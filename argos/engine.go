package argos

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
	"github.com/nonbili/meronpan/textseg"
)

//go:embed worker.py
var embeddedWorkerPy []byte

const (
	defaultWorkerIdleTimeout = 5 * time.Minute
	defaultTranslateTimeout  = 120 * time.Second
)

// LanguageDetector detects the canonical BCP-47 source language of text.
type LanguageDetector func(ctx context.Context, text string) (string, error)

// WorkerModelRef describes one extracted Argos model passed to worker.py.
type WorkerModelRef struct {
	PairKey  string `json:"pairKey"`
	ModelDir string `json:"modelDir"`
	SPMPath  string `json:"spmPath"`
}

type workerRequest struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Segments []string         `json:"segments,omitempty"`
	Models   []WorkerModelRef `json:"models,omitempty"`
}

type workerResponse struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// EngineOptions configures an Argos Translate Engine.
type EngineOptions struct {
	Runtime          *RuntimeManager
	Models           *ModelStore
	DetectLanguage   LanguageDetector
	IdleTimeout      time.Duration
	TranslateTimeout time.Duration
	// WorkerCommand overrides the command used to start the JSONL worker (for tests).
	WorkerCommand func() (name string, args []string)
}

// Engine coordinates Argos runtime/model management, language detection (reusing
// Bergamot's fastText LID), and a long-lived JSON-lines Python worker process.
type Engine struct {
	runtime          *RuntimeManager
	models           *ModelStore
	detectLang       LanguageDetector
	idleTimeout      time.Duration
	translateTimeout time.Duration
	workerCommand    func() (string, []string)

	callMu    sync.Mutex // serializes stdio JSON-line calls on the worker
	procMu    sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Scanner
	idleTimer *time.Timer
	closed    bool

	nextID atomic.Uint64
}

// NewEngine constructs an Argos Engine.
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
		runtime:          opts.Runtime,
		models:           opts.Models,
		detectLang:       opts.DetectLanguage,
		idleTimeout:      idle,
		translateTimeout: trTimeout,
		workerCommand:    opts.WorkerCommand,
	}
}

// Runtime returns the Argos RuntimeManager.
func (e *Engine) Runtime() *RuntimeManager { return e.runtime }

// Models returns the Argos ModelStore.
func (e *Engine) Models() *ModelStore { return e.models }

// Available reports whether the Argos Python runtime is installed and ready.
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
	return e.runtime != nil && e.runtime.Installed()
}

// StopWorker shuts down any running worker process without permanently closing
// the engine (e.g. before uninstalling the runtime so it can be re-enabled later).
func (e *Engine) StopWorker() {
	e.procMu.Lock()
	e.stopWorkerLocked()
	e.procMu.Unlock()
}

// Close shuts down the worker process tree and prevents future starts.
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

func (e *Engine) defaultWorkerCommand(scriptPath string) (string, []string) {
	return e.runtime.VenvPythonPath(), []string{"-I", "-u", scriptPath}
}

func (e *Engine) ensureWorkerLocked() error {
	if e.closed {
		return errors.New("argos engine closed")
	}
	if e.cmd != nil && e.stdin != nil && e.stdout != nil {
		return nil
	}

	var name string
	var args []string
	if e.workerCommand != nil {
		name, args = e.workerCommand()
	} else {
		if e.runtime == nil || !e.runtime.Installed() {
			return errors.New("argos runtime not installed")
		}
		scriptPath := filepath.Join(e.runtime.RootDir(), "worker.py")
		if err := writeFileAtomic(scriptPath, embeddedWorkerPy, 0o600); err != nil {
			return fmt.Errorf("write argos worker.py: %w", err)
		}
		name, args = e.defaultWorkerCommand(scriptPath)
	}

	cmd := exec.Command(name, args...)
	cmd.Env = isolatedPythonEnv(os.Environ())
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
	// Never inherit or log stderr with user text; discard worker noise.
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("start argos worker: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)

	e.cmd = cmd
	e.stdin = stdin
	e.stdout = scanner
	e.resetIdleTimerLocked()
	return nil
}

func (e *Engine) callWorker(ctx context.Context, req workerRequest) (workerResponse, error) {
	e.callMu.Lock()
	defer e.callMu.Unlock()

	req.ID = fmt.Sprintf("ar-%d", e.nextID.Add(1))
	payload, err := json.Marshal(req)
	if err != nil {
		return workerResponse{}, err
	}
	payload = append(payload, '\n')

	e.procMu.Lock()
	if err := e.ensureWorkerLocked(); err != nil {
		e.procMu.Unlock()
		return workerResponse{}, err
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
		resp workerResponse
		err  error
	}
	resCh := make(chan readResult, 1)
	go func() {
		if _, err := stdin.Write(payload); err != nil {
			resCh <- readResult{err: err}
			return
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				resCh <- readResult{err: err}
				return
			}
			resCh <- readResult{err: io.EOF}
			return
		}
		var resp workerResponse
		if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
			resCh <- readResult{err: fmt.Errorf("decode worker response: %w", err)}
			return
		}
		resCh <- readResult{resp: resp}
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
		// Kill the whole worker process tree on cancel/timeout so CPU-bound
		// CTranslate2 inference terminates immediately.
		e.procMu.Lock()
		e.stopWorkerLocked()
		e.procMu.Unlock()
		<-resCh
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return workerResponse{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: callCtx.Err()}
		}
		return workerResponse{}, ctx.Err()
	}
}

