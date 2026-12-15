package sftp

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
)

func TestDownloadPathTraversalAndSymlinkProtection(t *testing.T) {
	// 1. Validate ResolvePlacement / download path guard against Windows-style traversal and "a/..".
	for _, bad := range []string{"..\\..\\evil.exe", "a/..", "..", ".", "", "sub/file.txt", "bad\x00name", "C:evil.exe"} {
		if err := ValidateEntryName(bad); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("ValidateEntryName(%q) = %v, want ErrInvalidPath", bad, err)
		}
	}
	baseCheckDir := t.TempDir()
	for _, escape := range []string{
		baseCheckDir,
		filepath.Dir(baseCheckDir),
		filepath.Join(baseCheckDir, "..", "escape.txt"),
	} {
		if err := EnsureContainedLocalPath(baseCheckDir, escape); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("EnsureContainedLocalPath(%q, %q) = %v, want ErrInvalidPath", baseCheckDir, escape, err)
		}
	}
	if err := EnsureContainedLocalPath(baseCheckDir, filepath.Join(baseCheckDir, "ok.txt")); err != nil {
		t.Fatalf("EnsureContainedLocalPath valid child failed: %v", err)
	}

	// 2. Download over an existing local symlink target must fail fast and NEVER overwrite symlink target.
	srv := startTestSFTPServer(t, "dl-sec")
	remoteFile := path.Join(srv.rootDir, "payload.txt")
	if err := os.WriteFile(remoteFile, []byte("NEW-DATA"), 0o644); err != nil {
		t.Fatalf("write remote: %v", err)
	}

	outsideDir := t.TempDir()
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("ORIGINAL-SECRET"), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}

	destDir := t.TempDir()
	symlinkTarget := filepath.Join(destDir, "payload.txt")
	if err := os.Symlink(outsideSecret, symlinkTarget); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on windows: %v", err)
		}
		t.Fatalf("create symlink: %v", err)
	}

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = sc.Close() })
		return NewClient(sc)
	}

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	jobID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionDownload,
		Sources:     []string{remoteFile},
		From:        &srv.machine,
		Destination: destDir,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	prog, err := q.Wait(context.Background(), jobID)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if prog.State != StateFailed {
		t.Fatalf("expected download onto existing local symlink to FAIL, got state=%s err=%q", prog.State, prog.Error)
	}
	got, err := os.ReadFile(outsideSecret)
	if err != nil || string(got) != "ORIGINAL-SECRET" {
		t.Fatalf("outside symlink target was modified: got=%q err=%v", string(got), err)
	}
}

func TestSameServerSamePathRelayDoesNotTruncateAndRejectsSelfNesting(t *testing.T) {
	srv := startTestSFTPServer(t, "relay-self")
	srcDir := path.Join(srv.rootDir, "docs")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	srcFile := path.Join(srcDir, "important.txt")
	if err := os.WriteFile(srcFile, []byte("precious-content"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		t.Cleanup(func() { _ = sc.Close() })
		return NewClient(sc)
	}

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	// 1. Same-server same-path file relay (docs/important.txt -> docs with CollisionReplace)
	// MUST fail fast and MUST NOT truncate important.txt to 0 bytes!
	jobID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionRelay,
		Sources:     []string{srcFile},
		From:        &srv.machine,
		To:          &srv.machine,
		Destination: srcDir,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue same-path relay: %v", err)
	}
	prog, err := q.Wait(context.Background(), jobID)
	if err != nil {
		t.Fatalf("Wait same-path relay: %v", err)
	}
	if prog.State != StateFailed {
		t.Fatalf("expected same-server same-path relay to FAIL, got state=%s", prog.State)
	}
	got, err := os.ReadFile(srcFile)
	if err != nil || string(got) != "precious-content" {
		t.Fatalf("source file was truncated/corrupted: got=%q err=%v", string(got), err)
	}

	// 2. Directory self-nesting: relay docs -> docs/sub MUST fail fast.
	nestedDest := path.Join(srcDir, "sub")
	nestID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionRelay,
		Sources:     []string{srcDir},
		From:        &srv.machine,
		To:          &srv.machine,
		Destination: nestedDest,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue nested relay: %v", err)
	}
	nestProg, err := q.Wait(context.Background(), nestID)
	if err != nil {
		t.Fatalf("Wait nested relay: %v", err)
	}
	if nestProg.State != StateFailed {
		t.Fatalf("expected self-nesting relay to FAIL, got state=%s", nestProg.State)
	}
}

