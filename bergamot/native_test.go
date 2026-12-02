package bergamot

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	meronpan "github.com/nonbili/meronpan/server"
)

func TestParseRegistryForPlatformMobileVsDesktop(t *testing.T) {
	raw := `{
		"generated": "2026-01-01T00:00:00Z",
		"baseUrl": "https://example.invalid/models",
		"models": {
			"zh-en": [
				{
					"architecture": "base",
					"releaseStatus": "Release Desktop",
					"sourceLanguage": "zh",
					"targetLanguage": "en",
					"files": {
						"model": {"path": "zh-en/base/model.bin.gz", "uncompressedSize": 60000000, "uncompressedHash": "aaaa"},
						"lexicalShortlist": {"path": "zh-en/base/lex.bin.gz"},
						"vocab": {"path": "zh-en/base/vocab.spm.gz"}
					}
				},
				{
					"architecture": "base-memory",
					"releaseStatus": "Release Android",
					"sourceLanguage": "zh",
					"targetLanguage": "en",
					"files": {
						"model": {"path": "zh-en/mobile/model.bin.gz", "uncompressedSize": 44000000, "uncompressedHash": "bbbb"},
						"lexicalShortlist": {"path": "zh-en/mobile/lex.bin.gz"},
						"vocab": {"path": "zh-en/mobile/vocab.spm.gz"}
					}
				}
			],
			"fr-en": [
				{
					"architecture": "base-memory",
					"releaseStatus": "Release Android",
					"sourceLanguage": "fr",
					"targetLanguage": "en",
					"files": {
						"model": {"path": "fr-en/mobile/model.bin.gz", "uncompressedSize": 31000000, "uncompressedHash": "cccc"},
						"lexicalShortlist": {"path": "fr-en/mobile/lex.bin.gz"},
						"vocab": {"path": "fr-en/mobile/vocab.spm.gz"}
					}
				}
			]
		}
	}`

	desktop, err := ParseRegistryForPlatform([]byte(raw), "", false)
	if err != nil {
		t.Fatalf("desktop ParseRegistryForPlatform: %v", err)
	}
	if spec, ok := desktop.Pairs["zh-Hans-en"]; !ok || spec.Architecture != "base" || spec.ReleaseStatus != "Release Desktop" {
		t.Fatalf("desktop zh-Hans-en = %+v (ok=%v), want Release Desktop base", spec, ok)
	}
	if _, ok := desktop.Pairs["fr-en"]; ok {
		t.Fatalf("desktop should drop Release Android-only pair fr-en")
	}

	mobile, err := ParseRegistryForPlatform([]byte(raw), "", true)
	if err != nil {
		t.Fatalf("mobile ParseRegistryForPlatform: %v", err)
	}
	if spec, ok := mobile.Pairs["zh-Hans-en"]; !ok || spec.Architecture != "base-memory" || spec.ReleaseStatus != "Release Android" {
		t.Fatalf("mobile zh-Hans-en = %+v (ok=%v), want Release Android base-memory", spec, ok)
	}
	if spec, ok := mobile.Pairs["fr-en"]; !ok || spec.ReleaseStatus != "Release Android" {
		t.Fatalf("mobile should accept Release Android-only pair fr-en, got %+v (ok=%v)", spec, ok)
	}
}

type mockNativeRunner struct {
	detectLang string
	detectConf float64
	evictCount atomic.Int32
	closed     atomic.Bool
	lastModels []NativeModelSpec
	lastLID    string
}

func (m *mockNativeRunner) DetectLanguage(_ context.Context, lidModelPath, _ string) (string, float64, error) {
	m.lastLID = lidModelPath
	return m.detectLang, m.detectConf, nil
}

func (m *mockNativeRunner) Translate(_ context.Context, models []NativeModelSpec, segments []string) ([]string, error) {
	m.lastModels = append([]NativeModelSpec(nil), models...)
	out := make([]string, len(segments))
	for i, s := range segments {
		out[i] = "[tr]" + s
	}
	return out, nil
}

func (m *mockNativeRunner) EvictModels() {
	m.evictCount.Add(1)
}

func (m *mockNativeRunner) Close() error {
	m.closed.Store(true)
	return nil
}

func TestEngineWithNativeRunner(t *testing.T) {
	tmp := t.TempDir()
	rtDir := filepath.Join(tmp, "bundled-rt")
	if err := os.MkdirAll(rtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("dummy-lid"), 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewStore(StoreOptions{
		StateDir:          tmp,
		BundledRuntime:    true,
		BundledRuntimeDir: rtDir,
	})

	// Seed a cached registry and one downloaded pair (de-en) on disk.
	verHash := "1234567890abcdef1234567890abcdef"
	verKey := verHash[:16]
	pairDir := filepath.Join(store.RootDir(), "pairs", "de-en", verKey)
	if err := os.MkdirAll(pairDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"model.bin", "lex.bin", "vocab.spm"} {
		if err := os.WriteFile(filepath.Join(pairDir, f), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	metaBytes, _ := json.Marshal(pairMeta{
		PairKey:          "de-en",
		SourceLanguage:   "de",
		TargetLanguage:   "en",
		Architecture:     "base-memory",
		UncompressedHash: verHash,
		SizeBytes:        12,
	})
	if err := os.WriteFile(filepath.Join(pairDir, "meta.json"), metaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	regDoc := `{"baseUrl":"https://example.invalid","models":{"de-en":[{"architecture":"base-memory","releaseStatus":"Release","sourceLanguage":"de","targetLanguage":"en","files":{"model":{"path":"m.gz","uncompressedSize":12,"uncompressedHash":"` + verHash + `"},"lexicalShortlist":{"path":"l.gz"},"vocab":{"path":"v.gz"}}}]}}`
	if err := os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(regDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	mock := &mockNativeRunner{detectLang: "de", detectConf: 0.99}
	eng := NewEngine(EngineOptions{
		Store:  store,
		Native: mock,
	})
	if !eng.Available() || !eng.IsNative() {
		t.Fatalf("native engine should be available immediately without WebView status")
	}

	ctx := context.Background()
	res, err := eng.Translate(ctx, meronpan.TranslateRequest{
		TargetLanguage: "en",
		Text:           "Hallo Welt",
	}, nil)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if res.SourceLanguage != "de" || res.Text != "[tr]Hallo Welt" || res.Backend != BackendID {
		t.Fatalf("unexpected result: %+v", res)
	}
	if mock.lastLID != filepath.Join(rtDir, "lid.176.ftz") {
		t.Fatalf("LID path = %q, want %q", mock.lastLID, filepath.Join(rtDir, "lid.176.ftz"))
	}
	if len(mock.lastModels) != 1 || mock.lastModels[0].ModelPath != filepath.Join(pairDir, "model.bin") {
		t.Fatalf("unexpected native models: %+v", mock.lastModels)
	}

	eng.EvictModels()
	if mock.evictCount.Load() != 1 {
		t.Fatalf("EvictModels did not forward to native runner")
	}
	if err := eng.Close(); err != nil || !mock.closed.Load() {
		t.Fatalf("Close failed: err=%v closed=%v", err, mock.closed.Load())
	}
	if eng.Available() {
		t.Fatalf("engine should be unavailable after Close")
	}
}
