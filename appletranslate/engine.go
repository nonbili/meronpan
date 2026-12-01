package appletranslate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	// BackendID is the MCP backend identifier for Apple Translation.
	BackendID = "apple"
	// BackendName is the human-readable backend name reported by MCP.
	BackendName = "Apple Translation (on-device)"

	// HelperBinaryName is the sidecar executable placed next to meronpan in Contents/MacOS.
	HelperBinaryName = "meronpan-apple-translate"
	// HelperEnvVar overrides helper discovery during development and tests.
	HelperEnvVar = "MERONPAN_APPLE_TRANSLATE_BIN"

	defaultWorkerIdleTimeout = 5 * time.Minute
	defaultTranslateTimeout  = 120 * time.Second
	defaultCancelGrace       = 1 * time.Second
)

// LanguageDetector detects the canonical BCP-47 source language of text.
type LanguageDetector func(ctx context.Context, text string) (string, error)

type helperRequest struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	TargetID string   `json:"targetId,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Source   string   `json:"source,omitempty"`
	Target   string   `json:"target,omitempty"`
}

type helperResponse struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Source   string   `json:"source,omitempty"`
	Target   string   `json:"target,omitempty"`
	Error    string   `json:"error,omitempty"`
	Code     string   `json:"code,omitempty"`
}

// EngineOptions configures an Apple Translation Engine.
type EngineOptions struct {
	// HelperPath overrides the sidecar binary path. When empty, Engine checks
	// MERONPAN_APPLE_TRANSLATE_BIN and then looks for HelperBinaryName next to
	// os.Executable().
	HelperPath string
	// DetectLanguage is an optional source-language detector (e.g. Bergamot's
	// fastText LID). When nil, the Swift helper detects via NaturalLanguage.
	DetectLanguage   LanguageDetector
	IdleTimeout      time.Duration
	TranslateTimeout time.Duration
	// WorkerCommand overrides the command used to start the NDJSON helper (for tests).
	WorkerCommand func() (name string, args []string)
}

// Engine manages a long-lived macOS Swift sidecar helper speaking NDJSON over
// stdin/stdout to translate text via Apple's on-device Translation framework.
type Engine struct {
	helperPath       string
	detectLang       LanguageDetector
	idleTimeout      time.Duration
	translateTimeout time.Duration
	cancelGrace      time.Duration
	workerCommand    func() (string, []string)

	callMu    sync.Mutex // serializes stdio JSON-line calls on the helper
	procMu    sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Scanner
	idleTimer *time.Timer
	closed    bool

	nextID atomic.Uint64
}

// NewEngine constructs an Apple Translation Engine.
func NewEngine(opts EngineOptions) *Engine {
	idle := opts.IdleTimeout
	if idle <= 0 {
		idle = defaultWorkerIdleTimeout
	}
	trTimeout := opts.TranslateTimeout
	if trTimeout <= 0 {
		trTimeout = defaultTranslateTimeout
	}
	return &Engine{
		helperPath:       strings.TrimSpace(opts.HelperPath),
		detectLang:       opts.DetectLanguage,
		idleTimeout:      idle,
		translateTimeout: trTimeout,
		cancelGrace:      defaultCancelGrace,
		workerCommand:    opts.WorkerCommand,
	}
}

// Available reports whether Apple Translation is supported on this OS (macOS 26+)
// and the sidecar helper binary is present.
func (e *Engine) Available() bool {
	e.procMu.Lock()
	closed := e.closed
	e.procMu.Unlock()
	if closed {
		return false
	}
	if e.workerCommand != nil {
		return true
	}
	if !osSupported() {
		return false
	}
	return e.resolveHelperPath() != ""
}

func (e *Engine) resolveHelperPath() string {
	candidates := make([]string, 0, 3)
	if e.helperPath != "" {
		candidates = append(candidates, e.helperPath)
	}
	if envPath := strings.TrimSpace(os.Getenv(HelperEnvVar)); envPath != "" {
		candidates = append(candidates, envPath)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), HelperBinaryName))
	}
	for _, p := range candidates {
		if isExecutableFile(p) {
			return p
		}
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode()&0o111 != 0
}

// parseMajorVersion extracts the leading integer from a macOS product version
// string like "26.0", "26.4.1", or "27.2.1".
func parseMajorVersion(version string) int {
	v := strings.TrimSpace(version)
	if v == "" {
		return 0
	}
	if idx := strings.IndexByte(v, '.'); idx >= 0 {
		v = v[:idx]
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Close shuts down the helper process tree and prevents future starts.
func (e *Engine) Close() error {
	e.procMu.Lock()
	e.closed = true
	e.stopWorkerLocked()
	e.procMu.Unlock()
	return nil
}

func (e *Engine) stopWorkerLocked() {
	if e.idleTimer != nil {
		e.idleTimer.Stop()
		e.idleTimer = nil
	}
	if e.stdin != nil {
		_ = e.stdin.Close()
		e.stdin = nil
	}
	if e.cmd != nil {
		killProcessTree(e.cmd)
		_ = e.cmd.Wait()
		e.cmd = nil
	}
	e.stdout = nil
}

func (e *Engine) resetIdleTimerLocked() {
	if e.idleTimer != nil {
		e.idleTimer.Stop()
	}
	e.idleTimer = time.AfterFunc(e.idleTimeout, func() {
		e.procMu.Lock()
		e.stopWorkerLocked()
		e.procMu.Unlock()
	})
}

func (e *Engine) ensureWorkerLocked() error {
	if e.closed {
		return errors.New("apple translation engine closed")
	}
	if e.cmd != nil && e.stdin != nil && e.stdout != nil {
		return nil
	}

	var name string
	var args []string
	if e.workerCommand != nil {
		name, args = e.workerCommand()
	} else {
		if !osSupported() {
			return errors.New("apple translation requires macOS 26 or later")
		}
		path := e.resolveHelperPath()
		if path == "" {
			return errors.New("apple translation helper not found")
		}
		name = path
	}

	cmd := exec.Command(name, args...)
	configureProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	// Never inherit or log stderr with user text; discard helper noise.
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("start apple translation helper: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)

	e.cmd = cmd
	e.stdin = stdin
	e.stdout = scanner
	e.resetIdleTimerLocked()
	return nil
}

func (e *Engine) callWorker(ctx context.Context, req helperRequest) (helperResponse, error) {
	e.callMu.Lock()
	defer e.callMu.Unlock()

	req.ID = fmt.Sprintf("ap-%d", e.nextID.Add(1))
	payload, err := json.Marshal(req)
	if err != nil {
		return helperResponse{}, err
	}
	payload = append(payload, '\n')

	e.procMu.Lock()
	if err := e.ensureWorkerLocked(); err != nil {
		e.procMu.Unlock()
		return helperResponse{}, err
	}
	stdin := e.stdin
	scanner := e.stdout
	if e.idleTimer != nil {
		e.idleTimer.Stop()
	}
	e.procMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, e.translateTimeout)
	defer cancel()

	type readResult struct {
		resp helperResponse
		err  error
	}
	resCh := make(chan readResult, 1)
	go func() {
		if _, err := stdin.Write(payload); err != nil {
			resCh <- readResult{err: err}
			return
		}
		for {
			if !scanner.Scan() {
				if err := scanner.Err(); err != nil {
					resCh <- readResult{err: err}
					return
				}
				resCh <- readResult{err: io.EOF}
				return
			}
			var resp helperResponse
			if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
				resCh <- readResult{err: fmt.Errorf("decode helper response: %w", err)}
				return
			}
			if resp.ID != "" && resp.ID != req.ID {
				continue
			}
			resCh <- readResult{resp: resp}
			return
		}
	}()

	select {
	case rr := <-resCh:
		e.procMu.Lock()
		if rr.err != nil {
			e.stopWorkerLocked()
		} else if !e.closed {
			e.resetIdleTimerLocked()
		}
		e.procMu.Unlock()
		return rr.resp, rr.err
	case <-callCtx.Done():
		// Ask the helper to call session.cancel() for the in-flight request and
		// wait for its reply (cancelled error or late success) so the helper
		// stays alive across rapid auto-translate cancellations. Only kill the
		// process tree if writing cancel fails, reading fails, or the grace
		// window expires without a reply.
		cancelReq := helperRequest{
			ID:       fmt.Sprintf("ap-cancel-%d", e.nextID.Add(1)),
			Type:     "cancel",
			TargetID: req.ID,
		}
		var writeErr error
		if b, err := json.Marshal(cancelReq); err == nil {
			_, writeErr = stdin.Write(append(b, '\n'))
		} else {
			writeErr = err
		}
		if writeErr != nil {
			e.procMu.Lock()
			e.stopWorkerLocked()
			e.procMu.Unlock()
			<-resCh
		} else {
			grace := time.NewTimer(e.cancelGrace)
			select {
			case rr := <-resCh:
				grace.Stop()
				e.procMu.Lock()
				if rr.err != nil {
					e.stopWorkerLocked()
				} else if !e.closed {
					e.resetIdleTimerLocked()
				}
				e.procMu.Unlock()
			case <-grace.C:
				e.procMu.Lock()
				e.stopWorkerLocked()
				e.procMu.Unlock()
				<-resCh
			}
		}
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return helperResponse{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: callCtx.Err()}
		}
		return helperResponse{}, ctx.Err()
	}
}

// Translate translates pre-segmented text on-device via Apple's Translation framework.
func (e *Engine) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if !e.Available() {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     errors.New("apple translation not available"),
		}
	}

	srcLang := strings.TrimSpace(req.SourceLanguage)
	if srcLang == "" && e.detectLang != nil {
		detected, err := e.detectLang(ctx, req.Text)
		if err != nil {
			if ctx.Err() != nil {
				return meronpan.TranslateResult{}, ctx.Err()
			}
		} else {
			srcLang = strings.TrimSpace(detected)
		}
	}

	if srcLang != "" && bergamot.SameLanguage(srcLang, req.TargetLanguage) {
		return meronpan.TranslateResult{
			Text:           req.Text,
			SourceLanguage: srcLang,
			Backend:        BackendID,
		}, nil
	}

	segments := req.TranslationSegments()
	resp, err := e.callWorker(ctx, helperRequest{
		Type:     "translate",
		Segments: segments,
		Source:   srcLang,
		Target:   strings.TrimSpace(req.TargetLanguage),
	})
	if err != nil {
		return meronpan.TranslateResult{}, err
	}
	if resp.Error != "" || resp.Code != "" {
		return meronpan.TranslateResult{}, mapHelperError(resp.Code, resp.Error)
	}
	if len(resp.Segments) != len(segments) {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemBadOutput,
			Err:     fmt.Errorf("apple translation returned %d segments, want %d", len(resp.Segments), len(segments)),
		}
	}

	resolvedSource := strings.TrimSpace(resp.Source)
	if resolvedSource == "" {
		resolvedSource = srcLang
	}
	if onProgress != nil {
		onProgress(1.0, 1.0)
	}
	return meronpan.TranslateResult{
		Text:           strings.Join(resp.Segments, "\n"),
		SourceLanguage: resolvedSource,
		Backend:        BackendID,
	}, nil
}

func mapHelperError(code, msg string) error {
	var err error
	if msg != "" {
		err = errors.New(msg)
	}
	switch code {
	case "notInstalled":
		return &meronpan.ProblemError{
			Problem: protocol.ProblemLanguageNotInstalled,
			Err:     err,
		}
	case "unsupportedSourceLanguage", "unsupportedTargetLanguage", "unsupportedLanguagePairing":
		return &meronpan.ProblemError{
			Problem: protocol.ProblemUnsupportedLanguage,
			Err:     err,
		}
	case "unableToIdentifyLanguage":
		return &meronpan.ProblemError{
			Problem: protocol.ProblemUnknownLanguage,
			Err:     err,
		}
	case "badOutput":
		return &meronpan.ProblemError{
			Problem: protocol.ProblemBadOutput,
			Err:     err,
		}
	case "unsupportedOS":
		return &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     err,
		}
	case "cancelled":
		return context.Canceled
	default:
		return &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     err,
		}
	}
}