func TestMeasureRemotePathSymlinkLoopAndDanglingSymlinkAndRemoveGuard(t *testing.T) {
	srv := startTestSFTPServer(t, "sym-srv")
	sshClient, sc := srv.dialSFTP(t)
	defer sshClient.Close()
	defer sc.Close()

	// 1. Remove must reject ".", "..", and "/".
	for _, bad := range []string{"", "/", ".", "..", "a/.."} {
		if err := sc.Remove(bad); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("Remove(%q) = %v, want ErrInvalidPath", bad, err)
		}
	}

	// 2. Symlink loop + dangling symlink inside remote directory must NOT infinite-loop or abort download!
	tree := filepath.Join(srv.rootDir, "tree")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tree, "real.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Symlink(".", filepath.Join(tree, "loop")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink unavailable: %v", err)
		}
		t.Fatalf("symlink loop: %v", err)
	}
	if err := os.Symlink("/does/not/exist/anywhere", filepath.Join(tree, "dangling")); err != nil {
		t.Fatalf("symlink dangling: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		bytes, files, err := measureRemotePath(context.Background(), sc, tree, 0)
		if err != nil {
			done <- err
			return
		}
		if files != 1 || bytes != 5 {
			done <- errors.New("unexpected count")
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("measureRemotePath on symlink loop/dangling failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("measureRemotePath hung on symlink loop")
	}

	// Verify download of tree succeeds and copies real.txt without looping or failing.
	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		c, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		return NewClientOwned(c)
	}
	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	dst := t.TempDir()
	jid, err := q.Enqueue(TransferRequest{
		Direction:   DirectionDownload,
		Sources:     []string{tree},
		From:        &srv.machine,
		Destination: dst,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	p, err := q.Wait(context.Background(), jid)
	if err != nil || p.State != StateDone {
		t.Fatalf("download tree with symlinks = (%+v, %v), want StateDone", p, err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "tree", "real.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("real.txt = (%q, %v), want hello", string(got), err)
	}
}

func TestNewClientOwnedClosesUnderlyingSSHConnection(t *testing.T) {
	srv := startTestSFTPServer(t, "owned-srv")
	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        srv.machine,
		Identity:       srv.identity,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}

	sc, err := NewClientOwned(sshClient)
	if err != nil {
		t.Fatalf("NewClientOwned: %v", err)
	}
	if err := sc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Underlying SSH connection MUST be closed now: SendRequest must fail!
	_, _, reqErr := sshClient.RawClient().SendRequest("keepalive@openssh.com", true, nil)
	if reqErr == nil {
		t.Fatal("expected underlying SSH client to be closed after NewClientOwned().Close(), but SendRequest succeeded")
	}
	_ = uuid.Nil
}

// startCustomHandlerSFTPServer launches a real SSH+SFTP server backed by pkgsftp.NewRequestServer.
func startCustomHandlerSFTPServer(t *testing.T, name string, handlers pkgsftp.Handlers) (domain.Machine, *domain.Identity) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(c, sc)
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
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
								_ = req.Reply(true, nil)
								rs := pkgsftp.NewRequestServer(ch, handlers)
								_ = rs.Serve()
								_ = rs.Close()
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          name,
		RemoteAddress: host,
		RemotePort:    strconv.Itoa(port),
		Attachment:    map[string]string{},
	}
	m.SetUsername("sftpuser")
	m.SetSignsInWithoutCredentials(true)
	return m, nil
}

func TestC3SameServerRelayAncestorWipeRejected(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	machine, _ := startCustomHandlerSFTPServer(t, "c3-ancestor", handlers)

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        machine,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		return NewClientOwned(sc)
	}

	// Seed /data/report/data (file) and /data/keep.txt inside the virtual SFTP root "/".
	setupClient, err := opener(context.Background(), machine)
	if err != nil {
		t.Fatalf("open setup client: %v", err)
	}
	if err := setupClient.Mkdir("/data/report"); err != nil {
		t.Fatalf("mkdir /data/report: %v", err)
	}
	if err := setupClient.WriteTextFile("/data/report/data", []byte("precious-nested-payload")); err != nil {
		t.Fatalf("write /data/report/data: %v", err)
	}
	if err := setupClient.WriteTextFile("/data/keep.txt", []byte("sibling-must-survive")); err != nil {
		t.Fatalf("write /data/keep.txt: %v", err)
	}
	_ = setupClient.Close()

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	// Relay /data/report/data -> / under CollisionReplace!
	// Target path is /data, which is an ancestor directory of /data/report/data.
	// Must fail fast with ErrInvalidPath and NEVER wipe /data or /data/report/data!
	jobID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionRelay,
		Sources:     []string{"/data/report/data"},
		From:        &machine,
		To:          &machine,
		Destination: "/",
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	prog, err := q.Wait(context.Background(), jobID)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if prog.State != StateFailed {
		t.Fatalf("expected relay of /data/report/data -> / to FAIL, got state=%s err=%q", prog.State, prog.Error)
	}
	if !strings.Contains(prog.Error, ErrInvalidPath.Error()) {
		t.Fatalf("expected error containing %q, got %q", ErrInvalidPath.Error(), prog.Error)
	}

	verifyClient, err := opener(context.Background(), machine)
	if err != nil {
		t.Fatalf("open verify client: %v", err)
	}
	defer verifyClient.Close()

	statData, err := verifyClient.Stat("/data")
	if err != nil || !statData.IsDir {
		t.Fatalf("/data directory was wiped or altered: stat=(%+v, %v)", statData, err)
	}
	gotSrc, err := verifyClient.ReadTextFile("/data/report/data", 1024)
	if err != nil || string(gotSrc) != "precious-nested-payload" {
		t.Fatalf("/data/report/data was lost or corrupted: got=(%q, %v)", string(gotSrc), err)
	}
	gotSibling, err := verifyClient.ReadTextFile("/data/keep.txt", 1024)
	if err != nil || string(gotSibling) != "sibling-must-survive" {
		t.Fatalf("/data/keep.txt was wiped: got=(%q, %v)", string(gotSibling), err)
	}
}

