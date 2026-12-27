package bergamot

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	meronpan "github.com/nonbili/meronpan/server"
)

const sampleModelsFixture = `{
  "generated": "2026-11-30T00:00:00Z",
  "baseUrl": "https://models.example",
  "models": {
    "en-de": [
      {
        "architecture": "tiny",
        "releaseStatus": "Release Android",
        "sourceLanguage": "en",
        "targetLanguage": "de",
        "files": {
          "model": {"path": "models/en-de/android/model.bin.gz", "uncompressedSize": 100, "uncompressedHash": "aaa"},
          "lexicalShortlist": {"path": "models/en-de/android/lex.bin.gz"},
          "vocab": {"path": "models/en-de/android/vocab.spm.gz"}
        }
      },
      {
        "architecture": "base-memory",
        "releaseStatus": "Release",
        "sourceLanguage": "en",
        "targetLanguage": "de",
        "files": {
          "model": {"path": "models/en-de/rel/model.bin.gz", "uncompressedSize": 200, "uncompressedHash": "bbb"},
          "lexicalShortlist": {"path": "models/en-de/rel/lex.bin.gz"},
          "vocab": {"path": "models/en-de/rel/vocab.spm.gz"}
        }
      },
      {
        "architecture": "base",
        "releaseStatus": "Release Desktop",
        "sourceLanguage": "en",
        "targetLanguage": "de",
        "files": {
          "model": {"path": "models/en-de/desktop/model.bin.gz", "uncompressedSize": 300, "uncompressedHash": "ccc1111111111111"},
          "lexicalShortlist": {"path": "models/en-de/desktop/lex.bin.gz"},
          "vocab": {"path": "models/en-de/desktop/vocab.spm.gz"}
        }
      }
    ],
    "fr-en": [
      {
        "architecture": "base-memory",
        "releaseStatus": "Release",
        "sourceLanguage": "fr",
        "targetLanguage": "en",
        "files": {
          "model": {"path": "models/fr-en/r1/model.bin.gz", "uncompressedSize": 250, "uncompressedHash": "ddd1111111111111"},
          "lexicalShortlist": {"path": "models/fr-en/r1/lex.bin.gz"},
          "vocab": {"path": "models/fr-en/r1/vocab.spm.gz"}
        }
      }
    ],
    "en-ja": [
      {
        "architecture": "base-memory",
        "releaseStatus": "Release",
        "sourceLanguage": "en",
        "targetLanguage": "ja",
        "files": {
          "model": {"path": "models/en-ja/r1/model.bin.gz", "uncompressedSize": 310, "uncompressedHash": "eee1111111111111"},
          "lexicalShortlist": {"path": "models/en-ja/r1/lex.bin.gz"},
          "srcVocab": {"path": "models/en-ja/r1/srcvocab.spm.gz"},
          "trgVocab": {"path": "models/en-ja/r1/trgvocab.spm.gz"}
        }
      }
    ],
    "en-zh_hant": [
      {
        "architecture": "base-memory",
        "releaseStatus": "Release",
        "sourceLanguage": "en",
        "targetLanguage": "zh_hant",
        "files": {
          "model": {"path": "models/en-zh_hant/r1/model.bin.gz", "uncompressedSize": 320, "uncompressedHash": "fff1111111111111"},
          "lexicalShortlist": {"path": "models/en-zh_hant/r1/lex.bin.gz"},
          "srcVocab": {"path": "models/en-zh_hant/r1/srcvocab.spm.gz"},
          "trgVocab": {"path": "models/en-zh_hant/r1/trgvocab.spm.gz"}
        }
      }
    ],
    "en-xx": [
      {
        "architecture": "base",
        "releaseStatus": "Nightly",
        "sourceLanguage": "en",
        "targetLanguage": "xx",
        "files": {
          "model": {"path": "models/en-xx/n1/model.bin.gz", "uncompressedSize": 100, "uncompressedHash": "999"},
          "lexicalShortlist": {"path": "models/en-xx/n1/lex.bin.gz"},
          "vocab": {"path": "models/en-xx/n1/vocab.spm.gz"}
        }
      }
    ]
  }
}`

