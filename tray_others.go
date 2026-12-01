//go:build !darwin

package main

func startTrayOnUIThread(t *trayController) {
	t.start()
}
