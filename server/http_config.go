//go:build !android && !ios

package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

type PairedClient struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash string `json:"tokenHash"`
	CreatedAt string `json:"createdAt"`
}

// PublicClient is the non-secret view of a PairedClient for settings/status UIs.
type PublicClient struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

// PendingPairing represents an in-flight pairing request awaiting user approval.
type PendingPairing struct {
	ID         string `json:"id"`
	ClientName string `json:"clientName"`
	Code       string `json:"code"`
	CreatedAt  string `json:"createdAt"`
}

// HTTPConfig is persisted in <stateDir>/mcp.json.
type HTTPConfig struct {
	Port    int            `json:"port"`
	Clients []PairedClient `json:"clients"`
}

func (c HTTPConfig) effectivePort() int {
	if c.Port >= 1024 && c.Port <= 65535 {
		return c.Port
	}
	return DefaultHTTPPort
}

// HTTPStatus reports the current state of the localhost MCP server.
func (s *HTTPService) loadConfig() {
	if s.configPath == "" {
		return
	}
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		return
	}
	var cfg HTTPConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return
	}
	s.config = cfg
}

func (s *HTTPService) saveConfigLocked() error {
	if s.configPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.configPath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(s.config, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.configPath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.configPath)
}

// Start binds 127.0.0.1:<port> and starts serving. If the port is in use, the
// error is recorded in Status().Error rather than picking a random port.
func (s *HTTPService) RevokeClient(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]PairedClient, 0, len(s.config.Clients))
	removed := false
	for _, c := range s.config.Clients {
		if c.ID == id {
			removed = true
			continue
		}
		next = append(next, c)
	}
	if !removed {
		return nil
	}
	s.config.Clients = next
	return s.saveConfigLocked()
}

// PendingPairings returns all pairing requests currently awaiting approval.
func (s *HTTPService) authenticateToken(token string) bool {
	hash := sha256.Sum256([]byte(token))
	s.mu.RLock()
	defer s.mu.RUnlock()
	matched := false
	for _, c := range s.config.Clients {
		expected, err := hex.DecodeString(c.TokenHash)
		if err != nil || len(expected) != sha256.Size {
			continue
		}
		if subtle.ConstantTimeCompare(expected, hash[:]) == 1 {
			matched = true
		}
	}
	return matched
}

func newBearerCredential() (token string, hashHex string, err error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(secret)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