func TestParseRegistryAndPairPlanning(t *testing.T) {
	reg, err := ParseRegistry([]byte(sampleModelsFixture), "")
	if err != nil {
		t.Fatalf("ParseRegistry: %v", err)
	}
	if _, ok := reg.Pairs["en-xx"]; ok {
		t.Fatalf("Nightly model en-xx must not be included")
	}
	// Prefer Release Desktop over Release for en-de.
	enDe, ok := reg.Pairs["en-de"]
	if !ok || enDe.ReleaseStatus != "Release Desktop" || enDe.Architecture != "base" {
		t.Fatalf("expected Release Desktop for en-de, got %+v", enDe)
	}

	// Direct pair with split vocab (en-ja).
	plan, err := reg.PlanPair("en-US", "ja")
	if err != nil || len(plan) != 1 || plan[0].PairKey != "en-ja" || plan[0].Files.SrcVocab == nil {
		t.Fatalf("unexpected en->ja plan: %+v, err=%v", plan, err)
	}

	// Direct pair with zh_hant canonicalization.
	plan, err = reg.PlanPair("en", "zh-TW")
	if err != nil || len(plan) != 1 || plan[0].PairKey != "en-zh-Hant" {
		t.Fatalf("unexpected en->zh-TW plan: %+v, err=%v", plan, err)
	}

	// Pivot through English (fr -> de => fr-en + en-de).
	plan, err = reg.PlanPair("fr", "de")
	if err != nil || len(plan) != 2 || plan[0].PairKey != "fr-en" || plan[1].PairKey != "en-de" {
		t.Fatalf("unexpected fr->de pivot plan: %+v, err=%v", plan, err)
	}

	// Unsupported pair.
	if _, err := reg.PlanPair("ja", "de"); !errors.Is(err, ErrUnsupportedLanguage) {
		t.Fatalf("expected ErrUnsupportedLanguage for ja->de, got %v", err)
	}

	targets := reg.SupportedTargetLanguages()
	wantTargets := []string{"de", "en", "ja", "zh-Hant"}
	if !slices.Equal(targets, wantTargets) {
		t.Fatalf("SupportedTargetLanguages = %v, want %v", targets, wantTargets)
	}
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestStoreDownloaderProgressHashAtomicityAndOffline(t *testing.T) {
	modelV1 := []byte("fake-bergamot-model-v1-payload-bytes")
	modelV2 := []byte("fake-bergamot-model-v2-retrained-bytes")
	lexBytes := []byte("fake-lex-shortlist")
	vocabBytes := []byte("fake-vocab-spm")
	lidModel := []byte("fake-lid-ftz")

	var mu sync.Mutex
	corruptModel := false
	currentModel := modelV1
	currentHash := sha256Hex(modelV1)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cm := currentModel
		ch := currentHash
		corrupt := corruptModel
		mu.Unlock()

		switch r.URL.Path {
		case "/db/models.json":
			doc := map[string]any{
				"generated": "2026-11-30T00:00:00Z",
				"baseUrl":   srvURL,
				"models": map[string]any{
					"en-de": []map[string]any{{
						"architecture":   "base",
						"releaseStatus":  "Release Desktop",
						"sourceLanguage": "en",
						"targetLanguage": "de",
						"files": map[string]any{
							"model":            map[string]any{"path": "models/en-de/model.bin.gz", "uncompressedSize": len(cm), "uncompressedHash": ch},
							"lexicalShortlist": map[string]any{"path": "models/en-de/lex.bin.gz"},
							"vocab":            map[string]any{"path": "models/en-de/vocab.spm.gz"},
						},
					}},
				},
			}
			_ = json.NewEncoder(w).Encode(doc)
		case "/models/en-de/model.bin.gz":
			if corrupt {
				_, _ = w.Write(gzipBytes(t, []byte("corrupted-bytes")))
				return
			}
			_, _ = w.Write(gzipBytes(t, cm))
		case "/models/en-de/lex.bin.gz":
			_, _ = w.Write(gzipBytes(t, lexBytes))
		case "/models/en-de/vocab.spm.gz":
			_, _ = w.Write(gzipBytes(t, vocabBytes))
		case "/rs/buckets/main/collections/translations-identification-models/records":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"name": lidModelRecordName, "version": lidModelRecordVersion, "attachment": map[string]any{"location": "att/lid.ftz", "hash": sha256Hex(lidModel), "size": len(lidModel)}},
				},
			})
		case "/att/lid.ftz":
			_, _ = w.Write(lidModel)
		default:
			http.NotFound(w, r)
		}
	}))
	srvURL = srv.URL
	defer srv.Close()

	stateDir := t.TempDir()

	// 0. Swapped Remote Settings record hash is refused even though the server's
	// payload matches the record's own hash (default pinned hashes don't match fake bytes).
	unpinnedStore := NewStore(StoreOptions{
		StateDir:           t.TempDir(),
		ModelsBaseURL:      srv.URL,
		RemoteSettingsURL:  srv.URL + "/rs",
		AttachmentsBaseURL: srv.URL + "/",
		HTTPClient:         srv.Client(),
	})
	if _, err := unpinnedStore.EnsureRuntime(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "remote settings hash mismatch") {
		t.Fatalf("expected pinned runtime hash rejection for swapped record, got %v", err)
	}

	store := NewStore(StoreOptions{
		StateDir:           stateDir,
		ModelsBaseURL:      srv.URL,
		RemoteSettingsURL:  srv.URL + "/rs",
		AttachmentsBaseURL: srv.URL + "/",
		HTTPClient:         srv.Client(),
		PinnedRuntimeHashes: &RuntimeHashes{
			LIDModel: sha256Hex(lidModel),
		},
	})

	// 1. Runtime download + progress
	var rtProgressCalls int
	rt, err := store.EnsureRuntime(t.Context(), func(done, total float64) {
		if done > 0 && total > 0 {
			rtProgressCalls++
		}
	})
	if err != nil {
		t.Fatalf("EnsureRuntime: %v", err)
	}
	if rtProgressCalls == 0 || rt.LIDModel == "" {
		t.Fatalf("expected runtime progress and paths, got calls=%d rt=%+v", rtProgressCalls, rt)
	}

	// 2. Hash mismatch fails cleanly and leaves no final model.bin on disk
	reg, err := store.Registry(t.Context())
	if err != nil {
		t.Fatalf("Registry: %v", err)
	}
	mu.Lock()
	corruptModel = true
	mu.Unlock()
	if _, err := store.EnsurePair(t.Context(), reg.Pairs["en-de"], nil); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	if len(store.ListDownloadedPairs()) != 0 {
		t.Fatalf("corrupted download must not leave a downloadable pair on disk")
	}

	// 3. Valid download succeeds with progress
	mu.Lock()
	corruptModel = false
	mu.Unlock()
	var pairProgress int
	pf1, err := store.EnsurePair(t.Context(), reg.Pairs["en-de"], func(done, total float64) {
		if done > 0 && total > 0 {
			pairProgress++
		}
	})
	if err != nil {
		t.Fatalf("EnsurePair v1: %v", err)
	}
	if pairProgress == 0 || pf1.VersionKey != sha256Hex(modelV1)[:16] {
		t.Fatalf("unexpected v1 pair: calls=%d pf=%+v", pairProgress, pf1)
	}

	// 4. Superseded version cleanup when registry updates to v2
	mu.Lock()
	currentModel = modelV2
	currentHash = sha256Hex(modelV2)
	mu.Unlock()
	reg2, err := store.RefreshRegistry(t.Context())
	if err != nil {
		t.Fatalf("RefreshRegistry: %v", err)
	}
	pf2, err := store.EnsurePair(t.Context(), reg2.Pairs["en-de"], nil)
	if err != nil {
		t.Fatalf("EnsurePair v2: %v", err)
	}
	if pf2.VersionKey != sha256Hex(modelV2)[:16] {
		t.Fatalf("expected v2 version key, got %+v", pf2)
	}
	oldDir := filepath.Join(store.RootDir(), "pairs", "en-de", pf1.VersionKey)
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected old version dir %s to be cleaned up", oldDir)
	}

	// 5. Offline mode: shut down HTTP server, create fresh Store on same stateDir -> still works!
	srv.Close()
	offlineStore := NewStore(StoreOptions{
		StateDir:           stateDir,
		ModelsBaseURL:      srv.URL,
		RemoteSettingsURL:  srv.URL + "/rs",
		AttachmentsBaseURL: srv.URL + "/",
	})
	if _, err := offlineStore.EnsureRuntime(t.Context(), nil); err != nil {
		t.Fatalf("offline EnsureRuntime failed: %v", err)
	}
	offlineReg, err := offlineStore.Registry(t.Context())
	if err != nil {
		t.Fatalf("offline Registry failed: %v", err)
	}
	if _, err := offlineStore.EnsurePair(t.Context(), offlineReg.Pairs["en-de"], nil); err != nil {
		t.Fatalf("offline EnsurePair failed: %v", err)
	}
}