type failingTmpRenameCmd struct {
	inner pkgsftp.FileCmder
}

func (f failingTmpRenameCmd) Filecmd(r *pkgsftp.Request) error {
	if r.Method == "Rename" && strings.Contains(path.Base(r.Filepath), ".tamio-part-") {
		return fmt.Errorf("injected rename failure for %s -> %s", r.Filepath, r.Target)
	}
	return f.inner.Filecmd(r)
}

func TestH6AtomicRemoteRenamePreservesOriginalOnFailure(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	handlers.FileCmd = failingTmpRenameCmd{inner: handlers.FileCmd}
	machine, _ := startCustomHandlerSFTPServer(t, "h6-rename", handlers)

	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        machine,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	sc, err := NewClientOwned(sshClient)
	if err != nil {
		t.Fatalf("NewClientOwned: %v", err)
	}
	defer sc.Close()

	if err := sc.WriteTextFile("/target.txt", []byte("ORIGINAL-IMPORTANT-DATA")); err != nil {
		t.Fatalf("write target: %v", err)
	}
	tmpPath := "/.tamio-part-new-upload"
	if err := sc.WriteTextFile(tmpPath, []byte("NEW-UPLOAD-DATA")); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	if err := atomicRemoteRename(sc, tmpPath, "/target.txt"); err == nil {
		t.Fatal("expected atomicRemoteRename to fail when tmp->dst rename fails")
	}

	// Original /target.txt MUST still exist and retain its original content intact!
	got, err := sc.ReadTextFile("/target.txt", 1024)
	if err != nil {
		t.Fatalf("original /target.txt was LOST after failed atomicRemoteRename: %v", err)
	}
	if string(got) != "ORIGINAL-IMPORTANT-DATA" {
		t.Fatalf("original /target.txt corrupted: got=%q, want ORIGINAL-IMPORTANT-DATA", string(got))
	}

	// No stale .tamigo-bak.* file should remain after rollback.
	entries, err := sc.ListDir("/")
	if err != nil {
		t.Fatalf("ListDir /: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name, ".tamigo-bak.") {
			t.Fatalf("unexpected leftover backup file after restore: %s", e.Name)
		}
	}
}

