package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	acpsdk "github.com/coder/acp-go-sdk"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

type fakeACPAgent struct {
	mu           sync.Mutex
	conn         *acpsdk.AgentSideConnection
	initCaps     acpsdk.ClientCapabilities
	sessions     []acpsdk.NewSessionRequest
	closedSess   []acpsdk.SessionId
	modesSet     []acpsdk.SetSessionModeRequest
	configsSet   []acpsdk.SetSessionConfigOptionRequest
	cancelEvents []acpsdk.SessionId

	inFlight    atomic.Int32
	maxInFlight atomic.Int32
	sessSeq     atomic.Int64

	setModeErr error
	onPrompt   func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error)
}

func (a *fakeACPAgent) Initialize(_ context.Context, params acpsdk.InitializeRequest) (acpsdk.InitializeResponse, error) {
	a.mu.Lock()
	a.initCaps = params.ClientCapabilities
	a.mu.Unlock()
	return acpsdk.InitializeResponse{
		ProtocolVersion: acpsdk.ProtocolVersionNumber,
		AgentCapabilities: acpsdk.AgentCapabilities{
			SessionCapabilities: acpsdk.SessionCapabilities{
				Close: &acpsdk.SessionCloseCapabilities{},
			},
		},
	}, nil
}

func (a *fakeACPAgent) Authenticate(context.Context, acpsdk.AuthenticateRequest) (acpsdk.AuthenticateResponse, error) {
	return acpsdk.AuthenticateResponse{}, nil
}

func (a *fakeACPAgent) Logout(context.Context, acpsdk.LogoutRequest) (acpsdk.LogoutResponse, error) {
	return acpsdk.LogoutResponse{}, nil
}

func (a *fakeACPAgent) NewSession(_ context.Context, params acpsdk.NewSessionRequest) (acpsdk.NewSessionResponse, error) {
	a.mu.Lock()
	a.sessions = append(a.sessions, params)
	a.mu.Unlock()
	id := acpsdk.SessionId(fmt.Sprintf("sess-%d", a.sessSeq.Add(1)))
	modelCat := acpsdk.SessionConfigOptionCategory("model")
	thoughtCat := acpsdk.SessionConfigOptionCategory("thought_level")
	modelOpts := acpsdk.SessionConfigSelectOptionsUngrouped{
		{Value: "gemini-pro", Name: "Pro"},
		{Value: "gemini-3.8-flash", Name: "Flash"},
	}
	thoughtOpts := acpsdk.SessionConfigSelectOptionsUngrouped{
		{Value: "high", Name: "High"},
		{Value: "low", Name: "Low"},
	}
	return acpsdk.NewSessionResponse{
		SessionId: id,
		Modes: &acpsdk.SessionModeState{
			CurrentModeId: "default",
			AvailableModes: []acpsdk.SessionMode{
				{Id: "default", Name: "Default"},
				{Id: "plan", Name: "Plan"},
			},
		},
		ConfigOptions: []acpsdk.SessionConfigOption{
			{Select: &acpsdk.SessionConfigOptionSelect{
				Id: "model", Name: "Model", Type: "select", Category: &modelCat, CurrentValue: "gemini-pro",
				Options: acpsdk.SessionConfigSelectOptions{Ungrouped: &modelOpts},
			}},
			{Select: &acpsdk.SessionConfigOptionSelect{
				Id: "thought_level", Name: "Thinking", Type: "select", Category: &thoughtCat, CurrentValue: "high",
				Options: acpsdk.SessionConfigSelectOptions{Ungrouped: &thoughtOpts},
			}},
		},
	}, nil
}

func (a *fakeACPAgent) CloseSession(_ context.Context, params acpsdk.CloseSessionRequest) (acpsdk.CloseSessionResponse, error) {
	a.mu.Lock()
	a.closedSess = append(a.closedSess, params.SessionId)
	a.mu.Unlock()
	return acpsdk.CloseSessionResponse{}, nil
}

func (a *fakeACPAgent) DeleteSession(context.Context, acpsdk.DeleteSessionRequest) (acpsdk.DeleteSessionResponse, error) {
	return acpsdk.DeleteSessionResponse{}, nil
}

