//go:build !android && !ios

package bergamot

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	meronpan "github.com/nonbili/meronpan/server"
	"golang.org/x/net/html"
)

// TestRealBergamotEndToEnd downloads the real Firefox Remote Settings lid.176.ftz
// and Mozilla fr->en / en->de models into a temp dir, verifies SHA-256 hashes,
// and executes real translations through the native meronpan-bergamot helper.
// Opt-in: MERONPAN_TEST_REAL_BERGAMOT=1 go test -v ./bergamot -run TestRealBergamotEndToEnd
func TestRealBergamotEndToEnd(t *testing.T) {
	if os.Getenv("MERONPAN_TEST_REAL_BERGAMOT") != "1" {
		t.Skip("set MERONPAN_TEST_REAL_BERGAMOT=1 to run real Bergamot download + native helper test")
	}

	helperPath := filepath.Join("..", "build", "native-bergamot", "out",
		fmt.Sprintf("%s-%s", runtime.GOOS, runtime.GOARCH), helperBinaryName())
	runner := NewNativeRunner(NativeOptions{HelperPath: helperPath})
	store := NewStore(StoreOptions{StateDir: t.TempDir()})
	eng := NewEngine(EngineOptions{
		Store:  store,
		Native: runner,
	})
	defer func() { _ = eng.Close() }()

	if !eng.Available() {
		t.Fatalf("native bergamot helper not available: %s", eng.UnavailableReason())
	}

	res, err := eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "Bonjour, merci beaucoup pour votre aide aujourd'hui.\n\nA demain matin!",
		TargetLanguage: "en",
	}, nil)
	if err != nil {
		t.Fatalf("real Bergamot Translate(fr->en): %v", err)
	}
	t.Logf("Detected=%q Backend=%q Output=%q", res.SourceLanguage, res.Backend, res.Text)
	if res.SourceLanguage != "fr" || res.Backend != BackendID {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	lower := strings.ToLower(res.Text)
	if !strings.Contains(lower, "thank") || !strings.Contains(lower, "help") || !strings.Contains(res.Text, "\n\n") {
		t.Fatalf("unexpected translation output: %q", res.Text)
	}

	// Exercise the same synthetic structure sent by Meron, including inline
	// formatting boundaries. Bergamot assigns spans by word alignment, so it
	// may reorder, repeat or empty the spans of a paragraph; Meron handles that
	// per paragraph. Each span must still come back, in its own paragraph.
	projection := `<p><span data-i="0">Bonjour, merci beaucoup pour votre aide aujourd'hui.</span></p>` +
		`<p><span data-i="1">Je vous souhaite </span><span data-i="2">une bonne journée.</span></p>` +
		`<p><span data-i="3">La </span><span data-i="4">nouvelle</span><span data-i="5"> voiture </span><span data-i="6">rouge</span><span data-i="7"> est arrivée.</span></p>` +
		`<p><span data-i="8">Merci d'</span><span data-i="9">envoyer</span><span data-i="10"> votre réponse.</span></p>`
	paragraphIDs := [][]string{{"0"}, {"1", "2"}, {"3", "4", "5", "6", "7"}, {"8", "9", "10"}}
	htmlResult, err := eng.TranslateHTML(t.Context(), meronpan.TranslateRequest{
		Text:           projection,
		SourceLanguage: "fr",
		TargetLanguage: "en",
	}, "Bonjour, merci beaucoup pour votre aide aujourd'hui.\nJe vous souhaite une bonne journée.\nLa nouvelle voiture rouge est arrivée.\nMerci d'envoyer votre réponse.\n", nil)
	if err != nil {
		t.Fatalf("real Bergamot TranslateHTML(fr->en): %v", err)
	}
	if htmlResult.Backend != BackendID || htmlResult.SourceLanguage != "fr" {
		t.Fatalf("unexpected HTML metadata: %+v", htmlResult)
	}
	z := html.NewTokenizer(strings.NewReader(htmlResult.Text))
	var paragraphs [][]string
	var content strings.Builder
	inParagraph, inSpan := false, false
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() != io.EOF {
				t.Fatalf("HTML tokenizer: %v", z.Err())
			}
			break
		}
		token := z.Token()
		switch {
		case kind == html.StartTagToken && token.Data == "p" && len(token.Attr) == 0 && !inParagraph:
			inParagraph = true
			paragraphs = append(paragraphs, nil)
		case kind == html.StartTagToken && token.Data == "span" && len(token.Attr) == 1 &&
			token.Attr[0].Key == "data-i" && inParagraph && !inSpan:
			inSpan = true
			last := len(paragraphs) - 1
			paragraphs[last] = append(paragraphs[last], token.Attr[0].Val)
		case kind == html.EndTagToken && token.Data == "span" && inSpan:
			inSpan = false
		case kind == html.EndTagToken && token.Data == "p" && inParagraph && !inSpan:
			inParagraph = false
		case kind == html.TextToken && (inSpan || strings.TrimSpace(token.Data) == ""):
			content.WriteString(token.Data)
		default:
			t.Fatalf("unexpected HTML token: %v; output=%q", token, htmlResult.Text)
		}
	}
	if inSpan || inParagraph {
		t.Fatalf("unclosed HTML element; output=%q", htmlResult.Text)
	}
	if len(paragraphs) != len(paragraphIDs) {
		t.Fatalf("HTML paragraphs=%v, want %d; output=%q", paragraphs, len(paragraphIDs), htmlResult.Text)
	}
	for i, ids := range paragraphs {
		for _, id := range ids {
			if !slices.Contains(paragraphIDs[i], id) {
				t.Fatalf("span %s returned in paragraph %d, want one of %v; output=%q", id, i, paragraphIDs[i], htmlResult.Text)
			}
		}
		for _, id := range paragraphIDs[i] {
			if !slices.Contains(ids, id) {
				t.Fatalf("span %s missing from paragraph %d; output=%q", id, i, htmlResult.Text)
			}
		}
	}
	lowerHTML := strings.ToLower(content.String())
	for _, word := range []string{"thank", "help", "car", "red", "send"} {
		if !strings.Contains(lowerHTML, word) {
			t.Fatalf("translated HTML text lacks %q: %q", word, content.String())
		}
	}
	t.Logf("HTML span order=%v", paragraphs)
	t.Logf("HTML output=%q", htmlResult.Text)

	res, err = eng.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "hi",
		TargetLanguage: "de",
		SourceLanguage: "en",
	}, nil)
	if err != nil {
		t.Fatalf(`real Bergamot Translate("hi", en->de): %v`, err)
	}
	t.Logf(`"hi" en->de: Source=%q Output=%q`, res.SourceLanguage, res.Text)
	if res.SourceLanguage != "en" || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("unexpected result: %+v", res)
	}
}
