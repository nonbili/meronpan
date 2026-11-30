package main

import (
	"embed"
	"encoding/json"
	"os"
	"path"
	"strings"
	"sync"
)

//go:embed locales/*.json
var localeCatalogFS embed.FS

type trayLabels struct {
	Show string
	Quit string
}

var (
	supportedUILanguages = map[string]struct{}{
		"ar": {}, "de": {}, "el": {}, "en": {}, "es": {}, "et": {},
		"fr": {}, "id": {}, "it": {}, "ja": {}, "ko": {}, "lv": {},
		"nl": {}, "pl": {}, "pt": {}, "pt_BR": {}, "ru": {}, "sv": {},
		"tr": {}, "uk": {}, "vi": {}, "zh_Hans": {}, "zh_Hant": {},
	}
	trayLabelsOnce sync.Once
	trayLabelsMap  map[string]trayLabels
)

func loadTrayLabelsMap() map[string]trayLabels {
	trayLabelsOnce.Do(func() {
		trayLabelsMap = make(map[string]trayLabels, len(supportedUILanguages))
		entries, err := localeCatalogFS.ReadDir("locales")
		if err != nil {
			return
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			lang := strings.TrimSuffix(entry.Name(), ".json")
			raw, err := localeCatalogFS.ReadFile(path.Join("locales", entry.Name()))
			if err != nil {
				continue
			}
			var catalog map[string]string
			if err := json.Unmarshal(raw, &catalog); err != nil {
				continue
			}
			trayLabelsMap[lang] = trayLabels{
				Show: strings.TrimSpace(catalog["tray.show"]),
				Quit: strings.TrimSpace(catalog["tray.quit"]),
			}
		}
	})
	return trayLabelsMap
}

// normalizeUILanguage returns the canonical supported locale code, or "" if
// unset or unsupported.
func normalizeUILanguage(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if _, ok := supportedUILanguages[trimmed]; ok {
		return trimmed
	}
	return ""
}

// resolveI18nLanguage maps a BCP-47 or POSIX locale string (e.g. "ja_JP.UTF-8",
// "zh-TW", "pt_BR") to a supported locale code, or "" if no match.
func resolveI18nLanguage(localeStr string) string {
	s := strings.TrimSpace(localeStr)
	if s == "" {
		return ""
	}
	// Strip POSIX encoding and modifier (e.g. ".UTF-8", "@euro").
	if idx := strings.IndexAny(s, ".@"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" || s == "C" || s == "POSIX" {
		return ""
	}
	normalized := strings.ReplaceAll(s, "_", "-")
	parts := strings.Split(normalized, "-")
	lang := strings.ToLower(parts[0])

	if lang == "zh" {
		for _, p := range parts[1:] {
			switch strings.ToLower(p) {
			case "hans":
				return "zh_Hans"
			case "hant":
				return "zh_Hant"
			}
		}
		if len(parts) > 1 {
			switch strings.ToUpper(parts[1]) {
			case "TW", "HK", "MO", "CHT":
				return "zh_Hant"
			}
		}
		return "zh_Hans"
	}

	if lang == "pt" {
		if len(parts) > 1 && strings.ToUpper(parts[1]) == "BR" {
			return "pt_BR"
		}
		return "pt"
	}

	if _, ok := supportedUILanguages[lang]; ok {
		return lang
	}
	return ""
}

// resolveSystemLanguage detects the active locale from standard POSIX env vars
// (LC_ALL, LC_MESSAGES, LANG) and falls back to "en".
func resolveSystemLanguage(getenv func(string) string) string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if resolved := resolveI18nLanguage(getenv(key)); resolved != "" {
			return resolved
		}
	}
	return "en"
}

func trayLabelsForLanguage(lang string) trayLabels {
	resolved := normalizeUILanguage(lang)
	if resolved == "" {
		resolved = resolveI18nLanguage(lang)
	}
	if resolved == "" {
		resolved = resolveSystemLanguage(os.Getenv)
	}
	m := loadTrayLabelsMap()
	labels := m[resolved]
	en := m["en"]
	if labels.Show == "" {
		labels.Show = en.Show
	}
	if labels.Show == "" {
		labels.Show = "Show"
	}
	if labels.Quit == "" {
		labels.Quit = en.Quit
	}
	if labels.Quit == "" {
		labels.Quit = "Quit"
	}
	return labels
}
