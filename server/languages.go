package server

import "slices"

// curatedLanguageTags is the default set of BCP-47 target language tags
// offered by meron.translate.languages. Clients localize these tags for
// display (for example with Intl.DisplayNames).
var curatedLanguageTags = []string{
	"ar",
	"bg",
	"bn",
	"ca",
	"cs",
	"da",
	"de",
	"el",
	"en",
	"es",
	"et",
	"eu",
	"fa",
	"fi",
	"fr",
	"gl",
	"he",
	"hi",
	"hr",
	"hu",
	"id",
	"it",
	"ja",
	"ko",
	"lt",
	"lv",
	"ms",
	"nl",
	"no",
	"pl",
	"pt",
	"pt-BR",
	"ro",
	"ru",
	"sk",
	"sl",
	"sr",
	"sv",
	"sw",
	"ta",
	"te",
	"th",
	"tl",
	"tr",
	"uk",
	"ur",
	"vi",
	"zh-Hans",
	"zh-Hant",
}

// DefaultLanguageTags returns a copy of the curated BCP-47 language tags.
func DefaultLanguageTags() []string {
	return slices.Clone(curatedLanguageTags)
}
