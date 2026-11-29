package acp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	acpsdk "github.com/coder/acp-go-sdk"
)

// BackendMode selects how Meronpan drives a backend executable.
type BackendMode string

const (
	ModeACP BackendMode = "acp"
	ModeCLI BackendMode = "cli"
)

// BackendSpec defines how to detect, launch, and harden an agent backend.
type BackendSpec struct {
	ID          string
	Name        string
	OnDevice    bool
	Mode        BackendMode
	CLIProtocol string // "claude" or "codex" when Mode == ModeCLI

	// Binaries are candidate executable names checked on PATH in order.
	Binaries []string
	// Args are passed to the executable when starting the process.
	Args []string
	// Env lists extra KEY=VALUE environment variables for the process.
	Env []string

	// PreferredModes lists ACP session mode IDs to request (ModeACP only).
	PreferredModes []string

	// SessionMeta is attached to NewSessionRequest.Meta (ModeACP only).
	SessionMeta acpsdk.Meta

	// PrepareWorkspace optionally prepares the empty per-backend temp dir
	// before starting the agent and may return extra KEY=VALUE env vars.
	PrepareWorkspace func(dir string) (extraEnv []string, err error)
}

// DefaultBackends returns the v1 hardened backends in priority order:
// agy via ACP, Claude Code via `claude` CLI, and Codex via `codex exec` CLI.
func DefaultBackends() []BackendSpec {
	return []BackendSpec{
		{
			ID:       "agy",
			Name:     "Antigravity",
			OnDevice: false,
			Mode:     ModeACP,
			Binaries: []string{"agy"},
			Args: []string{
				"acp",
				"--sandbox",
				"--disable-telemetry",
				"--include-default-customizations=false",
			},
			PreferredModes:   []string{"plan"},
			PrepareWorkspace: writeAgyDenyAllHooks,
		},
		{
			ID:          "claude",
			Name:        "Claude Code",
			OnDevice:    false,
			Mode:        ModeCLI,
			CLIProtocol: "claude",
			Binaries:    []string{"claude"},
			Args: []string{
				"-p",
				"--output-format", "stream-json",
				"--verbose",
				"--tools", "",
				"--setting-sources", "",
				"--strict-mcp-config",
				"--permission-mode", "dontAsk",
				"--no-session-persistence",
				"--model", "haiku",
				"--effort", "low",
			},
		},
		{
			ID:          "codex",
			Name:        "Codex",
			OnDevice:    false,
			Mode:        ModeCLI,
			CLIProtocol: "codex",
			Binaries:    []string{"codex"},
			Args: []string{
				"exec",
				"--json",
				"--ephemeral",
				"--skip-git-repo-check",
				"--ignore-user-config",
				"--ignore-rules",
				"-s", "read-only",
				"--disable", "shell_tool",
				"--disable", "unified_exec",
				"--disable", "apply_patch_freeform",
				"--disable", "web_search_request",
			},
		},
	}
}

// writeAgyDenyAllHooks writes .agents/hooks.json into dir so agy's PreToolUse
// lifecycle hook hard-blocks every tool call before execution (including
// read-only tools that plan mode otherwise auto-allows).
func writeAgyDenyAllHooks(dir string) ([]string, error) {
	agentsDir := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		return nil, err
	}
	cmd := `printf '{"decision":"deny","reason":"Tools are disabled in translation mode."}\n'`
	if runtime.GOOS == "windows" {
		cmd = `echo {"decision":"deny","reason":"Tools are disabled in translation mode."}`
	}
	hooks := map[string]any{
		"meronpan-deny-all": map[string]any{
			"PreToolUse": []map[string]any{
				{
					"matcher": "*",
					"hooks": []map[string]any{
						{
							"type":    "command",
							"command": cmd,
						},
					},
				},
			},
		},
	}
	raw, err := json.MarshalIndent(hooks, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "hooks.json"), raw, 0o600); err != nil {
		return nil, err
	}
	return nil, nil
}
