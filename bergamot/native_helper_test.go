//go:build !android && !ios

package bergamot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestBergamotHelperProcess is a mock helper subprocess invoked by unit tests
// when GO_WANT_BERGAMOT_HELPER_PROCESS=1 is set.
func TestBergamotHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_BERGAMOT_HELPER_PROCESS") != "1" {
		return
	}
	pid := os.Getpid()
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)

	var mu sync.Mutex
	cancelChs := make(map[string]chan struct{})
	var outMu sync.Mutex
	writeResp := func(resp helperResponse) {
		outMu.Lock()
		defer outMu.Unlock()
		b, _ := json.Marshal(resp)
		_, _ = os.Stdout.Write(append(b, '\n'))
	}

	for scanner.Scan() {
		var req helperRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			writeResp(helperResponse{Error: "bad json"})
			continue
		}
		switch req.Type {
		case "cancel":
			mu.Lock()
			if ch, ok := cancelChs[req.TargetID]; ok {
				close(ch)
				delete(cancelChs, req.TargetID)
			}
			mu.Unlock()
		case "detect":
			writeResp(helperResponse{
				ID:             req.ID,
				OK:             true,
				SourceLanguage: "en",
				Confidence:     0.98,
			})
		case "translate":
			if len(req.Segments) > 0 && req.Segments[0] == "CRASH" {
				os.Exit(2)
			}
			if len(req.Segments) > 0 && req.Segments[0] == "SLOW" {
				ch := make(chan struct{})
				mu.Lock()
				cancelChs[req.ID] = ch
				mu.Unlock()
				go func(r helperRequest, c chan struct{}) {
					select {
					case <-c:
						writeResp(helperResponse{ID: r.ID, Cancelled: true, Error: "cancelled"})
					case <-time.After(5 * time.Second):
						writeResp(helperResponse{ID: r.ID, OK: true, Segments: []string{"done"}})
					}
					mu.Lock()
					delete(cancelChs, r.ID)
					mu.Unlock()
				}(req, ch)
				continue
			}
			out := make([]string, len(req.Segments))
			for i, s := range req.Segments {
				out[i] = fmt.Sprintf("[%d]%s", pid, strings.ToUpper(s))
			}
			writeResp(helperResponse{ID: req.ID, OK: true, Segments: out})
		case "translateHtml":
			if os.Getenv("GO_WANT_HTML_HELPER") != "true" {
				writeResp(helperResponse{ID: req.ID, Error: "unknown type"})
				continue
			}
			if len(req.Segments) != 1 {
				writeResp(helperResponse{ID: req.ID, Error: "HTML projection must stay whole"})
				continue
			}
			writeResp(helperResponse{ID: req.ID, OK: true, Segments: []string{strings.ReplaceAll(req.Segments[0], "Hello", "Hola")}})
		case "shutdown":
			writeResp(helperResponse{ID: req.ID, OK: true})
			os.Exit(0)
		default:
			writeResp(helperResponse{ID: req.ID, Error: "unknown type"})
		}
	}
	os.Exit(0)
}

func mockHelperCommand(t *testing.T) func() (string, []string) {
	t.Helper()
	t.Setenv("GO_WANT_BERGAMOT_HELPER_PROCESS", "1")
	return func() (string, []string) {
		return os.Args[0], []string{"-test.run=^TestBergamotHelperProcess$"}
	}
}

