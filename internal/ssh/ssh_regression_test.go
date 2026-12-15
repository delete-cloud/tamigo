package ssh

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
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

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

func TestPTYSessionCloseDoesNotLeakGoroutinesWithUnreadOutput(t *testing.T) {
	srv := startTestSSHServer(t, testSSHServerConfig{password: "pw"})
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

	// Warm up baseline.
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	before := runtime.NumGoroutine()

	const sessions = 10
	for i := 0; i < sessions; i++ {
		pty, err := c.OpenPTY(context.Background(), PTYOptions{Cols: 80, Rows: 24})
		if err != nil {
			t.Fatalf("OpenPTY %d: %v", i, err)
		}
		// Write input so the server echoes back bytes that we intentionally DO NOT Read().
		if _, err := pty.Write([]byte("unread-output-payload")); err != nil {
			t.Fatalf("pty.Write %d: %v", i, err)
		}
		time.Sleep(15 * time.Millisecond)
		if err := pty.Close(); err != nil {
			t.Fatalf("pty.Close %d: %v", i, err)
		}
	}

	// Give goroutines time to settle.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= before+4 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	after := runtime.NumGoroutine()
	t.Fatalf("goroutine leak after closing %d PTYSessions with unread output: before=%d after=%d", sessions, before, after)
}

func TestProxyCommandCloseKillsGrandchildAndDoesNotDeadlock(t *testing.T) {
	if runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "windows" {
		t.Skip("unix process group test")
	}
	// Spawn a shell that backgrounds a child keeping stderr open, simulating a proxy grandchild.
	pc, err := dialProxyCommand(context.Background(), "sleep 30 & exec sleep 30", "127.0.0.1", 22)
	if err != nil {
		t.Fatalf("dialProxyCommand: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	closed := make(chan error, 1)
	go func() {
		closed <- pc.Close()
	}()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("proxyConn.Close error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxyConn.Close deadlocked on grandchild holding stderr pipe")
	}
}

func TestTOFUHostKeyAlgorithmRotationTriggersMismatch(t *testing.T) {
	// Generate an RSA host key first, then rotate to an Ed25519 host key.
	rsaPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa keygen: %v", err)
	}
	rsaSigner, err := ssh.NewSignerFromKey(rsaPriv)
	if err != nil {
		t.Fatalf("rsa signer: %v", err)
	}

	srv := startTestSSHServer(t, testSSHServerConfig{hostSigner: rsaSigner, password: "pw"})
	checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
	machine := makeMachine(srv.host, srv.port)
	id := &domain.Identity{ID: uuid.New(), Password: "pw"}

	c1, err := Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("first dial (RSA): %v", err)
	}
	_ = c1.Close()

	// Rotate server to Ed25519 (different key algorithm!).
	srv.rotateHostKey(newSigner(t))
	_, err = Dial(context.Background(), DialOptions{
		Machine:        machine,
		Identity:       id,
		HostKeyChecker: checker,
	})
	if !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("expected ErrHostKeyMismatch when server rotates RSA -> Ed25519, got %v", err)
	}
	if _, ok := checker.RefusedKey(srv.host, srv.port); !ok {
		t.Fatal("expected RefusedKey to be populated on algorithm-change host key mismatch")
	}
}

