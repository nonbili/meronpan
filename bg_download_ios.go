//go:build ios

package main

import (
	"sync"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type iosDownloadLifecycle struct {
	mu     sync.Mutex
	active int
}

func newMobileDownloadLifecycle() bergamot.DownloadLifecycle {
	return &iosDownloadLifecycle{}
}

func (l *iosDownloadLifecycle) Begin(_ string) (func(progress, total float64), func()) {
	l.mu.Lock()
	l.active++
	first := l.active == 1
	l.mu.Unlock()

	if first {
		// Request a background execution window (iOS caps this to ~30s on modern
		// versions, and expires cleanly via expirationHandler; longer absences
		// resume from the .part file via HTTP Range).
		application.IOS.BeginBackgroundTask(180)
	}

	var once sync.Once
	end := func() {
		once.Do(func() {
			l.mu.Lock()
			l.active--
			stop := l.active <= 0
			if l.active < 0 {
				l.active = 0
			}
			l.mu.Unlock()

			if stop {
				application.IOS.EndBackgroundTask()
			}
		})
	}
	return nil, end
}
