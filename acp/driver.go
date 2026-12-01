package acp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

// DefaultIdleTimeout is how long a warm ACP agent process stays alive without
// translation requests before being shut down.
const DefaultIdleTimeout = 5 * time.Minute

// Process represents a running agent stdio peer (either an OS subprocess or an
// in-process fake agent in tests).
type Process struct {
	Stdin  io.WriteCloser
	Stdout io.ReadCloser
	Kill   func()
	Close  func() error
}

// Options configures an ACP Driver.
type Options struct {
	// StateDir is meronpan's own state directory. Empty temp workspaces are
	// created under StateDir when set, or os.TempDir() otherwise.
	StateDir string

	// Backends overrides DefaultBackends().
	Backends []BackendSpec

	// LookPath overrides exec.LookPath for backend detection.
	LookPath func(file string) (string, error)

	// IdleTimeout overrides DefaultIdleTimeout.
	IdleTimeout time.Duration

	// StartProcess overrides how a backend process is spawned (used in tests).
	StartProcess func(ctx context.Context, spec BackendSpec, binary, workDir string) (*Process, error)

	// DefaultBackend optionally returns the preferred backend ID to use when a
	// request does not specify one. If empty or unavailable, the first available
	// backend is used.
	DefaultBackend func() string
}

// Driver implements server.Driver using hardened ACP and CLI agent processes.
type Driver struct {
	stateDir       string
	backends       []BackendSpec
	pathEnv        string
	lookPath       func(string) (string, error)
	idleTimeout    time.Duration
	startProcess   func(ctx context.Context, spec BackendSpec, binary, workDir string) (*Process, error)
	defaultBackend func() string

	mu      sync.Mutex
	workers map[string]*backendWorker
	closed  bool
}

// NewDriver constructs an agent Driver with the given options.
func NewDriver(opts Options) *Driver {
	backends := opts.Backends
	if len(backends) == 0 {
		backends = DefaultBackends()
	} else {
		backends = slices.Clone(backends)
	}
	pathEnv := ResolvedPATH()
	lookPath := opts.LookPath
	if lookPath == nil {
		lookPath = func(file string) (string, error) {
			return LookPathIn(file, pathEnv)
		}
	}
	idleTimeout := opts.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = DefaultIdleTimeout
	}
	startProcess := opts.StartProcess
	if startProcess == nil {
		startProcess = func(_ context.Context, spec BackendSpec, binary, workDir string) (*Process, error) {
			if spec.Mode == ModeCLI {
				return startOSCLIProcess(spec, binary, workDir, pathEnv)
			}
			return startOSProcess(spec, binary, workDir, pathEnv)
		}
	}
	return &Driver{
		stateDir:       opts.StateDir,
		backends:       backends,
		pathEnv:        pathEnv,
		lookPath:       lookPath,
		idleTimeout:    idleTimeout,
		startProcess:   startProcess,
		defaultBackend: opts.DefaultBackend,
		workers:        make(map[string]*backendWorker),
	}
}

func (d *Driver) resolveBinary(spec BackendSpec) (string, bool) {
	for _, bin := range spec.Binaries {
		if path, err := d.lookPath(bin); err == nil && path != "" {
			return path, true
		}
	}
	return "", false
}

// Backends reports all configured backends and whether each is installed on PATH.
func (d *Driver) Backends(_ context.Context) []protocol.BackendInfo {
	out := make([]protocol.BackendInfo, 0, len(d.backends))
	for _, spec := range d.backends {
		_, avail := d.resolveBinary(spec)
		out = append(out, protocol.BackendInfo{
			ID:        spec.ID,
			Name:      spec.Name,
			Available: avail,
			OnDevice:  spec.OnDevice,
		})
	}
	return out
}

// ActiveBackend returns the requested backend if available, or the preferred
// default (falling back to the first available) backend when requested is empty.
func (d *Driver) ActiveBackend(_ context.Context, requested string) *protocol.BackendRef {
	spec, _, ok := d.selectBackend(requested)
	if !ok {
		return nil
	}
	return &protocol.BackendRef{
		ID:       spec.ID,
		Name:     spec.Name,
		OnDevice: spec.OnDevice,
	}
}

