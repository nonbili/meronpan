//go:build !android && !ios

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/acp"
	"github.com/nonbili/meronpan/appletranslate"
	"github.com/nonbili/meronpan/argos"
	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/server"
)

//go:embed wails.json
var wailsConfigJSON []byte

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

func appUniqueID() string {
	if isWailsDevLaunch() {
		return "jp.nonbili.meronpan-dev"
	}
	return "jp.nonbili.meronpan"
}

func appStateDir() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "meronpan")
	}
	return filepath.Join(".", ".meronpan")
}

func cliFlagRequested(args []string, flags ...string) bool {
	for _, arg := range args {
		for _, f := range flags {
			if arg == f {
				return true
			}
		}
	}
	return false
}

func backgroundRequested(args []string) bool {
	return cliFlagRequested(args, "--background")
}

const isMobilePlatform = false

func (a *App) onWindowResized() {
	if a.windowTracker != nil {
		a.windowTracker.sampleAndSaveDebounced()
	}
}

// App owns the Meronpan desktop lifecycle, localhost MCP service, GUI
// translation bridge, and command dispatch.
type App struct {
	ctx               context.Context
	startInBackground bool
	windowHidden      atomic.Bool
	quitting          atomic.Bool

	mu            sync.RWMutex
	showFn        func()
	hideFn        func()
	quitFn        func()
	emitFn        func(name string, data any)
	trayLangFn    func(lang string)
	trayIconFn    func(monochrome bool)
	openURLFn     func(url string)
	stateDir      string
	prefs         UIPrefs
	windowTracker *windowTracker

	updateChannelOnce  sync.Once
	updateChannelValue updateChannel
	updaterOnce        sync.Once
	updater            *updater

	driver   server.Driver
	bergamot *bergamot.Engine
	argos    *argos.Engine
	apple    *appletranslate.Engine
	httpMCP  *server.HTTPService

	// In-memory MCP pair sharing a.driver so GUI translations execute through
	// the exact same server.NewServer + server.Driver path as HTTP MCP clients.
	localMu         sync.Mutex
	localServerSess *mcp.ServerSession
	localClientSess *mcp.ClientSession

	inFlightMu         sync.Mutex
	inFlight           map[string]context.CancelFunc
	argosInstallCancel context.CancelFunc
}

func newDesktopBergamotEngine(store *bergamot.Store) *bergamot.Engine {
	return bergamot.NewEngine(bergamot.EngineOptions{
		Store:  store,
		Native: bergamot.NewNativeRunner(bergamot.NativeOptions{}),
	})
}

