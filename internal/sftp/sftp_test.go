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
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	pkgsftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	tssh "github.com/delete-cloud/tamio-mygo/internal/ssh"
)

type testSFTPServer struct {
	rootDir  string
	machine  domain.Machine
	identity *domain.Identity
	listener net.Listener
	wg       sync.WaitGroup
}

func startTestSFTPServer(t *testing.T, name string) *testSFTPServer {
	t.Helper()
	rootDir := t.TempDir()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == "sftp-pw" {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad pw")
		},
	}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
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

	srv := &testSFTPServer{
		rootDir:  rootDir,
		machine:  m,
		identity: &domain.Identity{ID: uuid.New(), Password: "sftp-pw"},
		listener: ln,
	}

	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			srv.wg.Add(1)
			go func(c net.Conn) {
				defer srv.wg.Done()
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
								sftpSrv, err := pkgsftp.NewServer(ch, pkgsftp.WithServerWorkingDirectory(rootDir))
								if err != nil {
									return
								}
								_ = sftpSrv.Serve()
								_ = sftpSrv.Close()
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
		srv.wg.Wait()
	})
	return srv
}

func (s *testSFTPServer) dialSFTP(t *testing.T) (*tssh.Client, *Client) {
	t.Helper()
	checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
	sshClient, err := tssh.Dial(context.Background(), tssh.DialOptions{
		Machine:        s.machine,
		Identity:       s.identity,
		HostKeyChecker: checker,
	})
	if err != nil {
		t.Fatalf("ssh dial %s: %v", s.machine.Name, err)
	}
	sc, err := NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		t.Fatalf("sftp NewClient: %v", err)
	}
	return sshClient, sc
}

func TestSFTPClientOperationsAndSizeCap(t *testing.T) {
	srv := startTestSFTPServer(t, "server-a")
	sshClient, sc := srv.dialSFTP(t)
	defer sshClient.Close()
	defer sc.Close()

	dirPath := path.Join(srv.rootDir, "alpha", "nested")
	if err := sc.Mkdir(dirPath); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	fileA := path.Join(srv.rootDir, "alpha", "hello.txt")
	if err := sc.WriteTextFile(fileA, []byte("hello tamio")); err != nil {
		t.Fatalf("WriteTextFile: %v", err)
	}

	got, err := sc.ReadTextFile(fileA, 1024)
	if err != nil || string(got) != "hello tamio" {
		t.Fatalf("ReadTextFile = (%q, %v), want (hello tamio, nil)", string(got), err)
	}
	// Size cap must fail fast with ErrFileTooLarge.
	if _, err := sc.ReadTextFile(fileA, 5); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}

	entries, err := sc.ListDir(path.Join(srv.rootDir, "alpha"))
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Name != "nested" || entries[1].Name != "hello.txt" {
		t.Fatalf("unexpected ListDir order/contents: %+v", entries)
	}

	renamed := path.Join(srv.rootDir, "alpha", "renamed.txt")
	if err := sc.Rename(fileA, renamed); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	st, err := sc.Stat(renamed)
	if err != nil || st.Size != 11 {
		t.Fatalf("Stat renamed = (%+v, %v)", st, err)
	}

	// Recursive directory remove must remove non-empty directory cleanly.
	if err := sc.Remove(path.Join(srv.rootDir, "alpha")); err != nil {
		t.Fatalf("Remove recursive dir: %v", err)
	}
	if _, err := sc.Stat(path.Join(srv.rootDir, "alpha")); err == nil {
		t.Fatal("expected Stat after Remove to fail")
	}
}

