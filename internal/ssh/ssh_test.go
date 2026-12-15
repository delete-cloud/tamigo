package ssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

type testSSHServerConfig struct {
	hostSigner   ssh.Signer
	password     string
	kbdPass      string
	allowedPub   ssh.PublicKey
	allowNone    bool
	onExec       func(cmd string, stdout, stderr io.Writer) int
	onWindowSize func(cols, rows int)
}

type testSSHServer struct {
	addr     string
	host     string
	port     int
	listener net.Listener
	mu       sync.Mutex
	cfg      testSSHServerConfig
	wg       sync.WaitGroup
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return signer
}

func startTestSSHServer(t *testing.T, cfg testSSHServerConfig) *testSSHServer {
	t.Helper()
	if cfg.hostSigner == nil {
		cfg.hostSigner = newSigner(t)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	srv := &testSSHServer{
		addr:     ln.Addr().String(),
		host:     host,
		port:     port,
		listener: ln,
		cfg:      cfg,
	}

	srv.wg.Add(1)
	go srv.acceptLoop()
	t.Cleanup(func() {
		_ = ln.Close()
		srv.wg.Wait()
	})
	return srv
}

func (s *testSSHServer) rotateHostKey(signer ssh.Signer) {
	s.mu.Lock()
	s.cfg.hostSigner = signer
	s.mu.Unlock()
}

func (s *testSSHServer) buildSSHConfig() *ssh.ServerConfig {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()

	sc := &ssh.ServerConfig{
		NoClientAuth: cfg.allowNone,
	}
	if cfg.password != "" {
		sc.PasswordCallback = func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == cfg.password {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad password")
		}
	}
	if cfg.kbdPass != "" {
		sc.KeyboardInteractiveCallback = func(_ ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			ans, err := challenge("user", "inst", []string{"Password:"}, []bool{false})
			if err != nil || len(ans) != 1 || ans[0] != cfg.kbdPass {
				return nil, fmt.Errorf("bad kbd password")
			}
			return &ssh.Permissions{}, nil
		}
	}
	if cfg.allowedPub != nil {
		want := cfg.allowedPub.Marshal()
		sc.PublicKeyCallback = func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), want) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unknown public key")
		}
	}
	sc.AddHostKey(cfg.hostSigner)
	return sc
}

func (s *testSSHServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer c.Close()
			sConn, chans, reqs, err := ssh.NewServerConn(c, s.buildSSHConfig())
			if err != nil {
				return
			}
			defer sConn.Close()
			go ssh.DiscardRequests(reqs)
			for newCh := range chans {
				if newCh.ChannelType() != "session" {
					_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
					continue
				}
				ch, chReqs, err := newCh.Accept()
				if err != nil {
					continue
				}
				go s.handleSession(ch, chReqs)
			}
		}(conn)
	}
}

