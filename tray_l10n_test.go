//go:build !android && !ios

package main

import (
	"testing"
)

func TestResolveI18nLanguage(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"en_US.UTF-8", "en"},
		{"ja_JP.UTF-8", "ja"},
		{"ar_EG.UTF-8", "ar"},
		{"zh_CN.UTF-8", "zh_Hans"},
		{"zh-Hans-SG", "zh_Hans"},
		{"zh_TW.UTF-8", "zh_Hant"},
		{"zh-HK", "zh_Hant"},
		{"zh-Hant", "zh_Hant"},
		{"pt_BR.UTF-8", "pt_BR"},
		{"pt-BR", "pt_BR"},
		{"pt_PT.UTF-8", "pt"},
		{"de_DE@euro", "de"},
		{"C", ""},
		{"POSIX", ""},
		{"C.UTF-8", ""},
		{"xx_YY.UTF-8", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := resolveI18nLanguage(tc.in); got != tc.want {
			t.Errorf("resolveI18nLanguage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveSystemLanguagePrecedence(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	if got := resolveSystemLanguage(env(map[string]string{
		"LC_ALL":      "ja_JP.UTF-8",
		"LC_MESSAGES": "fr_FR.UTF-8",
		"LANG":        "de_DE.UTF-8",
	})); got != "ja" {
		t.Fatalf("LC_ALL should win, got %q", got)
	}
	if got := resolveSystemLanguage(env(map[string]string{
		"LC_ALL":      "C",
		"LC_MESSAGES": "fr_FR.UTF-8",
		"LANG":        "de_DE.UTF-8",
	})); got != "fr" {
		t.Fatalf("LC_MESSAGES should win when LC_ALL=C, got %q", got)
	}
	if got := resolveSystemLanguage(env(map[string]string{
		"LANG": "pt_BR.UTF-8",
	})); got != "pt_BR" {
		t.Fatalf("LANG should resolve pt_BR, got %q", got)
	}
	if got := resolveSystemLanguage(env(map[string]string{})); got != "en" {
		t.Fatalf("empty env should fall back to en, got %q", got)
	}
}

func TestTrayLabelsForAllSupportedLanguages(t *testing.T) {
	for lang := range supportedUILanguages {
		labels := trayLabelsForLanguage(lang)
		if labels.Show == "" || labels.Quit == "" {
			t.Errorf("trayLabelsForLanguage(%q) = %+v, want non-empty Show and Quit", lang, labels)
		}
	}
	ja := trayLabelsForLanguage("ja")
	if ja.Show != "表示" || ja.Quit != "終了" {
		t.Errorf("trayLabelsForLanguage(ja) = %+v, want {表示 終了}", ja)
	}
	ar := trayLabelsForLanguage("ar")
	if ar.Show != "إظهار" || ar.Quit != "إنهاء" {
		t.Errorf("trayLabelsForLanguage(ar) = %+v, want {إظهار إنهاء}", ar)
	}
}

func TestPrefsLanguagePersistenceAndSetLanguageCommand(t *testing.T) {
	dir := t.TempDir()
	app := &App{stateDir: dir, prefs: loadUIPrefs(dir)}

	var updatedLang string
	app.bindTrayUpdater(func(lang string) {
		updatedLang = lang
	})

	if _, err := app.Invoke("prefs.set", map[string]any{"language": "ja"}); err != nil {
		t.Fatalf("prefs.set failed: %v", err)
	}
	reloaded := loadUIPrefs(dir)
	if reloaded.Language != "ja" {
		t.Fatalf("reloaded.Language = %q, want ja", reloaded.Language)
	}

	if _, err := app.Invoke("app.setLanguage", map[string]any{"language": "ar"}); err != nil {
		t.Fatalf("app.setLanguage failed: %v", err)
	}
	if updatedLang != "ar" {
		t.Fatalf("updatedLang = %q, want ar", updatedLang)
	}

	// Clearing back to system default persists "".
	if _, err := app.Invoke("prefs.set", map[string]any{"language": ""}); err != nil {
		t.Fatalf("prefs.set clear failed: %v", err)
	}
	if got := loadUIPrefs(dir).Language; got != "" {
		t.Fatalf("cleared Language = %q, want empty", got)
	}
}
