//go:build (android || ios) && cgo

package bergamot

/*
#cgo CFLAGS: -I${SRCDIR}/../nativebergamot
#cgo android,arm64 LDFLAGS: -L${SRCDIR}/../build/native-bergamot/out/android-arm64 -lbergamot_native -lc++_static -lc++abi -lm -ldl -llog
#include <stdlib.h>
#include "bergamot_capi.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode"
	"unsafe"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	defaultMobileWorkspaceMB    = 32
	defaultMobileMiniBatchWords = 256
	defaultMobileIdleTimeout    = 60 * time.Second
	nativeLIDMinConfidence      = 0.35
)

type nativeRunner struct {
	workspaceMB    int
	miniBatchWords int
	useMmap        bool
	idleTimeout    time.Duration

	mu           sync.Mutex
	closed       bool
	inFlight     int
	evictPending bool

	service *C.bergamot_service_t

	cachedKey   string
	cachedModel *C.bergamot_model_t
	idleTimer   *time.Timer

	lidPath string
	lid     *C.fasttext_lid_t
}

// NewNativeRunner constructs an in-process native Bergamot + fastText runner
// for mobile platforms.
func NewNativeRunner(opts NativeOptions) NativeRunner {
	ws := opts.WorkspaceMB
	if ws <= 0 {
		ws = defaultMobileWorkspaceMB
	}
	mbw := opts.MiniBatchWords
	if mbw <= 0 {
		mbw = defaultMobileMiniBatchWords
	}
	idle := opts.IdleTimeout
	if idle <= 0 {
		idle = defaultMobileIdleTimeout
	}
	return &nativeRunner{
		workspaceMB:    ws,
		miniBatchWords: mbw,
		useMmap:        opts.UseMmap,
		idleTimeout:    idle,
	}
}

func (r *nativeRunner) ensureServiceLocked() error {
	if r.closed {
		return errors.New("native bergamot runner closed")
	}
	if r.service == nil {
		r.service = C.bergamot_service_new()
		if r.service == nil {
			return errors.New("failed to initialize native bergamot service")
		}
	}
	return nil
}

func (r *nativeRunner) freeModelLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
	if r.cachedModel != nil {
		C.bergamot_model_free(r.cachedModel)
		r.cachedModel = nil
		r.cachedKey = ""
	}
}

func (r *nativeRunner) freeLIDLocked() {
	if r.lid != nil {
		C.fasttext_lid_free(r.lid)
		r.lid = nil
		r.lidPath = ""
	}
}

func (r *nativeRunner) scheduleIdleLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
	}
	if r.cachedModel == nil || r.closed {
		r.idleTimer = nil
		return
	}
	r.idleTimer = time.AfterFunc(r.idleTimeout, func() {
		r.mu.Lock()
		if r.inFlight == 0 && r.cachedModel != nil {
			log.Printf("bergamot native: evicting idle model %s", r.cachedKey)
			r.freeModelLocked()
		}
		r.mu.Unlock()
		runtime.GC()
		debug.FreeOSMemory()
	})
}

func (r *nativeRunner) EvictModels() {
	r.mu.Lock()
	if r.inFlight > 0 {
		r.evictPending = true
		r.mu.Unlock()
		return
	}
	r.freeModelLocked()
	r.freeLIDLocked()
	r.mu.Unlock()
	runtime.GC()
	debug.FreeOSMemory()
}

func (r *nativeRunner) Close() error {
	r.mu.Lock()
	r.closed = true
	r.freeModelLocked()
	r.freeLIDLocked()
	if r.service != nil {
		C.bergamot_service_free(r.service)
		r.service = nil
	}
	r.mu.Unlock()
	return nil
}

func (r *nativeRunner) loadModelLocked(spec NativeModelSpec) (*C.bergamot_model_t, error) {
	key := spec.PairKey + ":" + spec.ModelPath
	if r.cachedModel != nil && r.cachedKey == key {
		return r.cachedModel, nil
	}
	// Evict previous model BEFORE loading the new one so peak RAM stays
	// bounded to a single loaded model.
	r.freeModelLocked()

	cSrc := C.CString(spec.SourceLanguage)
	cTgt := C.CString(spec.TargetLanguage)
	cModel := C.CString(spec.ModelPath)
	cLex := C.CString(spec.LexicalShortlist)
	defer func() {
		C.free(unsafe.Pointer(cSrc))
		C.free(unsafe.Pointer(cTgt))
		C.free(unsafe.Pointer(cModel))
		C.free(unsafe.Pointer(cLex))
	}()

	var cVocab, cSrcVocab, cTrgVocab *C.char
	if spec.VocabPath != "" {
		cVocab = C.CString(spec.VocabPath)
		defer C.free(unsafe.Pointer(cVocab))
	} else {
		cSrcVocab = C.CString(spec.SrcVocabPath)
		cTrgVocab = C.CString(spec.TrgVocabPath)
		defer func() {
			C.free(unsafe.Pointer(cSrcVocab))
			C.free(unsafe.Pointer(cTrgVocab))
		}()
	}

	useMmap := C.int(0)
	if r.useMmap {
		useMmap = 1
	}

	var cErr *C.char
	m := C.bergamot_model_load(
		cSrc,
		cTgt,
		cModel,
		cLex,
		cVocab,
		cSrcVocab,
		cTrgVocab,
		C.int(r.workspaceMB),
		C.int(r.miniBatchWords),
		useMmap,
		&cErr,
	)
	if m == nil {
		msg := "bergamot_model_load failed"
		if cErr != nil {
			msg = C.GoString(cErr)
			C.bergamot_str_free(cErr)
		}
		return nil, errors.New(msg)
	}
	r.cachedKey = key
	r.cachedModel = m
	return m, nil
}

func (r *nativeRunner) translateSingleLocked(spec NativeModelSpec, bodies []string) ([]string, error) {
	if err := r.ensureServiceLocked(); err != nil {
		return nil, err
	}
	model, err := r.loadModelLocked(spec)
	if err != nil {
		return nil, err
	}

	n := len(bodies)
	if n == 0 {
		return nil, nil
	}

	cInputs := C.malloc(C.size_t(n) * C.size_t(unsafe.Sizeof(uintptr(0))))
	if cInputs == nil {
		return nil, errors.New("out of memory allocating native input array")
	}
	defer C.free(cInputs)

	inSlice := unsafe.Slice((**C.char)(cInputs), n)
	for i, s := range bodies {
		cs := C.CString(s)
		inSlice[i] = cs
	}
	defer func() {
		for _, cs := range inSlice {
			C.free(unsafe.Pointer(cs))
		}
	}()

	var cOutputs **C.char
	var cErr *C.char
	rc := C.bergamot_translate(
		r.service,
		model,
		nil,
		(**C.char)(cInputs),
		C.int(n),
		&cOutputs,
		&cErr,
	)
	if rc != 0 {
		msg := "bergamot_translate failed"
		if cErr != nil {
			msg = C.GoString(cErr)
			C.bergamot_str_free(cErr)
		}
		return nil, errors.New(msg)
	}
	defer C.bergamot_strings_free(cOutputs, C.int(n))

	outSlice := unsafe.Slice(cOutputs, n)
	out := make([]string, n)
	for i := 0; i < n; i++ {
		if outSlice[i] != nil {
			out[i] = C.GoString(outSlice[i])
		}
	}
	return out, nil
}

func (r *nativeRunner) Translate(ctx context.Context, models []NativeModelSpec, segments []string) ([]string, error) {
	if len(models) == 0 || len(models) > 2 {
		return nil, fmt.Errorf("invalid model count: %d", len(models))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Preserve blank segments and leading indentation verbatim (matches WASM worker).
	out := make([]string, len(segments))
	nonEmptyIdx := make([]int, 0, len(segments))
	leadingWS := make([]string, 0, len(segments))
	bodies := make([]string, 0, len(segments))

	for i, seg := range segments {
		if strings.TrimSpace(seg) == "" {
			out[i] = seg
			continue
		}
		trimmedLeft := strings.TrimLeftFunc(seg, unicode.IsSpace)
		indent := seg[:len(seg)-len(trimmedLeft)]
		nonEmptyIdx = append(nonEmptyIdx, i)
		leadingWS = append(leadingWS, indent)
		bodies = append(bodies, trimmedLeft)
	}
	if len(bodies) == 0 {
		return out, nil
	}

	type result struct {
		translated []string
		err        error
	}
	ch := make(chan result, 1)

	go func() {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			ch <- result{err: errors.New("native bergamot runner closed")}
			return
		}
		r.inFlight++
		defer func() {
			r.inFlight--
			if r.evictPending && r.inFlight == 0 {
				r.evictPending = false
				r.freeModelLocked()
				r.freeLIDLocked()
			} else {
				r.scheduleIdleLocked()
			}
			r.mu.Unlock()
		}()

		cur := bodies
		for _, spec := range models {
			if ctx.Err() != nil {
				ch <- result{err: ctx.Err()}
				return
			}
			next, err := r.translateSingleLocked(spec, cur)
			if err != nil {
				ch <- result{err: err}
				return
			}
			cur = next
		}
		ch <- result{translated: cur}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		for j, idx := range nonEmptyIdx {
			out[idx] = leadingWS[j] + res.translated[j]
		}
		return out, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: ctx.Err()}
		}
		return nil, ctx.Err()
	}
}

func (r *nativeRunner) DetectLanguage(ctx context.Context, lidModelPath, text string) (string, float64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	raw := strings.TrimSpace(text)
	hasLetter := false
	for _, ru := range raw {
		if unicode.IsLetter(ru) {
			hasLetter = true
			break
		}
	}
	if raw == "" || !hasLetter {
		return "", 0, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}

	// Collapse whitespace runs to a single space and cap at 4096 bytes (matches WASM worker).
	sample := strings.Join(strings.Fields(raw), " ")
	if len(sample) > 4096 {
		sample = sample[:4096]
	}

	type result struct {
		lang string
		conf float64
		err  error
	}
	ch := make(chan result, 1)

	go func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed {
			ch <- result{err: errors.New("native bergamot runner closed")}
			return
		}
		if r.lid == nil || r.lidPath != lidModelPath {
			r.freeLIDLocked()
			cPath := C.CString(lidModelPath)
			var cErr *C.char
			lid := C.fasttext_lid_load(cPath, &cErr)
			C.free(unsafe.Pointer(cPath))
			if lid == nil {
				msg := "fasttext_lid_load failed"
				if cErr != nil {
					msg = C.GoString(cErr)
					C.bergamot_str_free(cErr)
				}
				ch <- result{err: errors.New(msg)}
				return
			}
			r.lid = lid
			r.lidPath = lidModelPath
		}

		cText := C.CString(sample)
		defer C.free(unsafe.Pointer(cText))

		var cLang *C.char
		var cConf C.double
		var cErr *C.char
		rc := C.fasttext_lid_detect(r.lid, cText, C.size_t(len(sample)), &cLang, &cConf, &cErr)
		if rc != 0 {
			msg := "fasttext_lid_detect failed"
			if cErr != nil {
				msg = C.GoString(cErr)
				C.bergamot_str_free(cErr)
			}
			ch <- result{err: errors.New(msg)}
			return
		}
		var lang string
		if cLang != nil {
			lang = strings.TrimSpace(C.GoString(cLang))
			C.bergamot_str_free(cLang)
		}
		ch <- result{lang: lang, conf: float64(cConf)}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			return "", 0, res.err
		}
		if res.lang == "" || res.conf < nativeLIDMinConfidence {
			return "", res.conf, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
		}
		return res.lang, res.conf, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", 0, &meronpan.ProblemError{Problem: protocol.ProblemTimeout, Err: ctx.Err()}
		}
		return "", 0, ctx.Err()
	}
}