func (s *testSSHServer) handleSession(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			if len(req.Payload) < 4 {
				_ = req.Reply(false, nil)
				return
			}
			cmdLen := binary.BigEndian.Uint32(req.Payload[:4])
			cmd := string(req.Payload[4 : 4+cmdLen])
			_ = req.Reply(true, nil)

			s.mu.Lock()
			handler := s.cfg.onExec
			s.mu.Unlock()
			exitCode := 0
			if handler != nil {
				exitCode = handler(cmd, ch, ch.Stderr())
			} else {
				_, _ = io.WriteString(ch, "exec:"+cmd)
			}
			var exitPayload [4]byte
			binary.BigEndian.PutUint32(exitPayload[:], uint32(exitCode))
			_, _ = ch.SendRequest("exit-status", false, exitPayload[:])
			return
		case "pty-req":
			_ = req.Reply(true, nil)
		case "window-change":
			if len(req.Payload) >= 8 {
				cols := int(binary.BigEndian.Uint32(req.Payload[0:4]))
				rows := int(binary.BigEndian.Uint32(req.Payload[4:8]))
				s.mu.Lock()
				cb := s.cfg.onWindowSize
				s.mu.Unlock()
				if cb != nil {
					cb(cols, rows)
				}
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "shell":
			_ = req.Reply(true, nil)
			go func() {
				buf := make([]byte, 1024)
				for {
					n, err := ch.Read(buf)
					if n > 0 {
						_, _ = ch.Write([]byte("echo:" + string(buf[:n])))
					}
					if err != nil {
						var exitPayload [4]byte
						_, _ = ch.SendRequest("exit-status", false, exitPayload[:])
						_ = ch.Close()
						return
					}
				}
			}()
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func makeMachine(host string, port int) domain.Machine {
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "test-host",
		RemoteAddress: host,
		RemotePort:    strconv.Itoa(port),
		Attachment:    make(map[string]string),
	}
	m.SetUsername("ops")
	return m
}

func TestGenerateEd25519KeyAndAuth(t *testing.T) {
	privPEM, pubLine, err := GenerateEd25519Key("ops@tamio")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	if !strings.HasPrefix(privPEM, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("unexpected private PEM header: %q", privPEM[:40])
	}
	if !strings.HasPrefix(pubLine, "ssh-ed25519 ") || !strings.HasSuffix(pubLine, " ops@tamio") {
		t.Fatalf("unexpected public key line: %q", pubLine)
	}

	derived, err := PublicKeyFromPrivate(privPEM, "")
	if err != nil {
		t.Fatalf("PublicKeyFromPrivate: %v", err)
	}
	if !strings.HasPrefix(pubLine, derived) {
		t.Fatalf("derived public key %q does not match %q", derived, pubLine)
	}

	pubKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pubLine))
	if err != nil {
		t.Fatalf("ParseAuthorizedKey: %v", err)
	}
	srv := startTestSSHServer(t, testSSHServerConfig{allowedPub: pubKey})

	store := NewMemoryKnownHostStore()
	checker, err := NewTOFUChecker(store, true)
	if err != nil {
		t.Fatalf("NewTOFUChecker: %v", err)
	}

	id := &domain.Identity{
		ID:         uuid.New(),
		Username:   "ops",
		PrivateKey: privPEM,
		PublicKey:  pubLine,
	}
	client, err := Dial(context.Background(), DialOptions{
		Machine:        makeMachine(srv.host, srv.port),
		Identity:       id,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial with generated ed25519 key: %v", err)
	}
	defer client.Close()

	out, _, code, err := client.RunCommand(context.Background(), "hello")
	if err != nil || code != 0 || out != "exec:hello" {
		t.Fatalf("RunCommand = (%q, code=%d, err=%v), want (exec:hello, 0, nil)", out, code, err)
	}
}

