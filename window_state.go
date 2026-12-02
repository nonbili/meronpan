//go:build !android && !ios

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultWindowWidth  = 960
	defaultWindowHeight = 600
	minWindowWidth      = 480
	minWindowHeight     = 320
)

// windowState persists the main window size and maximised state in
// <stateDir>/window.json. Width and Height hold the unmaximised size, kept
// while the window is maximised so unmaximising after a restart restores it.
// Position is left to the window manager: Wayland does not let clients place
// themselves, and elsewhere a remembered position can land on a monitor that
// is gone.
type windowState struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximised bool `json:"maximised,omitempty"`
}

func windowStatePath(stateDir string) string {
	return filepath.Join(stateDir, "window.json")
}

func loadWindowState(stateDir string) windowState {
	ws := windowState{Width: defaultWindowWidth, Height: defaultWindowHeight}
	if stateDir == "" {
		return ws
	}
	raw, err := os.ReadFile(windowStatePath(stateDir))
	if err != nil {
		return ws
	}
	var saved windowState
	if err := json.Unmarshal(raw, &saved); err != nil {
		return ws
	}
	ws.Maximised = saved.Maximised
	if saved.Width >= minWindowWidth && saved.Height >= minWindowHeight {
		ws.Width = saved.Width
		ws.Height = saved.Height
	}
	return ws
}

func saveWindowState(stateDir string, ws windowState) error {
	if stateDir == "" {
		return nil
	}
	if ws.Width < minWindowWidth || ws.Height < minWindowHeight {
		return nil
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return err
	}
	path := windowStatePath(stateDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type windowTracker struct {
	mu        sync.Mutex
	stateDir  string
	sampleFn  func() (width, height int, maximised, ok bool)
	last      windowState
	saveTimer *time.Timer
}

func newWindowTracker(stateDir string, initial windowState) *windowTracker {
	return &windowTracker{
		stateDir: stateDir,
		last:     initial,
	}
}

func (t *windowTracker) bindSampler(fn func() (width, height int, maximised, ok bool)) {
	t.mu.Lock()
	t.sampleFn = fn
	t.mu.Unlock()
}

func (t *windowTracker) sampleAndSaveDebounced() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.sampleLocked() {
		return
	}
	if t.saveTimer == nil {
		t.saveTimer = time.AfterFunc(500*time.Millisecond, t.flush)
	} else {
		t.saveTimer.Reset(500 * time.Millisecond)
	}
}

func (t *windowTracker) rememberNow() {
	t.mu.Lock()
	t.sampleLocked()
	if t.saveTimer != nil {
		t.saveTimer.Stop()
		t.saveTimer = nil
	}
	ws := t.last
	dir := t.stateDir
	t.mu.Unlock()
	_ = saveWindowState(dir, ws)
}

func (t *windowTracker) flush() {
	t.mu.Lock()
	ws := t.last
	dir := t.stateDir
	t.mu.Unlock()
	_ = saveWindowState(dir, ws)
}

func (t *windowTracker) sampleLocked() bool {
	if t.sampleFn == nil {
		return false
	}
	w, h, maximised, ok := t.sampleFn()
	if !ok {
		return false
	}
	next := t.last
	if maximised {
		next.Maximised = true
	} else {
		if w < minWindowWidth || h < minWindowHeight {
			return false
		}
		next.Width = w
		next.Height = h
		next.Maximised = false
	}
	if next == t.last {
		return false
	}
	t.last = next
	return true
}