// startBlackholeSFTPServer accepts SSH + SFTP INIT/VERSION, then blackholes the SFTP channel
// (never sends EOF or replies to subsequent packets) until the underlying SSH connection closes.
func startBlackholeSFTPServer(t *testing.T) domain.Machine {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(c, sc)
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
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type == "subsystem" && len(req.Payload) >= 4 && string(req.Payload[4:]) == "sftp" {
								_ = req.Reply(true, nil)
								// Read the client's SSH_FXP_INIT packet (9 bytes: len=5, type=1, ver=3).
								buf := make([]byte, 9)
								if _, err := ch.Read(buf); err != nil {
									return
								}
								// Reply with SSH_FXP_VERSION (len=5, type=2, ver=3).
								_, _ = ch.Write([]byte{0, 0, 0, 5, 2, 0, 0, 0, 3})
								// Now blackhole the channel: never close ch or reply until TCP/SSH closes!
								_ = sConn.Wait()
								return
							}
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "blackhole-sftp",
		RemoteAddress: host,
		RemotePort:    portStr,
		Attachment:    map[string]string{},
	}
	m.SetUsername("u")
	m.SetSignsInWithoutCredentials(true)
	return m
}

func TestH9NewClientOwnedCloseUnblocksOnBlackholedSSH(t *testing.T) {
	machine := startBlackholeSFTPServer(t)
	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        machine,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	sc, err := NewClientOwned(sshClient)
	if err != nil {
		t.Fatalf("NewClientOwned: %v", err)
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- sc.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("sc.Close() on blackholed SSH returned unexpected error: %v", err)
		}
	case <-time.After(1 * time.Second):
		// Clean up so test can exit if it hung.
		_ = sshClient.Close()
		t.Fatal("Client.Close() deadlocked waiting on pkg/sftp receiver loop instead of closing ownedSSH first")
	}
}

func TestH9NewClientOwnedContextCancelsStalledSubsystemInit(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				sConn, chans, reqs, err := ssh.NewServerConn(c, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					ch, chReqs, err := newCh.Accept()
					if err != nil {
						return
					}
					defer ch.Close()
					for req := range chReqs {
						if req.Type == "subsystem" {
							// Stall subsystem reply until SSH connection is torn down.
							_ = sConn.Wait()
							return
						}
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	machine := domain.Machine{
		ID:            uuid.New(),
		Name:          "stalled-sftp-init",
		RemoteAddress: host,
		RemotePort:    portStr,
		Attachment:    map[string]string{},
	}
	machine.SetUsername("u")
	machine.SetSignsInWithoutCredentials(true)

	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        machine,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		_, openErr := NewClientOwnedContext(ctx, sshClient)
		done <- openErr
	}()

	select {
	case openErr := <-done:
		if !errors.Is(openErr, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded from stalled subsystem init, got %v", openErr)
		}
	case <-time.After(1 * time.Second):
		_ = sshClient.Close()
		t.Fatal("NewClientOwnedContext hung on stalled SFTP subsystem init")
	}

	// Owned SSH client must be closed after cancelled init.
	if _, _, reqErr := sshClient.RawClient().SendRequest("keepalive@openssh.com", true, nil); reqErr == nil {
		t.Fatal("expected sshClient to be closed after cancelled NewClientOwnedContext")
	}
}

func TestC3SameServerConflictDirectionsAndCanonicalizeFailFast(t *testing.T) {
	// Both directions must be rejected:
	// 1. target inside src (/data -> /data/sub/data)
	if err := sameServerConflict("/data", "/data/sub", "/data/sub/data", true); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for target inside src, got %v", err)
	}
	// 2. src inside target (/data/report/data -> / where target is /data)
	if err := sameServerConflict("/data/report/data", "/", "/data", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for src file inside target ancestor, got %v", err)
	}
	if err := sameServerConflict("/data/report/data", "/", "/data", true); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for src dir inside target ancestor, got %v", err)
	}
	// 3. Same path
	if err := sameServerConflict("/data/a.txt", "/data", "/data/a.txt", false); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for same path, got %v", err)
	}
	// 4. Valid copy into ancestor directory with a NON-ancestor target name (/data/sub/a.txt -> /data/a.txt)
	if err := sameServerConflict("/data/sub/a.txt", "/data", "/data/a.txt", false); err != nil {
		t.Fatalf("expected valid copy into parent dir to succeed, got %v", err)
	}
	// 5. Canonicalize failure must fail fast with ErrInvalidPath (never silently fall back).
	if _, err := canonicalRemotePath(nil, "/data"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath when canonicalRemotePath fails, got %v", err)
	}
}

