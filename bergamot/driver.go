package bergamot

import (
	"context"
	"errors"
	"strings"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

const (
	// ArgosBackendID and ArgosBackendName match argos.BackendID / BackendName
	// (defined here to avoid a circular import between bergamot and argos).
	ArgosBackendID   = "argos"
	ArgosBackendName = "Argos Translate (on-device)"

	// AppleBackendID and AppleBackendName match appletranslate.BackendID / BackendName
	// (defined here to avoid a circular import between bergamot and appletranslate).
	AppleBackendID   = "apple"
	AppleBackendName = "Apple Translation (on-device)"
)

// OnDeviceEngine is implemented by secondary on-device engines (e.g. Argos,
// Apple Translation) that can be composed alongside Bergamot inside CompositeDriver.
type OnDeviceEngine interface {
	Available() bool
	Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error)
	Close() error
}

// CompositeDriver combines the on-device Bergamot engine, optional on-device
// Argos and Apple Translation engines, and fallback cloud agent driver
// (acp.Driver) behind a single server.Driver interface.
//
// Privacy invariant: on-device translation NEVER silently falls back to a cloud
// agent, and an unavailable user default NEVER silently picks another backend.
// In automatic mode (empty request.Backend and empty userDefault), Bergamot may
// fall back to Argos ONLY because both are on-device (OnDevice: true), and
// TranslateResult.Backend reports whichever on-device engine served the call.
// Apple Translation is strictly opt-in: it is only advertised when available
// (macOS 26+ with helper binary present), is never chosen automatically, and
// never falls back to or from any other engine.
type CompositeDriver struct {
	bergamot       *Engine
	argos          OnDeviceEngine
	apple          OnDeviceEngine
	fallback       meronpan.Driver
	defaultBackend func() string
}

// NewCompositeDriver constructs a single server.Driver exposing Bergamot,
// optional secondary on-device engines, and fallback agent backends.
func NewCompositeDriver(engine *Engine, fallback meronpan.Driver, defaultBackend func() string) *CompositeDriver {
	return &CompositeDriver{
		bergamot:       engine,
		fallback:       fallback,
		defaultBackend: defaultBackend,
	}
}

// WithArgos attaches the optional on-device Argos engine to CompositeDriver.
func (d *CompositeDriver) WithArgos(argosEngine OnDeviceEngine) *CompositeDriver {
	d.argos = argosEngine
	return d
}

// WithApple attaches the optional on-device Apple Translation engine to CompositeDriver.
func (d *CompositeDriver) WithApple(appleEngine OnDeviceEngine) *CompositeDriver {
	d.apple = appleEngine
	return d
}

func (d *CompositeDriver) bergamotRef() *protocol.BackendRef {
	return &protocol.BackendRef{
		ID:       BackendID,
		Name:     BackendName,
		OnDevice: true,
	}
}

func (d *CompositeDriver) argosRef() *protocol.BackendRef {
	return &protocol.BackendRef{
		ID:       ArgosBackendID,
		Name:     ArgosBackendName,
		OnDevice: true,
	}
}

func (d *CompositeDriver) appleRef() *protocol.BackendRef {
	return &protocol.BackendRef{
		ID:       AppleBackendID,
		Name:     AppleBackendName,
		OnDevice: true,
	}
}

func (d *CompositeDriver) userDefault() string {
	if d.defaultBackend == nil {
		return ""
	}
	return strings.TrimSpace(d.defaultBackend())
}

// Backends lists Bergamot, Argos, Apple Translation (only when available on
// macOS 26+ with helper binary present), followed by all fallback agents.
func (d *CompositeDriver) Backends(ctx context.Context) []protocol.BackendInfo {
	out := []protocol.BackendInfo{
		{
			ID:        BackendID,
			Name:      BackendName,
			Available: d.bergamot != nil && d.bergamot.Available(),
			OnDevice:  true,
		},
		{
			ID:        ArgosBackendID,
			Name:      ArgosBackendName,
			Available: d.argos != nil && d.argos.Available(),
			OnDevice:  true,
		},
	}
	if d.apple != nil && d.apple.Available() {
		out = append(out, protocol.BackendInfo{
			ID:        AppleBackendID,
			Name:      AppleBackendName,
			Available: true,
			OnDevice:  true,
		})
	}
	if d.fallback != nil {
		out = append(out, d.fallback.Backends(ctx)...)
	}
	return out
}

