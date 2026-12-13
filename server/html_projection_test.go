package server

import (
	"strings"
	"testing"
)

func TestProjectionText(t *testing.T) {
	valid := `<p><span data-i="0">Bonjour &amp; bienvenue</span><span data-i="1">monde</span></p><p><span data-i="2">Suite &lt;texte&gt;</span></p>`
	got, err := projectionText(valid)
	if err != nil || !strings.Contains(got, "Bonjour & bienvenue monde") || !strings.Contains(got, "Suite <texte>") {
		t.Fatalf("text = %q, err = %v", got, err)
	}
	for _, bad := range []string{
		"", "<p></p>", "<p><span data-i=\"0\"> </span></p>", "<p><span data-i=\"1\">text</span></p>",
		"<p><span data-i=\"0\">text</span><span data-i=\"0\">text</span></p>",
		"<p><span data-i=\"0\" onclick=\"x\">text</span></p>", "<p><span data-i=\"0\"><img src=\"https://example.invalid/x\"></span></p>",
		"<p><span data-i=\"0\">text</p>", "<p><span data-i=\"0\">text</span></p><script>alert(1)</script>",
		"<p><span data-i=\"0\">text</span>extra</p>", "<p><span data-i=\"0\">text</span></p><!-- comment -->",
		"<p><span data-i=\"0\">text\x00rest</span></p>",
	} {
		if _, err := projectionText(bad); err == nil {
			t.Errorf("accepted invalid projection %q", bad)
		}
	}
}