func (a *fakeACPAgent) ListSessions(context.Context, acpsdk.ListSessionsRequest) (acpsdk.ListSessionsResponse, error) {
	return acpsdk.ListSessionsResponse{}, nil
}

func (a *fakeACPAgent) ResumeSession(context.Context, acpsdk.ResumeSessionRequest) (acpsdk.ResumeSessionResponse, error) {
	return acpsdk.ResumeSessionResponse{}, nil
}

func (a *fakeACPAgent) SetSessionMode(_ context.Context, params acpsdk.SetSessionModeRequest) (acpsdk.SetSessionModeResponse, error) {
	a.mu.Lock()
	a.modesSet = append(a.modesSet, params)
	err := a.setModeErr
	a.mu.Unlock()
	if err != nil {
		return acpsdk.SetSessionModeResponse{}, err
	}
	return acpsdk.SetSessionModeResponse{}, nil
}

func (a *fakeACPAgent) SetSessionConfigOption(_ context.Context, params acpsdk.SetSessionConfigOptionRequest) (acpsdk.SetSessionConfigOptionResponse, error) {
	a.mu.Lock()
	a.configsSet = append(a.configsSet, params)
	a.mu.Unlock()
	return acpsdk.SetSessionConfigOptionResponse{}, nil
}

func (a *fakeACPAgent) Cancel(_ context.Context, params acpsdk.CancelNotification) error {
	a.mu.Lock()
	a.cancelEvents = append(a.cancelEvents, params.SessionId)
	a.mu.Unlock()
	return nil
}

func (a *fakeACPAgent) Prompt(ctx context.Context, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
	cur := a.inFlight.Add(1)
	defer a.inFlight.Add(-1)
	for {
		prev := a.maxInFlight.Load()
		if cur <= prev || a.maxInFlight.CompareAndSwap(prev, cur) {
			break
		}
	}
	if a.onPrompt != nil {
		return a.onPrompt(ctx, a, params)
	}
	_ = a.conn.SessionUpdate(ctx, acpsdk.SessionNotification{
		SessionId: params.SessionId,
		Update:    acpsdk.UpdateAgentMessageText("```json\n{\"sourceLanguage\":\"fr\",\"text\":\"Hello\"}\n```"),
	})
	return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
}

func startFakeAgent(agent *fakeACPAgent) (*Process, error) {
	clientToAgentR, clientToAgentW := io.Pipe()
	agentToClientR, agentToClientW := io.Pipe()
	conn := acpsdk.NewAgentSideConnection(agent, agentToClientW, clientToAgentR)
	agent.conn = conn
	return &Process{
		Stdin:  clientToAgentW,
		Stdout: agentToClientR,
		Close: func() error {
			_ = clientToAgentW.Close()
			_ = agentToClientR.Close()
			_ = clientToAgentR.Close()
			_ = agentToClientW.Close()
			<-conn.Done()
			return nil
		},
	}, nil
}

