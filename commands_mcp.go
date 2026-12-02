//go:build !android && !ios

package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nonbili/meronpan/server"
)

func (a *App) handleMCPCommand(command string, payload map[string]any) (any, error) {
	switch command {
	case "mcp.status":
		a.mu.RLock()
		svc := a.httpMCP
		a.mu.RUnlock()
		if svc == nil {
			return server.HTTPStatus{
				Port:    server.DefaultHTTPPort,
				URL:     fmt.Sprintf("http://127.0.0.1:%d/mcp", server.DefaultHTTPPort),
				Clients: []server.PublicClient{},
			}, nil
		}
		return svc.Status(), nil

	case "mcp.setPort":
		a.mu.RLock()
		svc := a.httpMCP
		a.mu.RUnlock()
		if svc == nil {
			return nil, errors.New("mcp service not initialized")
		}
		port, ok := intArg(payload["port"])
		if !ok {
			return nil, errors.New("port is required")
		}
		err := svc.SetPort(port)
		status := svc.Status()
		if err != nil {
			return status, err
		}
		a.writeDiscoveryFile(status.Port)
		return status, nil

	case "mcp.revokeClient":
		a.mu.RLock()
		svc := a.httpMCP
		a.mu.RUnlock()
		if svc == nil {
			return nil, errors.New("mcp service not initialized")
		}
		id, _ := payload["id"].(string)
		if strings.TrimSpace(id) == "" {
			return nil, errors.New("id is required")
		}
		if err := svc.RevokeClient(strings.TrimSpace(id)); err != nil {
			return nil, err
		}
		return svc.Status(), nil

	case "pairing.pending":
		return a.pendingPairings(), nil

	case "pairing.resolve":
		a.mu.RLock()
		svc := a.httpMCP
		a.mu.RUnlock()
		if svc == nil {
			return nil, errors.New("mcp service not initialized")
		}
		id, _ := payload["id"].(string)
		approve, _ := payload["approve"].(bool)
		if err := svc.ResolvePairing(strings.TrimSpace(id), approve); err != nil {
			return nil, err
		}
		return svc.PendingPairings(), nil
	}
	return nil, fmt.Errorf("unknown command %q", command)
}

func intArg(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}
