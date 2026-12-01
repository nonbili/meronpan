package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// UIPrefs stores user-selected GUI defaults in <stateDir>/ui.json.
type UIPrefs struct {
	DefaultEngine          string `json:"defaultEngine"`
	TargetLanguage         string `json:"targetLanguage"`
	Theme                  string `json:"theme,omitempty"`                  // "", "system", "light", or "dark"
	Language               string `json:"language,omitempty"`               // "" (system default) or supported locale code
	AutoUpdateCheck        *bool  `json:"autoUpdateCheck,omitempty"`        // nil defaults to true
	DismissedUpdateVersion string `json:"dismissedUpdateVersion,omitempty"` // version whose update banner was dismissed
	TrayMonochrome         *bool  `json:"trayMonochrome,omitempty"`         // nil defaults to true; only macOS honours it
}

func boolPtr(v bool) *bool { return &v }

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
	p.TargetLanguage = strings.TrimSpace(p.TargetLanguage)
	p.Theme = normalizeTheme(p.Theme)
	p.Language = normalizeUILanguage(p.Language)
	if p.AutoUpdateCheck == nil {
		p.AutoUpdateCheck = boolPtr(true)
	}
	if p.TrayMonochrome == nil {
		p.TrayMonochrome = boolPtr(true)
	}
	p.DismissedUpdateVersion = strings.TrimSpace(p.DismissedUpdateVersion)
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
	p.TargetLanguage = strings.TrimSpace(p.TargetLanguage)
	p.Theme = normalizeTheme(p.Theme)
	p.Language = normalizeUILanguage(p.Language)
	if p.AutoUpdateCheck == nil {
		p.AutoUpdateCheck = boolPtr(true)
	}
	if p.TrayMonochrome == nil {
		p.TrayMonochrome = boolPtr(true)
	}
	p.DismissedUpdateVersion = strings.TrimSpace(p.DismissedUpdateVersion)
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