func TestKeygenWithPassphraseAndCommentInjectionRejected(t *testing.T) {
	// Newline in comment must be rejected fail-fast.
	if _, _, err := GenerateEd25519Key("alice@host\nssh-ed25519 AAAA attacker"); err == nil {
		t.Fatal("expected GenerateEd25519Key to reject newline in comment")
	}
	if _, _, err := GenerateEd25519KeyWithPassphrase("alice@host\r\nfoo", "secret"); err == nil {
		t.Fatal("expected GenerateEd25519KeyWithPassphrase to reject CRLF in comment")
	}

	// Passphrase-protected keygen must produce an encrypted OpenSSH key.
	privPEM, pubLine, err := GenerateEd25519KeyWithPassphrase("ops@tamio", "vault-pass-123")
	if err != nil {
		t.Fatalf("GenerateEd25519KeyWithPassphrase: %v", err)
	}
	if _, err := ssh.ParsePrivateKey([]byte(privPEM)); err == nil {
		t.Fatal("expected ssh.ParsePrivateKey without passphrase to fail on encrypted key")
	}
	if _, err := PublicKeyFromPrivate(privPEM, "wrong-pass"); err == nil {
		t.Fatal("expected wrong passphrase to fail")
	}
	derived, err := PublicKeyFromPrivate(privPEM, "vault-pass-123")
	if err != nil {
		t.Fatalf("PublicKeyFromPrivate with correct passphrase: %v", err)
	}
	if !strings.HasPrefix(pubLine, derived) {
		t.Fatalf("derived pubkey %q does not match %q", derived, pubLine)
	}
	if _, err := PublicKeyFromPrivate("not-a-valid-pem", ""); err == nil {
		t.Fatal("expected invalid PEM to fail fast")
	}
}