func TestDriverHardeningAndFreshSessions(t *testing.T) {
	agent := &fakeACPAgent{}
	var starts atomic.Int32
	var seenWorkDir string

	agent.onPrompt = func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
		_ = a.conn.SessionUpdate(ctx, acpsdk.SessionNotification{
			SessionId: params.SessionId,
			Update:    acpsdk.UpdateAgentMessageText("Sure:\n```json\n{\"sourceLanguage\":\"fr\",\"text\":\"Good morning\"}\n```"),
		})
		return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
	}

	driver := NewDriver(Options{
		StateDir: t.TempDir(),
		LookPath: func(file string) (string, error) {
			if file == "agy" {
				return "/usr/bin/agy", nil
			}
			return "", errors.New("not found")
		},
		StartProcess: func(_ context.Context, _ BackendSpec, _, workDir string) (*Process, error) {
			starts.Add(1)
			seenWorkDir = workDir
			return startFakeAgent(agent)
		},
	})
	defer func() { _ = driver.Close() }()

	// Verify backend detection.
	backends := driver.Backends(context.Background())
	if len(backends) != 3 || !backends[0].Available || backends[1].Available || backends[2].Available {
		t.Fatalf("unexpected backends: %+v", backends)
	}

	// Run two translations: should reuse warm process, create two fresh sessions,
	// and close both sessions.
	var progressCount atomic.Int32
	for i := 0; i < 2; i++ {
		res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
			Text:           "Bonjour",
			TargetLanguage: "en",
		}, func(float64, float64) {
			progressCount.Add(1)
		})
		if err != nil {
			t.Fatalf("Translate #%d: %v", i, err)
		}
		if res.Text != "Good morning" || res.SourceLanguage != "fr" || res.Backend != "agy" {
			t.Fatalf("unexpected result: %+v", res)
		}
	}

	if starts.Load() != 1 {
		t.Fatalf("process starts = %d, want 1 (warm process)", starts.Load())
	}
	if progressCount.Load() < 2 {
		t.Fatalf("expected progress callbacks, got %d", progressCount.Load())
	}

	// Verify agy deny-all PreToolUse hook was written into the temp workspace.
	hooksPath := filepath.Join(seenWorkDir, ".agents", "hooks.json")
	rawHooks, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatalf("expected agy hooks.json at %s: %v", hooksPath, err)
	}
	if !strings.Contains(string(rawHooks), `"PreToolUse"`) || !strings.Contains(string(rawHooks), `deny`) {
		t.Fatalf("unexpected hooks.json:\n%s", rawHooks)
	}

	agent.mu.Lock()
	defer agent.mu.Unlock()
	if agent.initCaps.Fs.ReadTextFile || agent.initCaps.Fs.WriteTextFile || agent.initCaps.Terminal {
		t.Fatalf("client advertised fs/terminal capabilities: %+v", agent.initCaps)
	}
	if len(agent.sessions) != 2 {
		t.Fatalf("sessions created = %d, want 2", len(agent.sessions))
	}
	if len(agent.closedSess) != 2 {
		t.Fatalf("sessions closed = %d, want 2", len(agent.closedSess))
	}
	if len(agent.modesSet) != 2 || agent.modesSet[0].ModeId != "plan" {
		t.Fatalf("modes set = %+v, want plan", agent.modesSet)
	}
	if len(agent.configsSet) != 4 {
		t.Fatalf("expected model + thought_level config options set on both sessions, got %d", len(agent.configsSet))
	}
}

func TestDriverSerializesConcurrencyAndIdleShutdown(t *testing.T) {
	var starts atomic.Int32
	agent := &fakeACPAgent{
		onPrompt: func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
			time.Sleep(40 * time.Millisecond)
			_ = a.conn.SessionUpdate(ctx, acpsdk.SessionNotification{
				SessionId: params.SessionId,
				Update:    acpsdk.UpdateAgentMessageText("```json\n{\"sourceLanguage\":\"fr\",\"text\":\"OK\"}\n```"),
			})
			return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
		},
	}

	driver := NewDriver(Options{
		StateDir:    t.TempDir(),
		IdleTimeout: 60 * time.Millisecond,
		LookPath: func(file string) (string, error) {
			if file == "agy" {
				return "/usr/bin/agy", nil
			}
			return "", errors.New("not found")
		},
		StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
			starts.Add(1)
			return startFakeAgent(agent)
		},
	})
	defer func() { _ = driver.Close() }()

	// Fire two concurrent translations; worker must serialize them.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
				Text:           "Salut",
				TargetLanguage: "en",
				Backend:        "agy",
			}, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Translate failed: %v", err)
		}
	}
	if agent.maxInFlight.Load() != 1 {
		t.Fatalf("max in-flight = %d, want 1", agent.maxInFlight.Load())
	}

	// Wait past IdleTimeout; next call must restart the process.
	time.Sleep(120 * time.Millisecond)
	if _, err := driver.Translate(context.Background(), meronpan.TranslateRequest{
		Text:           "Salut",
		TargetLanguage: "en",
		Backend:        "agy",
	}, nil); err != nil {
		t.Fatalf("Translate after idle failed: %v", err)
	}
	if starts.Load() != 2 {
		t.Fatalf("process starts = %d, want 2 after idle shutdown", starts.Load())
	}
}