// ActiveBackend resolves the active backend for meron.capabilities and for
// routing Translate requests with empty Backend.
func (d *CompositeDriver) ActiveBackend(ctx context.Context, requested string) *protocol.BackendRef {
	req := strings.TrimSpace(requested)
	if req == BackendID {
		if d.bergamot != nil && d.bergamot.Available() {
			return d.bergamotRef()
		}
		return nil
	}
	if req == ArgosBackendID {
		if d.argos != nil && d.argos.Available() {
			return d.argosRef()
		}
		return nil
	}
	if req == AppleBackendID {
		if d.apple != nil && d.apple.Available() {
			return d.appleRef()
		}
		return nil
	}
	if req != "" {
		if d.fallback != nil {
			return d.fallback.ActiveBackend(ctx, req)
		}
		return nil
	}

	// If the user pinned a default backend, strictly honor it without falling
	// back to a different backend if it is unavailable.
	if pref := d.userDefault(); pref != "" {
		return d.ActiveBackend(ctx, pref)
	}
	if d.bergamot != nil && d.bergamot.Available() {
		return d.bergamotRef()
	}
	if d.argos != nil && d.argos.Available() {
		return d.argosRef()
	}
	if d.fallback != nil {
		return d.fallback.ActiveBackend(ctx, "")
	}
	return nil
}

// Translate routes translation strictly honoring the on-device privacy invariant.
// In automatic mode (empty request.Backend and empty user default), Bergamot
// may fall back to Argos on unsupported_language because both are on-device.
// Apple Translation never falls back to or from any other engine.
// It never silently falls back to a cloud agent.
func (d *CompositeDriver) Translate(ctx context.Context, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	requested := strings.TrimSpace(req.Backend)
	ref := d.ActiveBackend(ctx, requested)
	if ref == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	if ref.ID == BackendID {
		res, err := d.bergamot.Translate(ctx, req, onProgress)
		if err != nil && requested == "" && d.userDefault() == "" && d.argos != nil && d.argos.Available() {
			var probErr *meronpan.ProblemError
			if errors.As(err, &probErr) && probErr.Problem == protocol.ProblemUnsupportedLanguage {
				return d.argos.Translate(ctx, req, onProgress)
			}
		}
		return res, err
	}
	if ref.ID == ArgosBackendID {
		return d.argos.Translate(ctx, req, onProgress)
	}
	if ref.ID == AppleBackendID {
		return d.apple.Translate(ctx, req, onProgress)
	}
	if d.fallback == nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	explicitReq := req
	explicitReq.Backend = ref.ID
	return d.fallback.Translate(ctx, explicitReq, onProgress)
}

// HTML is intentionally limited to Bergamot; never fall back to an agent or
// a plain-text engine, even if the selected language pair is unsupported.
func (d *CompositeDriver) SupportsHTML(ctx context.Context, requested string) bool {
	ref := d.ActiveBackend(ctx, requested)
	return ref != nil && ref.ID == BackendID && ref.OnDevice && d.bergamot.SupportsHTML()
}

func (d *CompositeDriver) TranslateHTML(ctx context.Context, req meronpan.TranslateRequest, sourceText string, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	if req.Backend != BackendID || !d.SupportsHTML(ctx, req.Backend) {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentNotFound}
	}
	return d.bergamot.TranslateHTML(ctx, req, sourceText, onProgress)
}

// Close closes Bergamot, Argos, Apple Translation, and the fallback agent driver.
func (d *CompositeDriver) Close() error {
	var firstErr error
	if d.bergamot != nil {
		if err := d.bergamot.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if d.argos != nil {
		if err := d.argos.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if d.apple != nil {
		if err := d.apple.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if d.fallback != nil {
		if err := d.fallback.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
