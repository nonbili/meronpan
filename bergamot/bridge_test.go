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

func TestBridgeTranslateCancelAndNotReady(t *testing.T) {
	// Pre-populate offline store so bridge tests need no network.
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "bergamot-translator.wasm"), []byte("w"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "fasttext_wasm.wasm"), []byte("f"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "runtime-meta.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)

	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":3}`), 0o600)

	var eng *Engine
	var cancelEvents atomic.Int32
	blockTranslate := make(chan struct{})
	holdTranslate := atomic.Bool{}

	eng = NewEngine(EngineOptions{
		Store: store,
		Emit: func(name string, data any) {
			if name == "bergamot.cancel" {
				cancelEvents.Add(1)
				return
			}
			if name != "bergamot.job" {
				return
			}
			job := data.(JobRequest)
			go func() {
				if job.Type == "detect" {
					if strings.Contains(job.Text, "???") {
						eng.CompleteJob(JobReply{JobID: job.JobID, Problem: string(protocol.ProblemUnknownLanguage)})
						return
					}
					eng.CompleteJob(JobReply{JobID: job.JobID, SourceLanguage: "fr", Confidence: 0.99})
					return
				}
				if holdTranslate.Load() {
					<-blockTranslate
					return
				}
				out := make([]string, len(job.Segments))
				for i, s := range job.Segments {
					if s == "" {
						out[i] = ""
					} else {
						out[i] = "EN:" + s
					}
				}
				eng.CompleteJob(JobReply{JobID: job.JobID, Segments: out})
			}()
		},
	})
	defer func() { _ = eng.Close() }()

	// 1. Not ready -> ProblemAgentNotFound
	if eng.Available() {
		t.Fatalf("expected unavailable before SetWebViewStatus")
	}
	if _, err := eng.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil); err == nil {
		t.Fatalf("expected error when webview not ready")
	}

	// 2. Ready -> happy path preserves blank lines and rejoins hard wraps
	eng.SetWebViewStatus(true, "")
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

	// 5. Cancellation emits bergamot.cancel and exits promptly
	holdTranslate.Store(true)
	defer close(blockTranslate)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if _, err := eng.Translate(ctx, meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if cancelEvents.Load() == 0 {
		t.Fatalf("expected bergamot.cancel event on cancellation")
	}
}

func TestBergamotExplicitSourceLanguageSkipsDetection(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "bergamot-translator.wasm"), []byte("w"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "fasttext_wasm.wasm"), []byte("f"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "runtime-meta.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)
	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":3}`), 0o600)

	var mu sync.Mutex
	detectCalls := 0
	var eng *Engine
	eng = NewEngine(EngineOptions{
		Store: store,
		Emit: func(name string, data any) {
			if name != "bergamot.job" {
				return
			}
			job := data.(JobRequest)
			go func() {
				if job.Type == "detect" {
					mu.Lock()
					detectCalls++
					mu.Unlock()
					// Like fastText on a two-letter word: not confident.
					eng.CompleteJob(JobReply{JobID: job.JobID, Problem: string(protocol.ProblemUnknownLanguage), Confidence: 0.2})
					return
				}
				eng.CompleteJob(JobReply{JobID: job.JobID, Segments: []string{"EN:" + job.Segments[0]}})
			}()
		},
	})
	eng.SetWebViewStatus(true, "")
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

	// CheckTranslation honours a known source too (no detect job).
	if got := eng.CheckTranslation(t.Context(), "salut", "en", "fr"); got.Problem != "" || got.SourceLanguage != "fr" {
		t.Fatalf("check with known source: %+v", got)
	}
	if detectCalls != 1 {
		t.Fatalf("check with known source must skip detection, detect calls = %d", detectCalls)
	}
}