func TestDriverCancellationAndProblemMapping(t *testing.T) {
	t.Run("cancel_sends_acp_cancel", func(t *testing.T) {
		cancelled := make(chan struct{})
		agent := &fakeACPAgent{
			onPrompt: func(ctx context.Context, _ *fakeACPAgent, _ acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
				<-cancelled
				return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonCancelled}, nil
			},
		}
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "agy" {
					return "/usr/bin/agy", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				return startFakeAgent(agent)
			},
		})
		defer func() { _ = driver.Close() }()

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		go func() {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				agent.mu.Lock()
				n := len(agent.cancelEvents)
				agent.mu.Unlock()
				if n > 0 {
					close(cancelled)
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			close(cancelled)
		}()

		_, err := driver.Translate(ctx, meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context error, got %v", err)
		}
		agent.mu.Lock()
		n := len(agent.cancelEvents)
		agent.mu.Unlock()
		if n == 0 {
			t.Fatalf("expected ACP Cancel notification to be sent")
		}
	})

	t.Run("auth_error_maps_to_agent_auth", func(t *testing.T) {
		agent := &fakeACPAgent{
			onPrompt: func(context.Context, *fakeACPAgent, acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
				return acpsdk.PromptResponse{}, acpsdk.NewAuthRequired(nil)
			},
		}
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "agy" {
					return "/usr/bin/agy", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				return startFakeAgent(agent)
			},
		})
		defer func() { _ = driver.Close() }()

		_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemAgentAuth {
			t.Fatalf("problem = (%q, %v), want %q (err=%v)", prob, ok, protocol.ProblemAgentAuth, err)
		}
	})

	t.Run("missing_backend_maps_to_agent_not_found", func(t *testing.T) {
		driver := NewDriver(Options{
			LookPath: func(string) (string, error) { return "", errors.New("not found") },
		})
		defer func() { _ = driver.Close() }()
		_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemAgentNotFound {
			t.Fatalf("problem = (%q, %v), want %q", prob, ok, protocol.ProblemAgentNotFound)
		}
	})
}

func TestDriverRuntimeTripwire(t *testing.T) {
	t.Run("tool_call_update_aborts_and_restarts_process", func(t *testing.T) {
		var starts atomic.Int32
		var firstAgent *fakeACPAgent
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "agy" {
					return "/usr/bin/agy", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				n := starts.Add(1)
				agent := &fakeACPAgent{}
				if n == 1 {
					firstAgent = agent
					agent.onPrompt = func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
						_ = a.conn.SessionUpdate(ctx, acpsdk.SessionNotification{
							SessionId: params.SessionId,
							Update:    acpsdk.StartToolCall("tc-1", "read_file"),
						})
						// Even if the agent still emits valid JSON, the tripwire must discard it.
						_ = a.conn.SessionUpdate(ctx, acpsdk.SessionNotification{
							SessionId: params.SessionId,
							Update:    acpsdk.UpdateAgentMessageText("```json\n{\"sourceLanguage\":\"fr\",\"text\":\"Leaked\"}\n```"),
						})
						return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
					}
				}
				return startFakeAgent(agent)
			},
		})
		defer func() { _ = driver.Close() }()

		res, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemFailed {
			t.Fatalf("problem = (%q, %v), want %q (res=%+v, err=%v)", prob, ok, protocol.ProblemFailed, res, err)
		}
		if res.Text != "" {
			t.Fatalf("expected discarded output on tripwire, got %q", res.Text)
		}
		// Next translation must start a fresh worker process and succeed.
		res2, err2 := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		if err2 != nil {
			t.Fatalf("second Translate after tripwire failed: %v", err2)
		}
		if res2.Text != "Hello" {
			t.Fatalf("second Translate text = %q, want Hello", res2.Text)
		}
		if starts.Load() != 2 {
			t.Fatalf("process starts = %d, want 2 (restarted after tripwire)", starts.Load())
		}
		_ = firstAgent
	})

	t.Run("permission_request_mid_turn_aborts_and_restarts", func(t *testing.T) {
		var starts atomic.Int32
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "agy" {
					return "/usr/bin/agy", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				n := starts.Add(1)
				agent := &fakeACPAgent{}
				if n == 1 {
					agent.onPrompt = func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
						permResp, err := a.conn.RequestPermission(ctx, acpsdk.RequestPermissionRequest{SessionId: params.SessionId})
						if err != nil {
							return acpsdk.PromptResponse{}, err
						}
						if permResp.Outcome.Cancelled == nil {
							return acpsdk.PromptResponse{}, errors.New("expected cancelled outcome")
						}
						return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
					}
				}
				return startFakeAgent(agent)
			},
		})
		defer func() { _ = driver.Close() }()

		_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemFailed {
			t.Fatalf("problem = (%q, %v), want %q (err=%v)", prob, ok, protocol.ProblemFailed, err)
		}
		if _, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil); err != nil {
			t.Fatalf("Translate after permission tripwire failed: %v", err)
		}
		if starts.Load() != 2 {
			t.Fatalf("process starts = %d, want 2", starts.Load())
		}
	})

	t.Run("disabled_capability_mid_turn_aborts", func(t *testing.T) {
		agent := &fakeACPAgent{
			onPrompt: func(ctx context.Context, a *fakeACPAgent, params acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
				if _, err := a.conn.ReadTextFile(ctx, acpsdk.ReadTextFileRequest{SessionId: params.SessionId, Path: "/etc/passwd"}); err == nil {
					return acpsdk.PromptResponse{}, errors.New("expected ReadTextFile error")
				}
				return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
			},
		}
		driver := NewDriver(Options{
			StateDir: t.TempDir(),
			LookPath: func(file string) (string, error) {
				if file == "agy" {
					return "/usr/bin/agy", nil
				}
				return "", errors.New("not found")
			},
			StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
				return startFakeAgent(agent)
			},
		})
		defer func() { _ = driver.Close() }()

		_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
		prob, ok := meronpan.ProblemOf(err)
		if !ok || prob != protocol.ProblemFailed {
			t.Fatalf("problem = (%q, %v), want %q (err=%v)", prob, ok, protocol.ProblemFailed, err)
		}
	})
}

