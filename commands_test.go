//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/acp"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
)

func TestInvokeAppInfo(t *testing.T) {
	app := NewApp()
	res, err := app.Invoke("app.info", nil)
	if err != nil {
		t.Fatalf("Invoke(app.info): %v", err)
	}
	info := res.(map[string]any)
	if info["name"] != "Meronpan" || info["version"] == "" {
		t.Fatalf("unexpected app.info: %+v", info)
	}
	if _, err := app.Invoke("unknown.cmd", nil); err == nil {
		t.Fatalf("expected error for unknown command")
	}
}

type fakeAppDriver struct {
	mu       sync.Mutex
	backends []protocol.BackendInfo
	blockCh  chan struct{}
	started  chan struct{}
	calls    int
}

func (f *fakeAppDriver) Backends(context.Context) []protocol.BackendInfo {
	return f.backends
}

func (f *fakeAppDriver) ActiveBackend(_ context.Context, requested string) *protocol.BackendRef {
	for _, b := range f.backends {
		if !b.Available {
			continue
		}
		if requested == "" || b.ID == requested {
			return &protocol.BackendRef{ID: b.ID, Name: b.Name, OnDevice: b.OnDevice}
		}
	}
	return nil
}

func (f *fakeAppDriver) Translate(ctx context.Context, req server.TranslateRequest, _ server.ProgressFunc) (server.TranslateResult, error) {
	f.mu.Lock()
	f.calls++
	started := f.started
	blockCh := f.blockCh
	f.mu.Unlock()

	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if blockCh != nil {
		select {
		case <-ctx.Done():
			return server.TranslateResult{}, ctx.Err()
		case <-blockCh:
		}
	}
	return server.TranslateResult{
		Text:           "translated:" + req.Text,
		SourceLanguage: "ja",
		Backend:        req.Backend,
	}, nil
}

func (f *fakeAppDriver) Close() error { return nil }

func TestPrefsPersistAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	app := NewApp()
	app.stateDir = dir

	if _, err := app.Invoke("prefs.set", map[string]any{
		"defaultEngine": "claude",
		"theme":         "dark",
	}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}

	reloaded := NewApp()
	reloaded.stateDir = dir
	reloaded.prefs = loadUIPrefs(dir)
	raw, err := reloaded.Invoke("prefs.get", nil)
	if err != nil {
		t.Fatalf("prefs.get: %v", err)
	}
	got := raw.(UIPrefs)
	if got.DefaultEngine != "claude" || got.Theme != "dark" {
		t.Fatalf("got prefs %+v, want claude/dark", got)
	}
}

func TestPrefsTabsPersistAndMigrate(t *testing.T) {
	// Legacy ui.json with only sourceLanguage/targetLanguage migrates to a single tab.
	legacyDir := t.TempDir()
	legacyJSON := `{"defaultEngine":"claude","sourceLanguage":"en","targetLanguage":"ja"}`
	if err := os.WriteFile(filepath.Join(legacyDir, "ui.json"), []byte(legacyJSON), 0o600); err != nil {
		t.Fatalf("write legacy ui.json: %v", err)
	}
	migrated := loadUIPrefs(legacyDir)
	if len(migrated.Tabs) != 1 || migrated.ActiveTabID != "tab-1" {
		t.Fatalf("unexpected migrated tabs: %+v active=%q", migrated.Tabs, migrated.ActiveTabID)
	}
	if migrated.Tabs[0].SourceLanguage != "en" || migrated.Tabs[0].TargetLanguage != "ja" {
		t.Fatalf("unexpected migrated tab pair: %+v", migrated.Tabs[0])
	}

	// Saving multiple tabs and activeTabId persists across restarts.
	dir := t.TempDir()
	app := NewApp()
	app.stateDir = dir

	if _, err := app.Invoke("prefs.set", map[string]any{
		"tabs": []map[string]any{
			{
				"id":             "t1",
				"sourceLanguage": "",
				"targetLanguage": "ja",
				"sourceText":     "  hello\n",
			},
			{
				"id":             "t2",
				"sourceLanguage": "de",
				"targetLanguage": "en",
				"sourceText":     "Hallo",
			},
		},
		"activeTabId": "t2",
	}); err != nil {
		t.Fatalf("prefs.set tabs: %v", err)
	}

	reloaded := loadUIPrefs(dir)
	if len(reloaded.Tabs) != 2 || reloaded.ActiveTabID != "t2" {
		t.Fatalf("got tabs=%+v active=%q", reloaded.Tabs, reloaded.ActiveTabID)
	}
	if reloaded.Tabs[0].SourceText != "  hello\n" || reloaded.Tabs[1].SourceLanguage != "de" || reloaded.Tabs[1].TargetLanguage != "en" {
		t.Fatalf("unexpected reloaded tabs: %+v", reloaded.Tabs)
	}

	// Invalid activeTabId falls back to the first tab.
	if _, err := app.Invoke("prefs.set", map[string]any{
		"activeTabId": "missing",
	}); err != nil {
		t.Fatalf("prefs.set invalid activeTabId: %v", err)
	}
	reloaded = loadUIPrefs(dir)
	if reloaded.ActiveTabID != "t1" {
		t.Fatalf("ActiveTabID = %q, want t1", reloaded.ActiveTabID)
	}
}

