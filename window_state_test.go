//go:build !android && !ios

package main

import (
	"os"
	"strings"
	"testing"
)

func TestWindowStatePersistenceAndBounds(t *testing.T) {
	dir := t.TempDir()

	// Default on missing file
	ws := loadWindowState(dir)
	if ws.Width != defaultWindowWidth || ws.Height != defaultWindowHeight || ws.Maximised {
		t.Fatalf("unexpected default windowState: %+v", ws)
	}

	// Legacy window.json containing x/y loads cleanly (ignores x/y)
	if err := os.WriteFile(windowStatePath(dir), []byte(`{"width":900,"height":540,"x":120,"y":80}`), 0o600); err != nil {
		t.Fatalf("write legacy window.json: %v", err)
	}
	reloaded := loadWindowState(dir)
	if reloaded.Width != 900 || reloaded.Height != 540 || reloaded.Maximised {
		t.Fatalf("unexpected reloaded legacy windowState: %+v", reloaded)
	}

	// Next save writes only size (no x/y fields)
	if err := saveWindowState(dir, reloaded); err != nil {
		t.Fatalf("saveWindowState: %v", err)
	}
	raw, err := os.ReadFile(windowStatePath(dir))
	if err != nil {
		t.Fatalf("read saved window.json: %v", err)
	}
	if strings.Contains(string(raw), `"x"`) || strings.Contains(string(raw), `"y"`) {
		t.Fatalf("saved window.json must not contain x/y:\n%s", string(raw))
	}

	// Too-small size is ignored on save
	if err := saveWindowState(dir, windowState{Width: 200, Height: 100}); err != nil {
		t.Fatalf("saveWindowState small: %v", err)
	}
	stillGood := loadWindowState(dir)
	if stillGood.Width != 900 || stillGood.Height != 540 {
		t.Fatalf("small size should not overwrite saved state: %+v", stillGood)
	}

	// Tracker remembers normal size, then keeps unmaximised size when maximised
	tracker := newWindowTracker(dir, stillGood)
	tracker.bindSampler(func() (int, int, bool, bool) {
		return 820, 500, false, true
	})
	tracker.rememberNow()
	afterNormal := loadWindowState(dir)
	if afterNormal.Width != 820 || afterNormal.Height != 500 || afterNormal.Maximised {
		t.Fatalf("after normal rememberNow: %+v", afterNormal)
	}

	tracker.bindSampler(func() (int, int, bool, bool) {
		return 1920, 1080, true, true
	})
	tracker.rememberNow()
	afterMax := loadWindowState(dir)
	if afterMax.Width != 820 || afterMax.Height != 500 || !afterMax.Maximised {
		t.Fatalf("maximised should keep unmaximised size 820x500: %+v", afterMax)
	}
}

func TestUIPrefsThemePersistence(t *testing.T) {
	dir := t.TempDir()
	if got := loadUIPrefs(dir).Theme; got != "system" {
		t.Fatalf("default theme = %q, want system", got)
	}
	if err := saveUIPrefs(dir, UIPrefs{DefaultEngine: "bergamot", TargetLanguage: "ja", Theme: "dark"}); err != nil {
		t.Fatalf("saveUIPrefs: %v", err)
	}
	loaded := loadUIPrefs(dir)
	if loaded.Theme != "dark" || loaded.TargetLanguage != "ja" || loaded.DefaultEngine != "bergamot" {
		t.Fatalf("unexpected loaded prefs: %+v", loaded)
	}
}
