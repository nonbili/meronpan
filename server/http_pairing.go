//go:build !android && !ios

package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

type pairingWaiter struct {
	info    PendingPairing
	normKey string
	result  chan pairingDecision
}

type pairingDecision struct {
	approved bool
	client   PairedClient
	token    string
	err      error
}

// HTTPService exposes the meronpan MCP server over Streamable HTTP on 127.0.0.1
// with token-based authentication, user-approved pairing, and Host/Origin checks.
func (s *HTTPService) cancelAllPending() {
	s.pairMu.Lock()
	waiters := make([]*pairingWaiter, 0, len(s.pending))
	for _, w := range s.pending {
		waiters = append(waiters, w)
	}
	s.pending = make(map[string]*pairingWaiter)
	s.pendingKey = make(map[string]string)
	s.pairMu.Unlock()

	for _, w := range waiters {
		select {
		case w.result <- pairingDecision{approved: false, err: errors.New("server shutting down")}:
		default:
		}
	}
}

// SetPort updates the configured port and restarts the listener if running.
func (s *HTTPService) PendingPairings() []PendingPairing {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	out := make([]PendingPairing, 0, len(s.pending))
	for _, w := range s.pending {
		out = append(out, w.info)
	}
	slices.SortFunc(out, func(a, b PendingPairing) int {
		return strings.Compare(a.CreatedAt, b.CreatedAt)
	})
	return out
}

// ResolvePairing approves or denies a pending pairing request by ID.
func (s *HTTPService) ResolvePairing(id string, approve bool) error {
	s.pairMu.Lock()
	w, ok := s.pending[id]
	if ok {
		delete(s.pending, id)
		delete(s.pendingKey, w.normKey)
	}
	s.pairMu.Unlock()

	if !ok {
		return errors.New("pairing request not found")
	}

	var decision pairingDecision
	if approve {
		token, hash, err := newBearerCredential()
		if err != nil {
			decision = pairingDecision{approved: false, err: err}
		} else {
			clientID, idErr := randomHex(12)
			if idErr != nil {
				decision = pairingDecision{approved: false, err: idErr}
			} else {
				client := PairedClient{
					ID:        clientID,
					Name:      w.info.ClientName,
					TokenHash: hash,
					CreatedAt: time.Now().UTC().Format(time.RFC3339),
				}
				s.mu.Lock()
				s.config.Clients = append(s.config.Clients, client)
				saveErr := s.saveConfigLocked()
				s.mu.Unlock()
				if saveErr != nil {
					decision = pairingDecision{approved: false, err: saveErr}
				} else {
					decision = pairingDecision{approved: true, client: client, token: token}
				}
			}
		}
	}

	select {
	case w.result <- decision:
	default:
	}

	if s.onPairingChange != nil {
		s.onPairingChange(false)
	}
	return nil
}

// Handler returns the HTTP handler enforcing Host/Origin checks, pairing, and
// bearer-token authentication for /mcp.
func (s *HTTPService) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		ClientName string `json:"clientName"`
		Code       string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}
	name, err := sanitizeClientName(req.ClientName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !isValidPairingCode(req.Code) {
		http.Error(w, "code must be exactly 6 ASCII digits", http.StatusBadRequest)
		return
	}
	normKey := strings.ToLower(name)

	s.pairMu.Lock()
	if _, exists := s.pendingKey[normKey]; exists {
		s.pairMu.Unlock()
		http.Error(w, "Pairing request already pending for this client", http.StatusConflict)
		return
	}
	now := time.Now()
	cutoff := now.Add(-s.pairRateWindow)
	kept := s.pairHits[:0]
	for _, ts := range s.pairHits {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	s.pairHits = kept
	if len(s.pairHits) >= s.pairRateLimit {
		s.pairMu.Unlock()
		http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
		return
	}
	s.pairHits = append(s.pairHits, now)

	pairID, err := randomHex(12)
	if err != nil {
		s.pairMu.Unlock()
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	waiter := &pairingWaiter{
		info: PendingPairing{
			ID:         pairID,
			ClientName: name,
			Code:       req.Code,
			CreatedAt:  now.UTC().Format(time.RFC3339),
		},
		normKey: normKey,
		result:  make(chan pairingDecision, 1),
	}
	s.pending[pairID] = waiter
	s.pendingKey[normKey] = pairID
	s.pairMu.Unlock()

	if s.onPairingChange != nil {
		s.onPairingChange(true)
	}

	timer := time.NewTimer(s.pairTimeout)
	defer timer.Stop()

	select {
	case dec := <-waiter.result:
		if dec.err != nil {
			http.Error(w, "Pairing failed", http.StatusInternalServerError)
			return
		}
		if !dec.approved {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "denied"})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"clientId":   dec.client.ID,
			"clientName": dec.client.Name,
			"token":      dec.token,
		})
	case <-timer.C:
		s.removePending(pairID, normKey)
		http.Error(w, "Pairing request timed out", http.StatusRequestTimeout)
	case <-r.Context().Done():
		s.removePending(pairID, normKey)
	}
}

func (s *HTTPService) removePending(id, normKey string) {
	s.pairMu.Lock()
	_, existed := s.pending[id]
	if existed {
		delete(s.pending, id)
		if s.pendingKey[normKey] == id {
			delete(s.pendingKey, normKey)
		}
	}
	s.pairMu.Unlock()
	if existed && s.onPairingChange != nil {
		s.onPairingChange(false)
	}
}

func sanitizeClientName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("clientName is required")
	}
	if len(name) > maxClientNameLen {
		return "", errors.New("clientName is too long")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", errors.New("clientName contains control characters")
		}
	}
	return name, nil
}

func isValidPairingCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// newBearerCredential generates a 32-byte random bearer token and its SHA-256 hex hash.
