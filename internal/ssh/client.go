package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamigo/internal/domain"
)

const (
	// DefaultTimeout is used when DialOptions.Timeout is not specified.
	DefaultTimeout = 15 * time.Second
	// DefaultClientVersion is advertised during SSH protocol handshake.
	DefaultClientVersion = "SSH-2.0-Tamio"
	// DefaultMaxCommandOutputBytes caps stdout/stderr captured per RunCommand call (16 MiB).
	DefaultMaxCommandOutputBytes = 16 * 1024 * 1024
	// DefaultCommandTeardownTimeout bounds waiting for SSH session cleanup when a command is cancelled.
	DefaultCommandTeardownTimeout = 200 * time.Millisecond
)

type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// DialOptions configures an outbound SSH connection.
type DialOptions struct {
	Machine           domain.Machine
	Identity          *domain.Identity
	Passphrase        string // Optional passphrase for encrypted private keys.
	HostKeyChecker    HostKeyChecker
	Timeout           time.Duration
	KeepAliveInterval time.Duration
	ClientVersion     string
}

// Client wraps a connected golang.org/x/crypto/ssh client along with any
// auxiliary transport/agent resources.
type Client struct {
	raw     *ssh.Client
	closers []io.Closer

	closeOnce sync.Once
	stopKA    chan struct{}
}

// Dial connects and authenticates to opts.Machine using pure-Go SSH.
// All Tamio auth modes are supported: none (Tailscale SSH), SSH agent
// (SSH_AUTH_SOCK / 1Password on desktop), private key (+ passphrase), and
// password (including keyboard-interactive).
func Dial(ctx context.Context, opts DialOptions) (*Client, error) {
	if err := opts.Machine.Validate(); err != nil {
		return nil, fmt.Errorf("ssh: invalid machine: %w", err)
	}
	if opts.HostKeyChecker == nil {
		return nil, ErrHostKeyCheckerRequired
	}

	port, err := opts.Machine.Port()
	if err != nil {
		return nil, fmt.Errorf("ssh: invalid port: %w", err)
	}
	host := strings.TrimSpace(opts.Machine.RemoteAddress)
	user := opts.Machine.LoginUsername(opts.Identity)

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	clientVersion := opts.ClientVersion
	if clientVersion == "" {
		clientVersion = DefaultClientVersion
	}

	authMethods, closers, err := buildAuthMethods(opts.Machine, opts.Identity, opts.Passphrase)
	if err != nil {
		return nil, err
	}
	cleanupClosers := func() {
		for _, c := range closers {
			_ = c.Close()
		}
	}

	preferredAlgos, err := opts.HostKeyChecker.PreferredAlgorithms(host, port)
	if err != nil {
		cleanupClosers()
		return nil, err
	}

	cfg := &ssh.ClientConfig{
		User:              user,
		Auth:              authMethods,
		HostKeyCallback:   opts.HostKeyChecker.HostKeyCallback(host, port),
		HostKeyAlgorithms: preferredAlgos,
		Timeout:           timeout,
		ClientVersion:     clientVersion,
	}

	dialCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		dialCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var conn net.Conn
	if proxyCmd := opts.Machine.ProxyCommand(); proxyCmd != "" {
		conn, err = dialProxyCommand(dialCtx, proxyCmd, host, port)
		if err != nil {
			cleanupClosers()
			return nil, err
		}
	} else {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		dialer := net.Dialer{Timeout: timeout}
		conn, err = dialer.DialContext(dialCtx, "tcp", addr)
		if err != nil {
			cleanupClosers()
			return nil, fmt.Errorf("ssh: dial %s: %w", addr, err)
		}
	}

	// Enforce context cancellation during the SSH handshake.
	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-dialCtx.Done():
			_ = conn.Close()
		case <-handshakeDone:
		}
	}()

	targetAddr := net.JoinHostPort(host, strconv.Itoa(port))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, targetAddr, cfg)
	close(handshakeDone)
	if err != nil {
		_ = conn.Close()
		cleanupClosers()
		if dialCtx.Err() != nil {
			return nil, fmt.Errorf("ssh: handshake %s: %w", targetAddr, dialCtx.Err())
		}
		return nil, fmt.Errorf("ssh: handshake %s: %w", targetAddr, err)
	}

	client := &Client{
		raw:     ssh.NewClient(sshConn, chans, reqs),
		closers: closers,
		stopKA:  make(chan struct{}),
	}

	if opts.KeepAliveInterval > 0 {
		go client.keepAliveLoop(opts.KeepAliveInterval)
	}
	return client, nil
}

