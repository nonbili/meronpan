package appletranslate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

// TestAppleHelperProcess is not a real test; it acts as a fake NDJSON Swift
// helper subprocess when invoked with GO_WANT_APPLE_HELPER=1.
func TestAppleHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_APPLE_HELPER") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)

	var outMu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	emit := func(r helperResponse) {
		outMu.Lock()
		defer outMu.Unlock()
		_ = enc.Encode(r)
	}

	var flightMu sync.Mutex
	inFlight := make(map[string]chan struct{})

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req helperRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			emit(helperResponse{Code: "badRequest", Error: err.Error()})
			continue
		}
		switch req.Type {
		case "ping":
			emit(helperResponse{ID: req.ID, OK: true})
		case "cancel":
			flightMu.Lock()
			if ch, ok := inFlight[req.TargetID]; ok {
				delete(inFlight, req.TargetID)
				close(ch)
			}
			flightMu.Unlock()
		case "translate":
			switch req.Target {
			case "not-installed":
				emit(helperResponse{
					ID:    req.ID,
					Code:  "notInstalled",
					Error: "Unable to Translate — Languages must be downloaded on-device.",
				})
			case "unsupported":
				emit(helperResponse{
					ID:    req.ID,
					Code:  "unsupportedTargetLanguage",
					Error: "Unable to Translate — Translation into Greek is not supported.",
				})
			case "unknown-src":
				emit(helperResponse{
					ID:    req.ID,
					Code:  "unableToIdentifyLanguage",
					Error: "Unable to identify source language.",
				})
			case "bad-output":
				emit(helperResponse{
					ID:    req.ID,
					Code:  "badOutput",
					Error: "partial translation: received 1 of 2 segments",
				})
			case "bad-count":
				emit(helperResponse{
					ID:       req.ID,
					Segments: []string{"only-one"},
					Source:   "en",
					Target:   req.Target,
				})
			case "slow-cancel":
				ch := make(chan struct{})
				flightMu.Lock()
				inFlight[req.ID] = ch
				flightMu.Unlock()
				go func(id string, cancelCh chan struct{}) {
					select {
					case <-cancelCh:
						emit(helperResponse{ID: id, Code: "cancelled", Error: "cancelled"})
					case <-time.After(5 * time.Second):
						emit(helperResponse{ID: id, Segments: []string{"late"}, Source: "en", Target: "ja"})
					}
				}(req.ID, ch)
			case "hang":
				// Intentionally ignore cancel and block to test unresponsive kill.
				go func() {
					time.Sleep(10 * time.Second)
				}()
			default:
				out := make([]string, len(req.Segments))
				for i, seg := range req.Segments {
					if strings.TrimSpace(seg) == "" {
						out[i] = seg
						continue
					}
					trimmed := strings.TrimLeft(seg, " \t")
					indent := seg[:len(seg)-len(trimmed)]
					out[i] = fmt.Sprintf("%s[%s->%s] %s", indent, req.Source, req.Target, trimmed)
				}
				src := req.Source
				if src == "" {
					src = "en"
				}
				emit(helperResponse{
					ID:       req.ID,
					Segments: out,
					Source:   src,
					Target:   req.Target,
				})
			}
		default:
			emit(helperResponse{ID: req.ID, Code: "badRequest", Error: "unknown type"})
		}
	}
	os.Exit(0)
}