// Translate translates req.Text into req.TargetLanguage on-device via Argos.
func (e *Engine) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if !e.Available() {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     errors.New("argos runtime not installed"),
		}
	}
	if e.detectLang == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("language detector not configured"),
		}
	}
	if e.models == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("argos model store not configured"),
		}
	}

	srcLang := CanonicalLang(req.SourceLanguage)
	if srcLang == "" {
		detected, err := e.detectLang(ctx, req.Text)
		if err != nil {
			return meronpan.TranslateResult{}, err
		}
		srcLang = CanonicalLang(detected)
	}
	if srcLang == "" {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}

	if bergamot.SameLanguage(srcLang, req.TargetLanguage) {
		return meronpan.TranslateResult{
			Text:           req.Text,
			SourceLanguage: srcLang,
			Backend:        BackendID,
		}, nil
	}

	idx, err := e.models.Index(ctx)
	if err != nil {
		return meronpan.TranslateResult{}, mapModelError(ctx, err)
	}
	plan, err := idx.PlanPair(srcLang, req.TargetLanguage)
	if err != nil {
		if errors.Is(err, ErrUnsupportedLanguage) {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{
				Problem: protocol.ProblemUnsupportedLanguage,
				Err:     err,
			}
		}
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: err}
	}

	modelRefs := make([]WorkerModelRef, 0, len(plan))
	for i, spec := range plan {
		installed, err := e.models.EnsurePair(ctx, spec, func(done, total float64) {
			if onProgress != nil && total > 0 {
				frac := (float64(i) + done/total) / float64(len(plan))
				onProgress(0.85*frac, 1.0)
			}
		})
		if err != nil {
			return meronpan.TranslateResult{}, mapModelError(ctx, err)
		}
		modelRefs = append(modelRefs, WorkerModelRef{
			PairKey:  installed.PairKey,
			ModelDir: installed.ModelDir,
			SPMPath:  installed.SPMPath,
		})
	}

	segments := textseg.MailTranslationSegments(req.Text)
	resp, err := e.callWorker(ctx, workerRequest{
		Type:     "translate",
		Segments: segments,
		Models:   modelRefs,
	})
	if err != nil {
		return meronpan.TranslateResult{}, err
	}
	if resp.Error != "" {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New(resp.Error),
		}
	}
	if len(resp.Segments) != len(segments) {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemBadOutput,
			Err:     fmt.Errorf("argos returned %d segments, want %d", len(resp.Segments), len(segments)),
		}
	}
	if onProgress != nil {
		onProgress(1.0, 1.0)
	}
	return meronpan.TranslateResult{
		Text:           strings.Join(resp.Segments, "\n"),
		SourceLanguage: srcLang,
		Backend:        BackendID,
	}, nil
}

func mapModelError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: ctx.Err()}
		}
		return ctx.Err()
	}
	if bergamot.IsOfflineError(err) {
		return &meronpan.ProblemError{Problem: protocol.ProblemOffline, Err: err}
	}
	return &meronpan.ProblemError{Problem: protocol.ProblemDownloadFailed, Err: err}
}
