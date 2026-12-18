package server

import "testing"

func TestProjectionText(t *testing.T) {
	valid := `<p><span data-i="0">Bonjour &amp; bienvenue</span> <span data-i="1">monde</span></p><p><span data-i="2">Merci d'</span><span data-i="3">envoyer</span><span data-i="4"> 50 €</span></p><p><span data-i="5">Suite &lt;texte&gt;</span></p>`
	projection, got, err := parseProjection(valid)
	if want := "Bonjour & bienvenue monde\nMerci d'envoyer 50 €\nSuite <texte>\n"; err != nil || got != want {
		t.Fatalf("text = %q, err = %v, want %q", got, err, want)
	}
	if want := valid; projection != want {
		t.Fatalf("projection = %q, want %q", projection, want)
	}
	// Markup the tokenizer drops is not forwarded.
	for _, lax := range []string{
		`<p><span data-i="0">text</span extra="ok"></p>`,
		`<p><span data-i="0">text</span></p><img src="foo"`,
	} {
		if projection, _, err := parseProjection(lax); err == nil && projection != `<p><span data-i="0">text</span></p>` {
			t.Errorf("forwarded %q for %q", projection, lax)
		}
	}
	for _, bad := range []string{
		"", "<p></p>", "<p><span data-i=\"0\"> </span></p>", "<p><span data-i=\"1\">text</span></p>",
		"<p><span data-i=\"0\">text</span><span data-i=\"0\">text</span></p>",
		"<p><span data-i=\"0\" onclick=\"x\">text</span></p>", "<p><span data-i=\"0\"><img src=\"https://example.invalid/x\"></span></p>",
		"<p><span data-i=\"0\">text</p>", "<p><span data-i=\"0\">text</span></p><script>alert(1)</script>",
		"<p><span data-i=\"0\">text</span>extra</p>", "<p><span data-i=\"0\">text</span></p><!-- comment -->",
		"<p><span data-i=\"0\">text\x00rest</span></p>",
	} {
		if _, _, err := parseProjection(bad); err == nil {
			t.Errorf("accepted invalid projection %q", bad)
		}
	}
}
