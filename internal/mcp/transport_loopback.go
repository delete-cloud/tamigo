//go:build !ios && !android

package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	loopbackAuthPrefix  = "AUTH "
	loopbackAuthOK      = "OK"
	loopbackAuthTimeout = 5 * time.Second
)

// LoopbackEndpoint is written with 0600 permissions for localhost TCP + bearer token auth
// (used natively on Windows and testable on every desktop OS).
type LoopbackEndpoint struct {
	Address string `json:"address"`
	Token   string `json:"token"`
	PID     int    `json:"pid"`
}

// LoopbackTransport listens on 127.0.0.1 with a per-session random bearer token stored in a 0600 file.
type LoopbackTransport struct {
	server         *Server
	endpointPath   string
	address        string
	token          string
	listener       net.Listener
	maxConnections int

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	running bool
	conns   map[net.Conn]struct{}
	wg      sync.WaitGroup
}

func (t *LoopbackTransport) maxConns() int {
	if t.maxConnections > 0 {
		return t.maxConnections
	}
	if t.server != nil && t.server.maxConnections > 0 {
		return t.server.maxConnections
	}
	return MaxConnections
}

// StartLoopbackTransport starts a localhost TCP MCP server and writes endpointPath (0600).
func StartLoopbackTransport(server *Server, endpointPath string) (*LoopbackTransport, error) {
	if server == nil {
		return nil, fmt.Errorf("%w: server must not be nil", ErrInvalidArguments)
	}
	if strings.TrimSpace(endpointPath) == "" {
		return nil, fmt.Errorf("%w: endpoint path must not be empty", ErrInvalidArguments)
	}

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("generate session bearer token: %w", err)
	}
	token := hex.EncodeToString(tokenBytes)

	if err := os.MkdirAll(filepath.Dir(endpointPath), 0o700); err != nil {
		return nil, fmt.Errorf("create endpoint directory: %w", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback tcp: %w", err)
	}

	ep := LoopbackEndpoint{
		Address: ln.Addr().String(),
		Token:   token,
		PID:     os.Getpid(),
	}
	if err := writeEndpointFile(endpointPath, ep); err != nil {
		_ = ln.Close()
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	t := &LoopbackTransport{
		server:         server,
		endpointPath:   endpointPath,
		address:        ep.Address,
		token:          token,
		listener:       ln,
		maxConnections: server.maxConnections,
		ctx:            ctx,
		cancel:         cancel,
		running:        true,
		conns:          make(map[net.Conn]struct{}),
	}

	t.wg.Add(1)
	go t.acceptLoop()
	return t, nil
}

// Endpoint returns the path to the 0600 endpoint JSON file.
func (t *LoopbackTransport) Endpoint() string {
	return t.endpointPath
}

// Address returns the bound 127.0.0.1:<port> address.
func (t *LoopbackTransport) Address() string {
	return t.address
}

// IsRunning reports whether the transport is actively accepting connections.
func (t *LoopbackTransport) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

// Close shuts down the listener, closes active clients, waits for handlers, and deletes the endpoint file.
func (t *LoopbackTransport) Close() error {
	t.mu.Lock()
	if !t.running {
		t.mu.Unlock()
		return nil
	}
	t.running = false
	conns := make([]net.Conn, 0, len(t.conns))
	for c := range t.conns {
		conns = append(conns, c)
	}
	t.mu.Unlock()

	t.cancel()
	closeErr := t.listener.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	t.wg.Wait()

	if err := os.Remove(t.endpointPath); err != nil && !errors.Is(err, os.ErrNotExist) && closeErr == nil {
		closeErr = err
	}
	return closeErr
}

func (t *LoopbackTransport) acceptLoop() {
	defer t.wg.Done()
	defer func() {
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	}()
	var backoff time.Duration
	for {
		conn, err := t.listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || t.ctx.Err() != nil || !t.IsRunning() {
				return
			}
			var ok bool
			backoff, ok = waitAcceptBackoff(t.ctx, backoff)
			if !ok {
				return
			}
			continue
		}
		backoff = 0
		t.mu.Lock()
		if !t.running {
			t.mu.Unlock()
			_ = conn.Close()
			return
		}
		if len(t.conns) >= t.maxConns() {
			t.mu.Unlock()
			_ = conn.Close()
			continue
		}
		t.conns[conn] = struct{}{}
		t.mu.Unlock()

		t.wg.Add(1)
		go func(c net.Conn) {
			defer t.wg.Done()
			defer func() {
				t.mu.Lock()
				delete(t.conns, c)
				t.mu.Unlock()
				_ = c.Close()
			}()
			if err := t.authenticateConn(c); err != nil {
				return
			}
			serveConn(t.ctx, c, t.server)
		}(conn)
	}
}

