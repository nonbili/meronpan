//go:build windows

package main

import (
	_ "embed"
	"runtime"

	"fyne.io/systray"
)

// The Win32 notification area takes an .ico.
//
//go:embed build/tray-color.ico
var trayIconICO []byte

// Windows keeps the colour icon: the setting isn't offered there.
func applyPlatformTrayIcon(bool) error {
	systray.SetIcon(trayIconICO)
	return nil
}

// trayLoop runs systray on one dedicated OS thread.
//
// Win32 queues a window's messages to the thread that created it, and only that
// thread's GetMessage sees them. systray.RunWithExternalLoop creates the tray
// window on the caller's goroutine but pumps messages from another, which Go may
// schedule on a different OS thread: the icon shows but clicks go unanswered.
// systray.Run creates the window and runs the loop back to back, so locking the
// goroutine to its thread keeps both on one. It blocks until Quit.
func trayLoop(ready, exit func()) (start, stop func()) {
	start = func() {
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			systray.Run(ready, exit)
		}()
	}
	return start, systray.Quit
}
