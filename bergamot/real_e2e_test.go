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
	// formatting boundaries. The client can only reconstruct a message when
	// every original text slot is returned in order.
	projection := `<p><span data-i="0">Bonjour, merci beaucoup pour votre aide aujourd'hui.</span></p><p><span data-i="1">Je vous souhaite </span><span data-i="2">une bonne journée.</span></p>`
	htmlResult, err := eng.TranslateHTML(t.Context(), meronpan.TranslateRequest{
		Text:           projection,
		SourceLanguage: "fr",
		TargetLanguage: "en",
	}, "Bonjour, merci beaucoup pour votre aide aujourd'hui. Je vous souhaite une bonne journée.", nil)
	if err != nil {
		t.Fatalf("real Bergamot TranslateHTML(fr->en): %v", err)
	}
	if htmlResult.Backend != BackendID || htmlResult.SourceLanguage != "fr" {
		t.Fatalf("unexpected HTML metadata: %+v", htmlResult)
	}
	z := html.NewTokenizer(strings.NewReader(htmlResult.Text))
	var structure []string
	var content strings.Builder
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() != io.EOF {
				t.Fatalf("HTML tokenizer: %v", z.Err())
			}
			break
		}
		token := z.Token()
		switch kind {
		case html.StartTagToken:
			if token.Data == "span" && len(token.Attr) == 1 && token.Attr[0].Key == "data-i" {
				structure = append(structure, "span:"+token.Attr[0].Val)
			} else if token.Data == "p" && len(token.Attr) == 0 {
				structure = append(structure, "p")
			} else {
				t.Fatalf("unexpected HTML tag: %v", token)
			}
		case html.EndTagToken:
			structure = append(structure, "/"+token.Data)
		case html.TextToken:
			content.WriteString(token.Data)
		default:
			t.Fatalf("unexpected HTML token: %v", token)
		}
	}
	want := []string{"p", "span:0", "/span", "/p", "p", "span:1", "/span", "span:2", "/span", "/p"}
	if !slices.Equal(structure, want) {
		t.Fatalf("HTML structure=%v, want %v; output=%q", structure, want, htmlResult.Text)
	}
	if lower := strings.ToLower(content.String()); !strings.Contains(lower, "thank") || !strings.Contains(lower, "help") {
		t.Fatalf("unexpected translated HTML text: %q", content.String())
	}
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
