//go:build !android && !ios

package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/protocol"
	meronpan "github.com/nonbili/meronpan/server"
)

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen :0: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func startTestHTTPService(t *testing.T, opts meronpan.HTTPOptions) (*meronpan.HTTPService, string) {
	t.Helper()
	if opts.StateDir == "" {
		opts.StateDir = t.TempDir()
	}
	if opts.ServerOptions.Driver == nil {
		opts.ServerOptions = meronpan.Options{
			Driver:           fakeDriver{},
			MaxInputBytes:    64,
			TranslateTimeout: 150 * time.Millisecond,
		}
	}
	port := pickFreePort(t)
	svc := meronpan.NewHTTPService(opts)
	if err := svc.SetPort(port); err != nil {
		t.Fatalf("SetPort(%d): %v", port, err)
	}
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = svc.Stop() })
	return svc, fmt.Sprintf("http://127.0.0.1:%d", port)
}

func pairAndApprove(t *testing.T, svc *meronpan.HTTPService, baseURL, clientName string) (clientID, token string) {
	t.Helper()
	type pairResp struct {
		status int
		body   map[string]string
		err    error
	}
	ch := make(chan pairResp, 1)
	go func() {
		body, _ := json.Marshal(map[string]string{"clientName": clientName, "code": "123456"})
		resp, err := http.Post(baseURL+"/pair", "application/json", bytes.NewReader(body))
		if err != nil {
			ch <- pairResp{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&out)
		ch <- pairResp{status: resp.StatusCode, body: out}
	}()

	var pairID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending := svc.PendingPairings()
		if len(pending) > 0 {
			pairID = pending[0].ID
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pairID == "" {
		t.Fatalf("pairing request did not appear in PendingPairings")
	}
	if err := svc.ResolvePairing(pairID, true); err != nil {
		t.Fatalf("ResolvePairing: %v", err)
	}

	res := <-ch
	if res.err != nil {
		t.Fatalf("POST /pair: %v", res.err)
	}
	if res.status != http.StatusOK {
		t.Fatalf("POST /pair status = %d, want 200", res.status)
	}
	if len(res.body["token"]) != 64 {
		t.Fatalf("expected 64-hex-char (32-byte) token, got len=%d", len(res.body["token"]))
	}
	return res.body["clientId"], res.body["token"]
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(r)
}

func TestHTTPMCPAuthOriginHostAndRevoke(t *testing.T) {
	stateDir := t.TempDir()
	svc, baseURL := startTestHTTPService(t, meronpan.HTTPOptions{StateDir: stateDir})

	// 1. Unpaired /mcp call rejected with 401.
	resp, err := http.Post(baseURL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("unauth POST /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", resp.StatusCode)
	}

	// 2. Origin header rejected with 403 (browser protection).
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/pair", strings.NewReader(`{"clientName":"Evil","code":"123456"}`))
	req.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("origin POST /pair: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("origin status = %d, want 403", resp.StatusCode)
	}

	// 3. DNS-rebinding Host header rejected with 403.
	req, _ = http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(`{}`))
	req.Host = "attacker.example:" + strconv.Itoa(svc.Status().Port)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("bad host POST /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad host status = %d, want 403", resp.StatusCode)
	}

	// 4. Pair and approve; raw token must NOT be persisted in mcp.json.
	clientID, token := pairAndApprove(t, svc, baseURL, "Meron")
	rawCfg, err := os.ReadFile(filepath.Join(stateDir, "mcp.json"))
	if err != nil {
		t.Fatalf("read mcp.json: %v", err)
	}
	if strings.Contains(string(rawCfg), token) {
		t.Fatalf("raw bearer token was persisted in mcp.json")
	}

	// 5. Wrong token rejected with 401.
	req, _ = http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("0", 64))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("wrong token POST /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", resp.StatusCode)
	}

	// 6. Full MCP tool suite works over Streamable HTTP with valid bearer token.
	runServerSuite(t, func(t *testing.T, recorder *progressRecorder) *mcp.ClientSession {
		t.Helper()
		return connectClient(t, &mcp.StreamableClientTransport{
			Endpoint: baseURL + "/mcp",
			HTTPClient: &http.Client{
				Transport: bearerRoundTripper{token: token, base: http.DefaultTransport},
			},
			DisableStandaloneSSE: true,
		}, recorder)
	})

	// 7. Revoke client -> subsequent /mcp call immediately gets 401.
	if err := svc.RevokeClient(clientID); err != nil {
		t.Fatalf("RevokeClient: %v", err)
	}
	req, _ = http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("revoked token POST /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401", resp.StatusCode)
	}
}