func (d *Driver) selectBackend(requested string) (BackendSpec, string, bool) {
	if requested != "" {
		for _, spec := range d.backends {
			if spec.ID == requested {
				if path, ok := d.resolveBinary(spec); ok {
					return spec, path, true
				}
				return BackendSpec{}, "", false
			}
		}
		return BackendSpec{}, "", false
	}
	if d.defaultBackend != nil {
		if pref := strings.TrimSpace(d.defaultBackend()); pref != "" {
			for _, spec := range d.backends {
				if spec.ID == pref {
					if path, ok := d.resolveBinary(spec); ok {
						return spec, path, true
					}
					break
				}
			}
		}
	}
	for _, spec := range d.backends {
		if path, ok := d.resolveBinary(spec); ok {
			return spec, path, true
		}
	}
	return BackendSpec{}, "", false
}

// Translate executes a single hardened translation turn against the chosen backend.
func (d *Driver) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	spec, binary, ok := d.selectBackend(req.Backend)
	if !ok {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
		}
	}

	if spec.Mode == ModeCLI {
		return d.translateCLI(ctx, spec, binary, req, onProgress)
	}

	worker, err := d.getWorker(spec, binary)
	if err != nil {
		return meronpan.TranslateResult{}, err
	}
	return worker.translate(ctx, req, onProgress)
}

func (d *Driver) createTempWorkspace(backendID string) (string, error) {
	base := ""
	if d.stateDir != "" {
		base = filepath.Join(d.stateDir, "workspaces")
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "", err
		}
	}
	return os.MkdirTemp(base, "meronpan-"+backendID+"-*")
}

func (d *Driver) getWorker(spec BackendSpec, binary string) (*backendWorker, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: errors.New("driver closed")}
	}
	if w, ok := d.workers[spec.ID]; ok {
		return w, nil
	}
	w := &backendWorker{
		driver: d,
		spec:   spec,
		binary: binary,
		sem:    make(chan struct{}, 1),
	}
	d.workers[spec.ID] = w
	return w, nil
}

// Close shuts down all warm backend processes and removes their temp workspaces.
func (d *Driver) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	workers := make([]*backendWorker, 0, len(d.workers))
	for _, w := range d.workers {
		workers = append(workers, w)
	}
	d.workers = nil
	d.mu.Unlock()

	var firstErr error
	for _, w := range workers {
		if err := w.shutdown(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// backendWorker manages one warm ACP process and serializes translations (one
// in-flight translation per backend process, fresh session per translation).
type backendWorker struct {
	driver *Driver
	spec   BackendSpec
	binary string

	// sem enforces at most one in-flight translation per backend process.
	sem chan struct{}

	mu        sync.Mutex
	proc      *Process
	conn      *acpsdk.ClientSideConnection
	client    *hardenedClient
	workDir   string
	idleTimer *time.Timer
	canClose  bool
}

func (w *backendWorker) translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	// Queue behind any in-flight translation on this backend, respecting ctx.
	select {
	case w.sem <- struct{}{}:
		defer func() { <-w.sem }()
	case <-ctx.Done():
		return meronpan.TranslateResult{}, ctx.Err()
	}

	if err := w.ensureStarted(ctx); err != nil {
		return meronpan.TranslateResult{}, mapACPError(err)
	}
	defer w.armIdleTimer()

	w.mu.Lock()
	conn := w.conn
	client := w.client
	workDir := w.workDir
	canClose := w.canClose
	w.mu.Unlock()

	// Fresh session per translation so unrelated emails never share context.
	sessResp, err := conn.NewSession(ctx, acpsdk.NewSessionRequest{
		Cwd:        workDir,
		McpServers: []acpsdk.McpServer{},
		Meta:       w.spec.SessionMeta,
	})
	if err != nil {
		w.resetOnDeadConn(conn)
		return meronpan.TranslateResult{}, mapACPError(err)
	}
	sessionID := sessResp.SessionId
	if canClose {
		defer func() {
			closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = conn.CloseSession(closeCtx, acpsdk.CloseSessionRequest{SessionId: sessionID})
		}()
	}

	// Fail closed if a preferred read-only/plan mode is advertised and fails to apply.
	if err := w.configureSession(ctx, conn, sessResp); err != nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     err,
		}
	}

	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()

	client.beginTurn(sessionID, onProgress, func(string) {
		turnCancel()
	})
	promptDone := make(chan struct{})
	go func() {
		select {
		case <-turnCtx.Done():
			cancelCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = conn.Cancel(cancelCtx, acpsdk.CancelNotification{SessionId: sessionID})
		case <-promptDone:
		}
	}()

	promptText := BuildPrompt(req.TranslationSegments(), req.TargetLanguage, req.SourceLanguage)
	_, err = conn.Prompt(turnCtx, acpsdk.PromptRequest{
		SessionId: sessionID,
		Prompt:    []acpsdk.ContentBlock{acpsdk.TextBlock(promptText)},
	})
	close(promptDone)
	rawOutput, tripped, tripReason := client.endTurn()

	if tripped {
		// Shut the worker process down after a tripwire so the next translation starts clean.
		_ = w.shutdown()
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("agent tripped security boundary: " + tripReason),
		}
	}

	if err != nil {
		if ctx.Err() != nil {
			return meronpan.TranslateResult{}, ctx.Err()
		}
		w.resetOnDeadConn(conn)
		return meronpan.TranslateResult{}, mapACPError(err)
	}

	parsed, err := ParseOutput(rawOutput)
	if err != nil {
		return meronpan.TranslateResult{}, err
	}
	return meronpan.TranslateResult{
		Text:           parsed.Text,
		SourceLanguage: parsed.SourceLanguage,
		Backend:        w.spec.ID,
	}, nil
}