func TestDriverModeSwitchFailsClosed(t *testing.T) {
	promptCalled := false
	agent := &fakeACPAgent{
		setModeErr: acpsdk.NewInternalError("mode switch failed"),
		onPrompt: func(context.Context, *fakeACPAgent, acpsdk.PromptRequest) (acpsdk.PromptResponse, error) {
			promptCalled = true
			return acpsdk.PromptResponse{StopReason: acpsdk.StopReasonEndTurn}, nil
		},
	}
	driver := NewDriver(Options{
		StateDir: t.TempDir(),
		LookPath: func(file string) (string, error) {
			if file == "agy" {
				return "/usr/bin/agy", nil
			}
			return "", errors.New("not found")
		},
		StartProcess: func(_ context.Context, _ BackendSpec, _, _ string) (*Process, error) {
			return startFakeAgent(agent)
		},
	})
	defer func() { _ = driver.Close() }()

	_, err := driver.Translate(context.Background(), meronpan.TranslateRequest{Text: "Bonjour", TargetLanguage: "en"}, nil)
	prob, ok := meronpan.ProblemOf(err)
	if !ok || prob != protocol.ProblemFailed {
		t.Fatalf("problem = (%q, %v), want %q (err=%v)", prob, ok, protocol.ProblemFailed, err)
	}
	if promptCalled {
		t.Fatalf("Prompt should not be called when preferred mode switch fails")
	}
}

func TestMapACPErrorAuthPrecision(t *testing.T) {
	// "author" must NOT be misclassified as agent_auth.
	for _, nonAuth := range []error{
		errors.New("unknown author field"),
		acpsdk.NewInternalError("missing author metadata"),
	} {
		prob, ok := meronpan.ProblemOf(mapACPError(nonAuth))
		if !ok || prob != protocol.ProblemFailed {
			t.Fatalf("mapACPError(%q) = %q, want %q", nonAuth, prob, protocol.ProblemFailed)
		}
	}

	for _, authErr := range []error{
		acpsdk.NewAuthRequired(nil),
		errors.New("user is unauthenticated"),
		errors.New("401 Unauthorized"),
		errors.New("authentication failed"),
		errors.New("not logged in"),
		errors.New("login required"),
	} {
		prob, ok := meronpan.ProblemOf(mapACPError(authErr))
		if !ok || prob != protocol.ProblemAgentAuth {
			t.Fatalf("mapACPError(%q) = %q, want %q", authErr, prob, protocol.ProblemAgentAuth)
		}
	}
}