func TestTransferQueueUploadDownloadRelayAndCollisions(t *testing.T) {
	srvA := startTestSFTPServer(t, "server-a")
	srvB := startTestSFTPServer(t, "server-b")

	servers := map[uuid.UUID]*testSFTPServer{
		srvA.machine.ID: srvA,
		srvB.machine.ID: srvB,
	}

	var openSSHMu sync.Mutex
	var openSSH []*tssh.Client
	t.Cleanup(func() {
		openSSHMu.Lock()
		for _, c := range openSSH {
			_ = c.Close()
		}
		openSSHMu.Unlock()
	})

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		srv := servers[m.ID]
		checker, _ := tssh.NewTOFUChecker(tssh.NewMemoryKnownHostStore(), true)
		sc, err := tssh.Dial(ctx, tssh.DialOptions{
			Machine:        srv.machine,
			Identity:       srv.identity,
			HostKeyChecker: checker,
		})
		if err != nil {
			return nil, err
		}
		openSSHMu.Lock()
		openSSH = append(openSSH, sc)
		openSSHMu.Unlock()
		return NewClient(sc)
	}

	q, err := NewTransferQueue(opener, 2)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	// Prepare local nested directory tree for upload.
	localSrc := t.TempDir()
	nestedDir := filepath.Join(localSrc, "project", "sub")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localSrc, "project", "notes.txt"), []byte("version-1"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "deep.bin"), make([]byte, 64*1024), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	// 1. Recursive upload Local -> Remote A.
	remoteDestA := path.Join(srvA.rootDir, "uploads")
	jobID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionUpload,
		Sources:     []string{filepath.Join(localSrc, "project")},
		To:          &srvA.machine,
		Destination: remoteDestA,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue upload: %v", err)
	}
	prog, err := q.Wait(context.Background(), jobID)
	if err != nil || prog.State != StateDone {
		t.Fatalf("upload Wait = (%+v, %v), want StateDone", prog, err)
	}
	if prog.FinishedFiles != 2 || prog.DoneBytes != int64(len("version-1")+64*1024) {
		t.Fatalf("unexpected upload progress: %+v", prog)
	}

	// 2. Collision policy: skip, keepBoth, replace on Remote A.
	notesLocal := filepath.Join(localSrc, "project", "notes.txt")
	if err := os.WriteFile(notesLocal, []byte("version-2"), 0o644); err != nil {
		t.Fatalf("write v2: %v", err)
	}
	remoteProjectDir := path.Join(remoteDestA, "project")

	// Skip: existing notes.txt stays "version-1".
	skipID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionUpload,
		Sources:     []string{notesLocal},
		To:          &srvA.machine,
		Destination: remoteProjectDir,
		Collision:   CollisionSkip,
	})
	if err != nil {
		t.Fatalf("Enqueue skip: %v", err)
	}
	if p, err := q.Wait(context.Background(), skipID); err != nil || p.State != StateDone {
		t.Fatalf("skip Wait = (%+v, %v)", p, err)
	}
	gotV1, err := os.ReadFile(filepath.Join(srvA.rootDir, "uploads", "project", "notes.txt"))
	if err != nil || string(gotV1) != "version-1" {
		t.Fatalf("skip overwrote existing file: %q (%v)", string(gotV1), err)
	}

	// KeepBoth: creates "notes 2.txt" with "version-2".
	keepID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionUpload,
		Sources:     []string{notesLocal},
		To:          &srvA.machine,
		Destination: remoteProjectDir,
		Collision:   CollisionKeepBoth,
	})
	if err != nil {
		t.Fatalf("Enqueue keepBoth: %v", err)
	}
	if p, err := q.Wait(context.Background(), keepID); err != nil || p.State != StateDone {
		t.Fatalf("keepBoth Wait = (%+v, %v)", p, err)
	}
	gotCopy, err := os.ReadFile(filepath.Join(srvA.rootDir, "uploads", "project", "notes 2.txt"))
	if err != nil || string(gotCopy) != "version-2" {
		t.Fatalf("keepBoth missing notes 2.txt: %q (%v)", string(gotCopy), err)
	}

	// Replace: overwrites "notes.txt" with "version-2".
	repID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionUpload,
		Sources:     []string{notesLocal},
		To:          &srvA.machine,
		Destination: remoteProjectDir,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue replace: %v", err)
	}
	if p, err := q.Wait(context.Background(), repID); err != nil || p.State != StateDone {
		t.Fatalf("replace Wait = (%+v, %v)", p, err)
	}
	gotReplaced, err := os.ReadFile(filepath.Join(srvA.rootDir, "uploads", "project", "notes.txt"))
	if err != nil || string(gotReplaced) != "version-2" {
		t.Fatalf("replace failed: %q (%v)", string(gotReplaced), err)
	}

	// 3. Remote -> Remote stream relay (Server A -> Server B, recursive!).
	remoteDestB := path.Join(srvB.rootDir, "relayed")
	relayID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionRelay,
		Sources:     []string{remoteProjectDir},
		From:        &srvA.machine,
		To:          &srvB.machine,
		Destination: remoteDestB,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue relay: %v", err)
	}
	if p, err := q.Wait(context.Background(), relayID); err != nil || p.State != StateDone {
		t.Fatalf("relay Wait = (%+v, %v)", p, err)
	}
	relayedNotes, err := os.ReadFile(filepath.Join(srvB.rootDir, "relayed", "project", "notes.txt"))
	if err != nil || string(relayedNotes) != "version-2" {
		t.Fatalf("relayed notes.txt = (%q, %v)", string(relayedNotes), err)
	}
	relayedDeep, err := os.Stat(filepath.Join(srvB.rootDir, "relayed", "project", "sub", "deep.bin"))
	if err != nil || relayedDeep.Size() != 64*1024 {
		t.Fatalf("relayed deep.bin = (%+v, %v)", relayedDeep, err)
	}

	// 4. Recursive Download (Server B -> Local).
	localDownloadDir := t.TempDir()
	dlID, err := q.Enqueue(TransferRequest{
		Direction:   DirectionDownload,
		Sources:     []string{path.Join(remoteDestB, "project")},
		From:        &srvB.machine,
		Destination: localDownloadDir,
		Collision:   CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue download: %v", err)
	}
	if p, err := q.Wait(context.Background(), dlID); err != nil || p.State != StateDone {
		t.Fatalf("download Wait = (%+v, %v)", p, err)
	}
	dlNotes, err := os.ReadFile(filepath.Join(localDownloadDir, "project", "notes.txt"))
	if err != nil || string(dlNotes) != "version-2" {
		t.Fatalf("downloaded notes.txt = (%q, %v)", string(dlNotes), err)
	}
}

