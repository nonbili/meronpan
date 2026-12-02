package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

func (a *App) handlePrefsCommand(command string, payload map[string]any) (any, error) {
	switch command {
	case "app.info":
		return map[string]any{
			"name":       "Meronpan",
			"version":    appVersion(),
			"background": a.startInBackground,
			// macOS (template image) and Linux (symbolic icon) recolour a
			// monochrome tray icon to suit the bar; Windows can't.
			"trayMonochromeSupported": trayMonochromeSupported,
		}, nil

	case "app.setLanguage":
		lang, _ := payload["language"].(string)
		a.updateTrayLanguage(lang)
		return map[string]any{"ok": true}, nil

	case "app.openExternal":
		rawURL, _ := payload["url"].(string)
		if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
			return nil, fmt.Errorf("invalid url %q", rawURL)
		}
		a.openExternal(rawURL)
		return map[string]any{"ok": true}, nil

	case "prefs.get":
		a.mu.RLock()
		prefs := a.prefs
		a.mu.RUnlock()
		return prefs, nil

	case "prefs.set":
		a.mu.Lock()
		next := a.prefs
		if v, ok := payload["defaultEngine"].(string); ok {
			next.DefaultEngine = strings.TrimSpace(v)
		}
		if rawTabs, ok := payload["tabs"]; ok {
			b, err := json.Marshal(rawTabs)
			if err != nil {
				a.mu.Unlock()
				return nil, fmt.Errorf("invalid tabs payload: %w", err)
			}
			var parsed []TabPref
			if err := json.Unmarshal(b, &parsed); err != nil {
				a.mu.Unlock()
				return nil, fmt.Errorf("invalid tabs payload: %w", err)
			}
			next.Tabs = parsed
		}
		if v, ok := payload["activeTabId"].(string); ok {
			next.ActiveTabID = strings.TrimSpace(v)
		}
		next.Tabs, next.ActiveTabID = normalizeTabs(next.Tabs, next.ActiveTabID)
		if v, ok := payload["theme"].(string); ok {
			next.Theme = normalizeTheme(v)
		}
		if v, ok := payload["language"].(string); ok {
			next.Language = normalizeUILanguage(v)
		}
		if v, ok := payload["autoUpdateCheck"].(bool); ok {
			next.AutoUpdateCheck = boolPtr(v)
		}
		if v, ok := payload["dismissedUpdateVersion"].(string); ok {
			next.DismissedUpdateVersion = strings.TrimSpace(v)
		}
		if v, ok := stringList(payload["recentSourceLanguages"]); ok {
			next.RecentSourceLanguages = normalizeRecentLanguages(v)
		}
		if v, ok := stringList(payload["recentTargetLanguages"]); ok {
			next.RecentTargetLanguages = normalizeRecentLanguages(v)
		}
		trayChanged := false
		if v, ok := payload["trayMonochrome"].(bool); ok {
			trayChanged = next.TrayMonochrome == nil || *next.TrayMonochrome != v
			next.TrayMonochrome = boolPtr(v)
		}
		err := saveUIPrefs(a.stateDir, next)
		if err == nil {
			a.prefs = next
		}
		a.mu.Unlock()
		if err == nil && trayChanged {
			a.updateTrayIcon(*next.TrayMonochrome)
		}
		return next, err

	case "window.resized":
		if a.windowTracker != nil {
			a.windowTracker.sampleAndSaveDebounced()
		}
		return map[string]any{"ok": true}, nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

// stringList reads a JSON array of strings from an IPC payload value,
// skipping entries that are not strings.
func stringList(raw any) ([]string, bool) {
	items, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}
