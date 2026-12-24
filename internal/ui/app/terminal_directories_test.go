package app

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

type directoryClient struct {
	files.RemoteClient
	reads atomic.Int32
}

func (c *directoryClient) Close() error { return nil }
func (c *directoryClient) ListDir(dir string) ([]sftp.FileEntry, error) {
	c.reads.Add(1)
	if dir == "/broken" {
		return nil, errors.New("connection lost")
	}
	return []sftp.FileEntry{{Name: "entry", Path: dir + "/entry"}}, nil
}

func TestWatchTerminalDirectories(t *testing.T) {
	app := &state.AppState{
		ActiveRoute:  ui.NewSignal(state.RouteHome),
		Locked:       ui.NewSignal(false),
		SFTPRequests: ui.NewSignalFunc([]state.SFTPRequest{}, nil),
	}
	mode := ui.NewSignal(mobileModeRoute)
	term := terminal.NewController(nil)
	defer term.CloseAll()
	client := &directoryClient{}
	var dials atomic.Int32
	fc := files.NewController(nil, files.WithLocalRoot(t.TempDir()), files.WithRemoteOpener(func(context.Context, uuid.UUID) (files.RemoteClient, error) {
		dials.Add(1)
		return client, nil
	}))
	tt := ui.NewTester(func() {
		fc.BindUIContext(ui.Current())
		watchTerminalDirectories(app, mode, term, fc)
		ui.Text("follow")
	}, 375, 600)
	defer tt.Close()
	defer fc.CloseAll()
	tt.Frame()
	mid := uuid.New()
	pane := fc.Right
	fc.SetPaneRemote(pane, mid, "/start")
	wait := func(path string) {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			tt.Frame()
			if pane.CurrentPath.Peek() == path && !pane.Loading.Peek() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("got %q (loading=%v), want %q", pane.CurrentPath.Peek(), pane.Loading.Peek(), path)
	}
	report := func(machine uuid.UUID, serial uint64, dir string) {
		t.Helper()
		term.DirectoryReports.Set(map[uuid.UUID]terminal.DirectoryReport{machine: {Path: dir, Serial: serial}})
		tt.Frame()
	}
	wait("/start")
	report(mid, 1, "/deferred")
	mode.Set(mobileModeSessions)
	app.ActiveRoute.Set(state.RouteFiles)
	tt.Frame()
	if pane.Loading.Peek() || client.reads.Load() != 1 {
		t.Fatal("followed when Files hidden")
	}
	mode.Set(mobileModeRoute)
	wait("/deferred")
	if len(pane.BackStack.Peek()) != 1 || pane.BackStack.Peek()[0] != "/start" || pane.Entries.Peek()[0].Path != "/deferred/entry" {
		t.Fatal("history or listing not updated")
	}
	fc.Navigate(pane, "/manual")
	wait("/manual")
	app.ActiveRoute.Set(state.RouteHome)
	app.ActiveRoute.Set(state.RouteFiles)
	report(mid, 1, "/deferred")
	report(uuid.New(), 2, "/other")
	fc.ShowPane(fc.Left)
	report(mid, 3, "/remote")
	if pane.Loading.Peek() || client.reads.Load() != 3 || fc.Left.Kind.Peek() != files.PaneLocal || pane.CurrentPath.Peek() != "/manual" {
		t.Fatal("old/foreign prompt or inactive pane overrode manual navigation")
	}
	app.Locked.Set(true)
	fc.ShowPane(pane)
	pane.RenameTarget.Set("/manual/entry")
	app.Locked.Set(false)
	tt.Frame()
	if pane.Loading.Peek() || client.reads.Load() != 3 {
		t.Fatal("navigated while locked or renaming")
	}
	pane.RenameTarget.Set("")
	wait("/remote")
	app.ActiveRoute.Set(state.RouteHome)
	report(mid, 4, "/old")
	app.SFTPRequests.Set([]state.SFTPRequest{{MachineID: mid, InitialPath: "/explicit"}})
	app.ActiveRoute.Set(state.RouteFiles)
	tt.Frame()
	app.SFTPRequests.Set(nil)
	fc.SetPaneRemote(pane, mid, "/explicit")
	wait("/explicit")
	report(mid, 5, "/broken")
	wait("/explicit")
	before := dials.Load()
	report(mid, 6, "/must-not-dial")
	if pane.Loading.Peek() || dials.Load() != before || pane.CurrentPath.Peek() != "/explicit" || pane.Error.Peek() != "" {
		t.Fatal("terminal report redialed after client eviction or changed the view")
	}
}