func TestDialAuthModesPasswordKbdNoneEncryptedKeyAndAgent(t *testing.T) {
	t.Run("password", func(t *testing.T) {
		srv := startTestSSHServer(t, testSSHServerConfig{password: "secret-pw"})
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
		c, err := Dial(context.Background(), DialOptions{
			Machine:        makeMachine(srv.host, srv.port),
			Identity:       &domain.Identity{ID: uuid.New(), Password: "secret-pw"},
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial password: %v", err)
		}
		_ = c.Close()
	})

	t.Run("keyboard-interactive", func(t *testing.T) {
		srv := startTestSSHServer(t, testSSHServerConfig{kbdPass: "pam-pass"})
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
		c, err := Dial(context.Background(), DialOptions{
			Machine:        makeMachine(srv.host, srv.port),
			Identity:       &domain.Identity{ID: uuid.New(), Password: "pam-pass"},
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial keyboard-interactive: %v", err)
		}
		_ = c.Close()
	})

	t.Run("none-tailscale", func(t *testing.T) {
		srv := startTestSSHServer(t, testSSHServerConfig{allowNone: true})
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
		m := makeMachine(srv.host, srv.port)
		m.SetSignsInWithoutCredentials(true)
		c, err := Dial(context.Background(), DialOptions{
			Machine:        m,
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial none auth: %v", err)
		}
		_ = c.Close()
	})

	t.Run("encrypted-private-key", func(t *testing.T) {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatalf("ed25519: %v", err)
		}
		block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "enc", []byte("vault-pass"))
		if err != nil {
			t.Fatalf("MarshalPrivateKeyWithPassphrase: %v", err)
		}
		encPEM := string(pem.EncodeToMemory(block))
		sshPub, _ := ssh.NewPublicKey(pub)
		srv := startTestSSHServer(t, testSSHServerConfig{allowedPub: sshPub})
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)

		// Missing passphrase must fail fast.
		_, err = Dial(context.Background(), DialOptions{
			Machine:        makeMachine(srv.host, srv.port),
			Identity:       &domain.Identity{ID: uuid.New(), PrivateKey: encPEM},
			HostKeyChecker: checker,
		})
		if err == nil {
			t.Fatal("expected error when passphrase is missing")
		}

		// Correct passphrase succeeds.
		c, err := Dial(context.Background(), DialOptions{
			Machine:        makeMachine(srv.host, srv.port),
			Identity:       &domain.Identity{ID: uuid.New(), PrivateKey: encPEM},
			Passphrase:     "vault-pass",
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial encrypted key: %v", err)
		}
		_ = c.Close()
	})

	if runtime.GOOS != "windows" {
		t.Run("ssh-agent-socket", func(t *testing.T) {
			pub, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatalf("ed25519: %v", err)
			}
			sshPub, _ := ssh.NewPublicKey(pub)
			kr := agent.NewKeyring()
			if err := kr.Add(agent.AddedKey{PrivateKey: priv, Comment: "agent-test"}); err != nil {
				t.Fatalf("keyring add: %v", err)
			}

			sockDir, err := os.MkdirTemp("/tmp", "ts-*")
			if err != nil {
				t.Fatalf("mkdirtemp: %v", err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
			sockPath := filepath.Join(sockDir, "a.sock")
			ln, err := net.Listen("unix", sockPath)
			if err != nil {
				t.Fatalf("listen unix agent: %v", err)
			}
			defer ln.Close()
			go func() {
				for {
					conn, err := ln.Accept()
					if err != nil {
						return
					}
					go func(c net.Conn) {
						defer c.Close()
						_ = agent.ServeAgent(kr, c)
					}(conn)
				}
			}()

			srv := startTestSSHServer(t, testSSHServerConfig{allowedPub: sshPub})
			checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
			id := &domain.Identity{ID: uuid.New(), Attachment: map[string]string{}}
			id.SetAgentSocket(&sockPath)

			c, err := Dial(context.Background(), DialOptions{
				Machine:        makeMachine(srv.host, srv.port),
				Identity:       id,
				HostKeyChecker: checker,
			})
			if err != nil {
				t.Fatalf("Dial via explicit agent socket: %v", err)
			}
			_ = c.Close()

			// Also verify default SSH_AUTH_SOCK resolution (empty socket string).
			t.Setenv("SSH_AUTH_SOCK", sockPath)
			emptySock := ""
			idEnv := &domain.Identity{ID: uuid.New(), Attachment: map[string]string{}}
			idEnv.SetAgentSocket(&emptySock)
			cEnv, err := Dial(context.Background(), DialOptions{
				Machine:        makeMachine(srv.host, srv.port),
				Identity:       idEnv,
				HostKeyChecker: checker,
			})
			if err != nil {
				t.Fatalf("Dial via SSH_AUTH_SOCK: %v", err)
			}
			_ = cEnv.Close()
		})
	}
}

func TestStrictTOFUHostKeyVerification(t *testing.T) {
	srv := startTestSSHServer(t, testSSHServerConfig{password: "pw"})
	store := NewMemoryKnownHostStore()
	checker, err := NewTOFUChecker(store, true)
	if err != nil {
		t.Fatalf("NewTOFUChecker: %v", err)
	}
	machine := makeMachine(srv.host, srv.port)
	id := &domain.Identity{ID: uuid.New(), Password: "pw"}

	// Nil HostKeyChecker must fail fast.
	if _, err := Dial(context.Background(), DialOptions{Machine: machine, Identity: id}); !errors.Is(err, ErrHostKeyCheckerRequired) {
		t.Fatalf("expected ErrHostKeyCheckerRequired, got %v", err)
	}

	// First connect trusts and saves host key.
	c1, err := Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("first TOFU dial failed: %v", err)
	}
	_ = c1.Close()

	algos, err := checker.PreferredAlgorithms(srv.host, srv.port)
	if err != nil || len(algos) == 0 || algos[0] != "ssh-ed25519" {
		t.Fatalf("PreferredAlgorithms = (%v, %v), want ssh-ed25519 first", algos, err)
	}

	// Second connect with same key succeeds.
	c2, err := Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("second dial with matching key failed: %v", err)
	}
	_ = c2.Close()

	// Rotate server host key -> MUST reject with ErrHostKeyMismatch!
	srv.rotateHostKey(newSigner(t))
	_, err = Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("expected ErrHostKeyMismatch after key rotation, got %v", err)
	}
	var hkErr *HostKeyError
	if !errors.As(err, &hkErr) || hkErr.Saved == nil || hkErr.Offered.Fingerprint() == hkErr.Saved.Fingerprint() {
		t.Fatalf("expected structured HostKeyError with distinct saved & offered keys, got %+v", hkErr)
	}
	if _, hasRefused := checker.RefusedKey(srv.host, srv.port); !hasRefused {
		t.Fatal("expected RefusedKey to record rejected host key")
	}

	// Forget host key -> next connect trusts new key.
	if err := checker.Forget(srv.host, srv.port); err != nil {
		t.Fatalf("Forget: %v", err)
	}
	c3, err := Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("dial after Forget failed: %v", err)
	}
	_ = c3.Close()

	// Non-TOFU strict checker rejects unseen host with ErrHostKeyUnknown.
	strictChecker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), false)
	_, err = Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: strictChecker,
	})
	if !errors.Is(err, ErrHostKeyUnknown) {
		t.Fatalf("expected ErrHostKeyUnknown on strict unseen host, got %v", err)
	}
}

