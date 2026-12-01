package appletranslate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
	"github.com/nonbili/meronpan/textseg"
)

func TestRealAppleTranslation(t *testing.T) {
	if os.Getenv("MERONPAN_TEST_REAL_APPLE") != "1" {
		t.Skip("set MERONPAN_TEST_REAL_APPLE=1 to run the real Apple Translation test")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("Apple Translation is only available on macOS")
	}
	if !osSupported() {
		t.Skip("Apple Translation requires macOS 26+")
	}

	dir := t.TempDir()
	binPath := filepath.Join(dir, HelperBinaryName)
	swiftArch := runtime.GOARCH
	if swiftArch == "amd64" {
		swiftArch = "x86_64"
	}
	buildCmd := exec.Command(
		"xcrun", "swiftc", "-O", "-parse-as-library", "-swift-version", "5",
		"-target", swiftArch+"-apple-macos15.0",
		"-framework", "Translation",
		"-framework", "NaturalLanguage",
		filepath.Join("helper", "main.swift"),
		"-o", binPath,
	)
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("swiftc failed: %v\n%s", err, out)
	}
	signCmd := exec.Command("codesign", "--force", "--sign", "-", binPath)
	if out, err := signCmd.CombinedOutput(); err != nil {
		t.Fatalf("codesign failed: %v\n%s", err, out)
	}

	eng := NewEngine(EngineOptions{
		HelperPath: binPath,
	})
	defer func() { _ = eng.Close() }()

	if !eng.Available() {
		t.Fatal("expected Engine.Available() == true")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	raw := "Hello, world!\n\n  This is an indented line."
	segments := textseg.MailTranslationSegments(raw)
	res, err := eng.Translate(ctx, meronpan.TranslateRequest{
		Text:           raw,
		Segments:       segments,
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, nil)
	if err != nil {
		t.Fatalf("Translate(en->ja): %v", err)
	}
	t.Logf("en->ja result:\n%s", res.Text)
	lines := strings.Split(res.Text, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d: %#v", len(lines), lines)
	}
	if lines[1] != "" {
		t.Fatalf("expected empty middle line, got %q", lines[1])
	}
	if !strings.HasPrefix(lines[2], "  ") {
		t.Fatalf("expected preserved 2-space indent on line 3, got %q", lines[2])
	}
	if res.Backend != BackendID {
		t.Fatalf("Backend = %q, want %q", res.Backend, BackendID)
	}

	// Unsupported target language maps to ProblemUnsupportedLanguage.
	_, err = eng.Translate(ctx, meronpan.TranslateRequest{
		Text:           "Hello",
		Segments:       []string{"Hello"},
		SourceLanguage: "en",
		TargetLanguage: "el",
	}, nil)
	prob, ok := meronpan.ProblemOf(err)
	if !ok || prob != protocol.ProblemUnsupportedLanguage {
		t.Fatalf("en->el ProblemOf(%v) = (%q, %v), want %q", err, prob, ok, protocol.ProblemUnsupportedLanguage)
	}
}
