package sftp

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/google/uuid"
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
