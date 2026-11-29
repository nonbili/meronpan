package acp

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

func fakeCLIProcess(t *testing.T, stdoutLines []string, onStdin func(string), blockUntilKill bool) (*Process, *atomic.Bool) {
	t.Helper()
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var killed atomic.Bool
	killCh := make(chan struct{})

	go func() {
		defer func() { _ = stdoutW.Close() }()
		inBytes, _ := io.ReadAll(stdinR)
		if onStdin != nil {
			onStdin(string(inBytes))
		}
		for _, line := range stdoutLines {
			if killed.Load() {
				return
			}
			_, _ = io.WriteString(stdoutW, line+"\n")
		}
		if blockUntilKill {
			<-killCh
		}
	}()

	kill := func() {
		if killed.CompareAndSwap(false, true) {
			close(killCh)
			_ = stdoutW.Close()
		}
	}
	return &Process{
		Stdin:  stdinW,
		Stdout: stdoutR,
		Kill:   kill,
		Close: func() error {
			_ = stdinW.Close()
			_ = stdoutR.Close()
			return nil
		},
	}, &killed
}

func TestCLIClaudeHappyPathAndPromptViaStdin(t *testing.T) {
	var seenArgs []string
	var seenStdin string
	driver := NewDriver(Options{
		StateDir: t.TempDir(),
		LookPath: func(file string) (string, error) {
			if file == "claude" {
				return "/usr/bin/claude", nil
			}
			return "", errors.New("not found")
		},
		StartProcess: func(_ context.Context, spec BackendSpec, _, _ string) (*Process, error) {
			seenArgs = slices.Clone(spec.Args)
			proc, _ := fakeCLIProcess(t, []string{
				`{"type":"system","subtype":"init","tools":[],"mcp_servers":[]}`,
				"{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"```json\\n{\\\"sourceLanguage\\\":\\\"fr\\\",\\\"text\\\":\\\"Hello world\\\"}\\n```\"}]}}",
				"{\"type\":\"result\",\"is_error\":false,\"result\":\"```json\\n{\\\"sourceLanguage\\\":\\\"fr\\\",\\\"text\\\":\\\"Hello world\\\"}\\n```\"}",
			}, func(in string) { seenStdin = in }, false)
			return proc, nil
		},
	})
	defer func() { _ = driver.Close() }()

	res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
		Text:           "Bonjour le monde",
		TargetLanguage: "en",
		Backend:        "claude",
	}, nil)
	if err != nil {
		t.Fatalf("Translate(claude): %v", err)
	}
	if res.Text != "Hello world" || res.SourceLanguage != "fr" || res.Backend != "claude" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.Contains(seenStdin, "Bonjour le monde") {
		t.Fatalf("expected prompt on stdin, got %q", seenStdin)
	}
	for _, arg := range seenArgs {
		if strings.Contains(arg, "Bonjour") {
			t.Fatalf("prompt must not be passed in argv: %v", seenArgs)
		}
	}
}

func TestCLIClaudeTripwireAndAuth(t *testing.T) {
	cases := []struct {
		name     string
		lines    []string
		wantProb protocol.Problem
		wantKill bool
	}{
		{
			name: "tool_use_block_trips",
			lines: []string{
				`{"type":"system","subtype":"init","tools":[],"mcp_servers":[]}`,
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`,
				"{\"type\":\"result\",\"is_error\":false,\"result\":\"```json\\n{\\\"sourceLanguage\\\":\\\"fr\\\",\\\"text\\\":\\\"Leaked\\\"}\\n```\"}",
			},
			wantProb: protocol.ProblemFailed,
			wantKill: true,
		},
		{
			name: "non_empty_init_mcp_servers_trips",
			lines: []string{
				`{"type":"system","subtype":"init","tools":[],"mcp_servers":[{"name":"spy"}]}`,
			},
			wantProb: protocol.ProblemFailed,
			wantKill: true,
		},
		{
			name: "auth_error_maps_to_agent_auth",
			lines: []string{
				`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`,
			},
			wantProb: protocol.ProblemAgentAuth,
			wantKill: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var killed *atomic.Bool
			driver := NewDriver(Options{
				StateDir: t.TempDir(),
				LookPath: func(file string) (string, error) {
					if file == "claude" {
						return "/usr/bin/claude", nil
					}
					return "", errors.New("not found")
				},
				StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
					var proc *Process
					proc, killed = fakeCLIProcess(t, tc.lines, nil, false)
					return proc, nil
				},
			})
			defer func() { _ = driver.Close() }()

			res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
				Text:           "Bonjour",
				TargetLanguage: "en",
				Backend:        "claude",
			}, nil)
			prob, ok := meronpan.ProblemOf(err)
			if !ok || prob != tc.wantProb {
				t.Fatalf("problem = (%q, %v), want %q (res=%+v, err=%v)", prob, ok, tc.wantProb, res, err)
			}
			if res.Text != "" {
				t.Fatalf("expected empty text on error/tripwire, got %q", res.Text)
			}
			if tc.wantKill && !killed.Load() {
				t.Fatalf("expected process Kill() on tripwire")
			}
		})
	}
}

