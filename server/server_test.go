package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

type fakeDriver struct{}

func (fakeDriver) Backends(context.Context) []protocol.BackendInfo {
	return []protocol.BackendInfo{
		{ID: "agy", Name: "Antigravity", Available: true, OnDevice: false},
		{ID: "local", Name: "Local Model", Available: true, OnDevice: true},
		{ID: "claude", Name: "Claude Code", Available: false, OnDevice: false},
	}
}

func (f fakeDriver) ActiveBackend(ctx context.Context, requested string) *protocol.BackendRef {
	backends := f.Backends(ctx)
	if requested != "" {
		for _, b := range backends {
			if b.ID == requested && b.Available {
				return &protocol.BackendRef{ID: b.ID, Name: b.Name, OnDevice: b.OnDevice}
			}
		}
		return nil
	}
	for _, b := range backends {
		if b.Available {
			return &protocol.BackendRef{ID: b.ID, Name: b.Name, OnDevice: b.OnDevice}
		}
	}
	return nil
}

func (f fakeDriver) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if onProgress != nil {
		onProgress(0.5, 1)
	}
	switch req.Text {
	case "ERR:agent_not_found":
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	case "ERR:agent_auth":
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentAuth}
	case "ERR:unknown_language":
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	case "ERR:bad_output":
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemBadOutput}
	case "ERR:unexpected":
		return meronpan.TranslateResult{}, errors.New("boom")
	case "ERR:slow":
		<-ctx.Done()
		return meronpan.TranslateResult{}, ctx.Err()
	}

	active := f.ActiveBackend(ctx, req.Backend)
	if active == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	if onProgress != nil {
		onProgress(1, 1)
	}
	return meronpan.TranslateResult{
		Text:           "[" + req.TargetLanguage + "] " + req.Text,
		SourceLanguage: "fr",
		Backend:        active.ID,
	}, nil
}

func (fakeDriver) Close() error { return nil }

func newTestServer() *mcp.Server {
	return meronpan.NewServer(meronpan.Options{
		Driver:           fakeDriver{},
		MaxInputBytes:    64,
		TranslateTimeout: 150 * time.Millisecond,
	})
}

func decodeStructured[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	var out T
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal structured content: %v", err)
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal structured content: %v", err)
		}
		return out
	}
	if len(res.Content) == 0 {
		t.Fatalf("empty tool result content")
	}
	textContent, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected TextContent, got %T", res.Content[0])
	}
	if err := json.Unmarshal([]byte(textContent.Text), &out); err != nil {
		t.Fatalf("unmarshal text content %q: %v", textContent.Text, err)
	}
	return out
}

type progressRecorder struct {
	mu     sync.Mutex
	events []mcp.ProgressNotificationParams
}

func (p *progressRecorder) handle(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if req.Params != nil {
		p.events = append(p.events, *req.Params)
	}
}

