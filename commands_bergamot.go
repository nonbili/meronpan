package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
)

func (a *App) handleBergamotCommand(command string, payload map[string]any) (any, error) {
	a.mu.RLock()
	bg := a.bergamot
	a.mu.RUnlock()

	switch command {
	case "bergamot.pairs":
		if bg == nil {
			return bergamot.PairsOverview{Pairs: []bergamot.PairStatus{}}, nil
		}
		return bg.PairsOverview(a.baseContext())

	case "bergamot.downloadPair":
		if bg == nil {
			return nil, errors.New("bergamot not initialized")
		}
		pairKey, _ := payload["pairKey"].(string)
		pairKey = strings.TrimSpace(pairKey)
		if pairKey == "" {
			return nil, errors.New("pairKey is required")
		}
		if err := bg.DownloadPair(a.baseContext(), pairKey, func(progress, total float64) {
			a.emit("bergamot.downloadProgress", map[string]any{
				"pairKey":  pairKey,
				"progress": progress,
				"total":    total,
			})
		}); err != nil {
			return nil, err
		}
		return bg.PairsOverview(a.baseContext())

	case "bergamot.deletePair":
		if bg == nil {
			return nil, errors.New("bergamot not initialized")
		}
		pairKey, _ := payload["pairKey"].(string)
		if err := bg.DeletePair(strings.TrimSpace(pairKey)); err != nil {
			return nil, err
		}
		return bg.PairsOverview(a.baseContext())

	case "bergamot.check":
		if bg == nil {
			return bergamot.CheckResult{Problem: string(protocol.ProblemAgentNotFound)}, nil
		}
		text, _ := payload["text"].(string)
		target, _ := payload["targetLanguage"].(string)
		src, _ := payload["sourceLanguage"].(string)
		return bg.CheckTranslation(a.baseContext(), text, strings.TrimSpace(target), strings.TrimSpace(src)), nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}