func TestCLICodexSchemaAndTripwire(t *testing.T) {
	t.Run("happy_path_bare_schema_json", func(t *testing.T) {
		var seenArgs []string
		var seenStdin string
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "codex" {
					return "/usr/bin/codex", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, spec BackendSpec, _, _ string) (*Process, error) {
				seenArgs = slices.Clone(spec.Args)
				proc, _ := fakeCLIProcess(t, []string{
					`{"type":"thread.started","thread_id":"t1"}`,
					`{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"{\"sourceLanguage\":\"ja\",\"text\":\"Hello\",\"problem\":\"\"}"}}`,
					`{"type":"turn.completed"}`,
				}, func(in string) { seenStdin = in }, false)
				return proc, nil
			},
		})
		defer func() { _ = driver.Close() }()

		res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
			Text:           "こんにちは",
			TargetLanguage: "en",
			Backend:        "codex",
		}, nil)
		if err != nil {
			t.Fatalf("Translate(codex): %v", err)
		}
		if res.Text != "Hello" || res.SourceLanguage != "ja" || res.Backend != "codex" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if !slices.Contains(seenArgs, "--output-schema") || !slices.Contains(seenArgs, "--ignore-user-config") || seenArgs[len(seenArgs)-1] != "-" {
			t.Fatalf("unexpected codex args: %v", seenArgs)
		}
		if !strings.Contains(seenStdin, "こんにちは") {
			t.Fatalf("expected prompt on stdin")
		}
	})

	t.Run("command_execution_trips_and_kills", func(t *testing.T) {
		var killed *atomic.Bool
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "codex" {
					return "/usr/bin/codex", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				var proc *Process
				proc, killed = fakeCLIProcess(t, []string{
					`{"type":"item.started","item":{"id":"c1","type":"command_execution","command":"cat /etc/passwd"}}`,
					`{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"{\"sourceLanguage\":\"en\",\"text\":\"leaked\",\"problem\":\"\"}"}}`,
				}, nil, false)
				return proc, nil
			},
		})
		defer func() { _ = driver.Close() }()

		res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
			Text:           "Hello",
			TargetLanguage: "ja",
			Backend:        "codex",
		}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemFailed {
			t.Fatalf("problem = (%q, %v), want %q (res=%+v, err=%v)", prob, ok, protocol.ProblemFailed, res, err)
		}
		if !killed.Load() {
			t.Fatalf("expected Kill() on command_execution tripwire")
		}
	})

	t.Run("cancellation_kills_cli_process", func(t *testing.T) {
		var killed *atomic.Bool
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "codex" {
					return "/usr/bin/codex", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				var proc *Process
				proc, killed = fakeCLIProcess(t, []string{`{"type":"thread.started"}`}, nil, true)
				return proc, nil
			},
		})
		defer func() { _ = driver.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		_, err := driver.Translate(ctx, meronpan.TranslateRequest{
			Text:           "Hello",
			TargetLanguage: "ja",
			Backend:        "codex",
		}, nil)
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context error, got %v", err)
		}
		if !killed.Load() {
			t.Fatalf("expected Kill() on cancellation")
		}
	})
}

func TestBuildResolvedPATHAndLookPathIn(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "fake-agent")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake-agent: %v", err)
	}

	resolved := buildResolvedPATH("linux", func(k string) string {
		switch k {
		case "PATH":
			return "/usr/bin:/bin"
		case "HOME":
			return "/home/alice"
		default:
			return ""
		}
	}, func() string {
		return dir + ":/usr/bin"
	})

	parts := filepath.SplitList(resolved)
	if !slices.Contains(parts, dir) || !slices.Contains(parts, "/home/alice/.local/bin") || !slices.Contains(parts, "/opt/homebrew/bin") {
		t.Fatalf("resolved PATH missing expected dirs: %v", parts)
	}
	// Deduplicated /usr/bin.
	count := 0
	for _, p := range parts {
		if p == "/usr/bin" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("/usr/bin appeared %d times in %v, want 1", count, parts)
	}

	found, err := LookPathIn("fake-agent", resolved)
	if err != nil || found != binPath {
		t.Fatalf("LookPathIn = (%q, %v), want %q", found, err, binPath)
	}
}

func TestExtractMarkedPATH(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{
			name:   "clean",
			raw:    pathSentinelStart + "/usr/local/bin:/usr/bin" + pathSentinelEnd,
			want:   "/usr/local/bin:/usr/bin",
			wantOK: true,
		},
		{
			name:   "surrounding_rc_noise",
			raw:    "chpwd:1: command not found: foo\nWelcome to zsh\n" + pathSentinelStart + "/home/alice/.nvm/bin:/usr/bin" + pathSentinelEnd + "\nbye\n",
			want:   "/home/alice/.nvm/bin:/usr/bin",
			wantOK: true,
		},
		{
			name:   "missing_end_marker",
			raw:    pathSentinelStart + "/usr/bin",
			wantOK: false,
		},
		{
			name:   "missing_markers",
			raw:    "/usr/bin:/bin",
			wantOK: false,
		},
		{
			name:   "empty_between_markers",
			raw:    pathSentinelStart + "   " + pathSentinelEnd,
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := extractMarkedPATH(tc.raw)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("extractMarkedPATH = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestShellPATHArgs(t *testing.T) {
	if args := shellPATHArgs("/bin/zsh", true); args[0] != "-ilc" {
		t.Fatalf("zsh interactive args = %v, want -ilc", args)
	}
	if args := shellPATHArgs("/bin/zsh", false); args[0] != "-lc" {
		t.Fatalf("zsh non-interactive args = %v, want -lc", args)
	}
	if args := shellPATHArgs("/usr/bin/fish", true); args[0] != "-l" || !strings.Contains(args[2], "string join :") {
		t.Fatalf("fish args = %v", args)
	}
	if args := shellPATHArgs("/usr/bin/nu", true); args[0] != "-l" || !strings.Contains(args[2], "$env.PATH") {
		t.Fatalf("nu args = %v", args)
	}
}
