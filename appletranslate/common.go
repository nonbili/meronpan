package appletranslate

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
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

// PairStatus describes the installation state of an Apple Translation language pair.
type PairStatus string

const (
	PairStatusInstalled   PairStatus = "installed"
	PairStatusSupported   PairStatus = "supported"
	PairStatusUnsupported PairStatus = "unsupported"
)

// StatusResult reports the availability of a source/target pair on Apple Translation.
type StatusResult struct {
	Status         PairStatus `json:"status"`
	SourceLanguage string     `json:"sourceLanguage,omitempty"`
	TargetLanguage string     `json:"targetLanguage,omitempty"`
	Problem        string     `json:"problem,omitempty"`
}

type helperRequest struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	TargetID string   `json:"targetId,omitempty"`
	Text     string   `json:"text,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Source   string   `json:"source,omitempty"`
	Target   string   `json:"target,omitempty"`
}

type helperResponse struct {
	ID       string   `json:"id"`
	OK       bool     `json:"ok,omitempty"`
	Status   string   `json:"status,omitempty"`
	Segments []string `json:"segments,omitempty"`
	Source   string   `json:"source,omitempty"`
	Target   string   `json:"target,omitempty"`
	Error    string   `json:"error,omitempty"`
	Code     string   `json:"code,omitempty"`
}

// EngineOptions configures an Apple Translation Engine.
type EngineOptions struct {
	// HelperPath overrides the sidecar binary path (macOS desktop only).
	// When empty, Engine checks MERONPAN_APPLE_TRANSLATE_BIN and then looks for
	// HelperBinaryName next to os.Executable().
	HelperPath string
	// DetectLanguage is an optional source-language detector (e.g. Bergamot's
	// fastText LID). When nil, the Swift layer detects via NaturalLanguage.
	DetectLanguage   LanguageDetector
	IdleTimeout      time.Duration
	TranslateTimeout time.Duration
	// WorkerCommand overrides the command used to start the NDJSON helper (for tests).
	WorkerCommand func() (name string, args []string)
}

// parseMajorVersion extracts the leading integer from an OS product version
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

func translateWithTransport(
	ctx context.Context,
	req meronpan.TranslateRequest,
	detectLang LanguageDetector,
	onProgress meronpan.ProgressFunc,
	call func(context.Context, helperRequest) (helperResponse, error),
) (meronpan.TranslateResult, error) {
	srcLang := strings.TrimSpace(req.SourceLanguage)
	if srcLang == "" && detectLang != nil {
		detected, err := detectLang(ctx, req.Text)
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
	resp, err := call(ctx, helperRequest{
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