func TestHelperRunnerLifecycleCancelCrashAndIdle(t *testing.T) {
	runner := NewNativeRunner(NativeOptions{
		IdleTimeout:   150 * time.Millisecond,
		CancelGrace:   1 * time.Second,
		WorkerCommand: mockHelperCommand(t),
	})
	defer func() { _ = runner.Close() }()

	model := []NativeModelSpec{{
		PairKey:          "en-de",
		SourceLanguage:   "en",
		TargetLanguage:   "de",
		ModelPath:        "/tmp/model.bin",
		LexicalShortlist: "/tmp/lex.bin",
		VocabPath:        "/tmp/vocab.spm",
	}}

	// 1. DetectLanguage
	lang, conf, err := runner.DetectLanguage(t.Context(), "/tmp/lid.176.ftz", "Hello world")
	if err != nil || lang != "en" || conf < 0.9 {
		t.Fatalf("DetectLanguage = (%q, %v, %v), want (en, >=0.9, nil)", lang, conf, err)
	}

	// 2. Translate preserves blank lines and leading indentation, and reuses process.
	out1, err := runner.Translate(t.Context(), model, []string{"  hello", "", "\tworld"})
	if err != nil {
		t.Fatalf("Translate 1: %v", err)
	}
	if len(out1) != 3 || !strings.HasPrefix(out1[0], "  [") || !strings.HasSuffix(out1[0], "]HELLO") || out1[1] != "" || !strings.HasPrefix(out1[2], "\t[") {
		t.Fatalf("unexpected out1: %#v", out1)
	}
	pidPrefix1 := strings.SplitN(strings.TrimSpace(out1[0]), "]", 2)[0]

	// 3. Cooperative cancel: helper receives cancel, replies cancelled, stays alive (same PID)!
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	if _, err := runner.Translate(ctx, model, []string{"SLOW"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	out2, err := runner.Translate(t.Context(), model, []string{"after-cancel"})
	if err != nil {
		t.Fatalf("Translate after cancel: %v", err)
	}
	pidPrefix2 := strings.SplitN(out2[0], "]", 2)[0]
	if pidPrefix2 != pidPrefix1 {
		t.Fatalf("expected helper to stay alive across cooperative cancel: pid1=%s pid2=%s", pidPrefix1, pidPrefix2)
	}

	// 4. Crash recovery: helper exits mid-request -> returns error -> respawns on next request with new PID.
	if _, err := runner.Translate(t.Context(), model, []string{"CRASH"}); err == nil {
		t.Fatalf("expected error on helper crash")
	}
	out3, err := runner.Translate(t.Context(), model, []string{"after-crash"})
	if err != nil {
		t.Fatalf("Translate after crash: %v", err)
	}
	pidPrefix3 := strings.SplitN(out3[0], "]", 2)[0]
	if pidPrefix3 == pidPrefix2 {
		t.Fatalf("expected new helper PID after crash, still got %s", pidPrefix3)
	}

	// 5. Idle exit: wait past 150ms idle timeout -> next request spawns a fresh helper (new PID).
	time.Sleep(250 * time.Millisecond)
	out4, err := runner.Translate(t.Context(), model, []string{"after-idle"})
	if err != nil {
		t.Fatalf("Translate after idle: %v", err)
	}
	pidPrefix4 := strings.SplitN(out4[0], "]", 2)[0]
	if pidPrefix4 == pidPrefix3 {
		t.Fatalf("expected new helper PID after idle exit, still got %s", pidPrefix4)
	}
}

func TestHelperRunnerHTMLMode(t *testing.T) {
	models := []NativeModelSpec{{PairKey: "en-es"}}
	projection := "<p><span data-i=\"0\">Hello</span>\n<span data-i=\"1\">world</span></p>"
	for _, supported := range []bool{true, false} {
		t.Run(fmt.Sprint(supported), func(t *testing.T) {
			t.Setenv("GO_WANT_HTML_HELPER", fmt.Sprint(supported))
			runner := NewNativeRunner(NativeOptions{WorkerCommand: mockHelperCommand(t)})
			defer func() { _ = runner.Close() }()
			htmlRunner, ok := runner.(htmlNativeRunner)
			if !ok {
				t.Fatal("desktop helper has no HTML mode")
			}
			got, err := htmlRunner.TranslateHTML(t.Context(), models, projection)
			if !supported {
				if err == nil {
					t.Fatal("old helper must reject HTML mode")
				}
			} else if err != nil || got != strings.ReplaceAll(projection, "Hello", "Hola") {
				t.Fatalf("HTML=%q err=%v", got, err)
			}
			// Plain text remains supported after either success or rejection.
			plain, err := runner.Translate(t.Context(), models, []string{"hello"})
			if err != nil || len(plain) != 1 || !strings.HasSuffix(plain[0], "]HELLO") {
				t.Fatalf("plain=%v err=%v", plain, err)
			}
		})
	}
}
