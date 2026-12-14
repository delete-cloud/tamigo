package files

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/sftp"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	pkgsftp "github.com/pkg/sftp"
	xssh "golang.org/x/crypto/ssh"
)

type testSFTPFixture struct {
	rootDir  string
	machine  domain.Machine
	identity domain.Identity
}

func startLoopbackSFTP(t *testing.T, name string) *testSFTPFixture {
	t.Helper()
	rootDir := t.TempDir()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519: %v", err)
	}
	signer, err := xssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	sc := &xssh.ServerConfig{
		PasswordCallback: func(_ xssh.ConnMetadata, pass []byte) (*xssh.Permissions, error) {
			if string(pass) == "files-pw" {
				return &xssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	var (
		wg      sync.WaitGroup
		connsMu sync.Mutex
		conns   []net.Conn
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			connsMu.Lock()
			conns = append(conns, conn)
			connsMu.Unlock()
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				sConn, chans, reqs, err := xssh.NewServerConn(c, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go xssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(xssh.UnknownChannelType, "unsupported")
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
								srv, err := pkgsftp.NewServer(ch, pkgsftp.WithServerWorkingDirectory(rootDir))
								if err != nil {
									return
								}
								_ = srv.Serve()
								_ = srv.Close()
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
		connsMu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		connsMu.Unlock()
		wg.Wait()
	})

	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	ident := domain.Identity{
		ID:       uuid.New(),
		Username: "ops",
		Password: "files-pw",
	}
	idStr := ident.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               name,
		RemoteAddress:      host,
		RemotePort:         strconv.Itoa(port),
		AssociatedIdentity: &idStr,
		Attachment:         map[string]string{},
	}
	m.SetUsername("ops")
	m.SetFileTransferLoginPath(rootDir)

	return &testSFTPFixture{rootDir: rootDir, machine: m, identity: ident}
}

func waitUntil(tt *ui.Tester, cond func() bool) bool {
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return true
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	return cond()
}

func TestDualPaneSFTPNavigationTransferQueueAndRemoteEditor(t *testing.T) {
	srv := startLoopbackSFTP(t, "web-01")
	localDir := t.TempDir()

	// Seed local and remote files.
	if err := os.WriteFile(filepath.Join(localDir, "upload.txt"), []byte("from-local"), 0o644); err != nil {
		t.Fatalf("write local: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, ".hidden"), []byte("secret"), 0o644); err != nil {
		t.Fatalf("write hidden: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srv.rootDir, "config.yaml"), []byte("port: 8080\n"), 0o644); err != nil {
		t.Fatalf("write remote: %v", err)
	}

	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vault.Close()

	app, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	if err := app.SaveIdentity(srv.identity); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	if err := app.SaveMachine(srv.machine); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	ctrl := NewController(app, WithLocalRoot(localDir))
	defer ctrl.CloseAll()

	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	// Hidden files are excluded by default.
	if slices.Contains(tt.Texts(), ".hidden") {
		t.Fatal("hidden file should not be shown when ShowHidden is false")
	}
	if !slices.Contains(tt.Texts(), "upload.txt") {
		t.Fatalf("expected upload.txt in local pane, got %v", tt.Texts())
	}

	// Consume SFTP launch request -> right pane opens remote root and lists config.yaml.
	app.OpenSFTPAtPath(srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool {
		return slices.Contains(tt.Texts(), "config.yaml")
	}) {
		t.Fatalf("remote pane did not list config.yaml; texts=%v err=%q", tt.Texts(), ctrl.Right.Error.Peek())
	}

	// 1. Upload upload.txt from Left (Local) -> Right (Remote) and verify in Transfer Queue + disk!
	if err := tt.Click("Transfer upload.txt"); err != nil {
		t.Fatalf("Click(Transfer upload.txt): %v", err)
	}
	if !waitUntil(tt, func() bool {
		jobs := ctrl.QueueJobs.Peek()
		return len(jobs) == 1 && jobs[0].State == sftp.StateDone
	}) {
		t.Fatalf("upload transfer did not complete: %+v", ctrl.QueueJobs.Peek())
	}
	uploaded, err := os.ReadFile(filepath.Join(srv.rootDir, "upload.txt"))
	if err != nil || string(uploaded) != "from-local" {
		t.Fatalf("uploaded remote file = (%q, %v), want (from-local, nil)", string(uploaded), err)
	}

	// Transfer queue drawer displays the completed job and Clear Finished clears it.
	if !slices.Contains(tt.Texts(), "Transfer Queue") || !slices.Contains(tt.Texts(), "done") {
		t.Fatalf("expected Transfer Queue & done state in %v", tt.Texts())
	}
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatalf("Click(Clear Finished): %v", err)
	}
	tt.Frame()
	if len(ctrl.QueueJobs.Peek()) != 0 {
		t.Fatalf("expected 0 jobs after Clear Finished, got %d", len(ctrl.QueueJobs.Peek()))
	}

	// 2. Remote Text File Editor: Edit config.yaml -> modify -> Revert -> edit again -> Save File!
	if err := tt.Click("Edit config.yaml"); err != nil {
		t.Fatalf("Click(Edit config.yaml): %v", err)
	}
	if !waitUntil(tt, func() bool {
		return ctrl.Editor.Open.Peek() && !ctrl.Editor.Loading.Peek() && ctrl.Editor.Content.Peek() == "port: 8080\n"
	}) {
		t.Fatalf("editor failed to load config.yaml: err=%q content=%q", ctrl.Editor.Error.Peek(), ctrl.Editor.Content.Peek())
	}

	ctrl.Editor.Content.Set("port: 9090\n")
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Modified") {
		t.Fatalf("expected Modified badge in %v", tt.Texts())
	}
	if err := tt.Click("Revert"); err != nil {
		t.Fatalf("Click(Revert): %v", err)
	}
	tt.Frame()
	if ctrl.Editor.Content.Peek() != "port: 8080\n" {
		t.Fatalf("Revert did not restore content: %q", ctrl.Editor.Content.Peek())
	}

	ctrl.Editor.Content.Set("port: 9443\n")
	tt.Frame()
	if err := tt.Click("Save File"); err != nil {
		t.Fatalf("Click(Save File): %v", err)
	}
	if !waitUntil(tt, func() bool {
		return !ctrl.Editor.Saving.Peek() && ctrl.Editor.OriginalContent.Peek() == "port: 9443\n"
	}) {
		t.Fatalf("Save File did not finish: err=%q", ctrl.Editor.Error.Peek())
	}
	savedRemote, err := os.ReadFile(filepath.Join(srv.rootDir, "config.yaml"))
	if err != nil || string(savedRemote) != "port: 9443\n" {
		t.Fatalf("saved remote config.yaml = (%q, %v)", string(savedRemote), err)
	}

	// 3. Toggle Collision Policy selector & Hidden files.
	if err := tt.Click("Keep Both"); err != nil {
		t.Fatalf("Click(Keep Both): %v", err)
	}
	tt.Frame()
	if ctrl.Collision.Peek() != sftp.CollisionKeepBoth {
		t.Fatalf("Collision = %s, want keepBoth", ctrl.Collision.Peek())
	}

	// 4. Compact mobile viewport renders Left Pane / Right Pane switcher cleanly.
	ttMobile := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, NewController(app, WithLocalRoot(localDir)))
		})
	}, 390, 844)
	defer ttMobile.Close()
	ttMobile.Frame()
	if !slices.Contains(ttMobile.Texts(), "Left Pane") || !slices.Contains(ttMobile.Texts(), "Right Pane") {
		t.Fatalf("compact mobile layout missing pane switcher tabs: %v", ttMobile.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("desktop untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("desktop static effects: %v", static)
	}
	if untracked := ttMobile.Untracked(); len(untracked) > 0 {
		t.Fatalf("mobile untracked signal reads: %v", untracked)
	}
	if static := ttMobile.StaticEffects(); len(static) > 0 {
		t.Fatalf("mobile static effects: %v", static)
	}
}

func TestBreadcrumbsAndCancelRetryQueueUI(t *testing.T) {
	crumbs := SplitBreadcrumbs("/var/log/nginx", false)
	if len(crumbs) != 4 || crumbs[0].Path != "/" || crumbs[3].Label != "nginx" || crumbs[3].Path != "/var/log/nginx" {
		t.Fatalf("unexpected breadcrumbs: %+v", crumbs)
	}
	if got := FormatBytes(1536); !strings.Contains(got, "1.5 KB") {
		t.Fatalf("FormatBytes(1536) = %q", got)
	}

	// Verify TransferQueue failed -> Retry UI button renders & invokes Retry.
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vault.Close()
	app, err := state.NewAppState(state.Options{Vault: vault})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	// Unreachable port causes transfer job to fail cleanly so Retry button appears.
	badM := domain.Machine{
		ID:            uuid.New(),
		Name:          "offline-host",
		RemoteAddress: "127.0.0.1",
		RemotePort:    "1",
		Attachment:    map[string]string{},
	}
	badM.SetSignsInWithoutCredentials(true)
	_ = app.SaveMachine(badM)

	ctrl := NewController(app, WithLocalRoot(t.TempDir()))
	ctrl.QueueOpen.Set(true)
	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1024, 720)
	defer tt.Close()
	tt.Frame()

	srcFile := filepath.Join(t.TempDir(), "test.txt")
	_ = os.WriteFile(srcFile, []byte("abc"), 0o644)
	jobID, err := app.Transfers().Enqueue(sftp.TransferRequest{
		Direction:   sftp.DirectionUpload,
		Sources:     []string{srcFile},
		To:          &badM,
		Destination: "/tmp",
		Collision:   sftp.CollisionReplace,
	})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if !waitUntil(tt, func() bool {
		j, ok := app.Transfers().Job(jobID)
		return ok && j.State == sftp.StateFailed && slices.Contains(tt.Texts(), "Retry")
	}) {
		t.Fatalf("expected failed job with Retry button, texts=%v", tt.Texts())
	}

	// Clicking Retry replaces the failed job with a fresh job ID.
	if err := tt.Click("Retry"); err != nil {
		t.Fatalf("Click(Retry): %v", err)
	}
	tt.Frame()
	if _, stillOld := app.Transfers().Job(jobID); stillOld {
		t.Fatal("expected old failed job ID to be replaced by Retry")
	}
	_ = context.Background()
}
