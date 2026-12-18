package server_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
)

type htmlRecordingDriver struct {
	fakeDriver
	mu         sync.Mutex
	calls      int
	req        server.TranslateRequest
	sourceText string
}

func (d *htmlRecordingDriver) SupportsHTML(ctx context.Context, requested string) bool {
	return requested == "local"
}

func (d *htmlRecordingDriver) TranslateHTML(ctx context.Context, req server.TranslateRequest, sourceText string, onProgress server.ProgressFunc) (server.TranslateResult, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	d.req = req
	d.sourceText = sourceText
	return server.TranslateResult{Text: req.Text, SourceLanguage: "fr", Backend: "local"}, nil
}

func TestTranslateHTMLCapabilityAndRouting(t *testing.T) {
	drv := &htmlRecordingDriver{}
	srv := server.NewServer(server.Options{Driver: drv, MaxInputBytes: 256})
	st, ct := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	session := connectClient(t, ct, nil)
	call := func(name string, args any) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("%s: err=%v result=%+v", name, err, res)
		}
		return res
	}

	for _, backend := range []string{"", "agy", "local", "claude"} {
		res := call(protocol.ToolCapabilities, protocol.CapabilitiesInput{Backend: backend})
		out := decodeStructured[protocol.CapabilitiesOutput](t, res)
		if slices.Contains(out.Features, protocol.FeatureTranslateHTML) != (backend == "local") {
			t.Fatalf("capabilities for %q: %+v", backend, out)
		}
	}

	projection := `<p><span data-i="0">Bonjour </span><span data-i="1">monde</span></p>`
	for _, tc := range []struct {
		name  string
		input protocol.TranslateHTMLInput
		want  protocol.Problem
	}{
		{"valid", protocol.TranslateHTMLInput{HTML: projection, TargetLanguage: "es", Backend: "local"}, ""},
		{"cloud", protocol.TranslateHTMLInput{HTML: projection, TargetLanguage: "es", Backend: "agy"}, protocol.ProblemAgentNotFound},
		{"automatic", protocol.TranslateHTMLInput{HTML: projection, TargetLanguage: "es", Backend: ""}, protocol.ProblemAgentNotFound},
		{"malformed", protocol.TranslateHTMLInput{HTML: "<img src='https://example.invalid/x'>", TargetLanguage: "es", Backend: "local"}, protocol.ProblemBadOutput},
		{"too long", protocol.TranslateHTMLInput{HTML: strings.Repeat("x", 257), TargetLanguage: "es", Backend: "local"}, protocol.ProblemTooLong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := decodeStructured[protocol.TranslateTextOutput](t, call(protocol.ToolTranslateHTML, tc.input))
			if out.Problem != tc.want {
				t.Fatalf("problem=%q want=%q", out.Problem, tc.want)
			}
			if tc.want == "" && (out.Text != projection || out.Backend != "local") {
				t.Fatalf("unexpected output: %+v", out)
			}
		})
	}
	drv.mu.Lock()
	defer drv.mu.Unlock()
	if drv.calls != 1 || drv.req.Text != projection || drv.req.Backend != "local" ||
		len(drv.req.Segments) != 0 || !strings.Contains(drv.sourceText, "Bonjour monde") {
		t.Fatalf("unexpected HTML driver requests: %d %+v %q", drv.calls, drv.req, drv.sourceText)
	}
}
