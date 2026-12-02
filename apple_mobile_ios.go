//go:build ios

package main

import "github.com/nonbili/meronpan/appletranslate"

func newMobileAppleEngine(detect appletranslate.LanguageDetector) mobileAppleEngine {
	return appletranslate.NewEngine(appletranslate.EngineOptions{
		DetectLanguage: detect,
	})
}