func (w *backendWorker) configureSession(ctx context.Context, conn *acpsdk.ClientSideConnection, resp acpsdk.NewSessionResponse) error {
	if resp.Modes != nil && len(w.spec.PreferredModes) > 0 {
		if modeID, ok := pickPreferredMode(resp.Modes, w.spec.PreferredModes); ok && modeID != resp.Modes.CurrentModeId {
			if _, err := conn.SetSessionMode(ctx, acpsdk.SetSessionModeRequest{
				SessionId: resp.SessionId,
				ModeId:    modeID,
			}); err != nil {
				return err
			}
		}
	}
	for _, opt := range resp.ConfigOptions {
		sel := opt.Select
		if sel == nil || sel.Category == nil {
			continue
		}
		cat := string(*sel.Category)
		switch cat {
		case "model":
			if val, ok := pickFastModelOption(sel); ok && val != sel.CurrentValue {
				_, _ = conn.SetSessionConfigOption(ctx, acpsdk.SetSessionConfigOptionRequest{
					ValueId: &acpsdk.SetSessionConfigOptionValueId{
						SessionId: resp.SessionId,
						ConfigId:  sel.Id,
						Value:     val,
					},
				})
			}
		case "thought_level":
			if val, ok := pickLowThoughtOption(sel); ok && val != sel.CurrentValue {
				_, _ = conn.SetSessionConfigOption(ctx, acpsdk.SetSessionConfigOptionRequest{
					ValueId: &acpsdk.SetSessionConfigOptionValueId{
						SessionId: resp.SessionId,
						ConfigId:  sel.Id,
						Value:     val,
					},
				})
			}
		}
	}
	return nil
}

func pickPreferredMode(modes *acpsdk.SessionModeState, preferred []string) (acpsdk.SessionModeId, bool) {
	for _, want := range preferred {
		for _, avail := range modes.AvailableModes {
			if string(avail.Id) == want {
				return avail.Id, true
			}
		}
	}
	return "", false
}

func flattenSelectValues(sel *acpsdk.SessionConfigOptionSelect) []acpsdk.SessionConfigValueId {
	var values []acpsdk.SessionConfigValueId
	if sel.Options.Ungrouped != nil {
		for _, o := range *sel.Options.Ungrouped {
			values = append(values, o.Value)
		}
	}
	if sel.Options.Grouped != nil {
		for _, g := range *sel.Options.Grouped {
			for _, o := range g.Options {
				values = append(values, o.Value)
			}
		}
	}
	return values
}

func pickFastModelOption(sel *acpsdk.SessionConfigOptionSelect) (acpsdk.SessionConfigValueId, bool) {
	values := flattenSelectValues(sel)
	for _, needle := range []string{"flash", "haiku", "mini"} {
		for _, v := range values {
			if strings.Contains(strings.ToLower(string(v)), needle) {
				return v, true
			}
		}
	}
	return "", false
}

func pickLowThoughtOption(sel *acpsdk.SessionConfigOptionSelect) (acpsdk.SessionConfigValueId, bool) {
	for _, v := range flattenSelectValues(sel) {
		if strings.EqualFold(string(v), "low") || strings.EqualFold(string(v), "minimal") {
			return v, true
		}
	}
	return "", false
}

