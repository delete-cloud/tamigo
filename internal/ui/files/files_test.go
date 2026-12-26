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

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
	srv := startLoopbackSFTP(t, "US web-01")
	localDir := t.TempDir()
	subDir := filepath.Join(localDir, "docs")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}

	// Seed local and remote files.
	if err := os.WriteFile(filepath.Join(localDir, "upload.txt"), []byte("from-local"), 0o644); err != nil {
		t.Fatalf("write local: %v", err)
	}
	if err := os.WriteFile(filepath.Join(localDir, ".hidden"), []byte("secret"), 0o644); err != nil {
		t.Fatalf("write hidden: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "readme.md"), []byte("# docs"), 0o644); err != nil {
		t.Fatalf("write docs/readme.md: %v", err)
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
	tt.SetSystemMenus(true)
	tt.Frame()

	// Hidden files are excluded by default and toggled via pane Actions menu.
	if slices.Contains(tt.Texts(), ".hidden") {
		t.Fatal("hidden file should not be shown when ShowHidden is false")
	}
	if !slices.Contains(tt.Texts(), "upload.txt") {
		t.Fatalf("expected upload.txt in local pane, got %v", tt.Texts())
	}
	showHiddenLabel := trPeek(app, i18n.KeyFilesShowHidden)
	if err := tt.Click("Left Actions"); err != nil {
		t.Fatalf("Click(Left Actions): %v", err)
	}
	if err := tt.ChooseMenuItem(showHiddenLabel); err != nil {
		t.Fatalf("ChooseMenuItem(Show Hidden Files): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), ".hidden") {
		t.Fatalf("expected .hidden after enabling Show Hidden Files, got %v", tt.Texts())
	}
	if err := tt.Click("Left Actions"); err != nil {
		t.Fatalf("Click(Left Actions off): %v", err)
	}
	if err := tt.ChooseMenuItem(showHiddenLabel); err != nil {
		t.Fatalf("ChooseMenuItem(Show Hidden Files off): %v", err)
	}
	tt.Frame()

	// Navigate into docs -> Back -> Forward history stack works cleanly.
	docRect, ok := tt.Find("docs")
	if !ok {
		t.Fatalf("docs row missing: %v", tt.Texts())
	}
	beforeDir := ctrl.Left.CurrentPath.Peek()
	tt.ClickCount(docRect.Center(), 1)
	if got := ctrl.Left.CurrentPath.Peek(); got != beforeDir {
		t.Fatalf("single click on docs navigated to %q, want %q", got, beforeDir)
	}
	tt.ClickCount(docRect.Center(), 2)
	if !waitUntil(tt, func() bool { return slices.Contains(tt.Texts(), "readme.md") }) {
		t.Fatalf("expected readme.md inside docs after double click, got %v", tt.Texts())
	}
	if err := tt.Click("Left Back"); err != nil {
		t.Fatalf("Click(Left Back): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "upload.txt") {
		t.Fatalf("expected upload.txt after Left Back, got %v", tt.Texts())
	}
	if err := tt.Click("Left Forward"); err != nil {
		t.Fatalf("Click(Left Forward): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "readme.md") {
		t.Fatalf("expected readme.md after Left Forward, got %v", tt.Texts())
	}
	ctrl.NavigateUp(ctrl.Left)
	tt.Frame()

	// Consume SFTP launch request -> right pane opens remote root and lists config.yaml.
	app.OpenSFTPAtPath(srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool {
		return slices.Contains(tt.Texts(), "config.yaml")
	}) {
		t.Fatalf("remote pane did not list config.yaml; texts=%v err=%q", tt.Texts(), ctrl.Right.Error.Peek())
	}

	// Verify centered Terminal | Files | Monitor tool switcher switches to Monitor.
	if err := tt.Click("Monitor"); err != nil {
		t.Fatalf("Click(Monitor): %v", err)
	}
	if !waitUntil(tt, func() bool {
		return app.ActiveRoute.Peek() == state.RouteMonitor
	}) {
		t.Fatalf("ActiveRoute = %s, want RouteMonitor", app.ActiveRoute.Peek())
	}

	// 1. Upload upload.txt from Left (Local) -> Right (Remote) via context menu and verify in Transfer Queue + disk!
	if err := tt.RightClick("upload.txt"); err != nil {
		t.Fatalf("RightClick(upload.txt): %v", err)
	}
	copyLabel := trfPeek(app, i18n.KeyFilesCopyTo, paneSourceNamePeek(ctrl, ctrl.Right))
	if err := tt.ChooseMenuItem(copyLabel); err != nil {
		t.Fatalf("ChooseMenuItem(%s): %v", copyLabel, err)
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
	if !slices.Contains(tt.Texts(), "Transfer Queue (1)") || !slices.Contains(tt.Texts(), "done") {
		t.Fatalf("expected Transfer Queue (1) & done state in %v", tt.Texts())
	}
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatalf("Click(Clear Finished): %v", err)
	}
	tt.Frame()
	if len(ctrl.QueueJobs.Peek()) != 0 {
		t.Fatalf("expected 0 jobs after Clear Finished, got %d", len(ctrl.QueueJobs.Peek()))
	}

	// 2. Remote Text File Editor sheet: Edit config.yaml -> modify -> Revert -> edit again -> Save File!
	if err := tt.RightClick("config.yaml"); err != nil {
		t.Fatalf("RightClick(config.yaml): %v", err)
	}
	if err := tt.ChooseMenuItem(trPeek(app, i18n.KeyFilesEditRemoteFile)); err != nil {
		t.Fatalf("ChooseMenuItem(Edit Remote File): %v", err)
	}
	if !waitUntil(tt, func() bool {
		return ctrl.Editor.Open.Peek() && !ctrl.Editor.Loading.Peek() && ctrl.Editor.Content.Peek() == "port: 8080\n"
	}) {
		t.Fatalf("editor failed to load config.yaml: err=%q content=%q", ctrl.Editor.Error.Peek(), ctrl.Editor.Content.Peek())
	}

	ctrl.Editor.Content.Set("port: 9090\n")
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Modified") {
		t.Fatalf("expected Modified tag in %v", tt.Texts())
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
	if err := tt.Click("Close Editor"); err != nil {
		t.Fatalf("Click(Close Editor): %v", err)
	}
	tt.Frame()

	// 3. Collision Policy submenu in pane Actions menu updates policy & per-pane sorting toggles cleanly.
	ctrl.Collision.Set(sftp.CollisionAsk)
	tt.Frame()
	collisionMenu := trPeek(app, i18n.KeyFilesCollisionPolicy)
	if err := tt.Click("Left Actions"); err != nil {
		t.Fatalf("Click(Left Actions collision): %v", err)
	}
	if !slices.Contains(tt.Menu(), collisionMenu) {
		t.Fatalf("expected %q in Actions menu: %v", collisionMenu, tt.Menu())
	}
	if err := tt.ChooseMenuItem(collisionMenu, trPeek(app, i18n.KeyFilesKeepBoth)); err != nil {
		t.Fatalf("ChooseMenuItem(Keep Both): %v", err)
	}
	if ctrl.Collision.Peek() != sftp.CollisionKeepBoth {
		t.Fatalf("Collision = %v, want CollisionKeepBoth", ctrl.Collision.Peek())
	}
	if err := tt.Click("left Sort Size"); err != nil {
		t.Fatalf("Click(left Sort Size): %v", err)
	}
	tt.Frame()
	if ctrl.Left.SortBy.Peek() != SortSize || !ctrl.Left.SortAsc.Peek() {
		t.Fatalf("SortBy=%s asc=%v, want size/true", ctrl.Left.SortBy.Peek(), ctrl.Left.SortAsc.Peek())
	}

	// 4. Compact mobile viewport renders Segmented Left Pane / Right Pane switcher cleanly.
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
		t.Fatalf("compact mobile layout missing pane switcher segments: %v", ttMobile.Texts())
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

func TestBreadcrumbsFileKindsAndCancelRetryQueueUI(t *testing.T) {
	crumbs := SplitBreadcrumbs("/var/log/nginx", false)
	if len(crumbs) != 4 || crumbs[0].Path != "/" || crumbs[3].Label != "nginx" || crumbs[3].Path != "/var/log/nginx" {
		t.Fatalf("unexpected breadcrumbs: %+v", crumbs)
	}
	if got := FormatBytes(1536); !strings.Contains(got, "1.5 KB") {
		t.Fatalf("FormatBytes(1536) = %q", got)
	}

	kindCases := []struct {
		entry sftp.FileEntry
		kind  string
		icon  theme.IconName
	}{
		{sftp.FileEntry{Name: "etc", IsDir: true}, "Folder", theme.IconFolder},
		{sftp.FileEntry{Name: "main.go"}, "Code", theme.IconCodeXML},
		{sftp.FileEntry{Name: "config.yaml"}, "Text", theme.IconFileText},
		{sftp.FileEntry{Name: "id_ed25519"}, "Secret", theme.IconLock},
		{sftp.FileEntry{Name: "backup.tar.gz"}, "Archive", theme.IconFileArchive},
		{sftp.FileEntry{Name: "banner.png"}, "Image", theme.IconImage},
		{sftp.FileEntry{Name: "latest", IsSymlink: true}, "Alias", theme.IconForward},
	}
	for _, tc := range kindCases {
		if got := FileKind(tc.entry); got != tc.kind {
			t.Errorf("FileKind(%s) = %q, want %q", tc.entry.Name, got, tc.kind)
		}
		if got := FileIcon(tc.entry); got != tc.icon {
			t.Errorf("FileIcon(%s) = %q, want %q", tc.entry.Name, got, tc.icon)
		}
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

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
	_ = context.Background()
}

func TestSharedAndCloseShared(t *testing.T) {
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

	c1 := Shared(app)
	c2 := Shared(app)
	if c1 != c2 {
		t.Fatal("Shared(app) must return the same memoized Controller")
	}
	CloseShared(app)
	c3 := Shared(app)
	if c3 == c1 {
		t.Fatal("Shared(app) after CloseShared must allocate a fresh Controller")
	}
	CloseShared(app)
}

func TestFilesSFTPTOFUTrustMismatchAndShowHiddenPref(t *testing.T) {
	srv := startLoopbackSFTP(t, "TOFU Box")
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

	// 1. Seed a different key for the loopback server -> real dial MUST surface a MITM mismatch prompt.
	wrongKey := domain.HostKey{Type: "ssh-ed25519", Key: []byte("01234567890123456789012345678901")}
	portNum, _ := strconv.Atoi(srv.machine.RemotePort)
	if err := app.TrustHostKey(srv.machine.RemoteAddress, portNum, wrongKey.Line()); err != nil {
		t.Fatalf("seed wrong host key: %v", err)
	}

	var firstUnseen = true
	unseenKey := domain.HostKey{Type: "ssh-ed25519", Key: []byte("abcdefghijklmnopqrstuvwxyz012345")}
	ctrl := NewController(app, WithLocalRoot(t.TempDir()))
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

	// ShowHidden persists to AppState.Preferences.
	ctrl.SetShowHidden(true)
	tt.Frame()
	if !app.Preferences.Peek().ShowHiddenFiles {
		t.Fatal("SetShowHidden(true) did not persist to AppState.Preferences.ShowHiddenFiles")
	}

	// Connecting with a mismatched stored key MUST surface HostKeyPrompt.Mismatch=true and REFUSE auto-trust.
	ctrl.SetPaneRemote(ctrl.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt, func() bool {
		return ctrl.Right.HostKeyPrompt.Peek() != nil
	}) {
		t.Fatalf("expected SFTP MITM HostKeyPrompt, err=%q", ctrl.Right.Error.Peek())
	}
	if !ctrl.Right.HostKeyPrompt.Peek().Mismatch {
		t.Fatal("expected Mismatch=true for changed host key")
	}
	if err := ctrl.TrustHostKeyAndReconnect(ctrl.Right); err == nil {
		t.Fatal("TrustHostKeyAndReconnect must refuse mismatched host keys")
	}
	ctrl.CloseAll()

	// 2. Verify unseen ErrHostKeyUnknown prompt trusts key & saves KnownHost on approval.
	ctrl2 := NewController(app, WithLocalRoot(t.TempDir()), WithRemoteOpener(func(ctx context.Context, mid uuid.UUID) (RemoteClient, error) {
		if firstUnseen {
			firstUnseen = false
			return nil, &tssh.HostKeyError{
				Err:     tssh.ErrHostKeyUnknown,
				Host:    "new-sftp.example.com",
				Port:    22,
				Offered: unseenKey,
			}
		}
		return app.OpenSFTPClient(ctx, mid)
	}))
	tt2 := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl2)
		})
	}, 1280, 820)
	defer tt2.Close()
	tt2.Frame()

	ctrl2.SetPaneRemote(ctrl2.Right, srv.machine.ID, srv.rootDir)
	if !waitUntil(tt2, func() bool {
		return ctrl2.Right.HostKeyPrompt.Peek() != nil
	}) {
		t.Fatalf("expected unseen HostKeyPrompt, err=%q", ctrl2.Right.Error.Peek())
	}
	if ctrl2.Right.HostKeyPrompt.Peek().Mismatch {
		t.Fatal("unseen host key must not have Mismatch=true")
	}
	if err := ctrl2.TrustHostKeyAndReconnect(ctrl2.Right); err != nil {
		t.Fatalf("TrustHostKeyAndReconnect(unseen): %v", err)
	}
	tt2.Frame()
	foundNew := false
	for _, kh := range app.KnownHosts.Peek() {
		if kh.Name == domain.KnownHostName("new-sftp.example.com", 22) {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatal("TrustHostKeyAndReconnect did not persist newly trusted SFTP host key")
	}
	ctrl2.CloseAll()
}
