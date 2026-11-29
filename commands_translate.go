package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/nonbili/meronpan/protocol"
)

func (a *App) handleTranslateCommand(command string, payload map[string]any) (any, error) {
	switch command {
	case "translate.backends":
		sess, err := a.ensureLocalMCPClient(a.baseContext())
		if err != nil {
			return nil, err
		}
		return callLocalTool[protocol.BackendsOutput](a.baseContext(), sess, protocol.ToolBackends, protocol.BackendsInput{}, "")

	case "translate.languages":
		sess, err := a.ensureLocalMCPClient(a.baseContext())
		if err != nil {
			return nil, err
		}
		return callLocalTool[protocol.LanguagesOutput](a.baseContext(), sess, protocol.ToolTranslateLanguages, protocol.LanguagesInput{}, "")

	case "translate.text":
		sess, err := a.ensureLocalMCPClient(a.baseContext())
		if err != nil {
			return nil, err
		}
		reqID, _ := payload["requestId"].(string)
		reqID = strings.TrimSpace(reqID)
		if reqID == "" {
			reqID = "gui-default"
		}
		text, _ := payload["text"].(string)
		target, _ := payload["targetLanguage"].(string)
		backend, _ := payload["backend"].(string)
		source, _ := payload["sourceLanguage"].(string)

		callCtx, cancel := context.WithCancel(a.baseContext())
		a.inFlightMu.Lock()
		if prev, ok := a.inFlight[reqID]; ok {
			prev()
		}
		a.inFlight[reqID] = cancel
		a.inFlightMu.Unlock()
		defer func() {
			cancel()
			a.inFlightMu.Lock()
			delete(a.inFlight, reqID)
			a.inFlightMu.Unlock()
		}()

		return callLocalTool[protocol.TranslateTextOutput](callCtx, sess, protocol.ToolTranslateText, protocol.TranslateTextInput{
			Text:           text,
			TargetLanguage: strings.TrimSpace(target),
			SourceLanguage: strings.TrimSpace(source),
			Backend:        strings.TrimSpace(backend),
		}, reqID)

	case "translate.cancel":
		reqID, _ := payload["requestId"].(string)
		reqID = strings.TrimSpace(reqID)
		if reqID != "" {
			a.inFlightMu.Lock()
			cancel, ok := a.inFlight[reqID]
			delete(a.inFlight, reqID)
			a.inFlightMu.Unlock()
			if ok {
				cancel()
			}
		}
		return map[string]any{"ok": true}, nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}
