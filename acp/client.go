package acp

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	acpsdk "github.com/coder/acp-go-sdk"
	meronpan "github.com/nonbili/meronpan/server"
)

// hardenedClient implements acp.Client with zero host capabilities and a
// fail-closed runtime tripwire: any tool call update, permission request, or
// fs/terminal/elicitation callback during a turn trips the turn immediately.
type hardenedClient struct {
	mu           sync.Mutex
	activeSessID acpsdk.SessionId
	buf          strings.Builder
	onProgress   meronpan.ProgressFunc
	onTripwire   func(reason string)
	tripped      bool
	tripReason   string
	chunks       int

	rejectedPermissions atomic.Int64
	rejectedCapCalls    atomic.Int64
}

func (c *hardenedClient) beginTurn(sessionID acpsdk.SessionId, onProgress meronpan.ProgressFunc, onTripwire func(reason string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.activeSessID = sessionID
	c.buf.Reset()
	c.onProgress = onProgress
	c.onTripwire = onTripwire
	c.tripped = false
	c.tripReason = ""
	c.chunks = 0
}

func (c *hardenedClient) endTurn() (output string, tripped bool, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	tripped = c.tripped
	reason = c.tripReason
	if !tripped {
		output = c.buf.String()
	}
	c.activeSessID = ""
	c.buf.Reset()
	c.onProgress = nil
	c.onTripwire = nil
	c.tripped = false
	c.tripReason = ""
	c.chunks = 0
	return output, tripped, reason
}

func (c *hardenedClient) trip(reason string) {
	c.mu.Lock()
	if c.activeSessID == "" || c.tripped {
		c.mu.Unlock()
		return
	}
	c.tripped = true
	c.tripReason = reason
	c.buf.Reset()
	cb := c.onTripwire
	c.mu.Unlock()
	if cb != nil {
		cb(reason)
	}
}

func (c *hardenedClient) RejectedPermissions() int64 {
	return c.rejectedPermissions.Load()
}

func (c *hardenedClient) RejectedCapCalls() int64 {
	return c.rejectedCapCalls.Load()
}

func (c *hardenedClient) SessionUpdate(_ context.Context, params acpsdk.SessionNotification) error {
	c.mu.Lock()
	if c.activeSessID == "" || params.SessionId != c.activeSessID {
		c.mu.Unlock()
		return nil
	}
	if params.Update.ToolCall != nil || params.Update.ToolCallUpdate != nil {
		c.mu.Unlock()
		c.trip("tool_call")
		return nil
	}
	if !c.tripped && params.Update.AgentMessageChunk != nil && params.Update.AgentMessageChunk.Content.Text != nil {
		c.buf.WriteString(params.Update.AgentMessageChunk.Content.Text.Text)
		c.chunks++
		chunks := c.chunks
		onProgress := c.onProgress
		c.mu.Unlock()
		if onProgress != nil {
			onProgress(float64(chunks), 0)
		}
		return nil
	}
	c.mu.Unlock()
	return nil
}

func (c *hardenedClient) RequestPermission(_ context.Context, _ acpsdk.RequestPermissionRequest) (acpsdk.RequestPermissionResponse, error) {
	c.rejectedPermissions.Add(1)
	c.trip("request_permission")
	return acpsdk.RequestPermissionResponse{
		Outcome: acpsdk.NewRequestPermissionOutcomeCancelled(),
	}, nil
}

func (c *hardenedClient) disabledCap(reason string) error {
	c.rejectedCapCalls.Add(1)
	c.trip(reason)
	return acpsdk.NewRequestError(-32601, "capability disabled", nil)
}

func (c *hardenedClient) ReadTextFile(context.Context, acpsdk.ReadTextFileRequest) (acpsdk.ReadTextFileResponse, error) {
	return acpsdk.ReadTextFileResponse{}, c.disabledCap("read_text_file")
}

func (c *hardenedClient) WriteTextFile(context.Context, acpsdk.WriteTextFileRequest) (acpsdk.WriteTextFileResponse, error) {
	return acpsdk.WriteTextFileResponse{}, c.disabledCap("write_text_file")
}

func (c *hardenedClient) CreateTerminal(context.Context, acpsdk.CreateTerminalRequest) (acpsdk.CreateTerminalResponse, error) {
	return acpsdk.CreateTerminalResponse{}, c.disabledCap("create_terminal")
}

func (c *hardenedClient) KillTerminal(context.Context, acpsdk.KillTerminalRequest) (acpsdk.KillTerminalResponse, error) {
	return acpsdk.KillTerminalResponse{}, c.disabledCap("kill_terminal")
}

func (c *hardenedClient) TerminalOutput(context.Context, acpsdk.TerminalOutputRequest) (acpsdk.TerminalOutputResponse, error) {
	return acpsdk.TerminalOutputResponse{}, c.disabledCap("terminal_output")
}

func (c *hardenedClient) ReleaseTerminal(context.Context, acpsdk.ReleaseTerminalRequest) (acpsdk.ReleaseTerminalResponse, error) {
	return acpsdk.ReleaseTerminalResponse{}, c.disabledCap("release_terminal")
}

func (c *hardenedClient) WaitForTerminalExit(context.Context, acpsdk.WaitForTerminalExitRequest) (acpsdk.WaitForTerminalExitResponse, error) {
	return acpsdk.WaitForTerminalExitResponse{}, c.disabledCap("wait_for_terminal_exit")
}

func (c *hardenedClient) CreateElicitation(context.Context, acpsdk.CreateElicitationRequest) (acpsdk.CreateElicitationResponse, error) {
	return acpsdk.CreateElicitationResponse{}, c.disabledCap("create_elicitation")
}

func (c *hardenedClient) CompleteElicitation(context.Context, acpsdk.CompleteElicitationNotification) error {
	return nil
}
