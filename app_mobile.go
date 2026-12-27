//go:build android || ios

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/appletranslate"
	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed wails.json
var wailsConfigJSON []byte

const (
	isMobilePlatform        = true
	trayMonochromeSupported = false
)

var (
	appVersionOnce  sync.Once
	appVersionValue string
)

func appVersion() string {
	appVersionOnce.Do(func() {
		var cfg struct {
			Info struct {
				ProductVersion string `json:"productVersion"`
			} `json:"info"`
		}
		if err := json.Unmarshal(wailsConfigJSON, &cfg); err == nil {
			appVersionValue = strings.TrimSpace(cfg.Info.ProductVersion)
		}
	})
	return appVersionValue
}

func appStateDir() string {
	if base := strings.TrimSpace(application.Mobile.StoragePath()); base != "" {
		dir := filepath.Join(base, "meronpan")
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return dir
		}
		log.Printf("mobile: failed to create state dir %q: using storage root", dir)
		return base
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "meronpan")
	}
	return filepath.Join(os.TempDir(), "meronpan")
}

type mobileAppleEngine interface {
	bergamot.OnDeviceEngine
	PairStatus(ctx context.Context, source, target, text string) (appletranslate.StatusResult, error)
	RequestDownload(ctx context.Context, source, target string) error
}

// mobileDriver exposes the on-device Bergamot engine and, on iOS 26+, the
// opt-in Apple Translation engine as a server.Driver.
//
// Rules match bergamot.CompositeDriver: Apple is advertised only when
// available, never chosen automatically, and never falls back to or from
// another engine.
type mobileDriver struct {
	bergamot       *bergamot.Engine
	apple          bergamot.OnDeviceEngine
	defaultBackend func() string
}

func (d *mobileDriver) userDefault() string {
	if d.defaultBackend == nil {
		return ""
	}
	return strings.TrimSpace(d.defaultBackend())
}

func (d *mobileDriver) Backends(_ context.Context) []protocol.BackendInfo {
	out := []protocol.BackendInfo{
		{
			ID:        bergamot.BackendID,
			Name:      bergamot.BackendName,
			Available: d.bergamot != nil && d.bergamot.Available(),
			OnDevice:  true,
		},
	}
	if d.apple != nil && d.apple.Available() {
		out = append(out, protocol.BackendInfo{
			ID:        appletranslate.BackendID,
			Name:      appletranslate.BackendName,
			Available: true,
			OnDevice:  true,
		})
	}
	return out
}

func (d *mobileDriver) ActiveBackend(_ context.Context, requested string) *protocol.BackendRef {
	req := strings.TrimSpace(requested)
	if req == bergamot.BackendID {
		if d.bergamot != nil && d.bergamot.Available() {
			return &protocol.BackendRef{
				ID:       bergamot.BackendID,
				Name:     bergamot.BackendName,
				OnDevice: true,
			}
		}
		return nil
	}
	if req == appletranslate.BackendID {
		if d.apple != nil && d.apple.Available() {
			return &protocol.BackendRef{
				ID:       appletranslate.BackendID,
				Name:     appletranslate.BackendName,
				OnDevice: true,
			}
		}
		return nil
	}
	if req != "" {
		return nil
	}
	if pref := d.userDefault(); pref != "" {
		return d.ActiveBackend(context.Background(), pref)
	}
	if d.bergamot != nil && d.bergamot.Available() {
		return &protocol.BackendRef{
			ID:       bergamot.BackendID,
			Name:     bergamot.BackendName,
			OnDevice: true,
		}
	}
	return nil
}