func TestH6AtomicRemoteRenameV3SuccessRemovesBackup(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	machine, _ := startCustomHandlerSFTPServer(t, "h6-v3-ok", handlers)

	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        machine,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	sc, err := NewClientOwned(sshClient)
	if err != nil {
		t.Fatalf("NewClientOwned: %v", err)
	}
	defer sc.Close()

	if err := sc.WriteTextFile("/target.txt", []byte("OLD-DATA")); err != nil {
		t.Fatalf("write old: %v", err)
	}
	if err := sc.WriteTextFile("/.tamio-part-ok", []byte("NEW-DATA")); err != nil {
		t.Fatalf("write tmp: %v", err)
	}

	if err := atomicRemoteRename(sc, "/.tamio-part-ok", "/target.txt"); err != nil {
		t.Fatalf("atomicRemoteRename SFTP v3 replace failed: %v", err)
	}
	got, err := sc.ReadTextFile("/target.txt", 1024)
	if err != nil || string(got) != "NEW-DATA" {
		t.Fatalf("/target.txt = (%q, %v), want NEW-DATA", string(got), err)
	}
	entries, err := sc.ListDir("/")
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name, ".tamigo-bak.") || strings.Contains(e.Name, ".tamio-part-") {
			t.Fatalf("unexpected leftover temp/backup file after commit: %s", e.Name)
		}
	}
}

func TestC3MultiSourceSameServerRelayPreflightsAllTargetsBeforeAnyRemove(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	machine, _ := startCustomHandlerSFTPServer(t, "c3-multi-source", handlers)
	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{Machine: m, HostKeyChecker: checker})
		if err != nil {
			return nil, err
		}
		return NewClientOwnedContext(ctx, sc)
	}

	setupClient, err := opener(context.Background(), machine)
	if err != nil {
		t.Fatalf("open setup client: %v", err)
	}
	if err := setupClient.Mkdir("/other"); err != nil {
		t.Fatalf("mkdir /other: %v", err)
	}
	if err := setupClient.WriteTextFile("/other/data", []byte("file-named-data")); err != nil {
		t.Fatalf("write /other/data: %v", err)
	}
	if err := setupClient.Mkdir("/data/nested"); err != nil {
		t.Fatalf("mkdir /data/nested: %v", err)
	}
	if err := setupClient.WriteTextFile("/data/nested/secret.txt", []byte("DO-NOT-DELETE")); err != nil {
		t.Fatalf("write /data/nested/secret.txt: %v", err)
	}
	_ = setupClient.Close()

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	// Source 1 ("/other/data", a file) targets "/data" (currently a directory) under CollisionReplace.
	// Source 2 ("/data/nested/secret.txt") lives INSIDE "/data"!
	// Preflight MUST detect that Source 1's target "/data" is an ancestor of Source 2 and reject
	// the entire batch BEFORE calling Remove("/data")!
	jobID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionRelay,
		Sources:     []string{"/other/data", "/data/nested/secret.txt"},
		From:        &machine,
		To:          &machine,
		Destination: "/",
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	prog, err := q.Wait(context.Background(), jobID)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if prog.State != StateFailed {
		t.Fatalf("expected multi-source conflicting relay to FAIL, got state=%s err=%q", prog.State, prog.Error)
	}
	if !strings.Contains(prog.Error, ErrInvalidPath.Error()) {
		t.Fatalf("expected error containing %q, got %q", ErrInvalidPath.Error(), prog.Error)
	}

	verifyClient, err := opener(context.Background(), machine)
	if err != nil {
		t.Fatalf("open verify client: %v", err)
	}
	defer verifyClient.Close()

	gotSecret, err := verifyClient.ReadTextFile("/data/nested/secret.txt", 1024)
	if err != nil || string(gotSecret) != "DO-NOT-DELETE" {
		t.Fatalf("/data/nested/secret.txt was deleted or corrupted by source 1's Remove: got=(%q, %v)", string(gotSecret), err)
	}
}

