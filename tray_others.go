//go:build !darwin && !android && !ios

package main

func startTrayOnUIThread(t *trayController) {
	t.start()
}