func NewApp() *App {
	dir := appStateDir()
	store := bergamot.NewStore(bergamot.StoreOptions{StateDir: dir})
	return &App{
		stateDir: dir,
		prefs:    loadUIPrefs(dir),
		bergamot: newDesktopBergamotEngine(store),
		inFlight: make(map[string]context.CancelFunc),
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

func (a *App) bindRuntime(show, hide, quit func(), emit func(name string, data any)) {
	a.mu.Lock()
	a.showFn = show
	a.hideFn = hide
	a.quitFn = quit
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

func (a *App) bindTrayUpdater(fn func(lang string)) {
	a.mu.Lock()
	a.trayLangFn = fn
	a.mu.Unlock()
}

func (a *App) updateTrayLanguage(lang string) {
	a.mu.RLock()
	fn := a.trayLangFn
	a.mu.RUnlock()
	if fn != nil {
		fn(lang)
	}
}

func (a *App) bindTrayIconUpdater(fn func(monochrome bool)) {
	a.mu.Lock()
	a.trayIconFn = fn
	a.mu.Unlock()
}

func (a *App) updateTrayIcon(monochrome bool) {
	a.mu.RLock()
	fn := a.trayIconFn
	a.mu.RUnlock()
	if fn != nil {
		fn(monochrome)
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
	sweepReplacedExecutable()
	cleanupUpdateCache()
	a.mu.Lock()
	a.prefs = loadUIPrefs(a.stateDir)
	if a.bergamot == nil {
		store := bergamot.NewStore(bergamot.StoreOptions{StateDir: a.stateDir})
		a.bergamot = newDesktopBergamotEngine(store)
	}
	if store := a.bergamot.Store(); store != nil {
		store.CleanupStaleWasmRuntime()
	}
	if a.argos == nil {
		a.argos = argos.NewEngine(argos.EngineOptions{
			Runtime:        argos.NewRuntimeManager(argos.RuntimeOptions{StateDir: a.stateDir}),
			Models:         argos.NewModelStore(argos.ModelStoreOptions{StateDir: a.stateDir}),
			DetectLanguage: a.bergamot.DetectLanguage,
		})
	}
	if a.apple == nil {
		a.apple = appletranslate.NewEngine(appletranslate.EngineOptions{
			DetectLanguage: a.bergamot.DetectLanguage,
		})
	}
	if a.driver == nil {
		acpDrv := acp.NewDriver(acp.Options{
			StateDir:       a.stateDir,
			DefaultBackend: a.defaultEngine,
		})
		a.driver = bergamot.NewCompositeDriver(a.bergamot, acpDrv, a.defaultEngine).
			WithArgos(a.argos).
			WithApple(a.apple)
	}
	if a.httpMCP == nil {
		a.httpMCP = server.NewHTTPService(server.HTTPOptions{
			StateDir: a.stateDir,
			ServerOptions: server.Options{
				StateDir: a.stateDir,
				Driver:   a.driver,
				Version:  appVersion(),
			},
			OnPairingChange: func(added bool) {
				if added {
					a.ShowMainWindow()
				}
				a.emit("pairing.pending", a.pendingPairings())
			},
		})
	}
	svc := a.httpMCP
	a.mu.Unlock()

	// Port bind errors are recorded in svc.Status().Error for the UI rather
	// than silently picking a random port.
	_ = svc.Start()
	a.writeDiscoveryFile(svc.Status().Port)
}

func (a *App) Shutdown() {
	a.quitting.Store(true)
	a.stopTray()

	a.inFlightMu.Lock()
	for id, cancel := range a.inFlight {
		cancel()
		delete(a.inFlight, id)
	}
	if a.argosInstallCancel != nil {
		a.argosInstallCancel()
		a.argosInstallCancel = nil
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
	svc := a.httpMCP
	drv := a.driver
	a.httpMCP = nil
	a.driver = nil
	a.mu.Unlock()

	if svc != nil {
		_ = svc.Stop()
	}
	if drv != nil {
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
		Name:    "meronpan-gui",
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

func (a *App) pendingPairings() []server.PendingPairing {
	a.mu.RLock()
	svc := a.httpMCP
	a.mu.RUnlock()
	if svc == nil {
		return []server.PendingPairing{}
	}
	return svc.PendingPairings()
}

func (a *App) shouldQuit() bool {
	if a.windowTracker != nil {
		a.windowTracker.rememberNow()
	}
	a.quitting.Store(true)
	return true
}

// ShowMainWindow reveals and focuses the main translator window.
func (a *App) ShowMainWindow() {
	a.windowHidden.Store(false)
	a.mu.RLock()
	fn := a.showFn
	a.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// HideMainWindow hides the main translator window to the system tray.
func (a *App) HideMainWindow() {
	if a.windowTracker != nil {
		a.windowTracker.rememberNow()
	}
	a.windowHidden.Store(true)
	a.mu.RLock()
	fn := a.hideFn
	a.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// Quit marks the app as quitting and exits the Wails event loop.
func (a *App) Quit() {
	a.quitting.Store(true)
	a.mu.RLock()
	fn := a.quitFn
	a.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// handleWindowClosing hides the window to tray and returns true to cancel the
// native close, unless Quit() has been requested.
func (a *App) handleWindowClosing() bool {
	if a.quitting.Load() {
		return false
	}
	a.HideMainWindow()
	return true
}

// HandleSecondInstanceLaunch brings the existing window forward unless the
// second invocation explicitly requested --background.
func (a *App) HandleSecondInstanceLaunch(args []string) {
	if backgroundRequested(args) {
		return
	}
	a.ShowMainWindow()
}

// Invoke dispatches frontend IPC commands by domain prefix.
func (a *App) Invoke(command string, payload map[string]any) (any, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	switch {
	case command == "app.info" || command == "app.setLanguage" || command == "app.openExternal" || command == "window.resized" || strings.HasPrefix(command, "prefs."):
		return a.handlePrefsCommand(command, payload)
	case strings.HasPrefix(command, "changelog."):
		return a.handleChangelogCommand(command)
	case strings.HasPrefix(command, "update."):
		return a.handleUpdateCommand(command)
	case strings.HasPrefix(command, "translate."):
		return a.handleTranslateCommand(command, payload)
	case strings.HasPrefix(command, "mcp.") || strings.HasPrefix(command, "pairing."):
		return a.handleMCPCommand(command, payload)
	case strings.HasPrefix(command, "bergamot."):
		return a.handleBergamotCommand(command, payload)
	case strings.HasPrefix(command, "argos."):
		return a.handleArgosCommand(command, payload)
	}
	return nil, fmt.Errorf("unknown command %q", command)
}