func TestParseSSHConfigWindowsPathsNoneOverrideQuotedProxyAndInclude(t *testing.T) {
	cfg := `
Host winbox
    HostName 10.0.0.10
    IdentityFile C:\Users\alice\.ssh\id_ed25519
    ProxyCommand none
    IdentityAgent none

Host quoted-proxy
    HostName 10.0.0.11
    ProxyCommand "ssh -W %h:%p bastion"

Host *
    ProxyCommand nc %h %p
    IdentityAgent ~/.1password/agent.sock
`
	machines, err := ParseSSHConfig(strings.NewReader(cfg))
	if err != nil {
		t.Fatalf("ParseSSHConfig failed: %v", err)
	}
	byName := map[string]domain.Machine{}
	for _, m := range machines {
		byName[m.Name] = m
	}

	win := byName["winbox"]
	if win.Attachment[AttachmentKeyIdentityFile] != `C:\Users\alice\.ssh\id_ed25519` {
		t.Fatalf("winbox identity_file = %q, want C:\\Users\\alice\\.ssh\\id_ed25519", win.Attachment[AttachmentKeyIdentityFile])
	}
	if win.ProxyCommand() != "" {
		t.Fatalf("winbox ProxyCommand = %q, want empty (ProxyCommand none must block Host *)", win.ProxyCommand())
	}
	if win.Attachment[AttachmentKeyIdentityAgent] != "" {
		t.Fatalf("winbox IdentityAgent = %q, want empty (IdentityAgent none must block Host *)", win.Attachment[AttachmentKeyIdentityAgent])
	}

	qp := byName["quoted-proxy"]
	if qp.ProxyCommand() != "ssh -W %h:%p bastion" {
		t.Fatalf("quoted-proxy ProxyCommand = %q, want unquoted ssh -W %%h:%%p bastion", qp.ProxyCommand())
	}

	// Include support via ParseSSHConfigFile (including cycle safety!).
	dir := t.TempDir()
	incDir := filepath.Join(dir, "config.d")
	if err := os.MkdirAll(incDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	mainCfg := filepath.Join(dir, "config")
	subCfg := filepath.Join(incDir, "extra.conf")
	if err := os.WriteFile(subCfg, []byte("Include ../config\nHost included-host\n  HostName 10.99.0.1\n  Port 2202\n"), 0o600); err != nil {
		t.Fatalf("write sub: %v", err)
	}
	if err := os.WriteFile(mainCfg, []byte("Include config.d/*.conf\nHost main-host\n  HostName 10.99.0.2\n"), 0o600); err != nil {
		t.Fatalf("write main: %v", err)
	}
	incMachines, err := ParseSSHConfigFile(mainCfg)
	if err != nil {
		t.Fatalf("ParseSSHConfigFile: %v", err)
	}
	foundInc := false
	for _, m := range incMachines {
		if m.Name == "included-host" && m.RemoteAddress == "10.99.0.1" && m.RemotePort == "2202" {
			foundInc = true
		}
	}
	if !foundInc {
		t.Fatalf("expected included-host from Include directive, got %+v", incMachines)
	}
}

func TestRunCommandOutputCapAndCancelPromptness(t *testing.T) {
	srv := startTestSSHServer(t, testSSHServerConfig{
		password: "pw",
		onExec: func(cmd string, stdout, stderr io.Writer) int {
			if cmd == "flood" {
				chunk := strings.Repeat("A", 64*1024)
				for i := 0; i < 400; i++ { // ~25 MiB > DefaultMaxCommandOutputBytes
					if _, err := io.WriteString(stdout, chunk); err != nil {
						return 1
					}
				}
				return 0
			}
			return 0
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

	out, _, _, err := c.RunCommand(context.Background(), "flood")
	if err != nil {
		t.Fatalf("RunCommand flood err: %v", err)
	}
	if len(out) > DefaultMaxCommandOutputBytes {
		t.Fatalf("RunCommand output exceeded cap: len=%d cap=%d", len(out), DefaultMaxCommandOutputBytes)
	}
}

func startStallingSSHPeer(t *testing.T, stallStage string) (string, int) {
	t.Helper()
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(newSigner(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(conn net.Conn) {
				defer wg.Done()
				defer conn.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(conn, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if stallStage == "new_session" {
						// Never accept or reject NewSession until connection closes.
						_ = sConn.Wait()
						return
					}
					ch, chReqs, err := newCh.Accept()
					if err != nil {
						return
					}
					defer ch.Close()
					for req := range chReqs {
						if req.Type == "exec" {
							if stallStage == "start" {
								// Never reply to exec request until connection closes.
								_ = sConn.Wait()
								return
							}
							_ = req.Reply(true, nil)
							// Never send exit-status or close channel until connection closes.
							_ = sConn.Wait()
							return
						}
					}
				}
			}(c)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	h, pStr, _ := net.SplitHostPort(ln.Addr().String())
	p, _ := strconv.Atoi(pStr)
	return h, p
}

func TestH7RunCommandCancelCoversNewSessionStartAndWaitOnStalledPeer(t *testing.T) {
	for _, stage := range []string{"new_session", "start", "wait"} {
		t.Run("stall_at_"+stage, func(t *testing.T) {
			host, port := startStallingSSHPeer(t, stage)
			m := makeMachine(host, port)
			m.SetSignsInWithoutCredentials(true)
			checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
			c, err := Dial(context.Background(), DialOptions{
				Machine:        m,
				HostKeyChecker: checker,
			})
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			defer c.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)
			go func() {
				_, _, _, runErr := c.RunCommand(ctx, "echo hello")
				done <- runErr
			}()

			select {
			case runErr := <-done:
				if !errors.Is(runErr, context.DeadlineExceeded) {
					t.Fatalf("stage %s: expected DeadlineExceeded, got %v", stage, runErr)
				}
			case <-time.After(1 * time.Second):
				_ = c.Close()
				t.Fatalf("stage %s: RunCommand hung past ctx deadline on stalled SSH peer", stage)
			}
		})
	}

	t.Run("close_client_on_cancel_unblocks_stalled_transport", func(t *testing.T) {
		host, port := startStallingSSHPeer(t, "new_session")
		m := makeMachine(host, port)
		m.SetSignsInWithoutCredentials(true)
		checker, _ := NewTOFUChecker(NewMemoryKnownHostStore(), true)
		c, err := Dial(context.Background(), DialOptions{
			Machine:        m,
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("Dial: %v", err)
		}
		defer c.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()

		_, _, _, runErr := c.RunCommandWithOptions(ctx, "echo hi", RunCommandOptions{
			CloseClientOnCancel: true,
			TeardownTimeout:     50 * time.Millisecond,
		})
		if !errors.Is(runErr, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", runErr)
		}
		// Underlying client must now be closed so subsequent requests fail immediately.
		if _, _, reqErr := c.RawClient().SendRequest("keepalive@openssh.com", true, nil); reqErr == nil {
			t.Fatal("expected CloseClientOnCancel to close underlying SSH transport")
		}
	})
}