func (w *backendWorker) ensureStarted(ctx context.Context) error {
	w.mu.Lock()
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	if w.conn != nil {
		select {
		case <-w.conn.Done():
			w.cleanupLocked()
		default:
			w.mu.Unlock()
			return nil
		}
	}
	w.mu.Unlock()

	workDir, err := w.createWorkspace()
	if err != nil {
		return err
	}
	launchSpec := w.spec
	if w.spec.PrepareWorkspace != nil {
		extraEnv, err := w.spec.PrepareWorkspace(workDir)
		if err != nil {
			_ = os.RemoveAll(workDir)
			return err
		}
		if len(extraEnv) > 0 {
			launchSpec.Env = append(slices.Clone(w.spec.Env), extraEnv...)
		}
	}

	proc, err := w.driver.startProcess(ctx, launchSpec, w.binary, workDir)
	if err != nil {
		_ = os.RemoveAll(workDir)
		return err
	}

	client := &hardenedClient{}
	conn := acpsdk.NewClientSideConnection(client, proc.Stdin, proc.Stdout)
	conn.SetLogger(slog.New(slog.DiscardHandler))

	initResp, err := conn.Initialize(ctx, acpsdk.InitializeRequest{
		ProtocolVersion:    acpsdk.ProtocolVersionNumber,
		ClientCapabilities: acpsdk.ClientCapabilities{},
		ClientInfo: &acpsdk.Implementation{
			Name:    "meronpan",
			Version: "0.1.0",
		},
	})
	if err != nil {
		_ = proc.Close()
		_ = os.RemoveAll(workDir)
		return err
	}

	w.mu.Lock()
	w.proc = proc
	w.conn = conn
	w.client = client
	w.workDir = workDir
	w.canClose = initResp.AgentCapabilities.SessionCapabilities.Close != nil
	w.mu.Unlock()
	return nil
}

func (w *backendWorker) createWorkspace() (string, error) {
	return w.driver.createTempWorkspace(w.spec.ID)
}

func (w *backendWorker) armIdleTimer() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.conn == nil {
		return
	}
	if w.idleTimer != nil {
		w.idleTimer.Stop()
	}
	w.idleTimer = time.AfterFunc(w.driver.idleTimeout, func() {
		// Try non-blocking acquire so we never kill an active translation.
		select {
		case w.sem <- struct{}{}:
			defer func() { <-w.sem }()
			_ = w.shutdown()
		default:
		}
	})
}

func (w *backendWorker) resetOnDeadConn(conn *acpsdk.ClientSideConnection) {
	select {
	case <-conn.Done():
		_ = w.shutdown()
	default:
	}
}

func (w *backendWorker) shutdown() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cleanupLocked()
}

func (w *backendWorker) cleanupLocked() error {
	if w.idleTimer != nil {
		w.idleTimer.Stop()
		w.idleTimer = nil
	}
	var err error
	if w.proc != nil && w.proc.Close != nil {
		err = w.proc.Close()
	}
	w.proc = nil
	w.conn = nil
	w.client = nil
	if w.workDir != "" {
		_ = os.RemoveAll(w.workDir)
		w.workDir = ""
	}
	return err
}

func startOSProcess(spec BackendSpec, binary, workDir, pathEnv string) (*Process, error) {
	cmd := exec.Command(binary, spec.Args...)
	cmd.Dir = workDir
	cmd.Env = envWithPATH(os.Environ(), pathEnv, spec.Env)
	configureProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	return &Process{
		Stdin:  stdin,
		Stdout: stdout,
		Kill: func() {
			killProcessTree(cmd)
		},
		Close: func() error {
			_ = stdin.Close()
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				return err
			case <-time.After(2 * time.Second):
				killProcessTree(cmd)
				return <-done
			}
		},
	}, nil
}

// mapACPError maps ACP JSON-RPC and transport errors to structured meronpan
// ProblemErrors.
func mapACPError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := meronpan.ProblemOf(err); ok {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var reqErr *acpsdk.RequestError
	if errors.As(err, &reqErr) {
		if reqErr.Code == -32000 || isAuthErrorMessage(reqErr.Message) {
			return &meronpan.ProblemError{
				Problem: protocol.ProblemAgentAuth,
				Err:     err,
			}
		}
	}
	if isAuthErrorMessage(err.Error()) {
		return &meronpan.ProblemError{
			Problem: protocol.ProblemAgentAuth,
			Err:     err,
		}
	}
	return &meronpan.ProblemError{
		Problem: protocol.ProblemFailed,
		Err:     err,
	}
}

func isAuthErrorMessage(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "authenticat") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "unauthenticated") ||
		strings.Contains(lower, "auth required") ||
		strings.Contains(lower, "auth_required") ||
		strings.Contains(lower, "login required") ||
		strings.Contains(lower, "not logged in")
}