func TestRunCommandAndPTYSession(t *testing.T) {
	var (
		mu       sync.Mutex
		lastCols int
		lastRows int
		resized  = make(chan struct{}, 1)
	)
	srv := startTestSSHServer(t, testSSHServerConfig{
		password: "pw",
		onExec: func(cmd string, stdout, stderr io.Writer) int {
			switch cmd {
			case "fail":
				_, _ = io.WriteString(stdout, "partial-out")
				_, _ = io.WriteString(stderr, "boom-err")
				return 42
			case "slow":
				time.Sleep(5 * time.Second)
				return 0
			default:
				_, _ = io.WriteString(stdout, "ok:"+cmd)
				return 0
			}
		},
		onWindowSize: func(cols, rows int) {
			mu.Lock()
			lastCols = cols
			lastRows = rows
			mu.Unlock()
			select {
			case resized <- struct{}{}:
			default:
			}
		},
	})

	checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
	c, err := Dial(context.Background(), DialOptions{
		Machine:        makeMachine(srv.host, srv.port),
		Identity:       &domain.Identity{ID: uuid.New(), Password: "pw"},
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()

	// Non-zero exit code returns captured stdout/stderr + exitCode with nil transport error.
	stdout, stderr, code, err := c.RunCommand(context.Background(), "fail")
	if err != nil {
		t.Fatalf("RunCommand fail unexpected error: %v", err)
	}
	if stdout != "partial-out" || stderr != "boom-err" || code != 42 {
		t.Fatalf("RunCommand fail = (%q, %q, %d), want (partial-out, boom-err, 42)", stdout, stderr, code)
	}

	// Context cancel interrupts slow command.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, _, err = c.RunCommand(cancelCtx, "slow")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on slow cmd, got %v", err)
	}

	// Interactive PTY read/write + Resize.
	pty, err := c.OpenPTY(context.Background(), PTYOptions{Term: "xterm-256color", Cols: 100, Rows: 30})
	if err != nil {
		t.Fatalf("OpenPTY: %v", err)
	}
	defer pty.Close()

	if _, err := pty.Write([]byte("ping")); err != nil {
		t.Fatalf("pty.Write: %v", err)
	}
	buf := make([]byte, 64)
	n, err := pty.Read(buf)
	if err != nil {
		t.Fatalf("pty.Read: %v", err)
	}
	if string(buf[:n]) != "echo:ping" {
		t.Fatalf("pty.Read = %q, want echo:ping", string(buf[:n]))
	}

	if err := pty.Resize(140, 45); err != nil {
		t.Fatalf("pty.Resize: %v", err)
	}
	select {
	case <-resized:
		mu.Lock()
		gotCols, gotRows := lastCols, lastRows
		mu.Unlock()
		if gotCols != 140 || gotRows != 45 {
			t.Fatalf("server saw resize %dx%d, want 140x45", gotCols, gotRows)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window-change event")
	}
}

func TestProxyCommandExpansionValidationAndDial(t *testing.T) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		t.Skip("desktop-only proxy test")
	}
	expanded, err := ExpandProxyCommand("nc %h %p %%literal", "10.0.0.5", 2222)
	if err != nil {
		t.Fatalf("ExpandProxyCommand: %v", err)
	}
	if expanded != "nc 10.0.0.5 2222 %literal" {
		t.Fatalf("expanded = %q", expanded)
	}
	if _, err := ExpandProxyCommand("nc %r@%h %p", "10.0.0.5", 22); err == nil {
		t.Fatal("expected error for unsupported %r token")
	}
	if _, err := ExpandProxyCommand("nc %h %p", "-badhost", 22); err == nil {
		t.Fatal("expected error for leading-dash unsafe host")
	}

	// Real ProxyCommand dial test on macOS/Linux using nc if present.
	if _, err := os.Stat("/usr/bin/nc"); err == nil {
		srv := startTestSSHServer(t, testSSHServerConfig{password: "pw"})
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
		m := makeMachine(srv.host, srv.port)
		m.SetProxyCommand("/usr/bin/nc %h %p")
		c, err := Dial(context.Background(), DialOptions{
			Machine:        m,
			Identity:       &domain.Identity{ID: uuid.New(), Password: "pw"},
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial via ProxyCommand: %v", err)
		}
		out, _, code, err := c.RunCommand(context.Background(), "via-proxy")
		_ = c.Close()
		if err != nil || code != 0 || out != "exec:via-proxy" {
			t.Fatalf("proxy RunCommand = (%q, %d, %v)", out, code, err)
		}
	}
}

func TestParseSSHConfig(t *testing.T) {
	cfg := `
# Global default before any Host block
User globaluser

Host prod-web prod-api
    HostName 10.10.0.5
    Port 2222
    User deploy
    IdentityFile ~/.ssh/id_prod
    IdentityFile "~/.ssh/my key.pem"
    ProxyCommand cloudflared access ssh --hostname %h

Host staging
    HostName=10.20.0.8
    IdentityAgent "~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock"

Host *.internal !bastion
    Port 2200

Host db.internal
    HostName 10.30.0.9

Host *
    User fallbackuser
    Port 2299
    ProxyCommand none

Match host prod-web
    Port 9999
`
	machines, err := ParseSSHConfig(strings.NewReader(cfg))
	if err != nil {
		t.Fatalf("ParseSSHConfig: %v", err)
	}
	// Wildcards (*.internal, !bastion, *) must NOT appear as standalone machines.
	if len(machines) != 4 {
		t.Fatalf("got %d machines (%+v), want 4", len(machines), machines)
	}

	byName := make(map[string]domain.Machine, len(machines))
	for _, m := range machines {
		byName[m.Name] = m
	}

	web := byName["prod-web"]
	if web.RemoteAddress != "10.10.0.5" || web.RemotePort != "2222" {
		t.Fatalf("prod-web addr/port = %s:%s, want 10.10.0.5:2222", web.RemoteAddress, web.RemotePort)
	}
	// First-value-wins: top-level "User globaluser" appeared BEFORE "Host prod-web"!
	if web.Username() != "globaluser" {
		t.Fatalf("prod-web user = %q, want globaluser (OpenSSH first-value-wins)", web.Username())
	}
	if web.ProxyCommand() != "cloudflared access ssh --hostname %h" {
		t.Fatalf("prod-web proxy = %q", web.ProxyCommand())
	}
	if web.Attachment[AttachmentKeyIdentityFile] != "~/.ssh/id_prod" {
		t.Fatalf("prod-web identity_file = %q", web.Attachment[AttachmentKeyIdentityFile])
	}
	if !strings.Contains(web.Attachment[AttachmentKeyIdentityFiles], "~/.ssh/my key.pem") {
		t.Fatalf("prod-web identity_files = %q", web.Attachment[AttachmentKeyIdentityFiles])
	}

	stg := byName["staging"]
	// staging inherits Port 2299 from Host * (first matching Port for staging), and globaluser.
	if stg.RemoteAddress != "10.20.0.8" || stg.RemotePort != "2299" {
		t.Fatalf("staging = %s:%s, want 10.20.0.8:2299", stg.RemoteAddress, stg.RemotePort)
	}
	if stg.Attachment[AttachmentKeyIdentityAgent] != domain.OnePasswordAgentSocket {
		t.Fatalf("staging identity_agent = %q", stg.Attachment[AttachmentKeyIdentityAgent])
	}
	// ProxyCommand none should not set a proxy command.
	if stg.ProxyCommand() != "" {
		t.Fatalf("staging proxy = %q, want empty", stg.ProxyCommand())
	}

	db := byName["db.internal"]
	if db.RemotePort != "2200" {
		t.Fatalf("db.internal port = %s, want 2200 from *.internal", db.RemotePort)
	}

	// Syntax errors must fail fast.
	if _, err := ParseSSHConfig(strings.NewReader("Host bad\n  Port 99999\n")); err == nil {
		t.Fatal("expected error for invalid port")
	}
	if _, err := ParseSSHConfig(strings.NewReader("Host bad\n  IdentityFile \"unclosed\n")); err == nil {
		t.Fatal("expected error for unclosed quote")
	}
}