type delayedDirectoryClient struct {
	*directoryClient
	started chan struct{}
	release chan struct{}
}

func (c *delayedDirectoryClient) ListDir(dir string) ([]sftp.FileEntry, error) {
	if dir == "/pending" {
		close(c.started)
		<-c.release
	}
	return c.directoryClient.ListDir(dir)
}

func TestFollowDirectoryDiscardsObsoleteResult(t *testing.T) {
	for _, change := range []string{"closed", "changed", "retargeted"} {
		t.Run(change, func(t *testing.T) {
			vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
			if err != nil {
				t.Fatal(err)
			}
			defer vault.Close()
			st, err := state.NewAppState(state.Options{Vault: vault})
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			m := domain.Machine{ID: uuid.New(), RemoteAddress: "first.invalid", RemotePort: "22"}
			if err := st.SaveMachine(m); err != nil {
				t.Fatal(err)
			}
			st.ActiveRoute.Set(state.RouteFiles)
			term := terminal.NewController(nil)
			defer term.CloseAll()
			client := &delayedDirectoryClient{&directoryClient{}, make(chan struct{}), make(chan struct{})}
			fc := files.NewController(st, files.WithLocalRoot(t.TempDir()), files.WithRemoteOpener(func(context.Context, uuid.UUID) (files.RemoteClient, error) { return client, nil }))
			tt := ui.NewTester(func() {
				fc.BindUIContext(ui.Current())
				watchTerminalDirectories(st, ui.NewSignal(mobileModeRoute), term, fc)
				ui.Text("follow")
			}, 375, 660)
			defer tt.Close()
			defer fc.CloseAll()
			tt.Frame()
			pane := fc.Right
			fc.SetPaneRemote(pane, m.ID, "/start")
			wait := func() {
				t.Helper()
				for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
					tt.Frame()
					if !pane.Loading.Peek() {
						return
					}
					time.Sleep(time.Millisecond)
				}
				t.Fatal("listing did not complete")
			}
			wait()
			tab := &terminal.Tab{ID: "reporter", MachineID: m.ID, Renderer: ui.NewSignal[terminal.TerminalRenderer](nil)}
			term.Tabs.Set([]*terminal.Tab{tab})
			report := func(serial uint64, dir string) {
				term.DirectoryReports.Set(map[uuid.UUID]terminal.DirectoryReport{m.ID: {Path: dir, Serial: serial}})
				tt.Frame()
			}
			report(1, "/pending")
			select {
			case <-client.started:
			case <-time.After(time.Second):
				t.Fatalf("not listing, path=%q err=%q", pane.CurrentPath.Peek(), pane.Error.Peek())
			}
			want := "/start"
			switch change {
			case "closed":
				term.CloseTab(tab.ID)
			case "changed":
				report(2, "/newer")
				want = "/newer"
			case "retargeted":
				m.RemoteAddress = "replacement.invalid"
				if err := st.SaveMachine(m); err != nil {
					t.Fatal(err)
				}
			}
			close(client.release)
			wait()
			if got := pane.CurrentPath.Peek(); got != want || slices.Contains(pane.BackStack.Peek(), "/pending") {
				t.Fatalf("stale listing applied: path=%q back=%v", got, pane.BackStack.Peek())
			}
			if change == "retargeted" {
				report(2, "/replacement")
				if pane.Loading.Peek() || client.reads.Load() != 2 {
					t.Fatal("new endpoint's prompt reached old SFTP client")
				}
			}
		})
	}
}
