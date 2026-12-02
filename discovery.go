//go:build !android && !ios

package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/nonbili/meronpan/protocol"
)

// appDiscoveryInfo is written to <stateDir>/app.json so companion apps like
// Meron can find Meronpan's executable and configured MCP port without guessing.
type appDiscoveryInfo struct {
	Executable      string `json:"executable"`
	Port            int    `json:"port"`
	Version         string `json:"version"`
	ProtocolVersion string `json:"protocolVersion"`
}

func resolveDiscoveryExecutable(getenv func(string) string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return desktopLaunchTarget(exe, getenv)
}

func writeAppDiscoveryFile(stateDir, executable string, port int, version string, getenv func(string) string) error {
	if isWailsDevLaunchEnv(getenv) {
		return nil
	}
	if stateDir == "" || executable == "" || port < 1024 || port > 65535 {
		return nil
	}
	info := appDiscoveryInfo{
		Executable:      executable,
		Port:            port,
		Version:         version,
		ProtocolVersion: protocol.ProtocolVersion,
	}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(stateDir, "app.json"), raw, 0o644, 0o755)
}

func (a *App) writeDiscoveryFile(port int) {
	exe := resolveDiscoveryExecutable(os.Getenv)
	if err := writeAppDiscoveryFile(a.stateDir, exe, port, appVersion(), os.Getenv); err != nil {
		log.Printf("discovery: cannot write app.json: %v", err)
	}
}
