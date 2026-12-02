//go:build !android && !ios

package bergamot

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// withEmbeddedHelper swaps in a fake embedded helper and an isolated cache
// directory for the duration of a test.
func withEmbeddedHelper(t *testing.T, content []byte) string {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	t.Setenv("LocalAppData", cache)
	prev := embeddedHelper
	embeddedHelper = content
	embeddedHelperState.mu.Lock()
	embeddedHelperState.path = ""
	embeddedHelperState.mu.Unlock()
	t.Cleanup(func() {
		embeddedHelper = prev
		embeddedHelperState.mu.Lock()
		embeddedHelperState.path = ""
		embeddedHelperState.mu.Unlock()
	})
	root, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "meronpan", "bergamot-helper")
}

func TestEmbeddedHelperPathWritesAndReuses(t *testing.T) {
	root := withEmbeddedHelper(t, []byte("#!/bin/sh\necho helper v2\n"))
	stale := filepath.Join(root, "0000000000000000")
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}

	path, err := embeddedHelperPath()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "#!/bin/sh\necho helper v2\n" {
		t.Fatalf("helper = %q, %v", got, err)
	}
	if runtime.GOOS != "windows" && !isExecutableFile(path) {
		t.Fatalf("helper %s is not executable", path)
	}
	if filepath.Base(path) != helperBinaryName() {
		t.Fatalf("helper name = %s", filepath.Base(path))
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("helper from an older version was not pruned: %v", err)
	}

	again, err := embeddedHelperPath()
	if err != nil || again != path {
		t.Fatalf("second call = %q, %v; want %q", again, err, path)
	}
}

func TestEmbeddedHelperPathRepairsCorruptFile(t *testing.T) {
	withEmbeddedHelper(t, []byte("good helper"))
	path, err := embeddedHelperPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("bad helper!"), 0o755); err != nil {
		t.Fatal(err)
	}
	embeddedHelperState.mu.Lock()
	embeddedHelperState.path = ""
	embeddedHelperState.mu.Unlock()

	if _, err := embeddedHelperPath(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "good helper" {
		t.Fatalf("corrupt helper was not replaced: %q", got)
	}
}

func TestLaunchPathPrefersEmbeddedHelper(t *testing.T) {
	withEmbeddedHelper(t, []byte("embedded"))
	t.Setenv(HelperEnvVar, "")
	r := NewNativeRunner(NativeOptions{}).(*helperRunner)
	if !r.Available() {
		t.Fatal("runner with an embedded helper should be available")
	}
	path, err := r.launchPath()
	if err != nil {
		t.Fatal(err)
	}
	want, _ := embeddedHelperPath()
	if path != want {
		t.Fatalf("launch path = %q, want embedded %q", path, want)
	}

	override := filepath.Join(t.TempDir(), helperBinaryName())
	if err := os.WriteFile(override, []byte("override"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(HelperEnvVar, override)
	if path, _ := r.launchPath(); path != override {
		t.Fatalf("launch path = %q, want explicit override %q", path, override)
	}
}