type recordingLifecycle struct{ got []float64 }

func (l *recordingLifecycle) Begin(string) (func(progress, total float64), func()) {
	return func(done, total float64) { l.got = append(l.got, done/total) }, func() {}
}

// The app and the Android notification show the same download, so their
// percentages have to agree.
func TestDownloadProgressMatchesLifecycle(t *testing.T) {
	model := bytes.Repeat([]byte("m"), 200)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/db/models.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"generated": "2026-11-30T00:00:00Z",
				"baseUrl":   srvURL,
				"models": map[string]any{"fr-en": []map[string]any{{
					"architecture":   "base",
					"releaseStatus":  "Release Desktop",
					"sourceLanguage": "fr",
					"targetLanguage": "en",
					"files": map[string]any{
						"model":            map[string]any{"path": "model.gz", "uncompressedSize": len(model), "uncompressedHash": sha256Hex(model)},
						"lexicalShortlist": map[string]any{"path": "lex.gz"},
						"vocab":            map[string]any{"path": "vocab.gz"},
					},
				}}},
			})
		case "/model.gz":
			raw := gzipBytes(t, model)
			w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
			_, _ = w.Write(raw[:len(raw)/4])
			w.(http.Flusher).Flush()
			time.Sleep(2 * downloadProgressInterval)
			_, _ = w.Write(raw[len(raw)/4:])
		default:
			_, _ = w.Write(gzipBytes(t, []byte("x")))
		}
	}))
	srvURL = srv.URL
	defer srv.Close()

	for name, download := range map[string]func(*Engine, func(done, total float64)) error{
		"translate": func(e *Engine, progress func(done, total float64)) error {
			_, err := e.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, progress)
			return err
		},
		"download": func(e *Engine, progress func(done, total float64)) error {
			return e.DownloadPair(t.Context(), "fr-en", progress)
		},
	} {
		t.Run(name, func(t *testing.T) {
			lifecycle := &recordingLifecycle{}
			store := NewStore(StoreOptions{
				StateDir:          t.TempDir(),
				ModelsBaseURL:     srv.URL,
				HTTPClient:        srv.Client(),
				DownloadLifecycle: lifecycle,
			})
			rtDir := filepath.Join(store.RootDir(), "runtime")
			if err := os.MkdirAll(rtDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := &fakeNativeRunner{}
			runner.available.Store(true)
			eng := NewEngine(EngineOptions{Store: store, Native: runner})
			defer func() { _ = eng.Close() }()

			var got []float64
			if err := download(eng, func(done, total float64) { got = append(got, done/total) }); err != nil {
				t.Fatal(err)
			}
			if len(lifecycle.got) < 2 || lifecycle.got[0] >= 0.5 {
				t.Fatalf("expected progress from early in the download, got %v", lifecycle.got)
			}
			if len(got) < len(lifecycle.got) || !slices.Equal(got[:len(lifecycle.got)], lifecycle.got) {
				t.Fatalf("app progress %v does not match lifecycle progress %v", got, lifecycle.got)
			}
		})
	}
}

