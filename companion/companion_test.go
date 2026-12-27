package companion

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nonbili/meronpan/bergamot"
	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
)

type fakeEngine struct {
	ready        bool
	languagesErr error
	translate    func(ctx context.Context, req server.TranslateRequest) (server.TranslateResult, error)
}

func (f *fakeEngine) TargetLanguages(context.Context) ([]string, error) {
	return []string{"de", "en"}, f.languagesErr
}

func (f *fakeEngine) CheckTranslation(_ context.Context, _, _, _ string) bergamot.CheckResult {
	return bergamot.CheckResult{Ready: f.ready, SourceLanguage: "fr", TotalBytes: 42}
}

func (f *fakeEngine) Translate(ctx context.Context, req server.TranslateRequest, _ server.ProgressFunc) (server.TranslateResult, error) {
	return f.translate(ctx, req)
}

func handle(t *testing.T, s *Service, method string, req map[string]string) map[string]any {
	t.Helper()
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(s.Handle(method, payload, false), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHandle(t *testing.T) {
	engine := &fakeEngine{translate: func(_ context.Context, req server.TranslateRequest) (server.TranslateResult, error) {
		if len(req.Segments) != 2 || req.TargetLanguage != "de" || req.SourceLanguage != "en" {
			t.Errorf("unexpected request %+v", req)
		}
		return server.TranslateResult{Text: "Hallo 👋", SourceLanguage: "en", Backend: "bergamot"}, nil
	}}
	s := NewService(func() Engine { return engine })

	if got := handle(t, s, MethodLanguages, nil)["tags"].([]any); len(got) != 2 {
		t.Errorf("languages = %v", got)
	}
	if got := handle(t, s, MethodCheck, map[string]string{"text": "Salut", "targetLanguage": "de"}); got["ready"] != false || got["totalBytes"] != 42.0 {
		t.Errorf("check = %v", got)
	}
	got := handle(t, s, MethodTranslate, map[string]string{"text": "Hi.\nBye.", "targetLanguage": "de", "sourceLanguage": "en"})
	if got["text"] != "Hallo 👋" || got["problem"] != nil {
		t.Errorf("translate = %v", got)
	}
}

func TestHandleProblems(t *testing.T) {
	engine := &fakeEngine{
		languagesErr: &server.ProblemError{Problem: protocol.ProblemOffline},
		translate: func(context.Context, server.TranslateRequest) (server.TranslateResult, error) {
			return server.TranslateResult{}, &server.ProblemError{Problem: protocol.ProblemUnsupportedLanguage}
		},
	}
	s := NewService(func() Engine { return engine })
	for _, tc := range []struct {
		method string
		req    map[string]string
		want   protocol.Problem
	}{
		{MethodLanguages, nil, protocol.ProblemOffline},
		{MethodTranslate, map[string]string{"text": "Hi", "targetLanguage": "xx"}, protocol.ProblemUnsupportedLanguage},
		{MethodTranslate, map[string]string{"text": "Hi"}, protocol.ProblemFailed},
		{MethodTranslate, map[string]string{"text": strings.Repeat("a", maxInputBytes+1), "targetLanguage": "de"}, protocol.ProblemTooLong},
		{"unknown", nil, protocol.ProblemFailed},
	} {
		if got := handle(t, s, tc.method, tc.req)["problem"]; got != string(tc.want) {
			t.Errorf("%s: problem = %v, want %s", tc.method, got, tc.want)
		}
	}
}

func TestCancel(t *testing.T) {
	for name, cancel := range map[string]func(s *Service){
		"by id": func(s *Service) { s.Handle(MethodCancel, []byte(`{"requestId":"1"}`), false) },
		"all":   func(s *Service) { s.CancelAll() },
	} {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{})
			engine := &fakeEngine{translate: func(ctx context.Context, _ server.TranslateRequest) (server.TranslateResult, error) {
				close(started)
				<-ctx.Done()
				return server.TranslateResult{}, ctx.Err()
			}}
			s := NewService(func() Engine { return engine })
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.Handle(MethodTranslate, []byte(`{"requestId":"1","text":"Hi","targetLanguage":"de"}`), false)
			}()
			<-started
			cancel(s)
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("request was not cancelled")
			}
		})
	}
}

func TestCancelBeforeRequest(t *testing.T) {
	calls := 0
	engine := &fakeEngine{translate: func(context.Context, server.TranslateRequest) (server.TranslateResult, error) {
		calls++
		return server.TranslateResult{Text: "Hallo"}, nil
	}}
	s := NewService(func() Engine { return engine })
	req := func(id string) map[string]string {
		return map[string]string{"requestId": id, "text": "Hi", "targetLanguage": "de"}
	}
	for i := range maxEarlyCancels {
		s.Handle(MethodCancel, fmt.Appendf(nil, `{"requestId":"old-%d"}`, i), false)
	}
	s.Handle(MethodCancel, []byte(`{"requestId":"1"}`), false)
	if len(s.earlyCancels) != maxEarlyCancels {
		t.Errorf("kept %d early cancels", len(s.earlyCancels))
	}
	if got := handle(t, s, MethodTranslate, req("1")); got["text"] != nil || calls != 0 {
		t.Errorf("cancelled request ran: %v", got)
	}
	if got := handle(t, s, MethodTranslate, req("2")); got["text"] != "Hallo" {
		t.Errorf("other request = %v", got)
	}
}

func TestMeteredDownloadNeedsPermission(t *testing.T) {
	const ask = `{"text":"Hi","targetLanguage":"de"}`
	const allow = `{"text":"Hi","targetLanguage":"de","allowMeteredDownload":true}`
	for _, tc := range []struct {
		name           string
		ready, metered bool
		payload        string
		refused        bool
	}{
		{"missing model on metered network", false, true, ask, true},
		{"allowed by the caller", false, true, allow, false},
		{"model already downloaded", true, true, ask, false},
		{"unmetered network", false, false, ask, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			engine := &fakeEngine{ready: tc.ready, translate: func(context.Context, server.TranslateRequest) (server.TranslateResult, error) {
				ran = true
				return server.TranslateResult{Text: "Hallo"}, nil
			}}
			reply := string(NewService(func() Engine { return engine }).Handle(MethodTranslate, []byte(tc.payload), tc.metered))
			if refused := strings.Contains(reply, `"problem":"metered_download"`); refused != tc.refused || ran == tc.refused {
				t.Errorf("reply = %s, ran = %v", reply, ran)
			}
		})
	}
}
