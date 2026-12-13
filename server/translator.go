package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/textseg"
)

// ProgressFunc reports incremental translation progress to the MCP caller.
type ProgressFunc func(progress, total float64)

// TranslateRequest is passed to a Driver to translate plain text.
type TranslateRequest struct {
	Text string
	// Segments holds pre-computed lines from textseg.MailTranslationSegments(Text).
	// Populated by server.NewServer; drivers should read it via TranslationSegments.
	Segments       []string
	TargetLanguage string
	// SourceLanguage is optional; empty means detect.
	SourceLanguage string
	Backend        string
}

// TranslationSegments returns pre-computed Segments when present, falling back
// to textseg.MailTranslationSegments(r.Text) for callers that invoke a Driver
// directly without going through server.NewServer.
func (r TranslateRequest) TranslationSegments() []string {
	if len(r.Segments) > 0 {
		return r.Segments
	}
	return textseg.MailTranslationSegments(r.Text)
}

// TranslateResult is returned by a Driver on a successful translation.
type TranslateResult struct {
	Text           string
	SourceLanguage string
	Backend        string
}

// ProblemError wraps a structured protocol.Problem returned by a Driver.
type ProblemError struct {
	Problem protocol.Problem
	Err     error
}

func (e *ProblemError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Problem, e.Err)
	}
	return string(e.Problem)
}

func (e *ProblemError) Unwrap() error {
	return e.Err
}

// ProblemOf extracts a structured protocol.Problem from err, if present.
func ProblemOf(err error) (protocol.Problem, bool) {
	var pe *ProblemError
	if errors.As(err, &pe) && pe.Problem != "" {
		return pe.Problem, true
	}
	return "", false
}

// Driver performs backend detection and translation for the MCP server.
type Driver interface {
	Backends(ctx context.Context) []protocol.BackendInfo
	ActiveBackend(ctx context.Context, requested string) *protocol.BackendRef
	Translate(ctx context.Context, req TranslateRequest, onProgress ProgressFunc) (TranslateResult, error)
	Close() error
}

// HTMLDriver is an optional extension of Driver. Plain-text-only drivers and
// older clients are unchanged.
type HTMLDriver interface {
	SupportsHTML(ctx context.Context, requested string) bool
	TranslateHTML(ctx context.Context, req TranslateRequest, sourceText string, onProgress ProgressFunc) (TranslateResult, error)
}

type noopDriver struct{}

func (noopDriver) Backends(context.Context) []protocol.BackendInfo {
	return []protocol.BackendInfo{}
}

func (noopDriver) ActiveBackend(context.Context, string) *protocol.BackendRef {
	return nil
}

func (noopDriver) Translate(context.Context, TranslateRequest, ProgressFunc) (TranslateResult, error) {
	return TranslateResult{}, &ProblemError{Problem: protocol.ProblemAgentNotFound}
}

func (noopDriver) Close() error { return nil }