func TestTransferQueueConcurrencyCancelAndRetry(t *testing.T) {
	srv := startTestSFTPServer(t, "server-c")

	var (
		inFlight      atomic.Int32
		maxInFlight   atomic.Int32
		failFirstOnce atomic.Bool
		gate          = make(chan struct{})
	)
	failFirstOnce.Store(true)

	opener := func(ctx context.Context, m domain.Machine) (*Client, error) {
		cur := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}

		// Wait on gate or cancellation to test concurrency cap and cancel.
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		if failFirstOnce.CompareAndSwap(true, false) {
			return nil, fmt.Errorf("transient network error")
		}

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

	q, err := NewTransferQueue(opener, 2)
	if err != nil {
		t.Fatalf("NewTransferQueue: %v", err)
	}
	defer q.Close()

	srcDir := t.TempDir()
	var ids []uuid.UUID
	for i := 0; i < 4; i++ {
		f := filepath.Join(srcDir, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(f, []byte("payload"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		id, err := q.Enqueue(TransferRequest{
			Direction:   DirectionUpload,
			Sources:     []string{f},
			To:          &srv.machine,
			Destination: path.Join(srv.rootDir, "batch"),
			Collision:   CollisionReplace,
		})
		if err != nil {
			t.Fatalf("Enqueue %d: %v", i, err)
		}
		ids = append(ids, id)
	}

	// Wait briefly so 2 workers enter opener; verify concurrency never exceeds 2.
	deadline := time.Now().Add(2 * time.Second)
	for inFlight.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := maxInFlight.Load(); got != 2 {
		t.Fatalf("maxInFlight = %d, want 2", got)
	}

	// Cancel one queued job (index 3) and one active job (index 1).
	if err := q.Cancel(ids[3]); err != nil {
		t.Fatalf("Cancel queued: %v", err)
	}
	if p, ok := q.Job(ids[3]); !ok || p.State != StateCancelled {
		t.Fatalf("queued cancel state = (%+v, %v), want StateCancelled", p, ok)
	}
	if err := q.Cancel(ids[1]); err != nil {
		t.Fatalf("Cancel running: %v", err)
	}

	// Release gate so remaining jobs proceed.
	close(gate)

	p1, err := q.Wait(context.Background(), ids[1])
	if err != nil || p1.State != StateCancelled {
		t.Fatalf("running cancel Wait = (%+v, %v), want StateCancelled", p1, err)
	}

	// One of ids[0]/ids[2] failed due to transient error -> retry it and verify success!
	var failedID uuid.UUID
	for _, id := range []uuid.UUID{ids[0], ids[2]} {
		p, err := q.Wait(context.Background(), id)
		if err != nil {
			t.Fatalf("Wait %s: %v", id, err)
		}
		if p.State == StateFailed {
			failedID = id
		}
	}
	if failedID == uuid.Nil {
		t.Fatal("expected one job to fail on transient error")
	}

	retryID, err := q.Retry(failedID)
	if err != nil {
		t.Fatalf("Retry: %v", err)
	}
	pRetry, err := q.Wait(context.Background(), retryID)
	if err != nil || pRetry.State != StateDone {
		t.Fatalf("Retry Wait = (%+v, %v), want StateDone", pRetry, err)
	}
}

func TestFreeName(t *testing.T) {
	taken := map[string]bool{
		"notes.txt":   false,
		"notes 2.txt": false,
		"v1.0":        true,
		".bashrc":     false,
	}
	if got := FreeName("notes.txt", false, taken); got != "notes 3.txt" {
		t.Fatalf("FreeName(notes.txt) = %q, want notes 3.txt", got)
	}
	if got := FreeName("v1.0", true, taken); got != "v1.0 2" {
		t.Fatalf("FreeName(v1.0 dir) = %q, want v1.0 2", got)
	}
	if got := FreeName(".bashrc", false, taken); got != ".bashrc 2" {
		t.Fatalf("FreeName(.bashrc) = %q, want .bashrc 2", got)
	}
}