func TestPairsOverviewDiskUsageBreakdown(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "bergamot-translator.wasm"), make([]byte, 5000), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "fasttext_wasm.wasm"), make([]byte, 2000), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), make([]byte, 3000), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "runtime-meta.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)

	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), make([]byte, 10000), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), make([]byte, 1000), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), make([]byte, 500), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":11500}`), 0o600)

	eng := NewEngine(EngineOptions{Store: store})
	defer func() { _ = eng.Close() }()

	ov, err := eng.PairsOverview(t.Context())
	if err != nil {
		t.Fatalf("PairsOverview: %v", err)
	}
	wantRuntime := int64(3000)
	if !ov.RuntimeDownloaded || ov.RuntimeDiskBytes != wantRuntime {
		t.Fatalf("RuntimeDownloaded=%v RuntimeDiskBytes=%d, want true/%d", ov.RuntimeDownloaded, ov.RuntimeDiskBytes, wantRuntime)
	}
	// Verify CleanupStaleWasmRuntime deletes stale WASM files while preserving lid.176.ftz.
	store.CleanupStaleWasmRuntime()
	for _, stale := range []string{"bergamot-translator.wasm", "fasttext_wasm.wasm", "runtime-meta.json"} {
		if _, err := os.Stat(filepath.Join(rtDir, stale)); !os.IsNotExist(err) {
			t.Fatalf("expected stale %s to be deleted", stale)
		}
	}
	if ok, sz := store.RuntimeStatus(); !ok || sz != wantRuntime {
		t.Fatalf("RuntimeStatus after cleanup = (%v, %d), want (true, %d)", ok, sz, wantRuntime)
	}
	if ov.ModelsDiskBytes != 11500 {
		t.Fatalf("ModelsDiskBytes=%d, want 11500", ov.ModelsDiskBytes)
	}
	if ov.TotalDiskBytes != ov.RuntimeDiskBytes+ov.ModelsDiskBytes {
		t.Fatalf("TotalDiskBytes=%d, want %d", ov.TotalDiskBytes, ov.RuntimeDiskBytes+ov.ModelsDiskBytes)
	}
}

