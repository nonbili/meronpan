//go:build !android && !ios

package bergamot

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
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	// HelperEnvVar overrides the path to the meronpan-bergamot helper binary.
	HelperEnvVar = "MERONPAN_BERGAMOT_HELPER"

	defaultDesktopIdleTimeout      = 60 * time.Second
	defaultDesktopTranslateTimeout = 90 * time.Second
	defaultDesktopCancelGrace      = 2 * time.Second
)

func helperBinaryName() string {
	if runtime.GOOS == "windows" {
		return "meronpan-bergamot.exe"
	}
	return "meronpan-bergamot"
}

type helperRequest struct {
	ID           string            `json:"id"`
	Type         string            `json:"type"`
	TargetID     string            `json:"targetId,omitempty"`
	LIDModelPath string            `json:"lidModelPath,omitempty"`
	Text         string            `json:"text,omitempty"`
	Models       []NativeModelSpec `json:"models,omitempty"`
	Segments     []string          `json:"segments,omitempty"`
}

type helperResponse struct {
	ID             string   `json:"id"`
	OK             bool     `json:"ok,omitempty"`
	SourceLanguage string   `json:"sourceLanguage,omitempty"`
	Confidence     float64  `json:"confidence,omitempty"`
	Segments       []string `json:"segments,omitempty"`
	Cancelled      bool     `json:"cancelled,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type helperRunner struct {
	helperPath       string
	idleTimeout      time.Duration
	translateTimeout time.Duration
	cancelGrace      time.Duration
	workerCommand    func() (string, []string)

	callMu    sync.Mutex // serializes stdio NDJSON calls on the helper
	procMu    sync.Mutex
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    *bufio.Scanner
	idleTimer *time.Timer
	idleGen   uint64 // bumped whenever a pending idle stop must be ignored
	closed    bool

	nextID atomic.Uint64
}

// NewNativeRunner constructs a desktop Bergamot runner backed by the standalone
// meronpan-bergamot native helper subprocess.
func NewNativeRunner(opts NativeOptions) NativeRunner {
	idle := opts.IdleTimeout
	if idle <= 0 {
		idle = defaultDesktopIdleTimeout
	}
	trTimeout := opts.TranslateTimeout
	if trTimeout <= 0 {
		trTimeout = defaultDesktopTranslateTimeout
	}
	grace := opts.CancelGrace
	if grace <= 0 {
		grace = defaultDesktopCancelGrace
	}
	return &helperRunner{
		helperPath:       strings.TrimSpace(opts.HelperPath),
		idleTimeout:      idle,
		translateTimeout: trTimeout,
		cancelGrace:      grace,
		workerCommand:    opts.WorkerCommand,
	}
}

func (r *helperRunner) Available() bool {
	r.procMu.Lock()
	closed := r.closed
	r.procMu.Unlock()
	if closed {
		return false
	}
	if r.workerCommand != nil || hasEmbeddedHelper() {
		return true
	}
	return r.resolveHelperPath() != ""
}

func (r *helperRunner) UnavailableReason() string {
	r.procMu.Lock()
	closed := r.closed
	r.procMu.Unlock()
	if closed {
		return "bergamot engine closed"
	}
	if r.workerCommand != nil || hasEmbeddedHelper() || r.resolveHelperPath() != "" {
		return ""
	}
	return "bergamot helper binary not found"
}

func (r *helperRunner) resolveHelperPath() string {
	binName := helperBinaryName()
	candidates := make([]string, 0, 4)
	if r.helperPath != "" {
		candidates = append(candidates, r.helperPath)
	}
	if envPath := strings.TrimSpace(os.Getenv(HelperEnvVar)); envPath != "" {
		candidates = append(candidates, envPath)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), binName))
	}
	// Dev fallback when running via `wails3 task dev` or `go test` from the repo root.
	devTarget := fmt.Sprintf("%s-%s", runtime.GOOS, runtime.GOARCH)
	candidates = append(candidates, filepath.Join("build", "native-bergamot", "out", devTarget, binName))

	for _, p := range candidates {
		if isExecutableFile(p) {
			return p
		}
	}
	return ""
}

func (r *helperRunner) overridePath() string {
	for _, p := range []string{r.helperPath, strings.TrimSpace(os.Getenv(HelperEnvVar))} {
		if p != "" && isExecutableFile(p) {
			return p
		}
	}
	return ""
}

// launchPath picks the helper to run: an explicit override, else the helper
// embedded in this binary (always the matching version), else one installed
// next to the binary.
func (r *helperRunner) launchPath() (string, error) {
	if p := r.overridePath(); p != "" {
		return p, nil
	}
	if hasEmbeddedHelper() {
		p, err := embeddedHelperPath()
		if err == nil {
			return p, nil
		}
		if alt := r.resolveHelperPath(); alt != "" {
			return alt, nil
		}
		return "", fmt.Errorf("prepare bergamot helper: %w", err)
	}
	if p := r.resolveHelperPath(); p != "" {
		return p, nil
	}
	return "", errors.New("bergamot helper binary not found")
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func (r *helperRunner) stopWorkerLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
	if r.stdin != nil {
		_ = r.stdin.Close()
		r.stdin = nil
	}
	if r.cmd != nil {
		killProcessTree(r.cmd)
		_ = r.cmd.Wait()
		r.cmd = nil
	}
	r.stdout = nil
}

func (r *helperRunner) resetIdleTimerLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
	}
	r.idleGen++
	gen := r.idleGen
	r.idleTimer = time.AfterFunc(r.idleTimeout, func() {
		r.procMu.Lock()
		defer r.procMu.Unlock()
		// A call that started after this timer fired owns the helper now.
		if r.idleGen != gen {
			return
		}
		r.stopWorkerLocked()
	})
}

func (r *helperRunner) ensureWorkerLocked() error {
	if r.closed {
		return errors.New("bergamot helper runner closed")
	}
	if r.cmd != nil && r.stdin != nil && r.stdout != nil {
		return nil
	}

	var name string
	var args []string
	if r.workerCommand != nil {
		name, args = r.workerCommand()
	} else {
		path, err := r.launchPath()
		if err != nil {
			return err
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
		return fmt.Errorf("start bergamot helper: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16<<20)

	r.cmd = cmd
	r.stdin = stdin
	r.stdout = scanner
	r.resetIdleTimerLocked()
	return nil
}

func (r *helperRunner) callHelper(ctx context.Context, req helperRequest) (helperResponse, error) {
	r.callMu.Lock()
	defer r.callMu.Unlock()

	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return helperResponse{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: err}
		}
		return helperResponse{}, err
	}

	req.ID = fmt.Sprintf("bg-%d", r.nextID.Add(1))
	payload, err := json.Marshal(req)
	if err != nil {
		return helperResponse{}, err
	}
	payload = append(payload, '\n')

	r.procMu.Lock()
	if err := r.ensureWorkerLocked(); err != nil {
		r.procMu.Unlock()
		return helperResponse{}, err
	}
	stdin := r.stdin
	scanner := r.stdout
	if r.idleTimer != nil {
		r.idleTimer.Stop()
	}
	r.idleGen++ // an idle stop already in flight must not kill this call's helper
	r.procMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, r.translateTimeout)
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
				resCh <- readResult{err: fmt.Errorf("decode bergamot helper response: %w", err)}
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
		r.procMu.Lock()
		if rr.err != nil {
			r.stopWorkerLocked()
		} else if !r.closed {
			r.resetIdleTimerLocked()
		}
		r.procMu.Unlock()
		return rr.resp, rr.err
	case <-callCtx.Done():
		// Ask the helper to trigger cooperative cancellation in Marian and wait
		// briefly for its reply so the warm model cache stays alive across rapid
		// auto-translate cancellations. Kill the helper only if cancel fails or
		// the grace window expires.
		cancelReq := helperRequest{
			ID:       fmt.Sprintf("bg-cancel-%d", r.nextID.Add(1)),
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
			r.procMu.Lock()
			r.stopWorkerLocked()
			r.procMu.Unlock()
			<-resCh
		} else {
			grace := time.NewTimer(r.cancelGrace)
			select {
			case rr := <-resCh:
				grace.Stop()
				r.procMu.Lock()
				if rr.err != nil {
					r.stopWorkerLocked()
				} else if !r.closed {
					r.resetIdleTimerLocked()
				}
				r.procMu.Unlock()
			case <-grace.C:
				r.procMu.Lock()
				r.stopWorkerLocked()
				r.procMu.Unlock()
				<-resCh
			}
		}
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return helperResponse{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: callCtx.Err()}
		}
		return helperResponse{}, ctx.Err()
	}
}

func (r *helperRunner) DetectLanguage(ctx context.Context, lidModelPath, text string) (string, float64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	sample, err := prepareLIDSample(text)
	if err != nil {
		return "", 0, err
	}

	resp, err := r.callHelper(ctx, helperRequest{
		Type:         "detect",
		LIDModelPath: lidModelPath,
		Text:         sample,
	})
	if err != nil {
		return "", 0, err
	}
	if resp.Error != "" {
		return "", 0, errors.New(resp.Error)
	}
	lang := strings.TrimSpace(resp.SourceLanguage)
	if lang == "" || resp.Confidence < nativeLIDMinConfidence {
		return "", resp.Confidence, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}
	return lang, resp.Confidence, nil
}

func (r *helperRunner) Translate(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error) {
	return r.translate(ctx, models, segments, "translate")
}

// TranslateHTML is a separate helper request so older helpers reject it rather
// than silently interpreting markup as plain text.
func (r *helperRunner) TranslateHTML(ctx context.Context, models []NativeModelSpec, html string) (string, error) {
	if strings.TrimSpace(html) == "" {
		return "", errors.New("empty HTML projection")
	}
	out, err := r.translate(ctx, models, []string{html}, "translateHtml")
	if err != nil {
		return "", err
	}
	if len(out) != 1 || strings.TrimSpace(out[0]) == "" {
		return "", &meronpan.ProblemError{Problem: protocol.ProblemBadOutput}
	}
	return out[0], nil
}

func (r *helperRunner) translate(ctx context.Context, models []NativeModelSpec, segments []string, requestType string) ([]string, error) {
	if len(models) == 0 || len(models) > 2 {
		return nil, fmt.Errorf("invalid model count: %d", len(models))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	out, nonEmptyIdx, leadingWS, bodies := splitSegmentsForTranslation(segments)
	if len(bodies) == 0 {
		return out, nil
	}

	resp, err := r.callHelper(ctx, helperRequest{
		Type:     requestType,
		Models:   models,
		Segments: bodies,
	})
	if err != nil {
		return nil, err
	}
	if resp.Cancelled {
		return nil, context.Canceled
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	if len(resp.Segments) != len(bodies) {
		return nil, fmt.Errorf("bergamot helper returned %d segments, want %d", len(resp.Segments), len(bodies))
	}
	for j, idx := range nonEmptyIdx {
		out[idx] = leadingWS[j] + resp.Segments[j]
	}
	return out, nil
}

func (r *helperRunner) EvictModels() {
	r.procMu.Lock()
	r.stopWorkerLocked()
	r.procMu.Unlock()
}

func (r *helperRunner) Close() error {
	r.procMu.Lock()
	r.closed = true
	r.stopWorkerLocked()
	r.procMu.Unlock()
	return nil
}
