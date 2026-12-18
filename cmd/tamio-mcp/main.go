package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/mcp"
)

var (
	defaultSocketPathFn   = mcp.DefaultEndpointPath
	launchAppFn           = launchTamigoApp
	defaultAutoLaunchWait = 15 * time.Second
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

type config struct {
	socketPath   string
	endpointPath string
	wait         time.Duration
	noLaunch     bool
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var cfg config
	fs := flag.NewFlagSet("tamigo-mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.socketPath, "socket", "", "Unix domain socket path for Tamigo's MCP server")
	fs.StringVar(&cfg.endpointPath, "endpoint", "", "Loopback bearer-token endpoint JSON file path")
	fs.DurationVar(&cfg.wait, "wait", 0, "Wait up to this duration for Tamigo's MCP server to become reachable")
	fs.BoolVar(&cfg.noLaunch, "no-launch", false, "Do not attempt to auto-launch Tamigo in the background when unreachable")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := dialWithRetry(ctx, cfg)
	if err != nil {
		fmt.Fprintf(stderr, "Tamigo's MCP server is not running (%v). Open Tamigo and turn on Settings > MCP > MCP server.\n", err)
		return 1
	}
	defer func() { _ = conn.Close() }()

	if err := bridge(ctx, conn, stdin, stdout); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(stderr, "tamigo-mcp relay error: %v\n", err)
		return 1
	}
	return 0
}

func shouldAutoLaunch(cfg config) bool {
	if cfg.noLaunch || launchAppFn == nil {
		return false
	}
	if firstNonEmpty(cfg.endpointPath, os.Getenv("TAMIGO_MCP_ENDPOINT"), os.Getenv("TAMIO_MCP_ENDPOINT")) != "" {
		return false
	}
	defaultSock, err := defaultSocketPathFn()
	if err != nil || strings.TrimSpace(defaultSock) == "" {
		return false
	}
	explicitSock := firstNonEmpty(
		cfg.socketPath,
		os.Getenv("TAMIGO_MCP_SOCKET"),
		os.Getenv("TAMIGO_SOCKET"),
		os.Getenv("TAMIO_MCP_SOCKET"),
		os.Getenv("TAMIO_SOCKET"),
	)
	if explicitSock == "" {
		return true
	}
	return filepath.Clean(explicitSock) == filepath.Clean(defaultSock)
}

func dialWithRetry(ctx context.Context, cfg config) (net.Conn, error) {
	conn, err := dialTarget(ctx, cfg)
	if err == nil {
		return conn, nil
	}

	wait := cfg.wait
	if shouldAutoLaunch(cfg) {
		if launchErr := launchAppFn(ctx); launchErr == nil {
			if wait < defaultAutoLaunchWait {
				wait = defaultAutoLaunchWait
			}
		}
	}
	if wait <= 0 {
		return nil, err
	}

	deadline := time.Now().Add(wait)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	lastErr := err
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			conn, err = dialTarget(ctx, cfg)
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
	}
	return nil, lastErr
}

type closeWriter interface {
	CloseWrite() error
}

// bridge relays bidirectional JSON-RPC traffic between stdin/stdout and conn.
// When stdin reaches EOF, it half-closes the write side of conn so pending server
// replies finish flushing to stdout before returning.
func bridge(ctx context.Context, conn net.Conn, stdin io.Reader, stdout io.Writer) error {
	ctxDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-ctxDone:
		}
	}()
	defer close(ctxDone)

	inErrCh := make(chan error, 1)
	go func() {
		_, err := io.Copy(conn, stdin)
		if cw, ok := conn.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
		inErrCh <- err
	}()

	_, outErr := io.Copy(stdout, conn)
	// Ensure stdin goroutine completes if conn closed first; if stdin is an os.File
	// blocking on read, don't hang forever after server closes connection.
	select {
	case inErr := <-inErrCh:
		if outErr != nil {
			return outErr
		}
		return inErr
	case <-time.After(250 * time.Millisecond):
		return outErr
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
