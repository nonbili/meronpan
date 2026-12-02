package bergamot

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	// BackendID is the stable backend identifier for the on-device Bergamot engine.
	BackendID = "bergamot"
	// BackendName is the user-facing name for the on-device Bergamot engine.
	BackendName = "Firefox Translations (on-device)"
	// AssetPrefix is the URL path prefix served by Meronpan's Wails asset handler
	// for verified WASM/model files on disk (never file://).
	AssetPrefix = "/bergamot-assets/"

	defaultJobTimeout = 90 * time.Second
)

// JobRequest is emitted to the WebView frontend ("bergamot.job") for execution
// inside the Bergamot Web Worker.
type JobRequest struct {
	JobID    string        `json:"jobId"`
	Type     string        `json:"type"` // "detect" or "translate"
	Text     string        `json:"text,omitempty"`
	Segments []string      `json:"segments,omitempty"`
	Runtime  RuntimeURLs   `json:"runtime"`
	Models   []ModelURLSet `json:"models,omitempty"`
}

// RuntimeURLs holds app-served HTTP asset URLs for WASM + LID model files.
type RuntimeURLs struct {
	BergamotWasm string `json:"bergamotWasm"`
	FastTextWasm string `json:"fasttextWasm"`
	LIDModel     string `json:"lidModel"`
}

// ModelURLSet holds app-served HTTP asset URLs for one Bergamot translation model.
type ModelURLSet struct {
	PairKey          string `json:"pairKey"`
	SourceLanguage   string `json:"sourceLanguage"`
	TargetLanguage   string `json:"targetLanguage"`
	Architecture     string `json:"architecture"`
	Model            string `json:"model"`
	LexicalShortlist string `json:"lexicalShortlist"`
	Vocab            string `json:"vocab,omitempty"`
	SrcVocab         string `json:"srcVocab,omitempty"`
	TrgVocab         string `json:"trgVocab,omitempty"`
}

