//go:build ios

package appletranslate

/*
#include <stdbool.h>
#include <stdlib.h>

extern bool meronpan_apple_translate_available(void);
extern char* meronpan_apple_translate_status_json(const char* request_json);
extern char* meronpan_apple_translate_batch_json(const char* request_json);
extern void meronpan_apple_translate_cancel(const char* request_id);
extern char* meronpan_apple_translate_download_json(const char* request_json);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

// Engine runs Apple's on-device Translation framework in-process on iOS 26+
// through the Swift @_cdecl bridge linked into the iOS app binary.
type Engine struct {
	detectLang       LanguageDetector
	translateTimeout time.Duration

	mu     sync.Mutex
	closed bool
	nextID atomic.Uint64
}

// NewEngine constructs an iOS Apple Translation Engine.
func NewEngine(opts EngineOptions) *Engine {
	trTimeout := opts.TranslateTimeout
	if trTimeout <= 0 {
		trTimeout = defaultTranslateTimeout
	}
	return &Engine{
		detectLang:       opts.DetectLanguage,
		translateTimeout: trTimeout,
	}
}

// Available reports whether Apple Translation is supported on this iOS device (iOS 26+).
func (e *Engine) Available() bool {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return false
	}
	return bool(C.meronpan_apple_translate_available())
}

// Close marks the engine closed so future requests are rejected.
func (e *Engine) Close() error {
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	return nil
}

// Translate translates pre-segmented text on-device via Apple's Translation framework.
func (e *Engine) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if !e.Available() {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     errors.New("apple translation not available"),
		}
	}
	return translateWithTransport(ctx, req, e.detectLang, onProgress, e.callBatchBridge)
}

// PairStatus checks whether a source/target language pair is installed,
// supported (downloadable), or unsupported by Apple Translation.
func (e *Engine) PairStatus(ctx context.Context, source, target, text string) (StatusResult, error) {
	if !e.Available() {
		return StatusResult{Status: PairStatusUnsupported}, nil
	}

	srcLang := strings.TrimSpace(source)
	tgtLang := strings.TrimSpace(target)
	if srcLang == "" && strings.TrimSpace(text) != "" && e.detectLang != nil {
		detected, err := e.detectLang(ctx, text)
		if err != nil && ctx.Err() != nil {
			return StatusResult{}, ctx.Err()
		}
		if err == nil {
			srcLang = strings.TrimSpace(detected)
		}
	}

	if srcLang != "" && tgtLang != "" && bergamot.SameLanguage(srcLang, tgtLang) {
		return StatusResult{
			Status:         PairStatusInstalled,
			SourceLanguage: srcLang,
			TargetLanguage: tgtLang,
		}, nil
	}

	req := helperRequest{
		ID:     fmt.Sprintf("ap-status-%d", e.nextID.Add(1)),
		Type:   "status",
		Source: srcLang,
		Target: tgtLang,
		Text:   text,
	}
	resp, err := e.callJSONBridge(ctx, req, func(cReq *C.char) *C.char {
		return C.meronpan_apple_translate_status_json(cReq)
	}, false)
	if err != nil {
		return StatusResult{}, err
	}
	if resp.Code != "" || resp.Error != "" {
		prob := ""
		var pe *meronpan.ProblemError
		if errors.As(mapHelperError(resp.Code, resp.Error), &pe) {
			prob = string(pe.Problem)
		}
		return StatusResult{
			Status:         PairStatusUnsupported,
			SourceLanguage: strings.TrimSpace(resp.Source),
			TargetLanguage: strings.TrimSpace(resp.Target),
			Problem:        prob,
		}, nil
	}

	status := PairStatusUnsupported
	switch strings.TrimSpace(resp.Status) {
	case string(PairStatusInstalled):
		status = PairStatusInstalled
	case string(PairStatusSupported):
		status = PairStatusSupported
	}
	resolvedSrc := strings.TrimSpace(resp.Source)
	if resolvedSrc == "" {
		resolvedSrc = srcLang
	}
	resolvedTgt := strings.TrimSpace(resp.Target)
	if resolvedTgt == "" {
		resolvedTgt = tgtLang
	}
	return StatusResult{
		Status:         status,
		SourceLanguage: resolvedSrc,
		TargetLanguage: resolvedTgt,
	}, nil
}

// RequestDownload presents the system language download prompt for the given
// source/target pair using SwiftUI's .translationTask / prepareTranslation().
func (e *Engine) RequestDownload(ctx context.Context, source, target string) error {
	if !e.Available() {
		return &meronpan.ProblemError{
			Problem: protocol.ProblemAgentNotFound,
			Err:     errors.New("apple translation not available"),
		}
	}
	req := helperRequest{
		ID:     fmt.Sprintf("ap-dl-%d", e.nextID.Add(1)),
		Type:   "download",
		Source: strings.TrimSpace(source),
		Target: strings.TrimSpace(target),
	}
	resp, err := e.callJSONBridge(ctx, req, func(cReq *C.char) *C.char {
		return C.meronpan_apple_translate_download_json(cReq)
	}, false)
	if err != nil {
		return err
	}
	if resp.Error != "" || resp.Code != "" {
		return mapHelperError(resp.Code, resp.Error)
	}
	if !resp.OK {
		return &meronpan.ProblemError{
			Problem: protocol.ProblemDownloadFailed,
			Err:     errors.New("language download did not complete"),
		}
	}
	return nil
}

func (e *Engine) callBatchBridge(ctx context.Context, req helperRequest) (helperResponse, error) {
	req.ID = fmt.Sprintf("ap-%d", e.nextID.Add(1))
	callCtx, cancel := context.WithTimeout(ctx, e.translateTimeout)
	defer cancel()

	resp, err := e.callJSONBridge(callCtx, req, func(cReq *C.char) *C.char {
		return C.meronpan_apple_translate_batch_json(cReq)
	}, true)
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return helperResponse{}, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: callCtx.Err()}
		}
		return helperResponse{}, err
	}
	return resp, nil
}

func (e *Engine) callJSONBridge(
	ctx context.Context,
	req helperRequest,
	fn func(*C.char) *C.char,
	cancellable bool,
) (helperResponse, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return helperResponse{}, err
	}

	type callResult struct {
		resp helperResponse
		err  error
	}
	resCh := make(chan callResult, 1)
	go func() {
		cPayload := C.CString(string(payload))
		defer C.free(unsafe.Pointer(cPayload))

		cResp := fn(cPayload)
		if cResp == nil {
			resCh <- callResult{err: errors.New("apple translation bridge returned null")}
			return
		}
		raw := C.GoString(cResp)
		C.free(unsafe.Pointer(cResp))

		var resp helperResponse
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			resCh <- callResult{err: fmt.Errorf("decode bridge response: %w", err)}
			return
		}
		resCh <- callResult{resp: resp}
	}()

	select {
	case rr := <-resCh:
		return rr.resp, rr.err
	case <-ctx.Done():
		if cancellable && req.ID != "" {
			cID := C.CString(req.ID)
			C.meronpan_apple_translate_cancel(cID)
			C.free(unsafe.Pointer(cID))
		}
		return helperResponse{}, ctx.Err()
	}
}