func TestTranslateCommandsUseDriverAndCancel(t *testing.T) {
	drv := &fakeAppDriver{
		backends: []protocol.BackendInfo{
			{ID: "claude", Name: "Claude Code", Available: true, OnDevice: false},
			{ID: "codex", Name: "Codex", Available: false, OnDevice: false},
		},
	}
	app := NewApp()
	app.stateDir = t.TempDir()
	app.driver = drv
	app.ctx = t.Context()
	defer app.Shutdown()

	rawBackends, err := app.Invoke("translate.backends", nil)
	if err != nil {
		t.Fatalf("translate.backends: %v", err)
	}
	backendsOut := rawBackends.(protocol.BackendsOutput)
	if len(backendsOut.Backends) != 2 || backendsOut.Backends[0].ID != "claude" {
		t.Fatalf("unexpected backends: %+v", backendsOut.Backends)
	}

	rawLangs, err := app.Invoke("translate.languages", nil)
	if err != nil {
		t.Fatalf("translate.languages: %v", err)
	}
	langsOut := rawLangs.(protocol.LanguagesOutput)
	if len(langsOut.Tags) == 0 {
		t.Fatalf("expected non-empty languages list")
	}

	rawTr, err := app.Invoke("translate.text", map[string]any{
		"requestId":      "req-1",
		"text":           "こんにちは",
		"targetLanguage": "en",
		"backend":        "claude",
	})
	if err != nil {
		t.Fatalf("translate.text: %v", err)
	}
	trOut := rawTr.(protocol.TranslateTextOutput)
	if trOut.Text != "translated:こんにちは" || trOut.SourceLanguage != "ja" || trOut.Backend != "claude" {
		t.Fatalf("unexpected translate output: %+v", trOut)
	}

	// Verify cancellation cancels an in-flight translation.
	drv.mu.Lock()
	drv.blockCh = make(chan struct{})
	drv.started = make(chan struct{}, 1)
	drv.mu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		_, err := app.Invoke("translate.text", map[string]any{
			"requestId":      "req-cancel",
			"text":           "hello",
			"targetLanguage": "ja",
			"backend":        "claude",
		})
		errCh <- err
	}()

	select {
	case <-drv.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for driver to start")
	}

	if _, err := app.Invoke("translate.cancel", map[string]any{"requestId": "req-cancel"}); err != nil {
		t.Fatalf("translate.cancel: %v", err)
	}

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatalf("expected cancelled translate.text to return error")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for cancelled translate.text to exit")
	}
}

type bearerHeaderRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerHeaderRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func TestHTTPMCPRespectsDefaultEnginePref(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen :0: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	var mu sync.Mutex
	var invokedBackends []string

	app := NewApp()
	app.stateDir = t.TempDir()
	app.driver = acp.NewDriver(acp.Options{
		StateDir:       app.stateDir,
		DefaultBackend: app.defaultEngine,
		LookPath: func(file string) (string, error) {
			if file == "claude" || file == "codex" {
				return "/usr/bin/" + file, nil
			}
			return "", errors.New("not found")
		},
		StartProcess: func(_ context.Context, spec acp.BackendSpec, _, _ string) (*acp.Process, error) {
			mu.Lock()
			invokedBackends = append(invokedBackends, spec.ID)
			mu.Unlock()

			stdinR, stdinW := io.Pipe()
			stdoutR, stdoutW := io.Pipe()
			go func() {
				defer func() { _ = stdoutW.Close() }()
				_, _ = io.ReadAll(stdinR)
				_, _ = io.WriteString(stdoutW, `{"type":"thread.started","thread_id":"t1"}`+"\n")
				_, _ = io.WriteString(stdoutW, `{"type":"item.completed","item":{"id":"i1","type":"agent_message","text":"{\"sourceLanguage\":\"ja\",\"text\":\"Hello from codex\",\"problem\":\"\"}"}}`+"\n")
				_, _ = io.WriteString(stdoutW, `{"type":"turn.completed"}`+"\n")
			}()
			return &acp.Process{
				Stdin:  stdinW,
				Stdout: stdoutR,
				Kill:   func() { _ = stdoutW.Close() },
				Close: func() error {
					_ = stdinW.Close()
					_ = stdoutR.Close()
					return nil
				},
			}, nil
		},
	})

	app.Startup(t.Context())
	defer app.Shutdown()

	if _, err := app.Invoke("mcp.setPort", map[string]any{"port": port}); err != nil {
		t.Fatalf("mcp.setPort(%d): %v", port, err)
	}

	// Set default engine to codex (second in priority after claude).
	if _, err := app.Invoke("prefs.set", map[string]any{"defaultEngine": "codex"}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}

	// Pair an HTTP MCP client.
	type pairResult struct {
		token string
		err   error
	}
	pairCh := make(chan pairResult, 1)
	go func() {
		resp, err := http.Post(fmt.Sprintf("http://127.0.0.1:%d/pair", port), "application/json", strings.NewReader(`{"clientName":"Meron","code":"654321"}`))
		if err != nil {
			pairCh <- pairResult{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			pairCh <- pairResult{err: err}
			return
		}
		pairCh <- pairResult{token: body.Token}
	}()

	var pairID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := app.Invoke("pairing.pending", nil)
		pending := raw.([]server.PendingPairing)
		if len(pending) > 0 {
			pairID = pending[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pairID == "" {
		t.Fatalf("expected pending pairing request")
	}
	if _, err := app.Invoke("pairing.resolve", map[string]any{"id": pairID, "approve": true}); err != nil {
		t.Fatalf("pairing.resolve: %v", err)
	}
	pr := <-pairCh
	if pr.err != nil || pr.token == "" {
		t.Fatalf("pair failed: err=%v token=%q", pr.err, pr.token)
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		HTTPClient: &http.Client{
			Transport: bearerHeaderRoundTripper{token: pr.token, base: http.DefaultTransport},
		},
	}
	sess, err := client.Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatalf("MCP Connect: %v", err)
	}
	defer func() { _ = sess.Close() }()

	caps, err := callLocalTool[protocol.CapabilitiesOutput](t.Context(), sess, protocol.ToolCapabilities, protocol.CapabilitiesInput{}, "")
	if err != nil {
		t.Fatalf("meron.capabilities: %v", err)
	}
	if caps.Backend == nil || caps.Backend.ID != "codex" {
		t.Fatalf("capabilities.Backend = %+v, want codex", caps.Backend)
	}

	tr, err := callLocalTool[protocol.TranslateTextOutput](t.Context(), sess, protocol.ToolTranslateText, protocol.TranslateTextInput{
		Text:           "こんにちは",
		TargetLanguage: "en",
	}, "")
	if err != nil {
		t.Fatalf("meron.translate.text: %v", err)
	}
	if tr.Problem != "" || tr.Backend != "codex" || tr.Text != "Hello from codex" {
		t.Fatalf("unexpected translate output: %+v", tr)
	}

	mu.Lock()
	gotInvoked := append([]string(nil), invokedBackends...)
	mu.Unlock()
	if len(gotInvoked) != 1 || gotInvoked[0] != "codex" {
		t.Fatalf("invoked backends = %v, want [codex]", gotInvoked)
	}
}

func TestTrayMonochromePrefDefaultsOnAndUpdatesTray(t *testing.T) {
	dir := t.TempDir()
	if got := loadUIPrefs(dir).TrayMonochrome; got == nil || !*got {
		t.Fatalf("default TrayMonochrome = %v, want true", got)
	}

	app := NewApp()
	app.stateDir = dir
	app.prefs = loadUIPrefs(dir)
	var applied []bool
	app.bindTrayIconUpdater(func(monochrome bool) { applied = append(applied, monochrome) })

	for _, v := range []bool{false, false, true} {
		if _, err := app.Invoke("prefs.set", map[string]any{"trayMonochrome": v}); err != nil {
			t.Fatalf("prefs.set: %v", err)
		}
	}
	if _, err := app.Invoke("prefs.set", map[string]any{"theme": "dark"}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}
	// Repeating a value or changing another pref leaves the tray alone.
	if fmt.Sprint(applied) != "[false true]" {
		t.Fatalf("tray updates = %v, want [false true]", applied)
	}

	if _, err := app.Invoke("prefs.set", map[string]any{"trayMonochrome": false}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}
	if got := loadUIPrefs(dir).TrayMonochrome; got == nil || *got {
		t.Fatalf("reloaded TrayMonochrome = %v, want false", got)
	}
}

func TestPrefsRecentLanguagesPersistAndNormalize(t *testing.T) {
	dir := t.TempDir()
	app := NewApp()
	app.stateDir = dir

	if _, err := app.Invoke("prefs.set", map[string]any{
		"recentSourceLanguages": []any{" en ", "", "EN", "de", 7},
		"recentTargetLanguages": []any{"ja", "fr", "es", "de", "it", "nl", "ja"},
	}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}
	// A payload without the lists leaves them alone.
	if _, err := app.Invoke("prefs.set", map[string]any{"theme": "dark"}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}

	reloaded := loadUIPrefs(dir)
	if got, want := reloaded.RecentSourceLanguages, []string{"en", "de"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recentSourceLanguages = %v, want %v", got, want)
	}
	if got, want := reloaded.RecentTargetLanguages, []string{"ja", "fr", "es", "de", "it"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("recentTargetLanguages = %v, want %v", got, want)
	}

	// An empty list clears it.
	if _, err := app.Invoke("prefs.set", map[string]any{"recentSourceLanguages": []any{}}); err != nil {
		t.Fatalf("prefs.set: %v", err)
	}
	if got := loadUIPrefs(dir).RecentSourceLanguages; got != nil {
		t.Fatalf("recentSourceLanguages = %v, want nil", got)
	}
}