func (p *progressRecorder) snapshot() []mcp.ProgressNotificationParams {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

func connectClient(t *testing.T, transport mcp.Transport, recorder *progressRecorder) *mcp.ClientSession {
	t.Helper()
	var opts *mcp.ClientOptions
	if recorder != nil {
		opts = &mcp.ClientOptions{
			ProgressNotificationHandler: recorder.handle,
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "meronpan-test", Version: "1"}, opts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func runServerSuite(t *testing.T, connect func(t *testing.T, recorder *progressRecorder) *mcp.ClientSession) {
	t.Helper()

	t.Run("capabilities", func(t *testing.T) {
		session := connect(t, nil)
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      protocol.ToolCapabilities,
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool capabilities: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError")
		}
		out := decodeStructured[protocol.CapabilitiesOutput](t, res)
		if out.ProtocolVersion != protocol.ProtocolVersion {
			t.Fatalf("protocolVersion = %q, want %q", out.ProtocolVersion, protocol.ProtocolVersion)
		}
		if out.OnDevice {
			t.Fatalf("onDevice = true, want false")
		}
		if !slices.Equal(out.Features, []string{protocol.FeatureTranslate}) {
			t.Fatalf("features = %v, want [%s]", out.Features, protocol.FeatureTranslate)
		}
		if out.Backend == nil || out.Backend.ID != "agy" || out.Backend.OnDevice {
			t.Fatalf("backend = %+v, want agy (onDevice=false)", out.Backend)
		}

		res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      protocol.ToolCapabilities,
			Arguments: map[string]any{"backend": "local"},
		})
		if err != nil {
			t.Fatalf("CallTool capabilities(local): %v", err)
		}
		out = decodeStructured[protocol.CapabilitiesOutput](t, res)
		if !out.OnDevice || out.Backend == nil || out.Backend.ID != "local" || !out.Backend.OnDevice {
			t.Fatalf("capabilities(local) = %+v, want onDevice=true", out)
		}

		res, err = session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      protocol.ToolCapabilities,
			Arguments: map[string]any{"backend": "claude"},
		})
		if err != nil {
			t.Fatalf("CallTool capabilities(claude): %v", err)
		}
		out = decodeStructured[protocol.CapabilitiesOutput](t, res)
		if out.Backend != nil || out.OnDevice {
			t.Fatalf("backend = %+v, onDevice = %v, want nil/false for unavailable backend", out.Backend, out.OnDevice)
		}
	})

	t.Run("backends", func(t *testing.T) {
		session := connect(t, nil)
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      protocol.ToolBackends,
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool backends: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError")
		}
		out := decodeStructured[protocol.BackendsOutput](t, res)
		if len(out.Backends) != 3 ||
			out.Backends[0].ID != "agy" || !out.Backends[0].Available || out.Backends[0].OnDevice ||
			out.Backends[1].ID != "local" || !out.Backends[1].Available || !out.Backends[1].OnDevice ||
			out.Backends[2].ID != "claude" || out.Backends[2].Available {
			t.Fatalf("unexpected backends: %+v", out.Backends)
		}
	})

	t.Run("languages", func(t *testing.T) {
		session := connect(t, nil)
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name:      protocol.ToolTranslateLanguages,
			Arguments: map[string]any{},
		})
		if err != nil {
			t.Fatalf("CallTool languages: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError")
		}
		out := decodeStructured[protocol.LanguagesOutput](t, res)
		for _, want := range []string{"en", "ja", "zh-Hans", "zh-Hant", "pt-BR"} {
			if !slices.Contains(out.Tags, want) {
				t.Fatalf("languages missing %q", want)
			}
		}
		seen := make(map[string]bool, len(out.Tags))
		for _, tag := range out.Tags {
			if seen[tag] {
				t.Fatalf("duplicate language tag %q", tag)
			}
			seen[tag] = true
		}
	})

	t.Run("translate_success_and_progress", func(t *testing.T) {
		recorder := &progressRecorder{}
		session := connect(t, recorder)
		params := &mcp.CallToolParams{
			Name: protocol.ToolTranslateText,
			Arguments: map[string]any{
				"text":           "Bonjour",
				"targetLanguage": "en",
			},
		}
		params.SetProgressToken("tok-1")
		res, err := session.CallTool(context.Background(), params)
		if err != nil {
			t.Fatalf("CallTool translate: %v", err)
		}
		if res.IsError {
			t.Fatalf("unexpected IsError")
		}
		out := decodeStructured[protocol.TranslateTextOutput](t, res)
		if out.Problem != "" {
			t.Fatalf("unexpected problem: %q", out.Problem)
		}
		if out.Text != "[en] Bonjour" || out.SourceLanguage != "fr" || out.Backend != "agy" {
			t.Fatalf("unexpected translate output: %+v", out)
		}
		deadline := time.Now().Add(2 * time.Second)
		for len(recorder.snapshot()) < 2 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		events := recorder.snapshot()
		if len(events) < 2 {
			t.Fatalf("expected >= 2 progress events, got %d (%+v)", len(events), events)
		}
	})

	t.Run("translate_problems", func(t *testing.T) {
		session := connect(t, nil)
		cases := []struct {
			name    string
			text    string
			backend string
			want    protocol.Problem
		}{
			{"agent_not_found", "ERR:agent_not_found", "", protocol.ProblemAgentNotFound},
			{"unavailable_backend", "Bonjour", "claude", protocol.ProblemAgentNotFound},
			{"agent_auth", "ERR:agent_auth", "", protocol.ProblemAgentAuth},
			{"unknown_language", "ERR:unknown_language", "", protocol.ProblemUnknownLanguage},
			{"bad_output", "ERR:bad_output", "", protocol.ProblemBadOutput},
			{"unexpected_failed", "ERR:unexpected", "", protocol.ProblemFailed},
			{"too_long", strings.Repeat("a", 65), "", protocol.ProblemTooLong},
			{"timeout", "ERR:slow", "", protocol.ProblemTimeout},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				args := map[string]any{
					"text":           tc.text,
					"targetLanguage": "en",
				}
				if tc.backend != "" {
					args["backend"] = tc.backend
				}
				res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
					Name:      protocol.ToolTranslateText,
					Arguments: args,
				})
				if err != nil {
					t.Fatalf("CallTool failed: %v", err)
				}
				if res.IsError {
					t.Fatalf("expected structured problem with IsError=false, got IsError=true")
				}
				out := decodeStructured[protocol.TranslateTextOutput](t, res)
				if out.Problem != tc.want {
					t.Fatalf("problem = %q, want %q", out.Problem, tc.want)
				}
			})
		}
	})

	t.Run("translate_invalid_args_are_protocol_errors", func(t *testing.T) {
		session := connect(t, nil)
		for _, args := range []map[string]any{
			{"text": "   ", "targetLanguage": "en"},
			{"text": "Hello", "targetLanguage": "  "},
		} {
			res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      protocol.ToolTranslateText,
				Arguments: args,
			})
			if err == nil && !res.IsError {
				t.Fatalf("expected IsError=true for args %v", args)
			}
		}
	})

	t.Run("translate_cancellation", func(t *testing.T) {
		session := connect(t, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := session.CallTool(ctx, &mcp.CallToolParams{
			Name: protocol.ToolTranslateText,
			Arguments: map[string]any{
				"text":           "ERR:slow",
				"targetLanguage": "en",
			},
		})
		if err == nil {
			t.Fatalf("expected cancellation error, got nil")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("cancellation took too long: %s", elapsed)
		}
	})
}

func TestServerInMemory(t *testing.T) {
	runServerSuite(t, func(t *testing.T, recorder *progressRecorder) *mcp.ClientSession {
		t.Helper()
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		serverSession, err := newTestServer().Connect(ctx, serverTransport, nil)
		if err != nil {
			t.Fatalf("server connect: %v", err)
		}
		t.Cleanup(func() { _ = serverSession.Close() })
		return connectClient(t, clientTransport, recorder)
	})
}
