package bergamot

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	// BackendID is the stable backend identifier for the on-device Bergamot engine.
	BackendID = "bergamot"
	// BackendName is the user-facing name for the on-device Bergamot engine.
	BackendName = "Firefox Translations (on-device)"
)

// EngineOptions configures a Bergamot Engine.
type EngineOptions struct {
	Store *Store
	// Native executes fastText LID and Bergamot translation natively
	// (in-process cgo on mobile, standalone meronpan-bergamot helper on desktop).
	Native NativeRunner
}

// Engine coordinates model downloading, language-pair planning, and native
// Bergamot + fastText execution for on-device translation.
type Engine struct {
	store  *Store
	native NativeRunner

	mu     sync.RWMutex
	closed bool
}

// NewEngine creates a new native Bergamot Engine.
func NewEngine(opts EngineOptions) *Engine {
	return &Engine{
		store:  opts.Store,
		native: opts.Native,
	}
}

// Store returns the underlying model/runtime Store.
func (e *Engine) Store() *Store {
	return e.store
}

// Available reports whether Bergamot can currently execute jobs.
func (e *Engine) Available() bool {
	e.mu.RLock()
	closed := e.closed
	e.mu.RUnlock()
	if closed || e.native == nil {
		return false
	}
	if ra, ok := e.native.(runnerAvailability); ok {
		return ra.Available()
	}
	return true
}

// IsNative reports whether this Engine has a native runner configured.
func (e *Engine) IsNative() bool {
	return e != nil && e.native != nil
}

// EvictModels releases any cached native models (e.g. on mobile LowMemory or
// stopping the desktop helper).
func (e *Engine) EvictModels() {
	if e != nil && e.native != nil {
		e.native.EvictModels()
	}
}

// UnavailableReason returns the human-readable reason when Available() is false.
func (e *Engine) UnavailableReason() string {
	e.mu.RLock()
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		return "bergamot engine closed"
	}
	if e.native == nil {
		return "bergamot native runner not configured"
	}
	if ra, ok := e.native.(runnerAvailability); ok {
		return ra.UnavailableReason()
	}
	return ""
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

// TargetLanguages returns the canonical tags the registry can translate into.
func (e *Engine) TargetLanguages(ctx context.Context) ([]string, error) {
	if e.store == nil {
		return nil, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("bergamot store not configured"),
		}
	}
	reg, err := e.store.Registry(ctx)
	if err != nil {
		return nil, mapDownloadError(ctx, err)
	}
	return reg.SupportedTargetLanguages(), nil
}

// Close stops the native runner and prevents further requests.
func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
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
		if errors.As(err, &pe) || errors.Is(err, context.Canceled) {
			return "", err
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
// Bergamot's native fastText LID engine. Reused by other on-device engines
// (e.g. Argos, Apple Translation).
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
	return e.detectNative(ctx, text, rtFiles)
}

// Translate runs on-device language detection, on-demand model download, and
// native Bergamot translation while preserving intentional line breaks.
func (e *Engine) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	return e.translate(ctx, req, req.Text, nil, onProgress)
}

func (e *Engine) SupportsHTML() bool {
	if e == nil || !e.Available() {
		return false
	}
	_, ok := e.native.(htmlNativeRunner)
	return ok
}

// TranslateHTML takes a caller-created inert projection, and uses its plain
// text (not the markup) for language detection. No line resegmentation.
func (e *Engine) TranslateHTML(ctx context.Context, req meronpan.TranslateRequest, sourceText string, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if !e.SupportsHTML() {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	return e.translate(ctx, req, sourceText, e.native.(htmlNativeRunner), onProgress)
}

func (e *Engine) translate(ctx context.Context, req meronpan.TranslateRequest, detectionText string, htmlRunner htmlNativeRunner, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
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
			// About 1 MB, so it counts for nothing next to the models.
			onProgress(0, 1.0)
		}
	})
	if err != nil {
		return meronpan.TranslateResult{}, mapDownloadError(ctx, err)
	}

	// Step 1: Use the caller's source language, or detect it with fastText LID.
	srcLang := CanonicalLang(req.SourceLanguage)
	if srcLang == "" {
		detected, err := e.detectNative(ctx, detectionText, rtFiles)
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
	nativeModels := make([]NativeModelSpec, 0, len(plan))
	rootDir := e.store.RootDir()
	for i, spec := range plan {
		pf, err := e.store.EnsurePair(ctx, spec, func(done, total float64) {
			if onProgress != nil && total > 0 {
				// The share of all legs, which for a single model is the same
				// percentage as in the Android download notification.
				onProgress((float64(i)+done/total)/float64(len(plan)), 1.0)
			}
		})
		if err != nil {
			return meronpan.TranslateResult{}, mapDownloadError(ctx, err)
		}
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
	}

	// Step 4: Translate the complete HTML projection or the usual text segments.
	var segments, translatedSegments []string
	if htmlRunner != nil {
		segments = []string{req.Text}
		var translated string
		translated, err = htmlRunner.TranslateHTML(ctx, nativeModels, req.Text)
		translatedSegments = []string{translated}
	} else {
		segments = req.TranslationSegments()
		translatedSegments, err = e.native.Translate(ctx, nativeModels, segments)
	}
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
