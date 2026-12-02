//go:build !android && !ios

package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/nonbili/meronpan/protocol"
	"github.com/nonbili/meronpan/server"
)

func TestWriteAppDiscoveryFile(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }

	if err := writeAppDiscoveryFile(dir, "/opt/meronpan/meronpan", 43828, "0.1.0", noEnv); err != nil {
		t.Fatalf("writeAppDiscoveryFile: %v", err)
	}
	p := filepath.Join(dir, "app.json")
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat app.json: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644", info.Mode().Perm())
	}
	var got appDiscoveryInfo
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal app.json: %v", err)
	}
	if got.Executable != "/opt/meronpan/meronpan" || got.Port != 43828 || got.Version != "0.1.0" || got.ProtocolVersion != protocol.ProtocolVersion {
		t.Fatalf("unexpected app.json: %+v", got)
	}
}

func TestWriteAppDiscoveryFileSkipsDevBuild(t *testing.T) {
	dir := t.TempDir()
	devEnv := func(k string) string {
		if k == "FRONTEND_DEVSERVER_URL" {
			return "http://127.0.0.1:9246"
		}
		return ""
	}
	if err := writeAppDiscoveryFile(dir, "/tmp/dev/meronpan", 43828, "0.1.0", devEnv); err != nil {
		t.Fatalf("writeAppDiscoveryFile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.json")); !os.IsNotExist(err) {
		t.Fatalf("dev launch should not write app.json, stat err = %v", err)
	}
}

func TestDesktopLaunchTargetUsedForAppImageDiscovery(t *testing.T) {
	mount := t.TempDir()
	exe := filepath.Join(mount, "usr", "bin", "meronpan")
	env := func(k string) string {
		switch k {
		case "APPIMAGE":
			return "/home/u/Apps/Meronpan.AppImage"
		case "APPDIR":
			return mount
		default:
			return ""
		}
	}
	got := desktopLaunchTarget(exe, env)
	if got != "/home/u/Apps/Meronpan.AppImage" {
		t.Fatalf("desktopLaunchTarget = %q, want AppImage path", got)
	}
}

func TestMCPSetPortRewritesAppJSON(t *testing.T) {
	dir := t.TempDir()
	svc := server.NewHTTPService(server.HTTPOptions{StateDir: dir})
	defer func() { _ = svc.Stop() }()

	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()

	app := &App{stateDir: dir, httpMCP: svc}
	if _, err := app.Invoke("mcp.setPort", map[string]any{"port": port}); err != nil {
		t.Fatalf("mcp.setPort: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "app.json"))
	if err != nil {
		t.Fatalf("read app.json after mcp.setPort: %v", err)
	}
	var got appDiscoveryInfo
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Port != port {
		t.Fatalf("app.json port = %d, want %d", got.Port, port)
	}
	if got.ProtocolVersion != protocol.ProtocolVersion {
		t.Fatalf("app.json protocolVersion = %q, want %q", got.ProtocolVersion, protocol.ProtocolVersion)
	}
	if got.Executable == "" {
		t.Fatal("app.json executable is empty")
	}
}