func TestPairsOverviewOfflineSurfacesDownloadedAndLoadError(t *testing.T) {
	stateDir := t.TempDir()
	// Unreachable models URL and no cached models.json.
	store := NewStore(StoreOptions{
		StateDir:      stateDir,
		ModelsBaseURL: "http://127.0.0.1:1",
	})
	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), make([]byte, 1024), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), make([]byte, 512), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), make([]byte, 256), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":1792}`), 0o600)

	eng := NewEngine(EngineOptions{Store: store})
	defer func() { _ = eng.Close() }()

	ov, err := eng.PairsOverview(t.Context())
	if err != nil {
		t.Fatalf("PairsOverview offline returned error: %v", err)
	}
	if ov.LoadError == "" {
		t.Fatalf("expected non-empty LoadError when models.json fetch fails offline")
	}
	if len(ov.Pairs) != 1 || ov.Pairs[0].PairKey != "fr-en" || !ov.Pairs[0].Downloaded {
		t.Fatalf("expected already-downloaded fr-en pair surfaced offline, got %+v", ov.Pairs)
	}
}

func TestResumableDownloadsAcrossInterruptions(t *testing.T) {
	rawPayload := bytes.Repeat([]byte("raw-runtime-chunk-"), 4096) // ~73 KB
	rawHash := sha256Hex(rawPayload)

	modelRaw := bytes.Repeat([]byte("model-weights-data-"), 4096)
	modelHash := sha256Hex(modelRaw)
	modelGz := gzipBytes(t, modelRaw)

	var (
		mu              sync.Mutex
		rawRequests     int
		rawSawRange     bool
		modelRequests   int
		modelSawRange   bool
		cutFirstAttempt = true
	)

	serveWithRange := func(w http.ResponseWriter, r *http.Request, data []byte, isFirstCut bool) {
		rangeHdr := r.Header.Get("Range")
		if strings.HasPrefix(rangeHdr, "bytes=") {
			spec := strings.TrimPrefix(rangeHdr, "bytes=")
			parts := strings.SplitN(spec, "-", 2)
			var start int64
			_, _ = fmt.Sscanf(parts[0], "%d", &start)
			if start >= int64(len(data)) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			chunk := data[start:]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(chunk)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(chunk)
			return
		}
		if isFirstCut {
			// Advertise full Content-Length, send half, then hijack/close to simulate abrupt drop.
			half := len(data) / 2
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data[:half])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cut := cutFirstAttempt
		switch r.URL.Path {
		case "/raw.wasm":
			rawRequests++
			reqNum := rawRequests
			if r.Header.Get("Range") != "" {
				rawSawRange = true
			}
			mu.Unlock()
			serveWithRange(w, r, rawPayload, cut && reqNum == 1)
		case "/model.bin.gz":
			modelRequests++
			reqNum := modelRequests
			if r.Header.Get("Range") != "" {
				modelSawRange = true
			}
			mu.Unlock()
			serveWithRange(w, r, modelGz, cut && reqNum == 1)
		default:
			mu.Unlock()
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	store := NewStore(StoreOptions{
		StateDir:   t.TempDir(),
		HTTPClient: srv.Client(),
	})

	// 1. Raw download interrupted mid-stream, then resumed with Range.
	rawDest := filepath.Join(store.RootDir(), "runtime", "test.wasm")
	if err := store.downloadRawVerified(t.Context(), srv.URL+"/raw.wasm", rawDest, rawHash, nil); err == nil {
		t.Fatalf("expected first interrupted raw download to fail")
	}
	if !fileNonEmpty(rawDest + ".part") {
		t.Fatalf("expected .part file to be retained after interrupted raw download")
	}
	if err := store.downloadRawVerified(t.Context(), srv.URL+"/raw.wasm", rawDest, rawHash, nil); err != nil {
		t.Fatalf("resumed raw download failed: %v", err)
	}
	if !rawSawRange {
		t.Fatalf("expected second raw download to send Range header")
	}
	if !verifyFileSHA256(rawDest, rawHash) {
		t.Fatalf("resumed raw file failed SHA-256 verification")
	}
	if _, err := os.Stat(rawDest + ".part"); !os.IsNotExist(err) {
		t.Fatalf("expected .part file to be removed after raw completion")
	}

	// 2. Gzipped model download interrupted mid-stream, then resumed with Range and gunzipped.
	modelDest := filepath.Join(store.RootDir(), "pairs", "en-de", "v1", "model.bin")
	if _, err := store.downloadGunzipVerified(t.Context(), srv.URL+"/model.bin.gz", modelDest, modelHash, nil); err == nil {
		t.Fatalf("expected first interrupted gzip download to fail")
	}
	if !fileNonEmpty(modelDest + ".part") {
		t.Fatalf("expected .part file to be retained after interrupted gzip download")
	}
	n, err := store.downloadGunzipVerified(t.Context(), srv.URL+"/model.bin.gz", modelDest, modelHash, nil)
	if err != nil {
		t.Fatalf("resumed gzip download failed: %v", err)
	}
	if !modelSawRange {
		t.Fatalf("expected second gzip download to send Range header")
	}
	if n != int64(len(modelRaw)) || !verifyFileSHA256(modelDest, modelHash) {
		t.Fatalf("resumed gzip file mismatch: n=%d want=%d", n, len(modelRaw))
	}
	if _, err := os.Stat(modelDest + ".part"); !os.IsNotExist(err) {
		t.Fatalf("expected .part file to be removed after gzip completion")
	}

	// 3. Stale/corrupt .part file recovers automatically by retrying from byte 0.
	mu.Lock()
	cutFirstAttempt = false
	mu.Unlock()
	corruptDest := filepath.Join(store.RootDir(), "runtime", "recover.wasm")
	_ = os.MkdirAll(filepath.Dir(corruptDest), 0o700)
	_ = os.WriteFile(corruptDest+".part", []byte("corrupt-prefix-bytes"), 0o600)
	if err := store.downloadRawVerified(t.Context(), srv.URL+"/raw.wasm", corruptDest, rawHash, nil); err != nil {
		t.Fatalf("download with corrupt .part should recover via retry, got: %v", err)
	}
	if !verifyFileSHA256(corruptDest, rawHash) {
		t.Fatalf("recovered file failed SHA-256 verification")
	}
}

func TestBundledRuntimeNeverHitsNetworkAndServesFromBundleDir(t *testing.T) {
	bundleDir := t.TempDir()
	lidPayload := []byte("bundled-lid-model")
	_ = os.WriteFile(filepath.Join(bundleDir, "lid.176.ftz"), lidPayload, 0o644)

	// Any HTTP call to Remote Settings or Attachments must fail the test.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected network request when runtime is bundled: %s %s", r.Method, r.URL.Path)
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv.Close()

	store := NewStore(StoreOptions{
		StateDir:           t.TempDir(),
		RemoteSettingsURL:  srv.URL + "/rs",
		AttachmentsBaseURL: srv.URL + "/",
		HTTPClient:         srv.Client(),
		BundledRuntime:     true,
		BundledRuntimeDir:  bundleDir,
	})

	ok, diskBytes := store.RuntimeStatus()
	if !ok || diskBytes != 0 {
		t.Fatalf("RuntimeStatus = (%v, %d), want (true, 0)", ok, diskBytes)
	}

	rt, err := store.EnsureRuntime(t.Context(), nil)
	if err != nil {
		t.Fatalf("EnsureRuntime with BundledRuntime failed: %v", err)
	}
	if rt.LIDModel != "runtime/lid.176.ftz" {
		t.Fatalf("unexpected RuntimeFiles: %+v", rt)
	}
}

// A short text like "hi" can't be detected confidently; with an explicit
// source language Bergamot must skip detection and translate anyway.
