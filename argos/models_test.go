package argos

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeFakeArgosModelZip(t *testing.T, pkgDir string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string]string{
		pkgDir + "/model/model.bin":              "fake-ctranslate2-model-bytes",
		pkgDir + "/model/shared_vocabulary.json": `["<unk>","<s>","</s>"]`,
		pkgDir + "/model/config.json":            `{}`,
		pkgDir + "/sentencepiece.model":          "fake-spm-bytes",
		pkgDir + "/metadata.json":                `{"package_version":"1.11","from_code":"en","to_code":"sw"}`,
		pkgDir + "/README.md":                    "# en_sw\n\nLicense: CC-BY-4.0 (OPUS / Wiktionary)\n",
		pkgDir + "/stanza/en/tokenize.pt":        "should-be-skipped-stanza-weights",
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip Create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("zip Write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip Close: %v", err)
	}
	return buf.Bytes()
}

func TestModelIndexPlanDownloadTOFUAndOffline(t *testing.T) {
	enSwZip := makeFakeArgosModelZip(t, "translate-en_sw-1_11")
	swEnZip := makeFakeArgosModelZip(t, "translate-sw_en-1_11")
	enDeZip := makeFakeArgosModelZip(t, "translate-en_de-1_9")

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			entries := []map[string]any{
				{
					"code": "translate-en_sw", "package_version": "1.9", "argos_version": "1.9",
					"from_code": "en", "to_code": "sw",
					"links": []string{srvURL + "/old.argosmodel"},
				},
				{
					"code": "translate-en_sw", "package_version": "1.11", "argos_version": "1.11",
					"from_code": "en", "to_code": "sw",
					"links": []string{srvURL + "/en_sw.argosmodel"},
				},
				{
					"code": "translate-sw_en", "package_version": "1.11", "argos_version": "1.11",
					"from_code": "sw", "to_code": "en",
					"links": []string{srvURL + "/sw_en.argosmodel"},
				},
				{
					"code": "translate-en_de", "package_version": "1.9", "argos_version": "1.9",
					"from_code": "en", "to_code": "de",
					"links": []string{srvURL + "/en_de.argosmodel"},
				},
				{
					"code": "translate-en_zt", "package_version": "1.9", "argos_version": "1.9",
					"from_code": "en", "to_code": "zt",
					"links": []string{srvURL + "/en_zt.argosmodel"},
				},
			}
			_ = json.NewEncoder(w).Encode(entries)
		case "/en_sw.argosmodel":
			_, _ = w.Write(enSwZip)
		case "/sw_en.argosmodel":
			_, _ = w.Write(swEnZip)
		case "/en_de.argosmodel":
			_, _ = w.Write(enDeZip)
		default:
			http.NotFound(w, r)
		}
	}))
	srvURL = srv.URL
	defer srv.Close()

	stateDir := t.TempDir()
	store := NewModelStore(ModelStoreOptions{
		StateDir:        stateDir,
		IndexURL:        srv.URL + "/index.json",
		HTTPClient:      srv.Client(),
		AllowHTTPInTest: true,
	})

	idx, err := store.Index(t.Context())
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	// Latest version (1.11 > 1.9) selected for en-sw.
	if got := idx.Pairs["en-sw"].PackageVersion; got != "1.11" {
		t.Fatalf("expected en-sw version 1.11, got %q", got)
	}
	// Argos "zt" canonicalizes to "zh-Hant".
	if _, ok := idx.Pairs["en-zh-Hant"]; !ok {
		t.Fatalf("expected zt to canonicalize to en-zh-Hant, pairs=%v", idx.Pairs)
	}

	// Direct pair plan.
	plan, err := idx.PlanPair("en-US", "sw")
	if err != nil || len(plan) != 1 || plan[0].PairKey != "en-sw" {
		t.Fatalf("unexpected en->sw plan: %+v, err=%v", plan, err)
	}
	// Pivot through English plan (sw -> de => sw-en + en-de).
	pivot, err := idx.PlanPair("sw", "de")
	if err != nil || len(pivot) != 2 || pivot[0].PairKey != "sw-en" || pivot[1].PairKey != "en-de" {
		t.Fatalf("unexpected sw->de pivot plan: %+v, err=%v", pivot, err)
	}
	// Unsupported pair.
	if _, err := idx.PlanPair("fr", "de"); !errors.Is(err, ErrUnsupportedLanguage) {
		t.Fatalf("expected ErrUnsupportedLanguage for fr->de, got %v", err)
	}

	// Download en->sw, verify TOFU SHA-256, license extraction, and stanza/ skipped.
	var progCalls int
	inst, err := store.EnsurePair(t.Context(), plan[0], func(done, total float64) {
		if done > 0 && total > 0 {
			progCalls++
		}
	})
	if err != nil {
		t.Fatalf("EnsurePair en-sw: %v", err)
	}
	if inst.SHA256 != sha256Hex(enSwZip) {
		t.Fatalf("TOFU sha256 mismatch: got %q want %q", inst.SHA256, sha256Hex(enSwZip))
	}
	if !strings.Contains(inst.License, "CC-BY") {
		t.Fatalf("expected extracted license containing CC-BY, got %q", inst.License)
	}
	if progCalls == 0 {
		t.Fatalf("expected progress callback to fire")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(inst.ModelDir), "stanza")); !os.IsNotExist(err) {
		t.Fatalf("stanza/ directory should have been skipped during extraction")
	}

	// Offline reuse: shut down server and open fresh ModelStore on same stateDir.
	srv.Close()
	offline := NewModelStore(ModelStoreOptions{
		StateDir:        stateDir,
		IndexURL:        srv.URL + "/index.json",
		AllowHTTPInTest: true,
	})
	offIdx, err := offline.Index(t.Context())
	if err != nil {
		t.Fatalf("offline Index: %v", err)
	}
	offInst, err := offline.EnsurePair(t.Context(), offIdx.Pairs["en-sw"], nil)
	if err != nil || offInst.SHA256 != inst.SHA256 {
		t.Fatalf("offline EnsurePair failed: %+v, err=%v", offInst, err)
	}
	if len(offline.ListDownloadedPairs()) != 1 {
		t.Fatalf("expected 1 downloaded pair, got %d", len(offline.ListDownloadedPairs()))
	}

	// DeletePair cleans up the model.
	if err := offline.DeletePair("en-sw"); err != nil {
		t.Fatalf("DeletePair: %v", err)
	}
	if len(offline.ListDownloadedPairs()) != 0 {
		t.Fatalf("expected 0 downloaded pairs after DeletePair")
	}
}
