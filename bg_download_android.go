//go:build android

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const foregroundStopGrace = 3 * time.Second

type androidDownloadLifecycle struct {
	mu        sync.Mutex
	active    int
	running   bool
	stopTimer *time.Timer
}

func newMobileDownloadLifecycle() bergamot.DownloadLifecycle {
	return &androidDownloadLifecycle{}
}

func (l *androidDownloadLifecycle) Begin(label string) (func(progress, total float64), func()) {
	text := "Downloading translation model…"
	if label == "runtime" {
		text = "Downloading translation engine…"
	} else if label != "" {
		text = fmt.Sprintf("Downloading %s model…", label)
	}

	l.mu.Lock()
	if l.stopTimer != nil {
		l.stopTimer.Stop()
		l.stopTimer = nil
	}
	l.active++
	needStart := !l.running
	l.running = true
	l.mu.Unlock()

	if needStart {
		payload, _ := json.Marshal(map[string]any{
			"title": "Meronpan",
			"text":  text,
		})
		application.Android.StartForegroundService(string(payload))
	} else {
		payload, _ := json.Marshal(map[string]any{
			"title":    "Meronpan",
			"text":     text,
			"progress": 0,
		})
		application.Android.StartForegroundService(string(payload))
	}

	var (
		updMu      sync.Mutex
		lastPct    = -1
		lastUpdate time.Time
		done       bool
	)

	update := func(progress, total float64) {
		if total <= 0 {
			return
		}
		pct := int(math.Round((progress / total) * 100))
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
		updMu.Lock()
		if done || pct == lastPct || (!lastUpdate.IsZero() && time.Since(lastUpdate) < 500*time.Millisecond && pct < 100) {
			updMu.Unlock()
			return
		}
		lastPct = pct
		lastUpdate = time.Now()
		updMu.Unlock()

		payload, _ := json.Marshal(map[string]any{
			"title":    "Meronpan",
			"text":     fmt.Sprintf("%s %d%%", text, pct),
			"progress": pct,
		})
		application.Android.StartForegroundService(string(payload))
	}

	var once sync.Once
	end := func() {
		once.Do(func() {
			updMu.Lock()
			done = true
			updMu.Unlock()

			l.mu.Lock()
			l.active--
			if l.active <= 0 {
				l.active = 0
				if l.stopTimer != nil {
					l.stopTimer.Stop()
				}
				l.stopTimer = time.AfterFunc(foregroundStopGrace, func() {
					l.mu.Lock()
					if l.active == 0 && l.running {
						l.running = false
						l.stopTimer = nil
						l.mu.Unlock()
						application.Android.StopForegroundService()
						return
					}
					l.mu.Unlock()
				})
			}
			l.mu.Unlock()
		})
	}
	return update, end
}
