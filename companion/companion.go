// Package companion answers translation requests from other apps on platforms
// where they call Meronpan directly instead of over MCP (Android, through a
// bound service that any app can use). Requests and replies are JSON; results
// reuse the MCP protocol types, and a failed request has a "problem" code.
package companion

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
	"github.com/nonbili/meronpan/textseg"
)

// Methods a client can call.
const (
	MethodLanguages = "languages"
	MethodCheck     = "check"
	MethodTranslate = "translate"
	MethodCancel    = "cancel"
)

// maxInputBytes keeps a request and its reply inside one Binder transaction.
const maxInputBytes = 256 * 1024

// maxEarlyCancels bounds the cancels kept for requests that have not arrived.
const maxEarlyCancels = 32

// Engine is the on-device engine requests run on.
type Engine interface {
	TargetLanguages(ctx context.Context) ([]string, error)
	CheckTranslation(ctx context.Context, text, targetLang, knownSourceLang string) bergamot.CheckResult
	Translate(ctx context.Context, req server.TranslateRequest, onProgress server.ProgressFunc) (server.TranslateResult, error)
}

type request struct {
	RequestID      string `json:"requestId"`
	Text           string `json:"text"`
	TargetLanguage string `json:"targetLanguage"`
	SourceLanguage string `json:"sourceLanguage"`
	// AllowMeteredDownload lets a translation download a model over a metered
	// network. Callers should ask their user first.
	AllowMeteredDownload bool `json:"allowMeteredDownload"`
}

type languagesReply struct {
	Tags    []string         `json:"tags"`
	Problem protocol.Problem `json:"problem,omitempty"`
}

type problemReply struct {
	Problem protocol.Problem `json:"problem,omitempty"`
}

type call struct{ cancel context.CancelFunc }

// Service runs client requests and tracks them so they can be cancelled.
type Service struct {
	engine func() Engine

	mu    sync.Mutex
	calls map[*call]string
	// Requests and cancels arrive on different threads, so a cancel can come
	// first. These are the ids of the latest ones that found nothing to stop.
	earlyCancels []string
}

// NewService returns a Service that asks engine for the engine of each request.
func NewService(engine func() Engine) *Service {
	return &Service{engine: engine, calls: make(map[*call]string)}
}

// Handle runs one request to completion and returns its JSON reply. metered
// says whether the device is on a metered network.
func (s *Service) Handle(method string, payload []byte, metered bool) []byte {
	var req request
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &req); err != nil {
			return encode(problemReply{Problem: protocol.ProblemFailed})
		}
	}
	if method == MethodCancel {
		s.cancel(req.RequestID)
		return encode(problemReply{})
	}

	ctx, done := s.begin(req.RequestID)
	defer done()
	if ctx.Err() != nil {
		return encode(problemReply{Problem: protocol.ProblemFailed})
	}
	engine := s.engine()
	target := strings.TrimSpace(req.TargetLanguage)
	source := strings.TrimSpace(req.SourceLanguage)

	switch method {
	case MethodLanguages:
		tags, err := engine.TargetLanguages(ctx)
		if err != nil {
			return encode(languagesReply{Tags: []string{}, Problem: problemOf(err)})
		}
		return encode(languagesReply{Tags: tags})
	case MethodCheck, MethodTranslate:
		if strings.TrimSpace(req.Text) == "" || target == "" {
			return encode(problemReply{Problem: protocol.ProblemFailed})
		}
		if len(req.Text) > maxInputBytes {
			return encode(problemReply{Problem: protocol.ProblemTooLong})
		}
		if method == MethodCheck {
			return encode(engine.CheckTranslation(ctx, req.Text, target, source))
		}
		if metered && !req.AllowMeteredDownload {
			check := engine.CheckTranslation(ctx, req.Text, target, source)
			if !check.Ready && check.Problem == "" {
				return encode(problemReply{Problem: protocol.ProblemMeteredDownload})
			}
		}
		res, err := engine.Translate(ctx, server.TranslateRequest{
			Text:           req.Text,
			TargetLanguage: target,
			SourceLanguage: source,
			Segments:       textseg.MailTranslationSegments(req.Text),
		}, nil)
		if err != nil {
			return encode(problemReply{Problem: problemOf(err)})
		}
		return encode(protocol.TranslateTextOutput{
			Text:           res.Text,
			SourceLanguage: res.SourceLanguage,
			Backend:        res.Backend,
		})
	}
	return encode(problemReply{Problem: protocol.ProblemFailed})
}

// CancelAll stops every running request, once no client is left to read them.
func (s *Service) CancelAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.calls {
		c.cancel()
	}
}

func (s *Service) begin(requestID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &call{cancel: cancel}
	s.mu.Lock()
	s.calls[c] = requestID
	if i := slices.Index(s.earlyCancels, requestID); i >= 0 {
		s.earlyCancels = slices.Delete(s.earlyCancels, i, i+1)
		cancel()
	}
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.calls, c)
		s.mu.Unlock()
	}
}

func (s *Service) cancel(requestID string) {
	if requestID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	for c, id := range s.calls {
		if id == requestID {
			c.cancel()
			found = true
		}
	}
	if found {
		return
	}
	if len(s.earlyCancels) == maxEarlyCancels {
		s.earlyCancels = slices.Delete(s.earlyCancels, 0, 1)
	}
	s.earlyCancels = append(s.earlyCancels, requestID)
}

func problemOf(err error) protocol.Problem {
	if problem, ok := server.ProblemOf(err); ok {
		return problem
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return protocol.ProblemTimeout
	}
	return protocol.ProblemFailed
}

func encode(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"problem":"failed"}`)
	}
	return raw
}