func TestC3MultiSourceSameServerRelayProtectsSelectedSymlinkUnderReplace(t *testing.T) {
	srv := startTestSFTPServer(t, "c3-multi-symlink")

	otherDir := filepath.Join(srv.rootDir, "other")
	dataNestedDir := filepath.Join(srv.rootDir, "data", "nested")
	outsideDir := filepath.Join(srv.rootDir, "outside")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatalf("mkdir other: %v", err)
	}
	if err := os.MkdirAll(dataNestedDir, 0o755); err != nil {
		t.Fatalf("mkdir data/nested: %v", err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatalf("mkdir outside: %v", err)
	}
	otherDataFile := filepath.Join(otherDir, "data")
	if err := os.WriteFile(otherDataFile, []byte("file-named-data"), 0o644); err != nil {
		t.Fatalf("write other/data: %v", err)
	}
	outsideTarget := filepath.Join(outsideDir, "target.txt")
	if err := os.WriteFile(outsideTarget, []byte("OUTSIDE-TARGET"), 0o644); err != nil {
		t.Fatalf("write outside/target.txt: %v", err)
	}
	keepSibling := filepath.Join(dataNestedDir, "keep.txt")
	if err := os.WriteFile(keepSibling, []byte("KEEP-INTACT"), 0o644); err != nil {
		t.Fatalf("write data/nested/keep.txt: %v", err)
	}
	selectedLink := filepath.Join(dataNestedDir, "link")
	if err := os.Symlink(outsideTarget, selectedLink); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unavailable on windows: %v", err)
		}
		t.Fatalf("create symlink: %v", err)
	}
	danglingLink := filepath.Join(dataNestedDir, "dangling")
	if err := os.Symlink("/nonexistent/dangling/target", danglingLink); err != nil {
		t.Fatalf("create dangling symlink: %v", err)
	}

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		return NewClientOwnedContext(ctx, sc)
	}

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	// Test both a live symlink pointing outside AND a dangling symlink inside /data/nested.
	for _, tc := range []struct {
		name    string
		sources []string
	}{
		{
			name:    "selected_live_symlink_inside_replaced_dir",
			sources: []string{filepath.ToSlash(otherDataFile), filepath.ToSlash(selectedLink)},
		},
		{
			name:    "selected_dangling_symlink_inside_replaced_dir",
			sources: []string{filepath.ToSlash(otherDataFile), filepath.ToSlash(danglingLink)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobID, err := q.Enqueue(TransferRequest{
				Direction:   DirectionRelay,
				Sources:     tc.sources,
				From:        &srv.machine,
				To:          &srv.machine,
				Destination: filepath.ToSlash(srv.rootDir),
				Collision:   CollisionReplace,
			})
			if err != nil {
				t.Fatalf("Enqueue: %v", err)
			}
			prog, err := q.Wait(context.Background(), jobID)
			if err != nil {
				t.Fatalf("Wait: %v", err)
			}
			if prog.State != StateFailed {
				t.Fatalf("expected conflicting multi-source relay with selected symlink to FAIL, got state=%s err=%q", prog.State, prog.Error)
			}
			if !strings.Contains(prog.Error, ErrInvalidPath.Error()) {
				t.Fatalf("expected error containing %q, got %q", ErrInvalidPath.Error(), prog.Error)
			}

			// Directory, sibling file, live symlink, and dangling symlink MUST all remain intact!
			if info, err := os.Lstat(filepath.Join(srv.rootDir, "data")); err != nil || !info.IsDir() {
				t.Fatalf("data directory was removed or replaced: info=%v err=%v", info, err)
			}
			if info, err := os.Lstat(selectedLink); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("selected live symlink was deleted: info=%v err=%v", info, err)
			}
			if info, err := os.Lstat(danglingLink); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Fatalf("selected dangling symlink was deleted: info=%v err=%v", info, err)
			}
			gotKeep, err := os.ReadFile(keepSibling)
			if err != nil || string(gotKeep) != "KEEP-INTACT" {
				t.Fatalf("sibling file inside data/nested was lost: got=(%q, %v)", string(gotKeep), err)
			}
		})
	}
}

func TestH9NewClientOwnedContextJoinsWatcherBeforeReturn(t *testing.T) {
	handlers := pkgsftp.InMemHandler()
	machine, _ := startCustomHandlerSFTPServer(t, "h9-watcher-join", handlers)
	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)

	// Immediately cancelling ctx right after NewClientOwnedContext returns a valid *Client
	// must NEVER race with a delayed watcher goroutine and close the live returned client.
	for i := range 40 {
		sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
			Machine:        machine,
			HostKeyChecker: checker,
		})
		if err != nil {
			t.Fatalf("iter %d Dial: %v", i, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		sc, err := NewClientOwnedContext(ctx, sshClient)
		if err != nil {
			cancel()
			t.Fatalf("iter %d NewClientOwnedContext: %v", i, err)
		}
		// Immediately cancel the init ctx on the very next instruction.
		cancel()
		runtime.Gosched()
		time.Sleep(2 * time.Millisecond)

		if _, err := sc.ListDir("/"); err != nil {
			_ = sc.Close()
			t.Fatalf("iter %d returned live Client was closed by delayed init watcher after cancel(): %v", i, err)
		}
		_ = sc.Close()
	}
}

