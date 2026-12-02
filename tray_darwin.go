//go:build darwin && !ios

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation

#import <Foundation/Foundation.h>

extern void goStartTray();

static inline void startTrayOnMainThread() {
    dispatch_async(dispatch_get_main_queue(), ^{
        goStartTray();
    });
}
*/
import "C"

import "fyne.io/systray"

// AppKit status items must be created on the main thread, which Wails owns;
// systray's external loop then runs on it.
func startTrayOnUIThread(_ *trayController) {
	C.startTrayOnMainThread()
}

//export goStartTray
func goStartTray() {
	if appTray != nil {
		appTray.start()
	}
}

// A template image lets the menu bar recolour the bun for light, dark and
// tinted bars. The fork's SetIcon clears the template flag again.
func applyPlatformTrayIcon(monochrome bool) error {
	if monochrome {
		systray.SetTemplateIcon(trayIconMonoPNG, trayIconMonoPNG)
	} else {
		systray.SetIcon(trayIconPNG)
	}
	return nil
}
