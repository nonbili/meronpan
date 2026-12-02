//go:build !android && !ios

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonbili/meronpan/protocol"
)

const (
	// DefaultHTTPPort is Meronpan's fixed default localhost MCP port
	// (distinct from Meron's own MCP port 43827).
	DefaultHTTPPort = 43828

	// DefaultPairTimeout is how long POST /pair waits for user approval.
	DefaultPairTimeout = 2 * time.Minute

	// DefaultPairRateLimit caps new pairing requests per DefaultPairRateWindow.
	DefaultPairRateLimit  = 5
	DefaultPairRateWindow = time.Minute

	maxClientNameLen = 64
)

// PairedClient is a client authorized to call /mcp. Only the SHA-256 hash of
// the bearer token is stored; raw tokens are returned once on pairing and never
// persisted or logged.
type HTTPStatus struct {
	Running bool           `json:"running"`
	Port    int            `json:"port"`
	URL     string         `json:"url"`
	Error   string         `json:"error,omitempty"`
	Clients []PublicClient `json:"clients"`
}

// HTTPOptions configures an HTTPService.
type HTTPOptions struct {
	StateDir        string
	ServerOptions   Options
	PairTimeout     time.Duration
	PairRateLimit   int
	PairRateWindow  time.Duration
	OnPairingChange func(added bool)
}

type HTTPService struct {
	configPath      string
	serverOpts      Options
	pairTimeout     time.Duration
	pairRateLimit   int
	pairRateWindow  time.Duration
	onPairingChange func(added bool)

	mcpServer *mcp.Server

	mu         sync.RWMutex
	config     HTTPConfig
	listener   net.Listener
	httpServer *http.Server
	startError string
	closed     bool

	pairMu     sync.Mutex
	pending    map[string]*pairingWaiter // by pairing ID
	pendingKey map[string]string         // normalized client name -> pairing ID
	pairHits   []time.Time               // sliding window for rate limiting
}

// NewHTTPService initializes an HTTPService and loads persisted config from StateDir.
func NewHTTPService(opts HTTPOptions) *HTTPService {
	pairTimeout := opts.PairTimeout
	if pairTimeout <= 0 {
		pairTimeout = DefaultPairTimeout
	}
	pairRateLimit := opts.PairRateLimit
	if pairRateLimit <= 0 {
		pairRateLimit = DefaultPairRateLimit
	}
	pairRateWindow := opts.PairRateWindow
	if pairRateWindow <= 0 {
		pairRateWindow = DefaultPairRateWindow
	}
	serverOpts := opts.ServerOptions
	if serverOpts.StateDir == "" {
		serverOpts.StateDir = opts.StateDir
	}

	var configPath string
	if opts.StateDir != "" {
		configPath = filepath.Join(opts.StateDir, "mcp.json")
	}

	s := &HTTPService{
		configPath:      configPath,
		serverOpts:      serverOpts,
		pairTimeout:     pairTimeout,
		pairRateLimit:   pairRateLimit,
		pairRateWindow:  pairRateWindow,
		onPairingChange: opts.OnPairingChange,
		mcpServer:       NewServer(serverOpts),
		pending:         make(map[string]*pairingWaiter),
		pendingKey:      make(map[string]string),
	}
	s.loadConfig()
	return s
}

func (s *HTTPService) Start() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("http service closed")
	}
	if s.httpServer != nil {
		s.mu.Unlock()
		return nil
	}
	port := s.config.effectivePort()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.startError = err.Error()
		s.mu.Unlock()
		return err
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.listener = ln
	s.httpServer = srv
	s.startError = ""
	s.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return nil
}

// Stop shuts down the HTTP server and cancels any pending pairing requests.
func (s *HTTPService) Stop() error {
	s.mu.Lock()
	s.closed = true
	srv := s.httpServer
	ln := s.listener
	s.httpServer = nil
	s.listener = nil
	s.mu.Unlock()

	s.cancelAllPending()

	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
	if ln != nil {
		return ln.Close()
	}
	return nil
}

func (s *HTTPService) SetPort(port int) error {
	if port < 1024 || port > 65535 {
		return fmt.Errorf("port must be between 1024 and 65535")
	}

	s.mu.Lock()
	wasRunning := s.httpServer != nil || s.startError != ""
	oldSrv := s.httpServer
	s.httpServer = nil
	s.listener = nil
	s.config.Port = port
	if err := s.saveConfigLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	if oldSrv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = oldSrv.Shutdown(ctx)
		cancel()
	}
	if wasRunning {
		return s.Start()
	}
	return nil
}

// Status returns the current server status and list of paired clients.
func (s *HTTPService) Status() HTTPStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	port := s.config.effectivePort()
	clients := make([]PublicClient, 0, len(s.config.Clients))
	for _, c := range s.config.Clients {
		clients = append(clients, PublicClient{
			ID:        c.ID,
			Name:      c.Name,
			CreatedAt: c.CreatedAt,
		})
	}
	return HTTPStatus{
		Running: s.httpServer != nil,
		Port:    port,
		URL:     fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		Error:   s.startError,
		Clients: clients,
	}
}

// RevokeClient removes a paired client by ID so its token is immediately rejected.
func (s *HTTPService) Handler() http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return s.mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		// Reject browser-originated requests and DNS-rebinding attempts.
		if len(r.Header.Values("Origin")) != 0 || !s.allowedHost(r.Host) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}

		switch r.URL.Path {
		case "/meronpan":
			s.handleIdentity(w, r)
		case "/pair":
			s.handlePair(w, r)
		case "/mcp":
			s.handleMCP(w, r, mcpHandler)
		default:
			http.NotFound(w, r)
		}
	})
}

func (s *HTTPService) allowedHost(host string) bool {
	s.mu.RLock()
	port := s.config.effectivePort()
	ln := s.listener
	s.mu.RUnlock()

	if ln != nil {
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port > 0 {
			port = tcpAddr.Port
		}
	}
	portStr := strconv.Itoa(port)
	h, p, err := net.SplitHostPort(host)
	if err != nil || p != portStr {
		return false
	}
	lower := strings.ToLower(h)
	return lower == "127.0.0.1" || lower == "localhost" || lower == "::1"
}

func (s *HTTPService) handleIdentity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"app":             "meronpan",
		"version":         s.serverOpts.Version,
		"protocolVersion": protocol.ProtocolVersion,
	})
}

func (s *HTTPService) handleMCP(w http.ResponseWriter, r *http.Request, mcpHandler http.Handler) {
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Meronpan"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	token := strings.TrimPrefix(auth, "Bearer ")
	if token == "" || !s.authenticateToken(token) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Meronpan"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	// Replies are always JSON here, so accept clients that omit event-stream.
	r.Header.Set("Accept", "application/json, text/event-stream")
	mcpHandler.ServeHTTP(w, r)
}