func TestC3SameServerRelayRejectsDotDotSourceBeforeLstatOrRemove(t *testing.T) {
	for _, tc := range []struct {
		p    string
		want bool
	}{
		{p: "/link/../secret", want: true},
		{p: "../secret", want: true},
		{p: "/a/b/..", want: true},
		{p: "..", want: true},
		{p: `a\..\b`, want: true},
		{p: "/a/..hidden/file", want: false},
		{p: "/a/foo../bar", want: false},
		{p: "/a/b/c.txt", want: false},
	} {
		if got := hasDotDotSegment(tc.p); got != tc.want {
			t.Fatalf("hasDotDotSegment(%q) = %v, want %v", tc.p, got, tc.want)
		}
	}

	srv := startTestSFTPServer(t, "c3-dotdot-src")

	otherDir := filepath.Join(srv.rootDir, "other")
	dataDir := filepath.Join(srv.rootDir, "data")
	dataSubDir := filepath.Join(dataDir, "sub")
	subDir := filepath.Join(srv.rootDir, "sub")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatalf("mkdir other: %v", err)
	}
	if err := os.MkdirAll(dataSubDir, 0o755); err != nil {
		t.Fatalf("mkdir data/sub: %v", err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	otherDataFile := filepath.Join(otherDir, "data")
	if err := os.WriteFile(otherDataFile, []byte("file-named-data"), 0o644); err != nil {
		t.Fatalf("write other/data: %v", err)
	}
	secretFile := filepath.Join(dataDir, "secret")
	if err := os.WriteFile(secretFile, []byte("DO-NOT-DELETE"), 0o644); err != nil {
		t.Fatalf("write data/secret: %v", err)
	}
	subLink := filepath.Join(subDir, "link")
	symlinkCreated := os.Symlink(dataSubDir, subLink) == nil

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		return NewClientOwnedContext(ctx, sc)
	}

	q, err := NewTransferQueue(opener, 1)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "nonexistent_link_dotdot_secret_fails_before_lstat",
			src:  "/link/../secret",
		},
		{
			name: "existing_dotdot_traversal_fails_before_remove",
			src:  filepath.ToSlash(dataSubDir) + "/../secret",
		},
	}
	if symlinkCreated {
		cases = append(cases, struct {
			name string
			src  string
		}{
			name: "symlink_ancestor_dotdot_secret_fails_before_remove",
			src:  filepath.ToSlash(subLink) + "/../secret",
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobID, err := q.Enqueue(TransferRequest{
				Direction:   DirectionRelay,
				Sources:     []string{filepath.ToSlash(otherDataFile), tc.src},
				From:        &srv.machine,
				To:          &srv.machine,
				Destination: filepath.ToSlash(srv.rootDir),
				Collision:   CollisionReplace,
			})
			if err != nil {
				t.Fatalf("Enqueue: %v", err)
			}
			prog, err := q.Wait(context.Background(), jobID)
			if err != nil {
				t.Fatalf("Wait: %v", err)
			}
			if prog.State != StateFailed {
				t.Fatalf("expected same-server relay with %q to FAIL, got state=%s err=%q", tc.src, prog.State, prog.Error)
			}
			if !strings.Contains(prog.Error, ErrInvalidPath.Error()) {
				t.Fatalf("expected ErrInvalidPath for %q BEFORE Lstat/Remove, got %q", tc.src, prog.Error)
			}

			// Verify /data and /data/secret were NEVER removed!
			if info, err := os.Lstat(dataDir); err != nil || !info.IsDir() {
				t.Fatalf("data directory was removed or replaced: info=%v err=%v", info, err)
			}
			got, err := os.ReadFile(secretFile)
			if err != nil || string(got) != "DO-NOT-DELETE" {
				t.Fatalf("data/secret was lost or modified: got=(%q, %v)", string(got), err)
			}
		})
	}
}