func (d *mobileDriver) Translate(ctx context.Context, req server.TranslateRequest, onProgress server.ProgressFunc) (server.TranslateResult, error) {
	ref := d.ActiveBackend(ctx, req.Backend)
	if ref == nil {
		return server.TranslateResult{}, &server.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	if ref.ID == appletranslate.BackendID {
		return d.apple.Translate(ctx, req, onProgress)
	}
	return d.bergamot.Translate(ctx, req, onProgress)
}

func (d *mobileDriver) Close() error {
	var firstErr error
	if d.bergamot != nil {
		if err := d.bergamot.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if d.apple != nil {
		if err := d.apple.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// App owns the Meronpan mobile lifecycle, on-device Bergamot engine,
// in-memory translation bridge, and command dispatch.
type App struct {
	ctx               context.Context
	startInBackground bool

	mu        sync.RWMutex
	emitFn    func(name string, data any)
	openURLFn func(url string)
	stateDir  string
	prefs     UIPrefs

	driver   server.Driver
	bergamot *bergamot.Engine
	apple    mobileAppleEngine

	localMu         sync.Mutex
	localServerSess *mcp.ServerSession
	localClientSess *mcp.ClientSession

	inFlightMu sync.Mutex
	inFlight   map[string]context.CancelFunc
}

func newMobileBergamotEngine(store *bergamot.Store) *bergamot.Engine {
	return bergamot.NewEngine(bergamot.EngineOptions{
		Store: store,
		Native: bergamot.NewNativeRunner(bergamot.NativeOptions{
			WorkspaceMB:    32,
			MiniBatchWords: 256,
			UseMmap:        true,
			IdleTimeout:    60 * time.Second,
		}),
	})
}

var (
	sharedEngineMu sync.Mutex
	sharedEngine   *bergamot.Engine
)

// sharedMobileEngine returns the process's one Bergamot engine, so the app and
// the Android translation service never load a model or download it twice.
func sharedMobileEngine(stateDir, runtimeDir string) *bergamot.Engine {
	sharedEngineMu.Lock()
	defer sharedEngineMu.Unlock()
	if sharedEngine == nil {
		sharedEngine = newMobileBergamotEngine(bergamot.NewStore(bergamot.StoreOptions{
			StateDir:          stateDir,
			DownloadLifecycle: newMobileDownloadLifecycle(),
			BundledRuntime:    true,
			BundledRuntimeDir: runtimeDir,
		}))
	}
	return sharedEngine
}

// forgetSharedEngine makes the next caller build a new engine once this one closes.
func forgetSharedEngine() {
	sharedEngineMu.Lock()
	sharedEngine = nil
	sharedEngineMu.Unlock()
}

func NewApp() *App {
	dir := appStateDir()
	rtDir := mobileBundledRuntimeDir()
	log.Printf("meronpan mobile: stateDir=%s bundledRuntimeDir=%s", dir, rtDir)
	return &App{
		stateDir: dir,
		prefs:    loadUIPrefs(dir),
		bergamot: sharedMobileEngine(dir, rtDir),
		inFlight: make(map[string]context.CancelFunc),
	}
}

func (a *App) evictBergamotModels() {
	a.mu.RLock()
	bg := a.bergamot
	a.mu.RUnlock()
	if bg != nil {
		bg.EvictModels()
	}
}

func (a *App) bergamotStore() *bergamot.Store {
	a.mu.RLock()
	bg := a.bergamot
	a.mu.RUnlock()
	if bg == nil {
		return nil
	}
	return bg.Store()
}

func (a *App) bindRuntime(emit func(name string, data any)) {
	a.mu.Lock()
	a.emitFn = emit
	a.mu.Unlock()
}

func (a *App) emit(name string, data any) {
	a.mu.RLock()
	fn := a.emitFn
	a.mu.RUnlock()
	if fn != nil {
		fn(name, data)
	}
}

func (a *App) bindOpenExternal(fn func(url string)) {
	a.mu.Lock()
	a.openURLFn = fn
	a.mu.Unlock()
}

func (a *App) openExternal(rawURL string) {
	a.mu.RLock()
	fn := a.openURLFn
	a.mu.RUnlock()
	if fn != nil {
		fn(rawURL)
	}
}

func (a *App) updateTrayLanguage(string) {}
func (a *App) updateTrayIcon(bool)       {}
func (a *App) onWindowResized()          {}

func (a *App) baseContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) defaultEngine() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.prefs.DefaultEngine
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.mu.Lock()
	a.prefs = loadUIPrefs(a.stateDir)
	if a.bergamot == nil {
		a.bergamot = sharedMobileEngine(a.stateDir, mobileBundledRuntimeDir())
	}
	if a.apple == nil {
		a.apple = newMobileAppleEngine(a.bergamot.DetectLanguage)
	}
	if a.driver == nil {
		a.driver = &mobileDriver{
			bergamot:       a.bergamot,
			apple:          a.apple,
			defaultBackend: a.defaultEngine,
		}
	}
	a.mu.Unlock()
}

func (a *App) Shutdown() {
	a.inFlightMu.Lock()
	for id, cancel := range a.inFlight {
		cancel()
		delete(a.inFlight, id)
	}
	a.inFlightMu.Unlock()

	a.localMu.Lock()
	clientSess := a.localClientSess
	serverSess := a.localServerSess
	a.localClientSess = nil
	a.localServerSess = nil
	a.localMu.Unlock()

	if clientSess != nil {
		_ = clientSess.Close()
	}
	if serverSess != nil {
		_ = serverSess.Close()
	}

	a.mu.Lock()
	drv := a.driver
	a.driver = nil
	a.mu.Unlock()

	if drv != nil {
		forgetSharedEngine()
		_ = drv.Close()
	}
}

func (a *App) ensureLocalMCPClient(ctx context.Context) (*mcp.ClientSession, error) {
	a.localMu.Lock()
	defer a.localMu.Unlock()
	if a.localClientSess != nil {
		return a.localClientSess, nil
	}

	a.mu.RLock()
	drv := a.driver
	stateDir := a.stateDir
	a.mu.RUnlock()
	if drv == nil {
		return nil, errors.New("translation driver not initialized")
	}

	srv := server.NewServer(server.Options{
		StateDir: stateDir,
		Driver:   drv,
		Version:  appVersion(),
	})
	srvT, cliT := mcp.NewInMemoryTransports()
	srvSess, err := srv.Connect(context.Background(), srvT, nil)
	if err != nil {
		return nil, err
	}

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "meronpan-mobile",
		Version: appVersion(),
	}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			if req == nil || req.Params == nil {
				return
			}
			reqID, _ := req.Params.ProgressToken.(string)
			if reqID == "" {
				return
			}
			a.emit("translate.progress", map[string]any{
				"requestId": reqID,
				"progress":  req.Params.Progress,
				"total":     req.Params.Total,
			})
		},
	})
	cliSess, err := client.Connect(ctx, cliT, nil)
	if err != nil {
		_ = srvSess.Close()
		return nil, err
	}
	a.localServerSess = srvSess
	a.localClientSess = cliSess
	return cliSess, nil
}