func (t *LoopbackTransport) authenticateConn(conn net.Conn) error {
	if err := conn.SetDeadline(time.Now().Add(loopbackAuthTimeout)); err != nil {
		return err
	}
	line, err := readUnbufferedLine(conn, 1024)
	if err != nil {
		return ErrUnauthorizedPeer
	}
	if !strings.HasPrefix(line, loopbackAuthPrefix) {
		return ErrUnauthorizedPeer
	}
	got := strings.TrimPrefix(line, loopbackAuthPrefix)
	if subtle.ConstantTimeCompare([]byte(got), []byte(t.token)) != 1 {
		return ErrUnauthorizedPeer
	}
	if _, err := io.WriteString(conn, loopbackAuthOK+"\n"); err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	return nil
}

// readUnbufferedLine reads one newline-terminated line byte-by-byte without over-reading
// subsequent pipelined JSON-RPC bytes from conn.
func readUnbufferedLine(r io.Reader, limit int) (string, error) {
	buf := make([]byte, 0, 128)
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n > 0 {
			if b[0] == '\n' {
				return strings.TrimSuffix(string(buf), "\r"), nil
			}
			if len(buf) >= limit {
				return "", errLineTooLarge
			}
			buf = append(buf, b[0])
		}
		if err != nil {
			return "", err
		}
	}
}

// ReadLoopbackEndpoint reads and validates a loopback endpoint file, enforcing
// that the address resolves to a literal loopback IP with a valid TCP port.
func ReadLoopbackEndpoint(path string) (LoopbackEndpoint, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return LoopbackEndpoint{}, err
	}
	var ep LoopbackEndpoint
	if err := json.Unmarshal(data, &ep); err != nil {
		return LoopbackEndpoint{}, fmt.Errorf("parse loopback endpoint %s: %w", path, err)
	}
	addr := strings.TrimSpace(ep.Address)
	tok := strings.TrimSpace(ep.Token)
	if addr == "" || tok == "" {
		return LoopbackEndpoint{}, fmt.Errorf("loopback endpoint %s missing address or token", path)
	}
	if strings.ContainsAny(tok, "\r\n") {
		return LoopbackEndpoint{}, fmt.Errorf("loopback endpoint %s contains invalid token", path)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return LoopbackEndpoint{}, fmt.Errorf("invalid loopback endpoint address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return LoopbackEndpoint{}, fmt.Errorf("invalid loopback endpoint port %q", portStr)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return LoopbackEndpoint{}, fmt.Errorf("loopback endpoint address %q must be a loopback IP", addr)
	}
	ep.Address = addr
	ep.Token = tok
	return ep, nil
}

// DialLoopbackEndpoint connects to a LoopbackTransport endpoint file and completes bearer token auth.
func DialLoopbackEndpoint(ctx context.Context, endpointPath string) (net.Conn, error) {
	ep, err := ReadLoopbackEndpoint(endpointPath)
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", ep.Address)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(loopbackAuthTimeout)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := io.WriteString(conn, loopbackAuthPrefix+ep.Token+"\n"); err != nil {
		_ = conn.Close()
		return nil, err
	}
	line, err := readUnbufferedLine(conn, 256)
	if err != nil || strings.TrimSpace(line) != loopbackAuthOK {
		_ = conn.Close()
		return nil, ErrUnauthorizedPeer
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func writeEndpointFile(path string, ep LoopbackEndpoint) error {
	data, err := json.Marshal(ep)
	if err != nil {
		return fmt.Errorf("marshal loopback endpoint: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".agent-endpoint-*")
	if err != nil {
		return fmt.Errorf("create temp endpoint file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	// Apply owner-only permissions (0600 on Unix, protected owner-only NTFS DACL on Windows)
	// BEFORE writing the bearer token so the secret is never exposed on disk.
	if err := restrictEndpointFile(tmpPath); err != nil {
		cleanup()
		return fmt.Errorf("restrict temp endpoint file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp endpoint file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp endpoint file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp endpoint file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename endpoint file: %w", err)
	}
	if err := restrictEndpointFile(path); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("restrict endpoint file: %w", err)
	}
	return nil
}