func buildAuthMethods(machine domain.Machine, identity *domain.Identity, passphrase string) ([]ssh.AuthMethod, []io.Closer, error) {
	if machine.SignsInWithoutCredentials() {
		// golang.org/x/crypto/ssh always attempts the "none" auth method before
		// iterating Auth; an empty slice performs pure "none" authentication.
		return nil, nil, nil
	}
	if identity == nil || !identity.HasCredentials() {
		return nil, nil, ErrNoAuthMethods
	}

	var methods []ssh.AuthMethod
	var closers []io.Closer

	if sock, ok := identity.AgentSocket(); ok {
		method, closer, err := connectAgent(sock, identity.PublicKey)
		if err != nil {
			return nil, nil, err
		}
		methods = append(methods, method)
		closers = append(closers, closer)
		// A pinned agent identity must not fall back to other credentials.
		if identity.PublicKey != "" {
			return methods, closers, nil
		}
	}

	if identity.PrivateKey != "" {
		effectivePass := passphrase
		if effectivePass == "" && identity.Password != "" {
			effectivePass = identity.Password
		}
		signer, err := parsePrivateKeyWithOptionalPassphrase([]byte(identity.PrivateKey), effectivePass)
		if err != nil {
			for _, c := range closers {
				_ = c.Close()
			}
			return nil, nil, err
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}

	if identity.Password != "" && identity.PrivateKey == "" {
		pw := identity.Password
		methods = append(methods,
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = pw
				}
				return answers, nil
			}),
		)
	}

	if len(methods) == 0 {
		for _, c := range closers {
			_ = c.Close()
		}
		return nil, nil, ErrNoAuthMethods
	}
	return methods, closers, nil
}

func parsePrivateKeyWithOptionalPassphrase(pemBytes []byte, passphrase string) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey(pemBytes)
	if err == nil {
		return signer, nil
	}
	var missingErr *ssh.PassphraseMissingError
	if errors.As(err, &missingErr) {
		if passphrase == "" {
			return nil, fmt.Errorf("ssh: private key requires passphrase: %w", err)
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("ssh: decrypt private key: %w", err)
		}
		return signer, nil
	}
	return nil, fmt.Errorf("ssh: parse private key: %w", err)
}

func (c *Client) keepAliveLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-c.stopKA:
			return
		case <-ticker.C:
			_, _, err := c.raw.SendRequest("keepalive@openssh.com", true, nil)
			if err != nil {
				return
			}
		}
	}
}

// RawClient exposes the underlying golang.org/x/crypto/ssh client for SFTP
// and port forwarding layers.
func (c *Client) RawClient() *ssh.Client {
	return c.raw
}

// ServerVersion returns the remote server's SSH identification banner string.
func (c *Client) ServerVersion() string {
	return string(c.raw.ServerVersion())
}

// IsRouterOS reports whether the server is MikroTik RouterOS, whose SSH server
// identifies itself as "SSH-2.0-ROSSSH". It runs exec requests in its own
// scripting language, not in a POSIX shell.
func (c *Client) IsRouterOS() bool {
	return isRouterOSVersion(c.ServerVersion())
}

// IsWindows reports whether the server is Microsoft's OpenSSH for Windows
// ("SSH-2.0-OpenSSH_for_Windows_9.5"). Its login shell is cmd.exe unless the
// owner picked another; neither cmd.exe nor PowerShell reads POSIX syntax.
func (c *Client) IsWindows() bool {
	return isWindowsVersion(c.ServerVersion())
}

func isWindowsVersion(version string) bool {
	return strings.HasPrefix(version, "SSH-2.0-OpenSSH_for_Windows")
}

func isRouterOSVersion(version string) bool {
	software, ok := strings.CutPrefix(strings.TrimSpace(version), "SSH-2.0-")
	software, _, _ = strings.Cut(software, " ") // comments may follow
	return ok && software == "ROSSSH"
}

// Close closes the SSH connection and all auxiliary resources (such as SSH agent
// sockets). It is safe to call multiple times.
func (c *Client) Close() error {
	var firstErr error
	c.closeOnce.Do(func() {
		close(c.stopKA)
		if c.raw != nil {
			if err := c.raw.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				firstErr = err
			}
		}
		for _, cl := range c.closers {
			if err := cl.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	})
	return firstErr
}