func TestHTTPPairingDenyDedupeAndRateLimit(t *testing.T) {
	svc, baseURL := startTestHTTPService(t, meronpan.HTTPOptions{
		PairRateLimit:  2,
		PairRateWindow: time.Minute,
	})

	// Invalid codes rejected with 400 Bad Request before consuming rate limit.
	for _, bad := range []string{
		`{"clientName":"Meron"}`,
		`{"clientName":"Meron","code":"12345"}`,
		`{"clientName":"Meron","code":"1234567"}`,
		`{"clientName":"Meron","code":"12345a"}`,
		`{"clientName":"Meron","code":"١٢٣٤٥٦"}`,
	} {
		resp, err := http.Post(baseURL+"/pair", "application/json", strings.NewReader(bad))
		if err != nil {
			t.Fatalf("bad code POST /pair: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad code %s status = %d, want 400", bad, resp.StatusCode)
		}
	}

	// Start first pairing request for "Meron".
	done1 := make(chan int, 1)
	go func() {
		resp, err := http.Post(baseURL+"/pair", "application/json", strings.NewReader(`{"clientName":"Meron","code":"482910"}`))
		if err != nil {
			done1 <- 0
			return
		}
		_ = resp.Body.Close()
		done1 <- resp.StatusCode
	}()

	var firstID, firstCode string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := svc.PendingPairings(); len(pending) > 0 {
			firstID = pending[0].ID
			firstCode = pending[0].Code
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if firstID == "" || firstCode != "482910" {
		t.Fatalf("expected pending pairing with code 482910, got id=%q code=%q", firstID, firstCode)
	}

	// Duplicate pending request for same client name (case-insensitive) -> 409 Conflict.
	dupResp, err := http.Post(baseURL+"/pair", "application/json", strings.NewReader(`{"clientName":"meron","code":"999999"}`))
	if err != nil {
		t.Fatalf("dup POST /pair: %v", err)
	}
	_ = dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate pending status = %d, want 409", dupResp.StatusCode)
	}

	// Deny the first request -> 403 Forbidden.
	if err := svc.ResolvePairing(firstID, false); err != nil {
		t.Fatalf("ResolvePairing(false): %v", err)
	}
	if status := <-done1; status != http.StatusForbidden {
		t.Fatalf("denied pairing status = %d, want 403", status)
	}
	if len(svc.Status().Clients) != 0 {
		t.Fatalf("expected 0 clients after deny")
	}

	// Second distinct pairing uses up the rate limit (2/2).
	_, _ = pairAndApprove(t, svc, baseURL, "Client2")

	// Third pairing within window -> 429 Too Many Requests.
	rateResp, err := http.Post(baseURL+"/pair", "application/json", strings.NewReader(`{"clientName":"Client3","code":"654321"}`))
	if err != nil {
		t.Fatalf("rate-limited POST /pair: %v", err)
	}
	_ = rateResp.Body.Close()
	if rateResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("rate-limited status = %d, want 429", rateResp.StatusCode)
	}
}

func TestHTTPPortInUseReportedInStatus(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = occupied.Close() }()
	busyPort := occupied.Addr().(*net.TCPAddr).Port

	svc := meronpan.NewHTTPService(meronpan.HTTPOptions{StateDir: t.TempDir()})
	if err := svc.SetPort(busyPort); err != nil {
		t.Fatalf("SetPort: %v", err)
	}
	if err := svc.Start(); err == nil {
		t.Fatalf("expected Start on busy port %d to fail", busyPort)
	}
	status := svc.Status()
	if status.Running || status.Port != busyPort || status.Error == "" {
		t.Fatalf("expected running=false, port=%d, non-empty error; got %+v", busyPort, status)
	}
}

// After "port unavailable", choosing another port in Settings must start the
// server right away, without restarting meronpan.
func TestHTTPSetPortRecoversFromBusyPortWithoutRestart(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = occupied.Close() }()
	busyPort := occupied.Addr().(*net.TCPAddr).Port

	svc := meronpan.NewHTTPService(meronpan.HTTPOptions{StateDir: t.TempDir()})
	defer func() { _ = svc.Stop() }()
	_ = svc.SetPort(busyPort)
	if err := svc.Start(); err == nil {
		t.Fatalf("expected Start on busy port %d to fail", busyPort)
	}

	// Find a free port, then switch to it.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	freePort := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()

	if err := svc.SetPort(freePort); err != nil {
		t.Fatalf("SetPort(%d) after busy port: %v", freePort, err)
	}
	status := svc.Status()
	if !status.Running || status.Port != freePort || status.Error != "" {
		t.Fatalf("expected running on %d with no error, got %+v", freePort, status)
	}
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(freePort)))
	if err != nil {
		t.Fatalf("new port not accepting connections: %v", err)
	}
	_ = conn.Close()
}

func TestHTTPIdentityEndpoint(t *testing.T) {
	svc := meronpan.NewHTTPService(meronpan.HTTPOptions{
		StateDir: t.TempDir(),
		ServerOptions: meronpan.Options{
			Version: "0.1.0",
		},
	})
	defer func() { _ = svc.Stop() }()

	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()

	if err := svc.SetPort(port); err != nil {
		t.Fatal(err)
	}
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	baseURL := "http://127.0.0.1:" + strconv.Itoa(port)

	resp, err := http.Get(baseURL + "/meronpan")
	if err != nil {
		t.Fatalf("GET /meronpan: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /meronpan status = %d, want 200", resp.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode /meronpan: %v", err)
	}
	if body["app"] != "meronpan" || body["version"] != "0.1.0" || body["protocolVersion"] != protocol.ProtocolVersion {
		t.Fatalf("unexpected /meronpan body: %+v", body)
	}

	// Non-GET rejected with 405.
	postResp, err := http.Post(baseURL+"/meronpan", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /meronpan: %v", err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST /meronpan status = %d, want 405", postResp.StatusCode)
	}

	// Browser Origin header rejected with 403.
	req, err := http.NewRequest(http.MethodGet, baseURL+"/meronpan", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://evil.example")
	originResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /meronpan with Origin: %v", err)
	}
	_ = originResp.Body.Close()
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("Origin status = %d, want 403", originResp.StatusCode)
	}
}
