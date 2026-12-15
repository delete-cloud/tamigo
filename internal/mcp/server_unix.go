//go:build unix && !ios && !android

package mcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const defaultBundleID = "sb.moe.tamigo"

// DefaultEndpointPath returns the default Unix domain socket path for Tamigo's MCP server.
// Honors TAMIGO_MCP_SOCKET and TAMIGO_SOCKET overrides (with legacy TAMIO_* fallbacks).
func DefaultEndpointPath() (string, error) {
	for _, key := range []string{"TAMIGO_MCP_SOCKET", "TAMIGO_SOCKET", "TAMIO_MCP_SOCKET", "TAMIO_SOCKET"} {
		if p := strings.TrimSpace(os.Getenv(key)); p != "" {
			return p, nil
		}
	}
	if runtime.GOOS == "darwin" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve user home dir: %w", err)
		}
		bundleID := strings.TrimSpace(os.Getenv("TAMIGO_BUNDLE_ID"))
		if bundleID == "" {
			bundleID = strings.TrimSpace(os.Getenv("TAMIO_BUNDLE_ID"))
		}
		if bundleID == "" {
			bundleID = defaultBundleID
		}
		return filepath.Join(home, "Library", "Application Support", bundleID, "agent.sock"), nil
	}
	if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		return filepath.Join(runtimeDir, "tamigo", "agent.sock"), nil
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(cfgDir, "tamigo", "agent.sock"), nil
}

// Transport serves Tamigo's MCP Server over a mode-0600 Unix domain socket with peer UID verification.
type Transport struct {
	server         *Server
	socketPath     string
	listener       *net.UnixListener
	maxConnections int

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	running bool
	conns   map[*net.UnixConn]struct{}
	wg      sync.WaitGroup
}

func (t *Transport) maxConns() int {
	if t.maxConnections > 0 {
		return t.maxConnections
	}
	if t.server != nil && t.server.maxConnections > 0 {
		return t.server.maxConnections
	}
	return MaxConnections
}

// StartTransport binds a Unix domain socket at socketPath (0600 perms) and starts serving MCP requests.
// If socketPath is empty, DefaultEndpointPath is used.
func StartTransport(server *Server, socketPath string) (*Transport, error) {
	if server == nil {
		return nil, fmt.Errorf("%w: server must not be nil", ErrInvalidArguments)
	}
	if strings.TrimSpace(socketPath) == "" {
		var err error
		socketPath, err = DefaultEndpointPath()
		if err != nil {
			return nil, err
		}
	}

	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return nil, fmt.Errorf("create socket directory: %w", err)
	}

	// Only unlink an existing socket file; never delete an unrelated regular file or directory.
	if info, err := os.Lstat(socketPath); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("refusing to overwrite non-socket path %s", socketPath)
		}
		if err := os.Remove(socketPath); err != nil {
			return nil, fmt.Errorf("remove stale socket %s: %w", socketPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat socket path %s: %w", socketPath, err)
	}

	addr, err := net.ResolveUnixAddr("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("resolve unix socket %s: %w", socketPath, err)
	}
	ln, err := net.ListenUnix("unix", addr)
	if err != nil {
		return nil, fmt.Errorf("listen unix socket %s: %w", socketPath, err)
	}
	// Do not let Go's net.UnixListener auto-unlink unexpectedly outside our controlled Close().
	ln.SetUnlinkOnClose(false)

	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(socketPath)
		return nil, fmt.Errorf("chmod socket 0600 %s: %w", socketPath, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t := &Transport{
		server:         server,
		socketPath:     socketPath,
		listener:       ln,
		maxConnections: server.maxConnections,
		ctx:            ctx,
		cancel:         cancel,
		running:        true,
		conns:          make(map[*net.UnixConn]struct{}),
	}
	t.wg.Add(1)
	go t.acceptLoop()
	return t, nil
}

// Endpoint returns the active Unix domain socket path.
func (t *Transport) Endpoint() string {
	return t.socketPath
}

// IsRunning reports whether the Unix socket listener is running.
func (t *Transport) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

// Close stops accepting connections, closes active clients, waits for handlers, and removes the socket.
func (t *Transport) Close() error {
	t.mu.Lock()
	if !t.running {
		t.mu.Unlock()
		return nil
	}
	t.running = false
	conns := make([]*net.UnixConn, 0, len(t.conns))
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

	if err := os.Remove(t.socketPath); err != nil && !errors.Is(err, os.ErrNotExist) && closeErr == nil {
		closeErr = err
	}
	return closeErr
}

func (t *Transport) acceptLoop() {
	defer t.wg.Done()
	defer func() {
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	}()
	var backoff time.Duration
	for {
		conn, err := t.listener.AcceptUnix()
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
		if err := verifyPeerUID(conn); err != nil {
			_ = conn.Close()
			continue
		}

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
		go func(c *net.UnixConn) {
			defer t.wg.Done()
			defer func() {
				t.mu.Lock()
				delete(t.conns, c)
				t.mu.Unlock()
				_ = c.Close()
			}()
			serveConn(t.ctx, c, t.server)
		}(conn)
	}
}