// RunCommandOptions configures cancellation and teardown behavior for RunCommandWithOptions.
type RunCommandOptions struct {
	// CloseClientOnCancel closes the underlying SSH client transport if ctx is cancelled
	// while NewSession, Start, Wait, or Close is blocked on a stalled/blackholed peer.
	CloseClientOnCancel bool
	// TeardownTimeout bounds waiting for session cleanup on cancellation or close
	// (defaults to DefaultCommandTeardownTimeout).
	TeardownTimeout time.Duration
}

// RunCommand executes cmd in a fresh SSH exec session and returns its captured
// stdout, stderr, and exit code.
//
// When the remote command runs and exits with a non-zero status code, RunCommand
// returns (stdout, stderr, exitCode, nil). Transport failures, context cancellation,
// or signal termination without exit code return a non-nil error.
// Context cancellation covers the full lifecycle: NewSession, Start, Wait, and Close.
func (c *Client) RunCommand(ctx context.Context, cmd string) (stdout, stderr string, exitCode int, err error) {
	return c.RunCommandWithOptions(ctx, cmd, RunCommandOptions{})
}

// RunCommandWithOptions executes cmd with configurable cancellation and teardown behavior.
func (c *Client) RunCommandWithOptions(ctx context.Context, cmd string, opts RunCommandOptions) (stdout, stderr string, exitCode int, err error) {
	if c == nil || c.raw == nil {
		return "", "", -1, ErrSessionClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", "", -1, err
	}

	teardown := opts.TeardownTimeout
	if teardown <= 0 {
		teardown = DefaultCommandTeardownTimeout
	}

	closeSessionBounded := func(s *ssh.Session) {
		if s == nil {
			return
		}
		closed := make(chan struct{})
		go func() {
			_ = s.Close()
			close(closed)
		}()
		select {
		case <-closed:
		case <-time.After(teardown):
			if opts.CloseClientOnCancel {
				_ = c.Close()
			}
		}
	}

	// Stage 1: NewSession under ctx.
	type sessionResult struct {
		session *ssh.Session
		err     error
	}
	sessCh := make(chan sessionResult, 1)
	go func() {
		s, sErr := c.raw.NewSession()
		sessCh <- sessionResult{session: s, err: sErr}
	}()

	var session *ssh.Session
	select {
	case res := <-sessCh:
		if res.err != nil {
			return "", "", -1, fmt.Errorf("ssh: open exec session: %w", res.err)
		}
		session = res.session
	case <-ctx.Done():
		if opts.CloseClientOnCancel {
			_ = c.Close()
		}
		go func() {
			if res := <-sessCh; res.session != nil {
				_ = res.session.Close()
			}
		}()
		return "", "", -1, ctx.Err()
	}

	outBuf := &cappedBuffer{max: DefaultMaxCommandOutputBytes}
	errBuf := &cappedBuffer{max: DefaultMaxCommandOutputBytes}
	session.Stdout = outBuf
	session.Stderr = errBuf

	// Stage 2: session.Start under ctx.
	startCh := make(chan error, 1)
	go func() {
		startCh <- session.Start(cmd)
	}()

	select {
	case startErr := <-startCh:
		if startErr != nil {
			closeSessionBounded(session)
			return "", "", -1, fmt.Errorf("ssh: start command: %w", startErr)
		}
	case <-ctx.Done():
		if opts.CloseClientOnCancel {
			_ = c.Close()
		}
		go func() {
			_ = session.Close()
		}()
		select {
		case <-startCh:
		case <-time.After(teardown):
			if opts.CloseClientOnCancel {
				_ = c.Close()
			}
		}
		return outBuf.String(), errBuf.String(), -1, ctx.Err()
	}

	// Stage 3: session.Wait under ctx.
	done := make(chan error, 1)
	go func() {
		done <- session.Wait()
	}()

	select {
	case waitErr := <-done:
		closeSessionBounded(session)
		if waitErr == nil {
			return outBuf.String(), errBuf.String(), 0, nil
		}
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			return outBuf.String(), errBuf.String(), exitErr.ExitStatus(), nil
		}
		return outBuf.String(), errBuf.String(), -1, fmt.Errorf("ssh: wait command: %w", waitErr)
	case <-ctx.Done():
		go func() {
			_ = session.Signal(ssh.SIGKILL)
			_ = session.Close()
		}()
		select {
		case <-done:
		case <-time.After(teardown):
			if opts.CloseClientOnCancel {
				_ = c.Close()
			}
		}
		return outBuf.String(), errBuf.String(), -1, ctx.Err()
	}
}

