//go:build !android && !ios

package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nonbili/meronpan/server"
)

func TestBackgroundFlagParsing(t *testing.T) {
	if backgroundRequested(nil) {
		t.Fatalf("expected false for empty args")
	}
	if backgroundRequested([]string{"--other"}) {
		t.Fatalf("expected false without --background")
	}
	if !backgroundRequested([]string{"--background"}) {
		t.Fatalf("expected true with --background")
	}
}

func TestWindowClosingHidesToTrayUntilQuit(t *testing.T) {
	app := NewApp()
	var shown, hidden, quitCalls int
	app.bindRuntime(
		func() { shown++ },
		func() { hidden++ },
		func() { quitCalls++ },
		nil,
	)

	// Closing the window hides to tray and cancels the close.
	if !app.handleWindowClosing() {
		t.Fatalf("expected handleWindowClosing to cancel close and hide to tray")
	}
	if hidden != 1 || !app.windowHidden.Load() {
		t.Fatalf("hidden=%d windowHidden=%v, want 1/true", hidden, app.windowHidden.Load())
	}

	// Second instance without --background shows the window.
	app.HandleSecondInstanceLaunch([]string{"--background"})
	if shown != 0 {
		t.Fatalf("second instance with --background should not show window")
	}
	app.HandleSecondInstanceLaunch(nil)
	if shown != 1 || app.windowHidden.Load() {
		t.Fatalf("shown=%d windowHidden=%v, want 1/false", shown, app.windowHidden.Load())
	}

	// Explicit Quit allows closing.
	app.Quit()
	if quitCalls != 1 {
		t.Fatalf("quitCalls=%d, want 1", quitCalls)
	}
	if app.handleWindowClosing() {
		t.Fatalf("expected handleWindowClosing to allow close when quitting")
	}
}

func TestShouldQuitAllowsAppLevelQuit(t *testing.T) {
	app := NewApp()
	if !app.shouldQuit() {
		t.Fatalf("expected shouldQuit to return true")
	}
	if app.handleWindowClosing() {
		t.Fatalf("expected handleWindowClosing to allow close after shouldQuit")
	}
}

func TestBackgroundAppShowsWindowOnPairingRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen :0: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	app := NewApp()
	app.stateDir = t.TempDir()
	app.startInBackground = true
	app.windowHidden.Store(true)

	var mu sync.Mutex
	var shown int
	var emitted []string
	app.bindRuntime(
		func() {
			mu.Lock()
			shown++
			mu.Unlock()
		},
		func() {},
		func() {},
		func(name string, _ any) {
			mu.Lock()
			emitted = append(emitted, name)
			mu.Unlock()
		},
	)

	app.Startup(t.Context())
	defer app.Shutdown()

	if _, err := app.Invoke("mcp.setPort", map[string]any{"port": port}); err != nil {
		t.Fatalf("mcp.setPort(%d): %v", port, err)
	}

	pairDone := make(chan int, 1)
	go func() {
		resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/pair", port), "application/json", strings.NewReader(`{"clientName":"Meron","code":"123456"}`))
		if err != nil {
			pairDone <- 0
			return
		}
		_ = resp.Body.Close()
		pairDone <- resp.StatusCode
	}()

	var pairID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := app.Invoke("pairing.pending", nil)
		pending := raw.([]server.PendingPairing)
		if len(pending) > 0 {
			pairID = pending[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pairID == "" {
		t.Fatalf("expected pending pairing request")
	}

	mu.Lock()
	gotShown := shown
	gotEmitted := append([]string(nil), emitted...)
	mu.Unlock()
	if gotShown == 0 || app.windowHidden.Load() {
		t.Fatalf("expected background app to show window on pairing request (shown=%d hidden=%v)", gotShown, app.windowHidden.Load())
	}
	if len(gotEmitted) == 0 || gotEmitted[0] != "pairing.pending" {
		t.Fatalf("expected pairing.pending event, got %v", gotEmitted)
	}

	if _, err := app.Invoke("pairing.resolve", map[string]any{"id": pairID, "approve": true}); err != nil {
		t.Fatalf("pairing.resolve: %v", err)
	}
	if code := <-pairDone; code != http.StatusOK {
		t.Fatalf("pair HTTP status = %d, want 200", code)
	}
}
