//go:build !android && !ios

package bergamot

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	meronpan "github.com/nonbili/meronpan/server"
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
