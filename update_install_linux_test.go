//go:build linux && !android

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func writeTarGz(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range entries {
		header := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReplaceTargetAppImage(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Meronpan.AppImage")
	if err := os.WriteFile(target, []byte("old image"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.AppImage")
	if err := os.WriteFile(payload, []byte("new image"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := replaceTarget(updateChannel{Kind: channelAppImage, Target: target}, payload); err != nil {
		t.Fatalf("replaceTarget: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new image" {
		t.Fatalf("target contents = %q, want %q", got, "new image")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("target mode = %v, want executable bit set", info.Mode().Perm())
	}
	assertNoLeftovers(t, dir, "Meronpan.AppImage")
}

func TestReplaceTargetTarball(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "meronpan")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.tar.gz")
	writeTarGz(t, payload, map[string]string{"meronpan": "new binary"})

	if err := replaceTarget(updateChannel{Kind: channelTarball, Target: target}, payload); err != nil {
		t.Fatalf("replaceTarget: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new binary" {
		t.Fatalf("target contents = %q, want %q", got, "new binary")
	}
	assertNoLeftovers(t, dir, "meronpan")
}

func TestReplaceTargetTarballInstallsHelper(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "meronpan")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.tar.gz")
	writeTarGz(t, payload, map[string]string{"meronpan": "new binary", "meronpan-bergamot": "new helper"})

	if err := replaceTarget(updateChannel{Kind: channelTarball, Target: target}, payload); err != nil {
		t.Fatalf("replaceTarget: %v", err)
	}
	for name, want := range map[string]string{"meronpan": "new binary", "meronpan-bergamot": "new helper"} {
		path := filepath.Join(dir, name)
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", name, got, err, want)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o755 {
			t.Fatalf("%s mode = %v, want 0755", name, info.Mode().Perm())
		}
	}
	assertNoLeftovers(t, dir, "meronpan", "meronpan-bergamot")
}

func TestReplaceTargetUnwritableDirStagesHelper(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only directory")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "meronpan")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.tar.gz")
	writeTarGz(t, payload, map[string]string{"meronpan": "new binary", "meronpan-bergamot": "new helper"})

	var helper string
	err := replaceTargetWithElevation(updateChannel{Kind: channelTarball, Target: target}, payload, func(_, helperSource, _ string) error {
		got, err := os.ReadFile(helperSource)
		if err != nil || string(got) != "new helper" {
			t.Fatalf("staged helper = %q, %v", got, err)
		}
		helper = helperSource
		return nil
	})
	if err != nil || helper == "" {
		t.Fatalf("error = %v, helper staged = %q", err, helper)
	}
}

func TestReplaceTargetTarballMissingBinary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "meronpan")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.tar.gz")
	writeTarGz(t, payload, map[string]string{"README": "nope"})

	err := replaceTarget(updateChannel{Kind: channelTarball, Target: target}, payload)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("error = %v, want not-found error", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old binary" {
		t.Fatalf("target was modified: %q", got)
	}
	assertNoLeftovers(t, dir, "meronpan")
}

func TestReplaceTargetRejectsManagedChannel(t *testing.T) {
	if err := replaceTarget(updateChannel{Kind: channelSnap, Managed: true}, "/dev/null"); err == nil {
		t.Fatal("expected error for store-managed channel")
	}
}

func TestReplaceTargetUnwritableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only directory")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "meronpan")
	if err := os.WriteFile(target, []byte("old binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	payload := filepath.Join(t.TempDir(), "meronpan-linux-amd64.AppImage")
	if err := os.WriteFile(payload, []byte("new image"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{channelAppImage, channelTarball} {
		t.Run(kind, func(t *testing.T) {
			if kind == channelTarball {
				writeTarGz(t, payload, map[string]string{"meronpan": "new image"})
			}
			cancelled := errors.New("authorization cancelled")
			var staged string
			err := replaceTargetWithElevation(updateChannel{Kind: kind, Target: target}, payload, func(source, _, dest string) error {
				staged = source
				if dest != target {
					t.Fatalf("target = %q, want %q", dest, target)
				}
				got, err := os.ReadFile(source)
				if err != nil || string(got) != "new image" {
					t.Fatalf("staged binary = %q, %v", got, err)
				}
				return cancelled
			})
			if !errors.Is(err, cancelled) {
				t.Fatalf("error = %v, want authorization cancellation", err)
			}
			if _, err := os.Stat(staged); !os.IsNotExist(err) {
				t.Fatalf("temporary binary was not cleaned up: %v", err)
			}
			got, _ := os.ReadFile(target)
			if string(got) != "old binary" {
				t.Fatalf("installed binary changed: %q", got)
			}
		})
	}
}

// End-to-end local Linux tarball update: serves a fake latest.json and a real
// .tar.gz containing an executable shell script, walks the updater through
// check -> download -> replaceTarget, and executes the replaced target to
// verify the new version runs.
func TestEndToEndLinuxTarballUpdate(t *testing.T) {
	installDir := t.TempDir()
	target := filepath.Join(installDir, "meronpan")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho v0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	tarPath := filepath.Join(t.TempDir(), "meronpan-linux-amd64.tar.gz")
	writeTarGz(t, tarPath, map[string]string{"meronpan": "#!/bin/sh\necho v99.0.0\n"})
	tarBytes, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(tarBytes)

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/meronpan-linux-amd64.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(tarBytes)
	})
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
		  "version": "99.0.0",
		  "pubDate": "2026-11-30T00:00:00Z",
		  "platforms": {"` + runtime.GOOS + `-` + runtime.GOARCH + `": {"tarball": {
		    "url": "` + srv.URL + `/meronpan-linux-amd64.tar.gz",
		    "sha256": "` + hex.EncodeToString(sum[:]) + `",
		    "size": ` + strconv.Itoa(len(tarBytes)) + `}}}
		}`))
	})

	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("MERONPAN_UPDATE_MANIFEST_URL", srv.URL+"/latest.json")

	app := &App{}
	ch := updateChannel{Kind: channelTarball, Target: target}
	app.updateChannelOnce.Do(func() { app.updateChannelValue = ch })
	u := app.ensureUpdater()

	if _, err := u.check(); err != nil {
		t.Fatalf("check: %v", err)
	}
	if _, err := u.startDownload(); err != nil {
		t.Fatalf("startDownload: %v", err)
	}
	waitForUpdateState(t, u, updateStateReady)

	u.mu.Lock()
	staged := u.stagedPath
	u.mu.Unlock()
	if err := replaceTarget(ch, staged); err != nil {
		t.Fatalf("replaceTarget: %v", err)
	}

	out, err := exec.Command(target).CombinedOutput()
	if err != nil {
		t.Fatalf("running updated binary: %v (%s)", err, out)
	}
	if strings.TrimSpace(string(out)) != "v99.0.0" {
		t.Fatalf("updated binary output = %q, want v99.0.0", strings.TrimSpace(string(out)))
	}
	assertNoLeftovers(t, installDir, "meronpan")
}

func assertNoLeftovers(t *testing.T, dir string, expected ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, name := range expected {
		allowed[name] = true
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] {
			t.Errorf("unexpected leftover file %q in install dir", entry.Name())
		}
	}
}
