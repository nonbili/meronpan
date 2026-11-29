package argos

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeFakePythonTarGz(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	pyRel := "python/bin/python3"
	if runtime.GOOS == "windows" {
		pyRel = "python/python.exe"
	}
	payload := []byte("#!/bin/sh\necho fake-python\n")
	hdr := &tar.Header{
		Name:     pyRel,
		Mode:     0o755,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("tar WriteHeader: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("tar Write: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestRuntimeInstallHashVerificationAndStateMachine(t *testing.T) {
	archive := makeFakePythonTarGz(t)
	goodHash := sha256Hex(archive)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/python.tar.gz":
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Wrong SHA-256 must fail and leave no installed runtime on disk.
	badState := t.TempDir()
	badMgr := NewRuntimeManager(RuntimeOptions{
		StateDir: badState,
		PythonRelease: &PythonRelease{
			URL:                  srv.URL + "/python.tar.gz",
			SHA256:               strings.Repeat("0", 64),
			ArchiveBytes:         int64(len(archive)),
			EstimatedWheelsBytes: 1000,
		},
		HTTPClient: srv.Client(),
	})
	if err := badMgr.Install(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
	if badMgr.Installed() {
		t.Fatalf("failed install must not report Installed() == true")
	}

	// 2. Happy-path install with fake RunCommand creates venv python & metadata.
	stateDir := t.TempDir()
	var ranCmds [][]string
	mgr := NewRuntimeManager(RuntimeOptions{
		StateDir: stateDir,
		PythonRelease: &PythonRelease{
			URL:                  srv.URL + "/python.tar.gz",
			SHA256:               goodHash,
			ArchiveBytes:         int64(len(archive)),
			EstimatedWheelsBytes: 1000,
		},
		HTTPClient: srv.Client(),
		RunCommand: func(_ context.Context, name string, args ...string) error {
			ranCmds = append(ranCmds, append([]string{name}, args...))
			// Verify `python -I -m venv <dir>` uses isolated mode and create fake venv python.
			if len(args) >= 4 && args[0] == "-I" && args[1] == "-m" && args[2] == "venv" {
				venvDir := args[3]
				venvPy := filepath.Join(venvDir, "bin", "python")
				if runtime.GOOS == "windows" {
					venvPy = filepath.Join(venvDir, "Scripts", "python.exe")
				}
				if err := os.MkdirAll(filepath.Dir(venvPy), 0o700); err != nil {
					return err
				}
				return os.WriteFile(venvPy, []byte("#!/bin/sh\n"), 0o700)
			}
			// Verify pip is invoked with -I, --isolated, --require-hashes, --only-binary=:all:.
			if len(args) >= 4 && args[1] == "-m" && args[2] == "pip" && args[3] == "install" {
				joined := strings.Join(args, " ")
				if args[0] != "-I" || !strings.Contains(joined, "--isolated") || !strings.Contains(joined, "--require-hashes") || !strings.Contains(joined, "--only-binary=:all:") {
					t.Errorf("pip install must enforce -I --isolated --require-hashes --only-binary=:all:, got: %s", joined)
				}
			}
			return nil
		},
	})

	if mgr.Installed() {
		t.Fatalf("expected Installed() == false before Install")
	}
	var progressCalls int
	if err := mgr.Install(t.Context(), func(done, total float64) {
		if total > 0 {
			progressCalls++
		}
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !mgr.Installed() || progressCalls == 0 {
		t.Fatalf("expected Installed()==true and progressCalls>0, got installed=%v calls=%d", mgr.Installed(), progressCalls)
	}
	st := mgr.Status()
	if !st.Installed || !st.Supported || st.DiskBytes <= 0 {
		t.Fatalf("unexpected Status after Install: %+v", st)
	}
	if len(ranCmds) < 2 {
		t.Fatalf("expected venv + pip commands, got %d", len(ranCmds))
	}

	// 3. Repair re-installs cleanly.
	if err := mgr.Repair(t.Context(), nil); err != nil {
		t.Fatalf("Repair: %v", err)
	}
	if !mgr.Installed() {
		t.Fatalf("expected Installed()==true after Repair")
	}

	// 4. Uninstall removes runtime completely.
	if err := mgr.Uninstall(); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if mgr.Installed() {
		t.Fatalf("expected Installed()==false after Uninstall")
	}
}

func TestIsolatedPythonEnvAndSiteCustomizeBlocked(t *testing.T) {
	// 1. isolatedPythonEnv drops all PYTHON*, PIP_*, and unrelated vars while
	// keeping PATH/HOME/TMP/locale/proxy/CA vars and setting PYTHONNOUSERSITE/PYTHONDONTWRITEBYTECODE.
	in := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/example",
		"TMPDIR=/tmp",
		"LANG=en_US.UTF-8",
		"LC_ALL=C.UTF-8",
		"HTTPS_PROXY=http://proxy.example:8080",
		"PYTHONPATH=/evil/dir",
		"PYTHONHOME=/evil/home",
		"PYTHONSTARTUP=/evil/startup.py",
		"PIP_INDEX_URL=http://evil.invalid/simple",
		"PIP_EXTRA_INDEX_URL=http://evil.invalid/extra",
		"PIP_TRUSTED_HOST=evil.invalid",
		"PIP_CONFIG_FILE=/evil/pip.conf",
		"SECRET_TOKEN=do-not-leak",
	}
	got := isolatedPythonEnv(in)
	gotMap := make(map[string]string, len(got))
	for _, kv := range got {
		k, v, ok := strings.Cut(kv, "=")
		if ok {
			gotMap[k] = v
		}
	}
	for _, kept := range []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "HTTPS_PROXY"} {
		if gotMap[kept] == "" {
			t.Fatalf("expected %s to be preserved in isolatedPythonEnv, got %v", kept, got)
		}
	}
	for _, dropped := range []string{"PYTHONPATH", "PYTHONHOME", "PYTHONSTARTUP", "PIP_INDEX_URL", "PIP_EXTRA_INDEX_URL", "PIP_TRUSTED_HOST", "PIP_CONFIG_FILE", "SECRET_TOKEN"} {
		if _, exists := gotMap[dropped]; exists {
			t.Fatalf("expected %s to be dropped by isolatedPythonEnv, got %v", dropped, got)
		}
	}
	if gotMap["PYTHONNOUSERSITE"] != "1" || gotMap["PYTHONDONTWRITEBYTECODE"] != "1" {
		t.Fatalf("expected PYTHONNOUSERSITE=1 and PYTHONDONTWRITEBYTECODE=1, got %v", gotMap)
	}

	// 2. Engine.defaultWorkerCommand passes -I -u <script>.
	mgr := NewRuntimeManager(RuntimeOptions{StateDir: t.TempDir()})
	eng := NewEngine(EngineOptions{Runtime: mgr})
	name, args := eng.defaultWorkerCommand("/tmp/worker.py")
	if name != mgr.VenvPythonPath() || len(args) != 3 || args[0] != "-I" || args[1] != "-u" || args[2] != "/tmp/worker.py" {
		t.Fatalf("unexpected defaultWorkerCommand: name=%q args=%v", name, args)
	}

	// 3. With real system python3 (when available), verify PYTHONPATH pointing to a
	// dir with sitecustomize.py does NOT execute under -I + isolatedPythonEnv.
	if _, err := exec.LookPath("python3"); err != nil {
		return
	}
	poisonDir := t.TempDir()
	markerPath := filepath.Join(poisonDir, "pwned.marker")
	siteCustomize := "open(" + `"` + filepath.ToSlash(markerPath) + `"` + ", 'w').write('executed')\n"
	if err := os.WriteFile(filepath.Join(poisonDir, "sitecustomize.py"), []byte(siteCustomize), 0o600); err != nil {
		t.Fatalf("write sitecustomize.py: %v", err)
	}
	t.Setenv("PYTHONPATH", poisonDir)

	cmd := exec.Command("python3", "-I", "-u", "-c", "import os, sys; assert 'PYTHONPATH' not in os.environ")
	cmd.Env = isolatedPythonEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("isolated python3 failed: %v (%s)", err, string(out))
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("sitecustomize.py executed despite -I and isolatedPythonEnv")
	}
}