func callLocalTool[Out any](ctx context.Context, session *mcp.ClientSession, name string, args any, progressToken string) (Out, error) {
	var zero Out
	params := &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	}
	if progressToken != "" {
		params.SetProgressToken(progressToken)
	}
	res, err := session.CallTool(ctx, params)
	if err != nil {
		return zero, err
	}
	if res.IsError {
		if len(res.Content) > 0 {
			if tc, ok := res.Content[0].(*mcp.TextContent); ok && tc.Text != "" {
				return zero, errors.New(tc.Text)
			}
		}
		return zero, fmt.Errorf("tool %s returned error", name)
	}
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			return zero, err
		}
		if err := json.Unmarshal(raw, &zero); err != nil {
			return zero, err
		}
		return zero, nil
	}
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*mcp.TextContent); ok {
			if err := json.Unmarshal([]byte(tc.Text), &zero); err != nil {
				return zero, err
			}
			return zero, nil
		}
	}
	return zero, fmt.Errorf("tool %s returned empty content", name)
}

// Invoke dispatches frontend IPC commands by domain prefix.
func (a *App) Invoke(command string, payload map[string]any) (any, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	switch {
	case command == "app.info" || command == "app.setLanguage" || command == "app.openExternal" || command == "window.resized" || strings.HasPrefix(command, "prefs."):
		return a.handlePrefsCommand(command, payload)
	case strings.HasPrefix(command, "translate."):
		return a.handleTranslateCommand(command, payload)
	case strings.HasPrefix(command, "bergamot."):
		return a.handleBergamotCommand(command, payload)
	case strings.HasPrefix(command, "apple."):
		return a.handleAppleCommand(command, payload)
	case command == "mcp.status":
		return map[string]any{"running": false, "port": 0, "url": "", "clients": []any{}}, nil
	case command == "pairing.pending":
		return []any{}, nil
	case command == "argos.overview":
		return map[string]any{"runtimeInstalled": false, "pairs": []any{}}, nil
	case command == "update.status":
		return map[string]any{"state": "disabled", "currentVersion": appVersion()}, nil
	case strings.HasPrefix(command, "update.") || strings.HasPrefix(command, "mcp.") || strings.HasPrefix(command, "pairing.") || strings.HasPrefix(command, "argos."):
		return nil, fmt.Errorf("command %q is not supported on mobile", command)
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

func (a *App) handleAppleCommand(command string, payload map[string]any) (any, error) {
	a.mu.RLock()
	apple := a.apple
	a.mu.RUnlock()

	switch command {
	case "apple.status":
		if apple == nil || !apple.Available() {
			return appletranslate.StatusResult{Status: appletranslate.PairStatusUnsupported}, nil
		}
		src, _ := payload["sourceLanguage"].(string)
		tgt, _ := payload["targetLanguage"].(string)
		text, _ := payload["text"].(string)
		return apple.PairStatus(a.baseContext(), src, tgt, text)

	case "apple.download":
		if apple == nil || !apple.Available() {
			return map[string]any{"ok": false, "problem": protocol.ProblemAgentNotFound}, nil
		}
		src, _ := payload["sourceLanguage"].(string)
		tgt, _ := payload["targetLanguage"].(string)
		err := apple.RequestDownload(a.baseContext(), src, tgt)
		if err == nil {
			return map[string]any{"ok": true}, nil
		}
		if errors.Is(err, context.Canceled) {
			return map[string]any{"ok": false, "cancelled": true}, nil
		}
		var pe *server.ProblemError
		if errors.As(err, &pe) {
			return map[string]any{"ok": false, "problem": pe.Problem, "error": err.Error()}, nil
		}
		return map[string]any{"ok": false, "problem": protocol.ProblemDownloadFailed, "error": err.Error()}, nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}
