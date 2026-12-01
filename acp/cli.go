package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

// codexOutputSchema enforces structured JSON output from `codex exec --output-schema`.
const codexOutputSchema = `{
  "type": "object",
  "properties": {
    "sourceLanguage": { "type": "string" },
    "text": { "type": "string" },
    "problem": { "type": "string" }
  },
  "required": ["sourceLanguage", "text", "problem"],
  "additionalProperties": false
}
`

func (d *Driver) translateCLI(ctx context.Context, spec BackendSpec, binary string, req meronpan.TranslateRequest, onProgress meronpan.ProgressFunc) (meronpan.TranslateResult, error) {
	workDir, err := d.createTempWorkspace(spec.ID)
	if err != nil {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: err}
	}
	defer func() { _ = os.RemoveAll(workDir) }()

	args := append([]string(nil), spec.Args...)
	if spec.CLIProtocol == "codex" {
		schemaPath := filepath.Join(workDir, "output-schema.json")
		if err := os.WriteFile(schemaPath, []byte(codexOutputSchema), 0o600); err != nil {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: err}
		}
		args = append(args, "--output-schema", schemaPath, "-C", workDir, "-")
	}

	var extraEnv []string
	if spec.PrepareWorkspace != nil {
		extraEnv, err = spec.PrepareWorkspace(workDir)
		if err != nil {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: err}
		}
	}
	launchSpec := spec
	launchSpec.Args = args
	if len(extraEnv) > 0 {
		launchSpec.Env = append(append([]string(nil), spec.Env...), extraEnv...)
	}

	proc, err := d.startProcess(ctx, launchSpec, binary, workDir)
	if err != nil {
		return meronpan.TranslateResult{}, mapACPError(err)
	}
	defer func() { _ = proc.Close() }()

	// Kill process tree promptly if caller cancels.
	done := make(chan struct{})
	var killOnce sync.Once
	killNow := func() {
		killOnce.Do(func() {
			if proc.Kill != nil {
				proc.Kill()
			} else if proc.Close != nil {
				_ = proc.Close()
			}
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			killNow()
		case <-done:
		}
	}()

	// Deliver prompt strictly via stdin (never argv).
	promptText := BuildPrompt(req.TranslationSegments(), req.TargetLanguage, req.SourceLanguage)
	if _, err := io.WriteString(proc.Stdin, promptText); err != nil {
		close(done)
		killNow()
		return meronpan.TranslateResult{}, mapACPError(err)
	}
	_ = proc.Stdin.Close()

	var (
		rawOut   string
		tripped  bool
		parseErr error
	)
	switch spec.CLIProtocol {
	case "claude":
		rawOut, tripped, parseErr = readClaudeStream(proc.Stdout, onProgress, killNow)
	case "codex":
		rawOut, tripped, parseErr = readCodexStream(proc.Stdout, onProgress, killNow)
	default:
		close(done)
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     fmt.Errorf("unknown CLI protocol %q", spec.CLIProtocol),
		}
	}
	close(done)

	waitErr := proc.Close()

	if tripped {
		return meronpan.TranslateResult{}, &meronpan.ProblemError{
			Problem: protocol.ProblemFailed,
			Err:     errors.New("agent CLI tripped tool-use security boundary"),
		}
	}
	if ctx.Err() != nil {
		return meronpan.TranslateResult{}, ctx.Err()
	}
	if parseErr != nil {
		return meronpan.TranslateResult{}, mapACPError(parseErr)
	}
	if waitErr != nil && strings.TrimSpace(rawOut) == "" {
		return meronpan.TranslateResult{}, mapACPError(waitErr)
	}

	parsed, err := parseCLIOutput(rawOut, spec.CLIProtocol == "codex")
	if err != nil {
		if waitErr != nil && isAuthErrorMessage(waitErr.Error()) {
			return meronpan.TranslateResult{}, &meronpan.ProblemError{Problem: protocol.ProblemAgentAuth, Err: waitErr}
		}
		return meronpan.TranslateResult{}, err
	}
	return meronpan.TranslateResult{
		Text:           parsed.Text,
		SourceLanguage: parsed.SourceLanguage,
		Backend:        spec.ID,
	}, nil
}

