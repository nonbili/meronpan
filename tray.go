//go:build !android && !ios

package main

import (
	"log"
	"runtime"
	"sync"

	"fyne.io/systray"
)

// The tray uses fyne.io/systray (Meron's nonbili/systray fork, see go.mod)
// rather than Wails' own tray: only it can publish a named symbolic icon on
// Linux, which GNOME and KDE recolour to suit the panel, and switch a macOS
// status item between template and colour images. Wails keeps the SNI
// IconName private and never clears the macOS template flag once set.

// trayMonochromeSupported is true where a monochrome icon can follow the bar's
// colours. Windows has no such mechanism, so it keeps the colour icon and the
// setting isn't offered there.
const trayMonochromeSupported = runtime.GOOS != "windows"

const trayTitle = "Meronpan"

type trayController struct {
	app *App

	mu         sync.Mutex
	lang       string
	monochrome bool
	iconLive   bool // the first icon has been applied; later changes apply at once
	showItem   *systray.MenuItem
	quitItem   *systray.MenuItem

	stop     func()
	stopOnce sync.Once
}

// appTray is the process's one tray; systray itself is a singleton.
var appTray *trayController

// startTray starts the tray with the saved language and style, and routes later
// changes from the frontend to it.
func (a *App) startTray() {
	a.mu.RLock()
	prefs := a.prefs
	a.mu.RUnlock()
	t := &trayController{
		app:        a,
		lang:       prefs.Language,
		monochrome: prefs.TrayMonochrome == nil || *prefs.TrayMonochrome,
	}
	appTray = t
	a.bindTrayUpdater(t.setLanguage)
	a.bindTrayIconUpdater(t.setMonochrome)
	startTrayOnUIThread(t)
}

func (a *App) stopTray() {
	if appTray != nil {
		appTray.shutdown()
	}
}

func (t *trayController) start() {
	// Set before the Linux backend snapshots ItemIsMenu on publication, so a
	// click opens the window and the menu stays on secondary click.
	systray.SetOnTapped(t.app.ShowMainWindow)
	if runtime.GOOS == "linux" {
		// The StatusNotifierItem is published from what is set before the
		// loop starts; an icon name or title set later can be lost.
		t.mu.Lock()
		t.applyIconLocked()
		t.mu.Unlock()
		systray.SetTitle(trayTitle)
		systray.SetTooltip(trayTitle)
	}
	start, stop := trayLoop(t.ready, func() {})
	t.mu.Lock()
	t.stop = stop
	t.mu.Unlock()
	start()
}

func (t *trayController) ready() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if runtime.GOOS != "linux" {
		t.applyIconLocked()
	}
	if runtime.GOOS != "darwin" {
		// On macOS the title would render as text beside the icon.
		systray.SetTitle(trayTitle)
	}
	systray.SetTooltip(trayTitle)

	labels := trayLabelsForLanguage(t.lang)
	t.showItem = systray.AddMenuItem(labels.Show, labels.Show)
	systray.AddSeparator()
	t.quitItem = systray.AddMenuItem(labels.Quit, labels.Quit)
	go handleTrayClicks(t.showItem.ClickedCh, t.app.ShowMainWindow)
	go handleTrayClicks(t.quitItem.ClickedCh, t.app.Quit)
}

func handleTrayClicks(clicked <-chan struct{}, fn func()) {
	for range clicked {
		fn()
	}
}

func (t *trayController) setMonochrome(monochrome bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.monochrome = monochrome
	if t.iconLive {
		t.applyIconLocked()
	}
}

func (t *trayController) setLanguage(lang string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lang = lang
	if t.showItem == nil {
		return // ready reads t.lang when it builds the menu
	}
	labels := trayLabelsForLanguage(lang)
	t.showItem.SetTitle(labels.Show)
	t.showItem.SetTooltip(labels.Show)
	t.quitItem.SetTitle(labels.Quit)
	t.quitItem.SetTooltip(labels.Quit)
}

func (t *trayController) applyIconLocked() {
	t.iconLive = true
	if err := applyPlatformTrayIcon(trayMonochromeSupported && t.monochrome); err != nil {
		log.Printf("tray: icon files unavailable, using the fallback pixmap: %v", err)
	}
}

func (t *trayController) shutdown() {
	t.mu.Lock()
	stop := t.stop
	t.mu.Unlock()
	if stop == nil {
		return
	}
	t.stopOnce.Do(func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("tray: stop recovered: %v", recovered)
			}
		}()
		stop()
	})
}
