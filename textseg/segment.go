// Package textseg splits plain-text emails into translation segments while
// rejoining hard-wrapped prose lines and preserving intentional line breaks.
package textseg

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Mail clients wrap plain text at 72-78 columns; a shorter line ended where its
// writer meant it to. Matches mobile's MailTranslator.kt.
const wrappedLineLength = 60

// MailTranslationSegments splits text into lines and rejoins hard-wrapped prose
// lines so sentences are translated whole while intentional line breaks,
// indentation, blank lines, and CJK line breaks survive.
func MailTranslationSegments(text string) []string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	rawLines := strings.Split(normalized, "\n")
	segments := make([]string, 0, len(rawLines))
	wrapping := false

	for _, raw := range rawLines {
		line := strings.TrimRightFunc(raw, unicode.IsSpace)
		if wrapping && len(line) > 0 {
			first, _ := utf8.DecodeRuneInString(line)
			if !unicode.IsSpace(first) {
				segments[len(segments)-1] = segments[len(segments)-1] + " " + line
				wrapping = utf8.RuneCountInString(line) >= wrappedLineLength && endsMidSentence(line)
				continue
			}
		}
		segments = append(segments, line)
		wrapping = utf8.RuneCountInString(line) >= wrappedLineLength && endsMidSentence(line)
	}
	return segments
}

// endsMidSentence reports whether s ends in a non-CJK word character, comma, or
// semicolon. CJK text is left alone because it is not wrapped at spaces.
func endsMidSentence(s string) bool {
	last, size := utf8.DecodeLastRuneInString(s)
	if size == 0 {
		return false
	}
	return last < 0x2E80 && (unicode.IsLetter(last) || unicode.IsDigit(last) || last == ',' || last == ';')
}