// JobReply is sent back from the WebView frontend via Invoke("bergamot.reply").
type JobReply struct {
	JobID          string   `json:"jobId"`
	SourceLanguage string   `json:"sourceLanguage,omitempty"`
	Confidence     float64  `json:"confidence,omitempty"`
	Segments       []string `json:"segments,omitempty"`
	Problem        string   `json:"problem,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// EngineOptions configures a Bergamot Engine.
type EngineOptions struct {
	Store      *Store
	Emit       func(name string, data any)
	JobTimeout time.Duration
	// Native optionally executes LID and translation natively in-process
	// (used on Android and iOS instead of the WebView WASM worker).
	Native NativeRunner
}

// Engine coordinates model downloading, language-pair planning, and Go <-> JS
// Web Worker (or native mobile) execution for on-device Bergamot translation.
type Engine struct {
	store      *Store
	jobTimeout time.Duration
	native     NativeRunner

	mu        sync.RWMutex
	emit      func(name string, data any)
	available bool
	reason    string
	closed    bool

	jobsMu  sync.Mutex
	jobs    map[string]chan JobReply
	nextJob atomic.Uint64
}

// NewEngine creates a new Bergamot Engine. When Native is nil (desktop), it
// starts unavailable until the WebView reports WebAssembly SIMD readiness via
// SetWebViewStatus. When Native is non-nil (mobile), it is available immediately.
func NewEngine(opts EngineOptions) *Engine {
	timeout := opts.JobTimeout
	if timeout <= 0 {
		timeout = defaultJobTimeout
	}
	avail := opts.Native != nil
	reason := "WebView not ready"
	if avail {
		reason = ""
	}
	return &Engine{
		store:      opts.Store,
		jobTimeout: timeout,
		native:     opts.Native,
		emit:       opts.Emit,
		available:  avail,
		reason:     reason,
		jobs:       make(map[string]chan JobReply),
	}
}

// Store returns the underlying model/runtime Store.
func (e *Engine) Store() *Store {
	return e.store
}

// SetEmit updates the event emitter (e.g. once Wails runtime is bound).
func (e *Engine) SetEmit(emit func(name string, data any)) {
	e.mu.Lock()
	e.emit = emit
	e.mu.Unlock()
}

// SetWebViewStatus records whether the WebView supports Bergamot WASM (SIMD)
// and is ready to process worker jobs.
func (e *Engine) SetWebViewStatus(available bool, reason string) {
	e.mu.Lock()
	e.available = available
	e.reason = strings.TrimSpace(reason)
	e.mu.Unlock()
}

// Available reports whether Bergamot can currently execute jobs.
func (e *Engine) Available() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.native != nil {
		return !e.closed
	}
	return e.available && !e.closed && e.emit != nil
}

// IsNative reports whether this Engine uses the in-process native runner.
func (e *Engine) IsNative() bool {
	return e != nil && e.native != nil
}

// EvictModels releases any cached native models (e.g. on mobile LowMemory).
func (e *Engine) EvictModels() {
	if e != nil && e.native != nil {
		e.native.EvictModels()
	}
}

// UnavailableReason returns the human-readable reason when Available() is false.
func (e *Engine) UnavailableReason() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.available && !e.closed {
		return ""
	}
	return e.reason
}

// SupportsTarget reports whether the cached/known registry supports targetLang.
// Returns false if no registry is available yet or targetLang is unsupported.
func (e *Engine) SupportsTarget(ctx context.Context, targetLang string) bool {
	if !e.Available() || e.store == nil {
		return false
	}
	reg, err := e.store.Registry(ctx)
	if err != nil {
		return false
	}
	return reg.SupportsTarget(targetLang)
}

// CompleteJob delivers a reply from the frontend Web Worker to the waiting Go call.
func (e *Engine) CompleteJob(reply JobReply) {
	if reply.JobID == "" {
		return
	}
	e.jobsMu.Lock()
	ch, ok := e.jobs[reply.JobID]
	if ok {
		delete(e.jobs, reply.JobID)
	}
	e.jobsMu.Unlock()
	if ok {
		select {
		case ch <- reply:
		default:
		}
	}
}

// Close cancels all pending worker jobs cleanly and frees native resources.
func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.available = false
	e.mu.Unlock()

	e.jobsMu.Lock()
	for id, ch := range e.jobs {
		select {
		case ch <- JobReply{JobID: id, Error: "bergamot engine closed"}:
		default:
		}
		delete(e.jobs, id)
	}
	e.jobsMu.Unlock()
	if e.native != nil {
		return e.native.Close()
	}
	return nil
}

func (e *Engine) lidModelDiskPath(rtFiles RuntimeFiles) string {
	if bundled := e.store.BundledRuntimeDir(); bundled != "" {
		return filepath.Join(bundled, filepath.Base(rtFiles.LIDModel))
	}
	return filepath.Join(e.store.RootDir(), filepath.FromSlash(rtFiles.LIDModel))
}

func (e *Engine) detectNative(ctx context.Context, text string, rtFiles RuntimeFiles) (string, error) {
	lang, _, err := e.native.DetectLanguage(ctx, e.lidModelDiskPath(rtFiles), text)
	if err != nil {
		var pe *meronpan.ProblemError
		if errors.As(err, &pe) {
			return "", pe
		}
		return "", &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: err}
	}
	srcLang := CanonicalLang(lang)
	if srcLang == "" {
		return "", &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}
	return srcLang, nil
}

// DetectLanguage identifies the canonical source language of text using
// Bergamot's fastText LID engine. Reused by other on-device engines (e.g. Argos, Apple).
func (e *Engine) DetectLanguage(ctx context.Context, text string) (string, error) {
	if !e.Available() {
		return "", &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     fmt.Errorf("bergamot LID unavailable: %s", e.UnavailableReason()),
		}
	}
	if e.store == nil {
		return "", &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("bergamot store not configured"),
		}
	}
	rtFiles, err := e.store.EnsureRuntime(ctx, nil)
	if err != nil {
		return "", mapDownloadError(ctx, err)
	}
	if e.native != nil {
		return e.detectNative(ctx, text, rtFiles)
	}
	return e.detectWithRuntime(ctx, text, RuntimeURLs{
		BergamotWasm: AssetPrefix + rtFiles.BergamotWasm,
		FastTextWasm: AssetPrefix + rtFiles.FastTextWasm,
		LIDModel:     AssetPrefix + rtFiles.LIDModel,
	})
}

// detectWithRuntime runs fastText LID in the worker and returns the canonical
// source language, or unknown_language when detection isn't confident.
func (e *Engine) detectWithRuntime(ctx context.Context, text string, rtURLs RuntimeURLs) (string, error) {
	detReply, err := e.runJob(ctx, JobRequest{
		Type:    "detect",
		Text:    text,
		Runtime: rtURLs,
	})
	if err != nil {
		return "", err
	}
	if detReply.Problem != "" {
		return "", &meronpan.ProblemError{Problem: protocol.Problem(detReply.Problem)}
	}
	if detReply.Error != "" {
		return "", &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: errors.New(detReply.Error)}
	}
	srcLang := CanonicalLang(detReply.SourceLanguage)
	if srcLang == "" {
		return "", &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}
	return srcLang, nil
}

// Translate runs on-device language detection, on-demand model download, and
// Bergamot WASM translation while preserving intentional line breaks.
func (e *Engine) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if !e.Available() {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     fmt.Errorf("bergamot unavailable: %s", e.UnavailableReason()),
		}
	}
	if e.store == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("bergamot store not configured"),
		}
	}

	rtFiles, err := e.store.EnsureRuntime(ctx, func(done, total float64) {
		if onProgress != nil && total > 0 {
			onProgress(done*0.25, total)
		}
	})
	if err != nil {
		return meronpan.TranslateResult{}, mapDownloadError(ctx, err)
	}
	rtURLs := RuntimeURLs{
		BergamotWasm: AssetPrefix + rtFiles.BergamotWasm,
		FastTextWasm: AssetPrefix + rtFiles.FastTextWasm,
		LIDModel:     AssetPrefix + rtFiles.LIDModel,
	}

	// Step 1: Use the caller's source language, or detect it with fastText LID.
	srcLang := CanonicalLang(req.SourceLanguage)
	if srcLang == "" {
		var detected string
		if e.native != nil {
			detected, err = e.detectNative(ctx, req.Text, rtFiles)
		} else {
			detected, err = e.detectWithRuntime(ctx, req.Text, rtURLs)
		}
		if err != nil {
			return meronpan.TranslateResult{}, err
		}
		srcLang = detected
	}
	if srcLang == "" {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemUnknownLanguage,
		}
	}

	// Already in target language: return text unchanged without downloading models.
	if SameLanguage(srcLang, req.TargetLanguage) {
		return meronpan.TranslateResult{
			Text:           req.Text,
			SourceLanguage: srcLang,
			Backend:        BackendID,
		}, nil
	}

	// Step 2: Load registry and plan direct or English-pivot models.
	reg, err := e.store.Registry(ctx)
	if err != nil {
		return meronpan.TranslateResult{}, mapDownloadError(ctx, err)
	}
	plan, err := reg.PlanPair(srcLang, req.TargetLanguage)
	if err != nil {
		if errors.Is(err, ErrUnsupportedLanguage) {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{
				Problem: protocol.ProblemUnsupportedLanguage,
				Err:     err,
			}
		}
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     err,
		}
	}

	// Step 3: Download/verify each required model in the plan.
	modelURLs := make([]ModelURLSet, 0, len(plan))
	nativeModels := make([]NativeModelSpec, 0, len(plan))
	rootDir := e.store.RootDir()
	for i, spec := range plan {
		pf, err := e.store.EnsurePair(ctx, spec, func(done, total float64) {
			if onProgress != nil && total > 0 {
				// Map download progress across all legs into 0.25..0.90.
				legFraction := (float64(i) + done/total) / float64(len(plan))
				onProgress(0.25+0.65*legFraction, 1.0)
			}
		})
		if err != nil {
			return meronpan.TranslateResult{}, mapDownloadError(ctx, err)
		}
		if e.native != nil {
			nm := NativeModelSpec{
				PairKey:          pf.PairKey,
				SourceLanguage:   pf.SourceLanguage,
				TargetLanguage:   pf.TargetLanguage,
				Architecture:     pf.Architecture,
				ModelPath:        filepath.Join(rootDir, filepath.FromSlash(pf.Model)),
				LexicalShortlist: filepath.Join(rootDir, filepath.FromSlash(pf.LexicalShortlist)),
			}
			if pf.Vocab != "" {
				nm.VocabPath = filepath.Join(rootDir, filepath.FromSlash(pf.Vocab))
			}
			if pf.SrcVocab != "" {
				nm.SrcVocabPath = filepath.Join(rootDir, filepath.FromSlash(pf.SrcVocab))
			}
			if pf.TrgVocab != "" {
				nm.TrgVocabPath = filepath.Join(rootDir, filepath.FromSlash(pf.TrgVocab))
			}
			nativeModels = append(nativeModels, nm)
		} else {
			m := ModelURLSet{
				PairKey:          pf.PairKey,
				SourceLanguage:   pf.SourceLanguage,
				TargetLanguage:   pf.TargetLanguage,
				Architecture:     pf.Architecture,
				Model:            AssetPrefix + pf.Model,
				LexicalShortlist: AssetPrefix + pf.LexicalShortlist,
			}
			if pf.Vocab != "" {
				m.Vocab = AssetPrefix + pf.Vocab
			}
			if pf.SrcVocab != "" {
				m.SrcVocab = AssetPrefix + pf.SrcVocab
			}
			if pf.TrgVocab != "" {
				m.TrgVocab = AssetPrefix + pf.TrgVocab
			}
			modelURLs = append(modelURLs, m)
		}
	}

	// Step 4: Translate pre-segmented text (native on mobile, Web Worker on desktop).
	segments := req.TranslationSegments()
	var translatedSegments []string
	if e.native != nil {
		translatedSegments, err = e.native.Translate(ctx, nativeModels, segments)
		if err != nil {
			var pe *meronpan.ProblemError
			if errors.As(err, &pe) || errors.Is(err, context.Canceled) {
				return meronpan.TranslateResult{}, err
			}
			return meronpan.TranslateResult{}, &meronpan.ProblemError{
				Problem: protocol.ProblemFailed,
				Err:     err,
			}
		}
	} else {
		trReply, err := e.runJob(ctx, JobRequest{
			Type:     "translate",
			Segments: segments,
			Runtime:  rtURLs,
			Models:   modelURLs,
		})
		if err != nil {
			return meronpan.TranslateResult{}, err
		}
		if trReply.Problem != "" {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{
				Problem: protocol.Problem(trReply.Problem),
			}
		}
		if trReply.Error != "" {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{
				Problem: protocol.ProblemFailed,
				Err:     errors.New(trReply.Error),
			}
		}
		translatedSegments = trReply.Segments
	}
	if len(translatedSegments) != len(segments) {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemBadOutput,
			Err:     fmt.Errorf("bergamot returned %d segments, want %d", len(translatedSegments), len(segments)),
		}
	}

	if onProgress != nil {
		onProgress(1.0, 1.0)
	}
	return meronpan.TranslateResult{
		Text:           strings.Join(translatedSegments, "\n"),
		SourceLanguage: srcLang,
		Backend:        BackendID,
	}, nil
}

func (e *Engine) runJob(ctx context.Context, req JobRequest) (JobReply, error) {
	e.mu.RLock()
	emit := e.emit
	avail := e.available && !e.closed
	e.mu.RUnlock()
	if !avail || emit == nil {
		return JobReply{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     errors.New("bergamot webview not ready"),
		}
	}

	jobID := fmt.Sprintf("bg-%d", e.nextJob.Add(1))
	req.JobID = jobID
	ch := make(chan JobReply, 1)

	e.jobsMu.Lock()
	e.jobs[jobID] = ch
	e.jobsMu.Unlock()

	defer func() {
		e.jobsMu.Lock()
		delete(e.jobs, jobID)
		e.jobsMu.Unlock()
	}()

	emit("bergamot.job", req)

	timer := time.NewTimer(e.jobTimeout)
	defer timer.Stop()

	select {
	case reply := <-ch:
		return reply, nil
	case <-ctx.Done():
		emit("bergamot.cancel", map[string]string{"jobId": jobID})
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return JobReply{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: ctx.Err()}
		}
		return JobReply{}, ctx.Err()
	case <-timer.C:
		emit("bergamot.cancel", map[string]string{"jobId": jobID})
		return JobReply{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: context.DeadlineExceeded}
	}
}

func mapDownloadError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: ctx.Err()}
		}
		return ctx.Err()
	}
	if IsOfflineError(err) {
		return &meronpan.ProblemError{Problem: protocol.ProblemOffline, Err: err}
	}
	return &meronpan.ProblemError{Problem: protocol.ProblemDownloadFailed, Err: err}
}

// AssetHandler serves verified Bergamot runtime & model files under AssetPrefix
// from store.RootDir(). Files are never exposed via file://.
func AssetHandler(store *Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if store == nil {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, AssetPrefix)
		cleaned := path.Clean("/" + rel)
		cleaned = strings.TrimPrefix(cleaned, "/")
		if cleaned == "" || strings.Contains(cleaned, "..") {
			http.NotFound(w, r)
			return
		}
		baseDir := store.RootDir()
		relPath := cleaned
		if bundledDir := store.BundledRuntimeDir(); bundledDir != "" && strings.HasPrefix(cleaned, "runtime/") {
			baseDir = bundledDir
			relPath = strings.TrimPrefix(cleaned, "runtime/")
		}
		fullPath := filepath.Join(baseDir, filepath.FromSlash(relPath))
		rootAbs, err := filepath.Abs(baseDir)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		fileAbs, err := filepath.Abs(fullPath)
		if err != nil || !strings.HasPrefix(fileAbs, rootAbs+string(os.PathSeparator)) {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(fileAbs, ".wasm") {
			w.Header().Set("Content-Type", "application/wasm")
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
		w.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeFile(w, r, fileAbs)
	})
}