// readClaudeStream consumes `claude -p --output-format stream-json --verbose`
// NDJSON output. Any tool_use block or non-empty tools/mcp_servers in init
// triggers the tripwire and kills the process immediately.
func readClaudeStream(r io.Reader, onProgress meronpan.ProgressFunc, killNow func()) (output string, tripped bool, retErr error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var assistantText strings.Builder
	var finalResult string
	var chunks int

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Type       string            `json:"type"`
			Subtype    string            `json:"subtype"`
			Tools      []json.RawMessage `json:"tools"`
			MCPServers []json.RawMessage `json:"mcp_servers"`
			IsError    bool              `json:"is_error"`
			Result     string            `json:"result"`
			Message    *struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}

		switch ev.Type {
		case "system":
			if ev.Subtype == "init" && (len(ev.Tools) > 0 || len(ev.MCPServers) > 0) {
				killNow()
				return "", true, nil
			}
		case "tool_use", "tool_result":
			killNow()
			return "", true, nil
		case "assistant":
			if ev.Message != nil {
				for _, block := range ev.Message.Content {
					if block.Type == "tool_use" || block.Type == "server_tool_use" || block.Type == "mcp_tool_use" {
						killNow()
						return "", true, nil
					}
					if block.Type == "text" && block.Text != "" {
						assistantText.WriteString(block.Text)
						chunks++
						if onProgress != nil {
							onProgress(float64(chunks), 0)
						}
					}
				}
			}
		case "result":
			if ev.IsError {
				if isAuthErrorMessage(ev.Result) {
					return "", false, &meronpan.ProblemError{Problem: protocol.ProblemAgentAuth, Err: errors.New(ev.Result)}
				}
				return "", false, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: errors.New(ev.Result)}
			}
			if ev.Result != "" {
				finalResult = ev.Result
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, err
	}
	if finalResult != "" {
		return finalResult, false, nil
	}
	return assistantText.String(), false, nil
}

// readCodexStream consumes `codex exec --json` JSONL events. Any tool/command/
// file/mcp/search item trips the security boundary and kills the process tree.
func readCodexStream(r io.Reader, onProgress meronpan.ProgressFunc, killNow func()) (output string, tripped bool, retErr error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var lastMessage string
	var chunks int

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
			Item *struct {
				Type    string `json:"type"`
				Text    string `json:"text"`
				Message string `json:"message"`
			} `json:"item"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}

		if ev.Type == "error" || ev.Type == "turn.failed" {
			msg := ev.Message
			if msg == "" && ev.Error != nil {
				msg = ev.Error.Message
			}
			if isAuthErrorMessage(msg) {
				return "", false, &meronpan.ProblemError{Problem: protocol.ProblemAgentAuth, Err: errors.New(msg)}
			}
			return "", false, &meronpan.ProblemError{Problem: protocol.ProblemFailed, Err: errors.New(msg)}
		}

		if ev.Item != nil {
			switch ev.Item.Type {
			case "", "agent_message", "reasoning", "error":
				if ev.Type == "item.completed" && ev.Item.Type == "agent_message" && ev.Item.Text != "" {
					lastMessage = ev.Item.Text
					chunks++
					if onProgress != nil {
						onProgress(float64(chunks), 0)
					}
				}
			default:
				// Any command_execution, file_change, mcp_tool_call, web_search, etc.
				killNow()
				return "", true, nil
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, err
	}
	return lastMessage, false, nil
}

// parseCLIOutput parses fenced JSON (via ParseOutput) and, when allowBareJSON
// is true (Codex --output-schema), also accepts a bare JSON object matching
// the translation schema.
func parseCLIOutput(raw string, allowBareJSON bool) (ParsedTranslation, error) {
	parsed, err := ParseOutput(raw)
	if err == nil || !allowBareJSON {
		return parsed, err
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return ParsedTranslation{}, err
	}
	var obj rawTranslationJSON
	if jErr := json.Unmarshal([]byte(trimmed), &obj); jErr != nil {
		return ParsedTranslation{}, err
	}
	if strings.EqualFold(strings.TrimSpace(obj.Problem), string(protocol.ProblemUnknownLanguage)) {
		return ParsedTranslation{}, &meronpan.ProblemError{Problem: protocol.ProblemUnknownLanguage}
	}
	src := strings.TrimSpace(obj.SourceLanguage)
	if obj.Text == "" || src == "" {
		return ParsedTranslation{}, &meronpan.ProblemError{
			Problem: protocol.ProblemBadOutput,
			Err:     errors.New("missing text or sourceLanguage in schema json"),
		}
	}
	return ParsedTranslation{Text: obj.Text, SourceLanguage: src}, nil
}

// startOSCLIProcess starts a CLI command in its own process group with resolved
// PATH, capturing stderr for error diagnostics.
func startOSCLIProcess(spec BackendSpec, binary, workDir, pathEnv string) (*Process, error) {
	cmd := exec.Command(binary, spec.Args...)
	cmd.Dir = workDir
	cmd.Env = envWithPATH(os.Environ(), pathEnv, spec.Env)
	configureProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &limitedBuffer{buf: &stderrBuf, max: 16 * 1024}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}

	var closeOnce sync.Once
	var waitErr error
	return &Process{
		Stdin:  stdin,
		Stdout: stdout,
		Kill: func() {
			killProcessTree(cmd)
		},
		Close: func() error {
			closeOnce.Do(func() {
				_ = stdin.Close()
				err := cmd.Wait()
				if err != nil {
					msg := strings.TrimSpace(stderrBuf.String())
					if msg != "" {
						waitErr = fmt.Errorf("%w: %s", err, msg)
					} else {
						waitErr = err
					}
				}
			})
			return waitErr
		},
	}, nil
}

type limitedBuffer struct {
	buf *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.max - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}
