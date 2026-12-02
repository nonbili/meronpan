package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TabPref stores a persisted translation tab in <stateDir>/ui.json.
type TabPref struct {
	ID             string `json:"id"`
	SourceLanguage string `json:"sourceLanguage"`
	TargetLanguage string `json:"targetLanguage"`
	SourceText     string `json:"sourceText"`
}

// UIPrefs stores user-selected GUI defaults in <stateDir>/ui.json.
type UIPrefs struct {
	DefaultEngine          string    `json:"defaultEngine"`
	SourceLanguage         string    `json:"sourceLanguage,omitempty"`
	TargetLanguage         string    `json:"targetLanguage,omitempty"`
	Tabs                   []TabPref `json:"tabs,omitempty"`
	ActiveTabID            string    `json:"activeTabId,omitempty"`
	Theme                  string    `json:"theme,omitempty"`                  // "", "system", "light", or "dark"
	Language               string    `json:"language,omitempty"`               // "" (system default) or supported locale code
	AutoUpdateCheck        *bool     `json:"autoUpdateCheck,omitempty"`        // nil defaults to true
	DismissedUpdateVersion string    `json:"dismissedUpdateVersion,omitempty"` // version whose update banner was dismissed
	TrayMonochrome         *bool     `json:"trayMonochrome,omitempty"`         // nil defaults to true; ignored on Windows
	RecentSourceLanguages  []string  `json:"recentSourceLanguages,omitempty"`  // newest first, picked in the source picker
	RecentTargetLanguages  []string  `json:"recentTargetLanguages,omitempty"`  // newest first, picked in the target picker
}

// maxRecentLanguages is how many recent picks each language picker keeps.
const maxRecentLanguages = 5

// normalizeRecentLanguages trims the tags, drops blanks and repeats (keeping
// the newest), and caps the list.
func normalizeRecentLanguages(tags []string) []string {
	out := make([]string, 0, min(len(tags), maxRecentLanguages))
	seen := make(map[string]struct{}, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		key := strings.ToLower(tag)
		if _, dup := seen[key]; tag == "" || dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, tag)
		if len(out) == maxRecentLanguages {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func boolPtr(v bool) *bool { return &v }

var supportedUILanguages = map[string]struct{}{
	"ar": {}, "de": {}, "el": {}, "en": {}, "es": {}, "et": {},
	"fr": {}, "id": {}, "it": {}, "ja": {}, "ko": {}, "lv": {},
	"nl": {}, "pl": {}, "pt": {}, "pt_BR": {}, "ru": {}, "sv": {},
	"tr": {}, "uk": {}, "vi": {}, "zh_Hans": {}, "zh_Hant": {},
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

func normalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return "system"
	}
}

func normalizeTabs(tabs []TabPref, activeID string) ([]TabPref, string) {
	if len(tabs) == 0 {
		return nil, ""
	}
	seen := make(map[string]struct{}, len(tabs))
	out := make([]TabPref, 0, len(tabs))
	nextAuto := 1
	for _, tab := range tabs {
		id := strings.TrimSpace(tab.ID)
		if _, exists := seen[id]; id == "" || exists {
			for {
				candidate := fmt.Sprintf("tab-%d", nextAuto)
				nextAuto++
				if _, exists := seen[candidate]; !exists {
					id = candidate
					break
				}
			}
		}
		seen[id] = struct{}{}
		out = append(out, TabPref{
			ID:             id,
			SourceLanguage: strings.TrimSpace(tab.SourceLanguage),
			TargetLanguage: strings.TrimSpace(tab.TargetLanguage),
			SourceText:     tab.SourceText,
		})
	}
	active := strings.TrimSpace(activeID)
	if _, ok := seen[active]; !ok {
		active = out[0].ID
	}
	return out, active
}

func defaultUIPrefs() UIPrefs {
	return UIPrefs{Theme: "system", AutoUpdateCheck: boolPtr(true), TrayMonochrome: boolPtr(true)}
}

func loadUIPrefs(stateDir string) UIPrefs {
	if stateDir == "" {
		return defaultUIPrefs()
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "ui.json"))
	if err != nil {
		return defaultUIPrefs()
	}
	var p UIPrefs
	if err := json.Unmarshal(raw, &p); err != nil {
		return defaultUIPrefs()
	}
	p.DefaultEngine = strings.TrimSpace(p.DefaultEngine)
	p.SourceLanguage = strings.TrimSpace(p.SourceLanguage)
	p.TargetLanguage = strings.TrimSpace(p.TargetLanguage)
	p.Tabs, p.ActiveTabID = normalizeTabs(p.Tabs, p.ActiveTabID)
	if len(p.Tabs) == 0 && (p.SourceLanguage != "" || p.TargetLanguage != "") {
		p.Tabs = []TabPref{{
			ID:             "tab-1",
			SourceLanguage: p.SourceLanguage,
			TargetLanguage: p.TargetLanguage,
		}}
		p.ActiveTabID = "tab-1"
	}
	p.Theme = normalizeTheme(p.Theme)
	p.Language = normalizeUILanguage(p.Language)
	if p.AutoUpdateCheck == nil {
		p.AutoUpdateCheck = boolPtr(true)
	}
	if p.TrayMonochrome == nil {
		p.TrayMonochrome = boolPtr(true)
	}
	p.DismissedUpdateVersion = strings.TrimSpace(p.DismissedUpdateVersion)
	p.RecentSourceLanguages = normalizeRecentLanguages(p.RecentSourceLanguages)
	p.RecentTargetLanguages = normalizeRecentLanguages(p.RecentTargetLanguages)
	return p
}

func saveUIPrefs(stateDir string, p UIPrefs) error {
	if stateDir == "" {
		return nil
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	p.DefaultEngine = strings.TrimSpace(p.DefaultEngine)
	p.SourceLanguage = strings.TrimSpace(p.SourceLanguage)
	p.TargetLanguage = strings.TrimSpace(p.TargetLanguage)
	p.Tabs, p.ActiveTabID = normalizeTabs(p.Tabs, p.ActiveTabID)
	p.Theme = normalizeTheme(p.Theme)
	p.Language = normalizeUILanguage(p.Language)
	if p.AutoUpdateCheck == nil {
		p.AutoUpdateCheck = boolPtr(true)
	}
	if p.TrayMonochrome == nil {
		p.TrayMonochrome = boolPtr(true)
	}
	p.DismissedUpdateVersion = strings.TrimSpace(p.DismissedUpdateVersion)
	p.RecentSourceLanguages = normalizeRecentLanguages(p.RecentSourceLanguages)
	p.RecentTargetLanguages = normalizeRecentLanguages(p.RecentTargetLanguages)
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir, "ui.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
