//go:build linux && !android

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type trayIconCall struct {
	pixmap          []byte
	name, themePath string
}

func stubTrayIcon(t *testing.T) (*[]trayIconCall, string) {
	t.Helper()
	var calls []trayIconCall
	root := t.TempDir()
	setIcon, dir := traySetIconWithName, trayIconDir
	traySetIconWithName = func(pixmap []byte, name, themePath string) {
		calls = append(calls, trayIconCall{pixmap, name, themePath})
	}
	trayIconDir = func() string { return root }
	trayIconFiles.Lock()
	trayIconFiles.dir = ""
	trayIconFiles.Unlock()
	t.Cleanup(func() { traySetIconWithName, trayIconDir = setIcon, dir })
	return &calls, root
}

func TestMonochromeTrayIconIsASymbolicIconTheShellCanRecolour(t *testing.T) {
	calls, root := stubTrayIcon(t)

	if err := applyPlatformTrayIcon(true); err != nil {
		t.Fatalf("applyPlatformTrayIcon(true): %v", err)
	}
	dir := filepath.Join(root, trayIconFilesVersion)
	got := (*calls)[0]
	if got.name != trayIconName || got.themePath != dir || !bytes.Equal(got.pixmap, trayFallbackMonoPNG) {
		t.Fatalf("mono icon = name %q path %q, want %q in %q with the grey fallback", got.name, got.themePath, trayIconName, dir)
	}
	svg, err := os.ReadFile(filepath.Join(dir, trayIconName+".svg"))
	if err != nil || !bytes.Equal(svg, traySymbolicSVG) {
		t.Fatalf("symbolic SVG not installed: %v", err)
	}
	if !bytes.Contains(svg, []byte(`fill="currentColor"`)) {
		t.Fatal("symbolic SVG must fill with currentColor so the shell can recolour it")
	}
}

func TestColourTrayIconReplacesTheSymbolicName(t *testing.T) {
	calls, _ := stubTrayIcon(t)

	if err := applyPlatformTrayIcon(true); err != nil {
		t.Fatal(err)
	}
	if err := applyPlatformTrayIcon(false); err != nil {
		t.Fatal(err)
	}
	got := (*calls)[1]
	if got.name != trayColourIconName || !bytes.Equal(got.pixmap, trayIconPNG) {
		t.Fatalf("colour icon = name %q, want %q with the colour pixmap", got.name, trayColourIconName)
	}
}

func TestTrayIconFallsBackToPixmapWithoutIconFiles(t *testing.T) {
	calls, root := stubTrayIcon(t)
	// A file where the icon directory should be makes installation fail.
	if err := os.WriteFile(filepath.Join(root, trayIconFilesVersion), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := applyPlatformTrayIcon(true); err == nil {
		t.Fatal("applyPlatformTrayIcon succeeded without icon files")
	}
	got := (*calls)[0]
	if got.name != "" || got.themePath != "" || !bytes.Equal(got.pixmap, trayFallbackMonoPNG) {
		t.Fatalf("fallback = name %q path %q, want only the grey pixmap", got.name, got.themePath)
	}
}

func TestOldTrayIconDirectoriesArePruned(t *testing.T) {
	_, root := stubTrayIcon(t)
	for _, name := range []string{"aaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbb", "keep-me"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := filepath.Join(root, "aaaaaaaaaaaaaaaaaaaaaaaa")
	past := mustStat(t, old).ModTime().Add(-3600e9)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}

	if _, err := writeTrayIcons(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"aaaaaaaaaaaaaaaaaaaaaaaa": false, // older of two previous versions
		"bbbbbbbbbbbbbbbbbbbbbbbb": true,  // newest previous version
		"keep-me":                  true,  // not ours
		trayIconFilesVersion:       true,
	} {
		if _, err := os.Stat(filepath.Join(root, name)); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", name, err == nil, want)
		}
	}
}

func mustStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
