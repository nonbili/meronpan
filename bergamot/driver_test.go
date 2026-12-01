package bergamot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

type fakeFallbackDriver struct {
	backends []protocol.BackendInfo
	calls    []string
}

func (f *fakeFallbackDriver) Backends(context.Context) []protocol.BackendInfo { return f.backends }
func (f *fakeFallbackDriver) ActiveBackend(_ context.Context, req string) *protocol.BackendRef {
	for _, b := range f.backends {
		if b.Available && (req == "" || b.ID == req) {
			return &protocol.BackendRef{ID: b.ID, Name: b.Name, OnDevice: b.OnDevice}
		}
	}
	return nil
}
func (f *fakeFallbackDriver) Translate(_ context.Context, req meronpan.TranslateRequest, _ meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	id := req.Backend
	if id == "" {
		if ref := f.ActiveBackend(context.Background(), ""); ref != nil {
			id = ref.ID
		}
	}
	f.calls = append(f.calls, id)
	return meronpan.TranslateResult{Text: "AGENT(" + id + "):" + req.Text, SourceLanguage: "ja", Backend: id}, nil
}
func (f *fakeFallbackDriver) Close() error { return nil }

func TestCompositeDriverSelectionOrder(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "bergamot-translator.wasm"), []byte("w"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "fasttext_wasm.wasm"), []byte("f"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "runtime-meta.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)
	verDir := filepath.Join(store.RootDir(), "pairs", "fr-en", "ddd1111111111111")
	_ = os.MkdirAll(verDir, 0o700)
	_ = os.WriteFile(filepath.Join(verDir, "model.bin"), []byte("m"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "lex.bin"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "vocab.spm"), []byte("v"), 0o600)
	_ = os.WriteFile(filepath.Join(verDir, "meta.json"), []byte(`{"pairKey":"fr-en","sourceLanguage":"fr","targetLanguage":"en","architecture":"base-memory","uncompressedHash":"ddd1111111111111","sizeBytes":3}`), 0o600)

	var eng *Engine
	eng = NewEngine(EngineOptions{
		Store: store,
		Emit: func(name string, data any) {
			if name != "bergamot.job" {
				return
			}
			job := data.(JobRequest)
			go func() {
				if job.Type == "detect" {
					lang := "fr"
					if strings.Contains(job.Text, "日本語") {
						lang = "ja"
					}
					eng.CompleteJob(JobReply{JobID: job.JobID, SourceLanguage: lang, Confidence: 0.99})
					return
				}
				eng.CompleteJob(JobReply{JobID: job.JobID, Segments: []string{"BERGAMOT:" + job.Segments[0]}})
			}()
		},
	})
	eng.SetWebViewStatus(true, "")
	defer func() { _ = eng.Close() }()

	fb := &fakeFallbackDriver{
		backends: []protocol.BackendInfo{
			{ID: "claude", Name: "Claude Code", Available: true, OnDevice: false},
			{ID: "codex", Name: "Codex", Available: true, OnDevice: false},
		},
	}

	userPref := ""
	drv := NewCompositeDriver(eng, fb, func() string { return userPref })

	// 1. No user default, Bergamot available, supported pair (fr->en):
	// ActiveBackend("") == bergamot and Translate uses bergamot.
	active := drv.ActiveBackend(t.Context(), "")
	if active == nil || active.ID != BackendID || !active.OnDevice {
		t.Fatalf("expected ActiveBackend bergamot (onDevice=true), got %+v", active)
	}
	res, err := drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	if err != nil || res.Backend != active.ID || res.Text != "BERGAMOT:Bonjour" {
		t.Fatalf("expected bergamot matching ActiveBackend, got %+v, err=%v", res, err)
	}

	// 2. Privacy invariant: automatic mode, Bergamot available, unsupported pair (ja->de)
	// MUST return ProblemUnsupportedLanguage and NEVER silently fall back to a cloud agent.
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de"}, nil)
	var probErr *meronpan.ProblemError
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemUnsupportedLanguage {
		t.Fatalf("expected ProblemUnsupportedLanguage (no silent cloud fallback), got %v", err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("cloud fallback agent must never be called when ActiveBackend is bergamot, got calls=%v", fb.calls)
	}

	// 3. Privacy invariant: user default="bergamot" when Bergamot is NOT ready ->
	// ActiveBackend("") == nil, Translate returns ProblemAgentNotFound, NEVER calls cloud agent.
	userPref = BackendID
	eng.SetWebViewStatus(false, "no SIMD")
	if ref := drv.ActiveBackend(t.Context(), ""); ref != nil {
		t.Fatalf("expected nil ActiveBackend when default bergamot is unavailable, got %+v", ref)
	}
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemAgentNotFound {
		t.Fatalf("expected ProblemAgentNotFound when default bergamot unavailable, got %v", err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("cloud fallback agent must never be called when default bergamot unavailable, got calls=%v", fb.calls)
	}

	// 4. Unavailable user default agent (codex unavailable, claude available) ->
	// ActiveBackend("") == nil, Translate returns ProblemAgentNotFound, NEVER silently picks claude.
	fb.backends[1].Available = false
	userPref = "codex"
	if ref := drv.ActiveBackend(t.Context(), ""); ref != nil {
		t.Fatalf("expected nil ActiveBackend when default codex is unavailable, got %+v", ref)
	}
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemAgentNotFound {
		t.Fatalf("expected ProblemAgentNotFound when default codex unavailable, got %v", err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("must not silently pick another agent when default codex unavailable, got calls=%v", fb.calls)
	}

	// 5. Available user default agent (codex) -> ActiveBackend == codex and Translate uses codex.
	fb.backends[1].Available = true
	eng.SetWebViewStatus(true, "")
	active = drv.ActiveBackend(t.Context(), "")
	if active == nil || active.ID != "codex" {
		t.Fatalf("ActiveBackend with user default codex = %+v", active)
	}
	res, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	if err != nil || res.Backend != active.ID {
		t.Fatalf("expected codex matching ActiveBackend, got %+v, err=%v", res, err)
	}

	// 6. No user default, Bergamot unavailable -> ActiveBackend == claude and Translate uses claude.
	userPref = ""
	eng.SetWebViewStatus(false, "no SIMD")
	active = drv.ActiveBackend(t.Context(), "")
	if active == nil || active.ID != "claude" {
		t.Fatalf("ActiveBackend when bergamot unavailable = %+v", active)
	}
	res, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	if err != nil || res.Backend != active.ID {
		t.Fatalf("expected claude matching ActiveBackend, got %+v, err=%v", res, err)
	}
}

type fakeArgosEngine struct {
	available   bool
	unsupported bool
	calls       int
}

func (f *fakeArgosEngine) Available() bool { return f.available }
func (f *fakeArgosEngine) UnavailableReason() string {
	if f.available {
		return ""
	}
	return "not installed"
}
func (f *fakeArgosEngine) Translate(_ context.Context, req meronpan.TranslateRequest, _ meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	f.calls++
	if f.unsupported {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemUnsupportedLanguage,
		}
	}
	return meronpan.TranslateResult{
		Text:           "ARGOS:" + req.Text,
		SourceLanguage: "ja",
		Backend:        ArgosBackendID,
	}, nil
}
func (f *fakeArgosEngine) Close() error { return nil }

func TestCompositeDriverArgosOnDeviceFallback(t *testing.T) {
	stateDir := t.TempDir()
	store := NewStore(StoreOptions{StateDir: stateDir})
	rtDir := filepath.Join(store.RootDir(), "runtime")
	_ = os.MkdirAll(rtDir, 0o700)
	_ = os.WriteFile(filepath.Join(rtDir, "bergamot-translator.wasm"), []byte("w"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "fasttext_wasm.wasm"), []byte("f"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "lid.176.ftz"), []byte("l"), 0o600)
	_ = os.WriteFile(filepath.Join(rtDir, "runtime-meta.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(store.RootDir(), "models.json"), []byte(sampleModelsFixture), 0o600)

	var eng *Engine
	eng = NewEngine(EngineOptions{
		Store: store,
		Emit: func(name string, data any) {
			if name != "bergamot.job" {
				return
			}
			job := data.(JobRequest)
			go func() {
				if job.Type == "detect" {
					eng.CompleteJob(JobReply{JobID: job.JobID, SourceLanguage: "ja", Confidence: 0.99})
					return
				}
				eng.CompleteJob(JobReply{JobID: job.JobID, Segments: []string{"BERGAMOT:" + job.Segments[0]}})
			}()
		},
	})
	eng.SetWebViewStatus(true, "")
	defer func() { _ = eng.Close() }()

	argosEng := &fakeArgosEngine{available: true}
	fb := &fakeFallbackDriver{
		backends: []protocol.BackendInfo{
			{ID: "claude", Name: "Claude Code", Available: true, OnDevice: false},
		},
	}

	userPref := ""
	drv := NewCompositeDriver(eng, fb, func() string { return userPref }).WithArgos(argosEng)

	// 1. Automatic mode: Bergamot returns unsupported_language (ja->de) and Argos is installed ->
	// falls back on-device to Argos, reports Backend="argos", NEVER calls cloud agent.
	res, err := drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de"}, nil)
	if err != nil || res.Backend != ArgosBackendID || res.Text != "ARGOS:日本語" {
		t.Fatalf("expected on-device argos fallback, got %+v err=%v", res, err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("cloud agent must never be called on on-device fallback, got %v", fb.calls)
	}

	// 2. Automatic mode: both Bergamot and Argos return unsupported_language ->
	// returns ProblemUnsupportedLanguage and NEVER calls cloud agent.
	argosEng.unsupported = true
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de"}, nil)
	var probErr *meronpan.ProblemError
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemUnsupportedLanguage {
		t.Fatalf("expected ProblemUnsupportedLanguage, got %v", err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("cloud agent must never be called when both on-device engines fail, got %v", fb.calls)
	}

	// 3. Explicit backend="bergamot" does NOT fall back to Argos.
	argosEng.unsupported = false
	beforeCalls := argosEng.calls
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de", Backend: BackendID}, nil)
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemUnsupportedLanguage {
		t.Fatalf("expected ProblemUnsupportedLanguage for explicit bergamot, got %v", err)
	}
	if argosEng.calls != beforeCalls {
		t.Fatalf("explicit bergamot must not fall back to argos")
	}

	// 4. User default="bergamot" does NOT fall back to Argos.
	userPref = BackendID
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de"}, nil)
	if !errors.As(err, &probErr) || probErr.Problem != protocol.ProblemUnsupportedLanguage {
		t.Fatalf("expected ProblemUnsupportedLanguage for user default bergamot, got %v", err)
	}
	if argosEng.calls != beforeCalls {
		t.Fatalf("user default bergamot must not fall back to argos")
	}

	// 5. User default="argos" uses Argos directly (and ActiveBackend reports argos, onDevice=true).
	userPref = ArgosBackendID
	active := drv.ActiveBackend(t.Context(), "")
	if active == nil || active.ID != ArgosBackendID || !active.OnDevice {
		t.Fatalf("expected ActiveBackend argos (onDevice=true), got %+v", active)
	}
	res, err = drv.Translate(t.Context(), meronpan.TranslateRequest{Text: "日本語", TargetLanguage: "de"}, nil)
	if err != nil || res.Backend != ArgosBackendID {
		t.Fatalf("expected argos result, got %+v err=%v", res, err)
	}
}

type fakeAppleEngine struct {
	available bool
	err       error
	calls     int
}

func (f *fakeAppleEngine) Available() bool { return f.available }
func (f *fakeAppleEngine) Translate(_ context.Context, req meronpan.TranslateRequest, _ meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	f.calls++
	if f.err != nil {
		return meronpan.TranslateResult{}, f.err
	}
	return meronpan.TranslateResult{
		Text:           "APPLE:" + req.Text,
		SourceLanguage: "en",
		Backend:        AppleBackendID,
	}, nil
}
func (f *fakeAppleEngine) Close() error { return nil }

func TestCompositeDriverAppleOptInAndNoFallback(t *testing.T) {
	fb := &fakeFallbackDriver{
		backends: []protocol.BackendInfo{
			{ID: "claude", Name: "Claude Code", Available: true, OnDevice: false},
		},
	}

	// 1. When unavailable, Apple is omitted from Backends() completely.
	appleEng := &fakeAppleEngine{available: false}
	userPref := ""
	drv := NewCompositeDriver(nil, fb, func() string { return userPref }).WithApple(appleEng)
	for _, b := range drv.Backends(t.Context()) {
		if b.ID == AppleBackendID {
			t.Fatalf("unavailable apple backend must be hidden from Backends(), got %+v", b)
		}
	}
	if active := drv.ActiveBackend(t.Context(), AppleBackendID); active != nil {
		t.Fatalf("expected nil ActiveBackend for unavailable apple, got %+v", active)
	}

	// 2. When available, Apple is listed in Backends(), but Automatic mode NEVER picks it.
	appleEng.available = true
	var foundApple bool
	for _, b := range drv.Backends(t.Context()) {
		if b.ID == AppleBackendID && b.Available && b.OnDevice {
			foundApple = true
		}
	}
	if !foundApple {
		t.Fatalf("expected available apple backend in Backends(): %+v", drv.Backends(t.Context()))
	}
	if active := drv.ActiveBackend(t.Context(), ""); active == nil || active.ID != "claude" {
		t.Fatalf("Automatic mode must not select apple, got %+v", active)
	}

	// 3. Explicit Backend="apple" translates via Apple and never falls back on error.
	res, err := drv.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "hello",
		TargetLanguage: "ja",
		Backend:        AppleBackendID,
	}, nil)
	if err != nil || res.Backend != AppleBackendID || res.Text != "APPLE:hello" {
		t.Fatalf("explicit apple translate got %+v err=%v", res, err)
	}

	appleEng.err = &meronpan.ProblemError{Problem: protocol.ProblemLanguageNotInstalled}
	_, err = drv.Translate(t.Context(), meronpan.TranslateRequest{
		Text:           "hello",
		TargetLanguage: "ja",
		Backend:        AppleBackendID,
	}, nil)
	prob, ok := meronpan.ProblemOf(err)
	if !ok || prob != protocol.ProblemLanguageNotInstalled {
		t.Fatalf("expected ProblemLanguageNotInstalled, got %v", err)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("apple failure must never fall back to cloud agent, got %v", fb.calls)
	}

	// 4. User default="apple" selects Apple when available, returns nil when unavailable.
	userPref = AppleBackendID
	if active := drv.ActiveBackend(t.Context(), ""); active == nil || active.ID != AppleBackendID {
		t.Fatalf("expected user default apple, got %+v", active)
	}
	appleEng.available = false
	if active := drv.ActiveBackend(t.Context(), ""); active != nil {
		t.Fatalf("unavailable user default apple must not fall back, got %+v", active)
	}
}