func fakeWorkerCommand(t *testing.T) func() (string, []string) {
	t.Helper()
	t.Setenv("GO_WANT_APPLE_HELPER", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return func() (string, []string) {
		return exe, []string{"-test.run=^TestAppleHelperProcess$"}
	}
}

func (e *Engine) helperPID() int {
	e.procMu.Lock()
	defer e.procMu.Unlock()
	if e.cmd == nil || e.cmd.Process == nil {
		return 0
	}
	return e.cmd.Process.Pid
}

func TestParseMajorVersion(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"26.0", 26},
		{"26.4.1", 26},
		{"27.2.1\n", 27},
		{"15.7.1", 15},
		{"", 0},
		{"invalid", 0},
	}
	for _, tc := range cases {
		if got := parseMajorVersion(tc.in); got != tc.want {
			t.Errorf("parseMajorVersion(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestTranslateSegmentsAndErrorMapping(t *testing.T) {
	eng := NewEngine(EngineOptions{
		WorkerCommand: fakeWorkerCommand(t),
	})
	defer func() { _ = eng.Close() }()

	if !eng.Available() {
		t.Fatal("expected engine to be available with WorkerCommand")
	}

	ctx := context.Background()

	// Pre-computed segments with empty line, indentation, and whitespace-only line.
	var lastProgress float64
	res, err := eng.Translate(ctx, meronpan.TranslateRequest{
		Text:           "ignored because Segments is pre-populated",
		Segments:       []string{"Hello world", "", "  Indented line", "   "},
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, func(p, _ float64) {
		lastProgress = p
	})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	wantText := "[en->ja] Hello world\n\n  [en->ja] Indented line\n   "
	if res.Text != wantText {
		t.Fatalf("Text = %q, want %q", res.Text, wantText)
	}
	if res.SourceLanguage != "en" || res.Backend != BackendID {
		t.Fatalf("unexpected metadata: %+v", res)
	}
	if lastProgress != 1.0 {
		t.Fatalf("lastProgress = %v, want 1.0", lastProgress)
	}

	// Same source and target short-circuits without calling the helper.
	sameRes, err := eng.Translate(ctx, meronpan.TranslateRequest{
		Text:           "Already Japanese",
		SourceLanguage: "ja",
		TargetLanguage: "ja-JP",
	}, nil)
	if err != nil {
		t.Fatalf("same language Translate: %v", err)
	}
	if sameRes.Text != "Already Japanese" || sameRes.Backend != BackendID {
		t.Fatalf("sameRes = %+v", sameRes)
	}

	// Error mappings.
	errCases := []struct {
		name   string
		target string
		want   protocol.Problem
	}{
		{"notInstalled", "not-installed", protocol.ProblemLanguageNotInstalled},
		{"unsupported", "unsupported", protocol.ProblemUnsupportedLanguage},
		{"unknownSource", "unknown-src", protocol.ProblemUnknownLanguage},
		{"badOutput", "bad-output", protocol.ProblemBadOutput},
		{"badCount", "bad-count", protocol.ProblemBadOutput},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := eng.Translate(ctx, meronpan.TranslateRequest{
				Segments:       []string{"a", "b"},
				SourceLanguage: "en",
				TargetLanguage: tc.target,
			}, nil)
			got, ok := meronpan.ProblemOf(err)
			if !ok || got != tc.want {
				t.Fatalf("ProblemOf(%v) = (%q, %v), want %q", err, got, ok, tc.want)
			}
		})
	}
}

func TestTranslateCancellationKeepsHelperAlive(t *testing.T) {
	eng := NewEngine(EngineOptions{
		WorkerCommand: fakeWorkerCommand(t),
	})
	defer func() { _ = eng.Close() }()

	// Warm up and capture helper PID.
	if _, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"warmup"},
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, nil); err != nil {
		t.Fatalf("warmup Translate: %v", err)
	}
	pidBefore := eng.helperPID()
	if pidBefore == 0 {
		t.Fatal("expected running helper PID after warmup")
	}

	// Cancel an in-flight request; helper acknowledges cancel cleanly and stays alive.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	_, err := eng.Translate(ctx, meronpan.TranslateRequest{
		Segments:       []string{"typing..."},
		SourceLanguage: "en",
		TargetLanguage: "slow-cancel",
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if pidAfterCancel := eng.helperPID(); pidAfterCancel != pidBefore {
		t.Fatalf("helper PID changed after cancel: got %d, want %d", pidAfterCancel, pidBefore)
	}

	// Next request succeeds on the exact same helper process with a clean stream.
	res, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"after cancel"},
		SourceLanguage: "en",
		TargetLanguage: "de",
	}, nil)
	if err != nil {
		t.Fatalf("follow-up Translate: %v", err)
	}
	if res.Text != "[en->de] after cancel" {
		t.Fatalf("follow-up Text = %q", res.Text)
	}
	if pidAfterNext := eng.helperPID(); pidAfterNext != pidBefore {
		t.Fatalf("helper PID changed on follow-up call: got %d, want %d", pidAfterNext, pidBefore)
	}
}

func TestTranslateUnresponsiveHelperKilledOnCancel(t *testing.T) {
	eng := NewEngine(EngineOptions{
		WorkerCommand: fakeWorkerCommand(t),
	})
	eng.cancelGrace = 120 * time.Millisecond
	defer func() { _ = eng.Close() }()

	if _, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"warmup"},
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, nil); err != nil {
		t.Fatalf("warmup Translate: %v", err)
	}
	pidBefore := eng.helperPID()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	_, err := eng.Translate(ctx, meronpan.TranslateRequest{
		Segments:       []string{"stuck"},
		SourceLanguage: "en",
		TargetLanguage: "hang",
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	if pid := eng.helperPID(); pid != 0 {
		t.Fatalf("expected unresponsive helper to be killed, still running pid=%d", pid)
	}

	// Next request spawns a fresh helper process and succeeds.
	res, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"recovered"},
		SourceLanguage: "en",
		TargetLanguage: "de",
	}, nil)
	if err != nil {
		t.Fatalf("recovery Translate: %v", err)
	}
	if res.Text != "[en->de] recovered" {
		t.Fatalf("recovery Text = %q", res.Text)
	}
	if pidAfter := eng.helperPID(); pidAfter == 0 || pidAfter == pidBefore {
		t.Fatalf("expected a new helper PID != %d, got %d", pidBefore, pidAfter)
	}
}

func TestIdleTimeoutStopsHelper(t *testing.T) {
	eng := NewEngine(EngineOptions{
		WorkerCommand: fakeWorkerCommand(t),
		IdleTimeout:   60 * time.Millisecond,
	})
	defer func() { _ = eng.Close() }()

	if _, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"first"},
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, nil); err != nil {
		t.Fatalf("first Translate: %v", err)
	}

	time.Sleep(150 * time.Millisecond)

	if pid := eng.helperPID(); pid != 0 {
		t.Fatalf("expected helper process to be stopped after idle timeout, still running pid=%d", pid)
	}

	// Lazy respawn works.
	if _, err := eng.Translate(context.Background(), meronpan.TranslateRequest{
		Segments:       []string{"second"},
		SourceLanguage: "en",
		TargetLanguage: "ja",
	}, nil); err != nil {
		t.Fatalf("second Translate after idle stop: %v", err)
	}
}

func TestResolveHelperPathEnvOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable bit check")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, HelperBinaryName)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake helper: %v", err)
	}
	t.Setenv(HelperEnvVar, bin)

	eng := NewEngine(EngineOptions{})
	if got := eng.resolveHelperPath(); got != bin {
		t.Fatalf("resolveHelperPath() = %q, want %q", got, bin)
	}
}
