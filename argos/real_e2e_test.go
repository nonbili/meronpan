package argos

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	meronpan "github.com/nonbili/meronpan/server"
)

// TestRealArgosEndToEnd is an opt-in end-to-end test that installs the real
// pinned python-build-standalone runtime + hash-pinned CTranslate2/SentencePiece
// wheels into a temp directory, downloads the real Argos en->sw model, and runs
// an actual English -> Swahili translation.
//
// Run with:
//
//	MERONPAN_TEST_REAL_ARGOS=1 go test -v -count=1 -timeout 10m ./argos -run TestRealArgosEndToEnd
func TestRealArgosEndToEnd(t *testing.T) {
	if os.Getenv("MERONPAN_TEST_REAL_ARGOS") != "1" {
		t.Skip("set MERONPAN_TEST_REAL_ARGOS=1 to run the real Argos end-to-end test")
	}

	stateDir := t.TempDir()
	mgr := NewRuntimeManager(RuntimeOptions{StateDir: stateDir})
	store := NewModelStore(ModelStoreOptions{StateDir: stateDir})

	// Poison PYTHONPATH (with a sitecustomize.py that writes a marker file) and
	// PIP_INDEX_URL / PIP_CONFIG_FILE to verify both pip and worker.py run isolated.
	poisonDir := t.TempDir()
	markerPath := filepath.Join(poisonDir, "pwned.marker")
	siteCustomize := "open(" + `"` + filepath.ToSlash(markerPath) + `"` + ", 'w').write('executed')\n"
	if err := os.WriteFile(filepath.Join(poisonDir, "sitecustomize.py"), []byte(siteCustomize), 0o600); err != nil {
		t.Fatalf("write sitecustomize.py: %v", err)
	}
	badPipConf := filepath.Join(poisonDir, "pip.conf")
	if err := os.WriteFile(badPipConf, []byte("[global]\nindex-url = http://127.0.0.1:1/invalid\n"), 0o600); err != nil {
		t.Fatalf("write pip.conf: %v", err)
	}
	t.Setenv("PYTHONPATH", poisonDir)
	t.Setenv("PIP_INDEX_URL", "http://127.0.0.1:1/invalid")
	t.Setenv("PIP_CONFIG_FILE", badPipConf)

	t0 := time.Now()
	if err := mgr.Install(t.Context(), nil); err != nil {
		t.Fatalf("RuntimeManager.Install: %v", err)
	}
	installDur := time.Since(t0)
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("sitecustomize.py was executed during venv/pip install (marker %s exists)", markerPath)
	}

	t1 := time.Now()
	idx, err := store.Index(t.Context())
	if err != nil {
		t.Fatalf("ModelStore.Index: %v", err)
	}
	plan, err := idx.PlanPair("en", "sw")
	if err != nil {
		t.Fatalf("PlanPair(en, sw): %v", err)
	}
	inst, err := store.EnsurePair(t.Context(), plan[0], nil)
	if err != nil {
		t.Fatalf("EnsurePair(en-sw): %v", err)
	}
	modelDur := time.Since(t1)

	eng := NewEngine(EngineOptions{
		Runtime: mgr,
		Models:  store,
		DetectLanguage: func(_ context.Context, _ string) (string, error) {
			return "en", nil
		},
	})
	defer func() { _ = eng.Close() }()

	input := "Good morning! Thank you very much for your help today.\n\nSee you tomorrow."
	t2 := time.Now()
	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           input,
		TargetLanguage: "sw",
	}, nil)
	if err != nil {
		t.Fatalf("Engine.Translate: %v", err)
	}
	translateDur := time.Since(t2)
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("sitecustomize.py was executed by argos worker (marker %s exists)", markerPath)
	}

	if res.Backend != BackendID {
		t.Fatalf("expected backend %q, got %q", BackendID, res.Backend)
	}
	if !strings.Contains(res.Text, "\n\n") {
		t.Fatalf("expected paragraph break preserved in output, got %q", res.Text)
	}
	if strings.EqualFold(strings.TrimSpace(res.Text), strings.TrimSpace(input)) {
		t.Fatalf("output looks untranslated: %q", res.Text)
	}

	// Second call reuses the warm worker + cached model.
	t3 := time.Now()
	res2, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Hello, how are you?",
		TargetLanguage: "sw",
	}, nil)
	if err != nil {
		t.Fatalf("second Engine.Translate: %v", err)
	}
	warmDur := time.Since(t3)

	root := mgr.RootDir()
	pythonMB := float64(dirSizeBytes(filepath.Join(root, "python"))) / (1024 * 1024)
	venvMB := float64(dirSizeBytes(filepath.Join(root, "venv"))) / (1024 * 1024)
	modelsMB := float64(dirSizeBytes(filepath.Join(root, "models"))) / (1024 * 1024)

	t.Logf("Argos real E2E succeeded:")
	t.Logf("  Runtime install time: %v", installDur.Round(time.Millisecond))
	t.Logf("  Model en-sw (%s) download time: %v (sha256=%s, license=%q)", inst.PackageVersion, modelDur.Round(time.Millisecond), inst.SHA256[:16], inst.License)
	t.Logf("  Cold translate time: %v -> %q", translateDur.Round(time.Millisecond), res.Text)
	t.Logf("  Warm translate time: %v -> %q", warmDur.Round(time.Millisecond), res2.Text)
	t.Logf("  Disk usage: python=%.1f MiB, venv=%.1f MiB, models(en-sw)=%.1f MiB, total=%.1f MiB",
		pythonMB, venvMB, modelsMB, pythonMB+venvMB+modelsMB)
}