// PTYOptions configures an interactive PTY terminal session.
type PTYOptions struct {
	Term    string
	Cols    int
	Rows    int
	Env     map[string]string
	Command string // Optional command instead of default login shell.
}

// PTYSession wraps an interactive SSH PTY session as an io.ReadWriteCloser with
// dynamic window resizing, suitable for MyGo plugins/terminal and mobile terminals.
type PTYSession struct {
	session *ssh.Session
	stdin   io.WriteCloser
	stdout  io.Reader
	pr      *io.PipeReader

	closeOnce sync.Once
	waitOnce  sync.Once
	waitErr   error
	done      chan struct{}
}

// OpenPTY allocates a remote PTY and launches an interactive shell (or opts.Command).
func (c *Client) OpenPTY(ctx context.Context, opts PTYOptions) (*PTYSession, error) {
	if c == nil || c.raw == nil {
		return nil, ErrSessionClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	term := strings.TrimSpace(opts.Term)
	if term == "" {
		term = "xterm-256color"
	}
	cols := opts.Cols
	if cols <= 0 {
		cols = 80
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = 24
	}

	session, err := c.raw.NewSession()
	if err != nil {
		return nil, fmt.Errorf("ssh: open pty session: %w", err)
	}

	for k, v := range opts.Env {
		if err := session.Setenv(k, v); err != nil {
			// Server AcceptEnv restrictions are expected on some hosts; do not abort
			// unless session itself is broken, which RequestPty will surface immediately.
			_ = err
		}
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty(term, rows, cols, modes); err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("ssh: request pty (%s %dx%d): %w", term, cols, rows, err)
	}

	stdin, err := session.StdinPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("ssh: pty stdin pipe: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("ssh: pty stdout pipe: %w", err)
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("ssh: pty stderr pipe: %w", err)
	}

	if opts.Command != "" {
		err = session.Start(opts.Command)
	} else {
		err = session.Shell()
	}
	if err != nil {
		_ = session.Close()
		return nil, fmt.Errorf("ssh: start pty shell: %w", err)
	}

	// Merge stdout and stderr into a single reader pipe for terminal emulators.
	pr, pw := io.Pipe()
	var wg sync.WaitGroup
	wg.Add(2)
	copyOut := func(src io.Reader) {
		defer wg.Done()
		_, _ = io.Copy(pw, src)
	}
	go copyOut(stdout)
	go copyOut(stderr)
	go func() {
		wg.Wait()
		_ = pw.Close()
	}()

	p := &PTYSession{
		session: session,
		stdin:   stdin,
		stdout:  pr,
		pr:      pr,
		done:    make(chan struct{}),
	}

	go func() {
		p.waitOnce.Do(func() {
			p.waitErr = session.Wait()
		})
		close(p.done)
	}()

	// Respect context cancellation by closing the session cleanly.
	if ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = p.Close()
			case <-p.done:
			}
		}()
	}

	return p, nil
}

// Read reads terminal output bytes from the remote PTY.
func (p *PTYSession) Read(b []byte) (int, error) {
	return p.stdout.Read(b)
}

// Write sends user input bytes to the remote PTY.
func (p *PTYSession) Write(b []byte) (int, error) {
	return p.stdin.Write(b)
}

// Resize informs the remote PTY of a terminal dimension change.
func (p *PTYSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("ssh: invalid pty size %dx%d", cols, rows)
	}
	if err := p.session.WindowChange(rows, cols); err != nil {
		return fmt.Errorf("ssh: pty resize %dx%d: %w", cols, rows, err)
	}
	return nil
}

// Wait blocks until the remote shell exits and returns its exit error, if any.
func (p *PTYSession) Wait() error {
	<-p.done
	return p.waitErr
}

// Close closes stdin, output pipe, and terminates the underlying SSH session.
func (p *PTYSession) Close() error {
	var err error
	p.closeOnce.Do(func() {
		_ = p.stdin.Close()
		if p.pr != nil {
			_ = p.pr.Close()
		}
		err = p.session.Close()
		if errors.Is(err, io.EOF) {
			err = nil
		}
	})
	return err
}

// Ensure *PTYSession implements io.ReadWriteCloser.
var _ io.ReadWriteCloser = (*PTYSession)(nil)
