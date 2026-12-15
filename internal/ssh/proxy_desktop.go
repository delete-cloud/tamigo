//go:build (darwin && !ios) || (linux && !android) || windows || freebsd || openbsd || netbsd

package ssh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ValidateProxyCommand validates a ProxyCommand template against Tamio's
// supported expansion tokens (%h, %p, %%) and safe hostname rules.
func ValidateProxyCommand(command, host string) error {
	if !isSafeHost(host) {
		return fmt.Errorf("ssh: unsafe host %q for ProxyCommand", host)
	}
	if strings.TrimSpace(command) == "" {
		return fmt.Errorf("ssh: ProxyCommand must not be empty")
	}
	if strings.ContainsAny(command, "\x00\r\n") {
		return fmt.Errorf("ssh: ProxyCommand contains invalid control characters")
	}
	for i := 0; i < len(command); i++ {
		if command[i] == '%' {
			if i+1 >= len(command) {
				return fmt.Errorf("ssh: ProxyCommand has trailing '%%'")
			}
			next := command[i+1]
			if next != 'h' && next != 'p' && next != '%' {
				return fmt.Errorf("ssh: unsupported ProxyCommand token %%%c (only %%h, %%p, %%%% are supported)", next)
			}
			i++
		}
	}
	return nil
}

// ExpandProxyCommand expands %h, %p, and %% in command after validation.
func ExpandProxyCommand(command, host string, port int) (string, error) {
	if err := ValidateProxyCommand(command, host); err != nil {
		return "", err
	}
	if port < 1 || port > 65535 {
		return "", fmt.Errorf("ssh: invalid port %d for ProxyCommand", port)
	}
	portStr := strconv.Itoa(port)
	var b strings.Builder
	b.Grow(len(command) + len(host) + len(portStr))
	for i := 0; i < len(command); i++ {
		if command[i] == '%' && i+1 < len(command) {
			switch command[i+1] {
			case 'h':
				b.WriteString(host)
			case 'p':
				b.WriteString(portStr)
			case '%':
				b.WriteByte('%')
			}
			i++
			continue
		}
		b.WriteByte(command[i])
	}
	return b.String(), nil
}

func isSafeHost(host string) bool {
	if host == "" || strings.HasPrefix(host, "-") {
		return false
	}
	for _, r := range host {
		ok := (r >= 'A' && r <= 'Z') ||
			(r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '-' || r == '_' || r == ':' || r == '[' || r == ']'
		if !ok {
			return false
		}
	}
	return true
}

// dialProxyCommand starts a local ProxyCommand subprocess and wraps its stdin/stdout
// pipes as a net.Conn suitable for ssh.NewClientConn.
func dialProxyCommand(ctx context.Context, command, host string, port int) (net.Conn, error) {
	expanded, err := ExpandProxyCommand(command, host, port)
	if err != nil {
		return nil, err
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", expanded)
	} else {
		cmd = exec.Command("/bin/sh", "-c", expanded)
	}
	configureProxyProcessGroup(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("ssh: proxy stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("ssh: proxy stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("ssh: proxy stderr pipe: %w", err)
	}
	var stderrBuf limitedBuffer
	stderrBuf.max = 4096

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderrPipe.Close()
		return nil, fmt.Errorf("ssh: start ProxyCommand: %w", err)
	}

	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		_, _ = io.Copy(&stderrBuf, stderrPipe)
	}()

	pc := &proxyConn{
		cmd:        cmd,
		stdin:      stdin,
		stdout:     stdout,
		stderr:     stderrPipe,
		stderrDone: stderrDone,
		stderrBuf:  &stderrBuf,
		localAddr:  proxyAddr("proxy-local"),
		remAddr:    proxyAddr(net.JoinHostPort(host, strconv.Itoa(port))),
	}

	// If ctx is already canceled before returning, tear down immediately.
	if err := ctx.Err(); err != nil {
		_ = pc.Close()
		return nil, err
	}
	return pc, nil
}

type proxyConn struct {
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	stderr     io.ReadCloser
	stderrDone chan struct{}
	stderrBuf  *limitedBuffer
	localAddr  net.Addr
	remAddr    net.Addr

	closeOnce sync.Once
	closeErr  error
}

func (p *proxyConn) Read(b []byte) (int, error) {
	n, err := p.stdout.Read(b)
	if err != nil && n == 0 {
		if msg := strings.TrimSpace(p.stderrBuf.String()); msg != "" {
			return 0, fmt.Errorf("%w (ProxyCommand stderr: %s)", err, msg)
		}
	}
	return n, err
}

func (p *proxyConn) Write(b []byte) (int, error) {
	return p.stdin.Write(b)
}

func (p *proxyConn) Close() error {
	p.closeOnce.Do(func() {
		_ = p.stdin.Close()
		killProxyProcessGroup(p.cmd)
		_ = p.stderr.Close()
		_ = p.stdout.Close()
		waitDone := make(chan struct{})
		go func() {
			defer close(waitDone)
			_ = p.cmd.Wait()
		}()
		select {
		case <-waitDone:
		case <-time.After(2 * time.Second):
		}
		select {
		case <-p.stderrDone:
		case <-time.After(500 * time.Millisecond):
		}
	})
	return p.closeErr
}

func (p *proxyConn) LocalAddr() net.Addr  { return p.localAddr }
func (p *proxyConn) RemoteAddr() net.Addr { return p.remAddr }

func (p *proxyConn) SetDeadline(_ time.Time) error      { return nil }
func (p *proxyConn) SetReadDeadline(_ time.Time) error  { return nil }
func (p *proxyConn) SetWriteDeadline(_ time.Time) error { return nil }

type proxyAddr string

func (a proxyAddr) Network() string { return "proxycommand" }
func (a proxyAddr) String() string  { return string(a) }

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rem := l.max - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}
