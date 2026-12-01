package textseg

import (
	"slices"
	"strings"
	"testing"
)

func TestMailTranslationSegments(t *testing.T) {
	// Ported from mobile MailTranslatorTest.kt: keepsLineBreaksAndRejoinsWrappedProse
	wrapped := "This paragraph was wrapped by a mail client at seventy-two columns and"
	text := "Name : Denso\nCode : 6902\n\n" + wrapped + "\ncontinues here.\n  Indented\n----\nName : Denso"
	got := MailTranslationSegments(text)
	want := []string{
		"Name : Denso",
		"Code : 6902",
		"",
		wrapped + " continues here.",
		"  Indented",
		"----",
		"Name : Denso",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("MailTranslationSegments:\ngot:  %#v\nwant: %#v", got, want)
	}

	// CRLF normalization and trailing whitespace trimming
	crlf := "Line one   \r\nLine two\r\n"
	if got := MailTranslationSegments(crlf); !slices.Equal(got, []string{"Line one", "Line two", ""}) {
		t.Fatalf("CRLF segments = %#v", got)
	}
}

func TestMailTranslationSegmentsDoesNotJoinCJK(t *testing.T) {
	// Ported from mobile MailTranslatorTest.kt: doesNotJoinCjkLines
	unit := "下記銘柄の配当金が入金されました。"
	runes := []rune(strings.Repeat(unit, 4))
	line := string(runes[:len(runes)-1])
	got := MailTranslationSegments(line + "\n次の行")
	want := []string{line, "次の行"}
	if !slices.Equal(got, want) {
		t.Fatalf("CJK segments:\ngot:  %#v\nwant: %#v", got, want)
	}
}
