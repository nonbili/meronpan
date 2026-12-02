package bergamot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

type fakeNativeRunner struct {
	available   atomic.Bool
	detectFn    func(ctx context.Context, lidPath, text string) (string, float64, error)
	translateFn func(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error)
	evictCount  atomic.Int32
	closed      atomic.Bool
}

func (f *fakeNativeRunner) Available() bool { return f.available.Load() }

func (f *fakeNativeRunner) UnavailableReason() string {
	if f.available.Load() {
		return ""
	}
	return "helper unavailable"
}

func (f *fakeNativeRunner) DetectLanguage(ctx context.Context, lidPath, text string) (string, float64, error) {
	if f.detectFn != nil {
		return f.detectFn(ctx, lidPath, text)
	}
	return "fr", 0.99, nil
}

func (f *fakeNativeRunner) Translate(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error) {
	if f.translateFn != nil {
		return f.translateFn(ctx, models, segments)
	}
	out := make([]string, len(segments))
	for i, s := range segments {
		if s == "" {
			out[i] = ""
		} else {
			out[i] = "EN:" + s
		}
	}
	return out, nil
}

func (f *fakeNativeRunner) EvictModels() { f.evictCount.Add(1) }
func (f *fakeNativeRunner) Close() error { f.closed.Store(true); return nil }

func TestEngineTranslateCancelAndNotReady(t *testing.T) {
	// Pre-populate offline store so engine tests need no network.
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)

	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":3}`), 0o600)

	holdTranslate := atomic.Bool{}
	runner := &fakeNativeRunner{
		detectFn: func(_ context.Context, _, text string) (string, float64, error) {
			if strings.Contains(text, "???") {
				return "", 0, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
			}
			return "fr", 0.99, nil
		},
		translateFn: func(ctx context.Context, _ []NativeModelSpec, segments []string) ([]string, error) {
			if holdTranslate.Load() {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			out := make([]string, len(segments))
			for i, s := range segments {
				if s == "" {
					out[i] = ""
				} else {
					out[i] = "EN:" + s
				}
			}
			return out, nil
		},
	}

	eng := NewEngine(EngineOptions{
		Store:  store,
		Native: runner,
	})
	defer func() { _ = eng.Close() }()

	// 1. Not ready -> ProblemAgentNotFound
	if eng.Available() {
		t.Fatalf("expected unavailable when runner reports unavailable")
	}
	if _, err := eng.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil); err == nil {
		t.Fatalf("expected error when runner not ready")
	}

	// 2. Ready -> happy path preserves blank lines and rejoins hard wraps
	runner.available.Store(true)
	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Bonjour tout le monde\n\nMerci beaucoup.",
		TargetLanguage: "en",
	}, nil)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.SourceLanguage != "fr" || res.Backend != BackendID || res.Text != "EN:Bonjour tout le monde\n\nEN:Merci beaucoup." {
		t.Fatalf("unexpected translate result: %+v", res)
	}

	// 3. Same language returns unchanged without downloading models
	same, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Bonjour",
		TargetLanguage: "fr",
	}, nil)
	if err != nil || same.Text != "Bonjour" || same.SourceLanguage != "fr" {
		t.Fatalf("unexpected same-language result: %+v, err=%v", same, err)
	}

	// 4. Unknown language
	_, err = eng.Translate(t.Context(), meronpan.TranslateRequest{Text: "???", TargetLanguage: "en"}, nil)
	var probErr *meronpan.ProblemError
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemUnknownLanguage {
		t.Fatalf("expected ProblemUnknownLanguage, got %v", err)
	}

	// 5. Cancellation propagates cleanly
	holdTranslate.Store(true)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if _, err := eng.Translate(ctx, meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestBergamotExplicitSourceLanguageSkipsDetection(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)
	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":3}`), 0o600)

	var mu sync.Mutex
	detectCalls := 0
	runner := &fakeNativeRunner{
		detectFn: func(_ context.Context, _, _ string) (string, float64, error) {
			mu.Lock()
			detectCalls++
			mu.Unlock()
			return "", 0.2, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
		},
		translateFn: func(_ context.Context, _ []NativeModelSpec, segments []string) ([]string, error) {
			return []string{"EN:" + segments[0]}, nil
		},
	}
	runner.available.Store(true)

	eng := NewEngine(EngineOptions{
		Store:  store,
		Native: runner,
	})
	defer func() { _ = eng.Close() }()

	// Without a source language: detection fails -> unknown_language.
	_, err := eng.Translate(t.Context(), meronpan.TranslateRequest{Text: "hi", TargetLanguage: "en"}, nil)
	if problem, _ := meronpan.ProblemOf(err); problem != protocol.ProblemUnknownLanguage {
		t.Fatalf("expected unknown_language without source, got %v", err)
	}
	if detectCalls != 1 {
		t.Fatalf("expected 1 detect call, got %d", detectCalls)
	}

	// With an explicit source language: no detection, translation succeeds.
	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{Text: "salut", TargetLanguage: "en", SourceLanguage: "fr"}, nil)
	if err != nil {
		t.Fatalf("translate with explicit source: %v", err)
	}
	if res.SourceLanguage != "fr" || res.Text != "EN:salut" {
		t.Fatalf("unexpected result %+v", res)
	}
	mu.Lock()
	defer mu.Unlock()
	if detectCalls != 1 {
		t.Fatalf("explicit source must skip detection, detect calls = %d", detectCalls)
	}

	// CheckTranslation honours a known source too (no detect call).
	if got := eng.CheckTranslation(t.Context(), "salut", "en", "fr"); got.Problem != "" || got.SourceLanguage != "fr" {
		t.Fatalf("check with known source: %+v", got)
	}
	if detectCalls != 1 {
		t.Fatalf("check with known source must skip detection, detect calls = %d", detectCalls)
	}
}
