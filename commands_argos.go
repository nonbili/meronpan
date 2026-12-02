//go:build !android && !ios

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nonbili/meronpan/argos"
)

func (a *App) handleArgosCommand(command string, payload map[string]any) (any, error) {
	a.mu.RLock()
	ag := a.argos
	a.mu.RUnlock()

	switch command {
	case "argos.overview":
		if ag == nil {
			return argos.Overview{Pairs: []argos.PairStatus{}}, nil
		}
		return ag.Overview(a.baseContext())

	case "argos.install":
		if ag == nil || ag.Runtime() == nil {
			return nil, errors.New("argos not initialized")
		}
		installCtx, cancel := context.WithCancel(a.baseContext())
		a.inFlightMu.Lock()
		if a.argosInstallCancel != nil {
			a.argosInstallCancel()
		}
		a.argosInstallCancel = cancel
		a.inFlightMu.Unlock()
		defer func() {
			cancel()
			a.inFlightMu.Lock()
			a.argosInstallCancel = nil
			a.inFlightMu.Unlock()
		}()
		if err := ag.Runtime().Install(installCtx, func(progress, total float64) {
			a.emit("argos.installProgress", map[string]any{
				"progress": progress,
				"total":    total,
			})
		}); err != nil {
			return nil, err
		}
		return ag.Overview(a.baseContext())

	case "argos.cancelInstall":
		a.inFlightMu.Lock()
		cancel := a.argosInstallCancel
		a.argosInstallCancel = nil
		a.inFlightMu.Unlock()
		if cancel != nil {
			cancel()
		}
		return map[string]any{"ok": true}, nil

	case "argos.uninstall":
		if ag == nil || ag.Runtime() == nil {
			return nil, errors.New("argos not initialized")
		}
		ag.StopWorker()
		if err := ag.Runtime().Uninstall(); err != nil {
			return nil, err
		}
		return ag.Overview(a.baseContext())

	case "argos.downloadPair":
		if ag == nil {
			return nil, errors.New("argos not initialized")
		}
		pairKey, _ := payload["pairKey"].(string)
		pairKey = strings.TrimSpace(pairKey)
		if pairKey == "" {
			return nil, errors.New("pairKey is required")
		}
		if err := ag.DownloadPair(a.baseContext(), pairKey, func(progress, total float64) {
			a.emit("argos.downloadProgress", map[string]any{
				"pairKey":  pairKey,
				"progress": progress,
				"total":    total,
			})
		}); err != nil {
			return nil, err
		}
		return ag.Overview(a.baseContext())

	case "argos.deletePair":
		if ag == nil {
			return nil, errors.New("argos not initialized")
		}
		pairKey, _ := payload["pairKey"].(string)
		if err := ag.DeletePair(strings.TrimSpace(pairKey)); err != nil {
			return nil, err
		}
		return ag.Overview(a.baseContext())

	case "argos.check":
		if ag == nil {
			return argos.CheckResult{}, nil
		}
		text, _ := payload["text"].(string)
		target, _ := payload["targetLanguage"].(string)
		src, _ := payload["sourceLanguage"].(string)
		return ag.CheckTranslation(a.baseContext(), text, strings.TrimSpace(target), strings.TrimSpace(src)), nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}
