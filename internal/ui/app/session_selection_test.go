package app_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func sidebarTab(machine uuid.UUID, id string) *terminal.Tab {
	return &terminal.Tab{
		ID: id, MachineID: machine, IsLocal: machine == uuid.Nil, HostLabel: "host-" + id,
		Title: ui.NewSignal("tab-" + id), Status: ui.NewSignal(terminal.StatusConnected),
		Renderer: ui.NewSignal[terminal.TerminalRenderer](nil),
	}
}

func TestSidebarMixedSessionClose(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	ctrl, fc := terminal.Shared(st), files.Shared(st)
	id, other := uuid.New(), uuid.New()
	a, b, local := sidebarTab(id, "a"), sidebarTab(id, "b"), sidebarTab(uuid.Nil, "local")
	ctrl.Tabs.Set([]*terminal.Tab{a, b, local})
	ctrl.SelectTab(a.ID)
	fc.Right.Kind.Set(files.PaneRemote)
	fc.Right.MachineID.Set(id)
	st.OpenMonitorForMachine(id)
	st.OpenMonitorForMachine(other)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	click := func(label string, mods ui.Modifiers) {
		t.Helper()
		tt.HoldModifiers(mods)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.HoldModifiers(0)
		tt.Frame()
	}
	menu := func(label, action string) {
		t.Helper()
		if err := tt.RightClick(label); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(action); err != nil {
			t.Fatalf("%v; menu %v", err, tt.Menu())
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}

	click("tab-b", ui.Cmd)
	if st.ActiveRoute.Peek() != state.RouteMonitor || *st.ActiveSessionMachineID.Peek() != other || ctrl.ActiveTabID.Peek() != a.ID {
		t.Fatal("modifier click navigated")
	}
	if err := tt.RightClick("tab-b"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tt.Menu(), "Close 2 Sessions") {
		t.Fatalf("expected active monitor and clicked terminal, menu %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Deselect All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click("host-a", 0)
	if st.ActiveRoute.Peek() != state.RouteTerminal || ctrl.ActiveTabID.Peek() != a.ID {
		t.Fatal("plain click did not activate owner's first terminal")
	}
	// Both children and their parent are in range. The two terminals, pane
	// and monitor must each close once, after one confirmation.
	click("tab-b", ui.Shift)
	menu("tab-a", "Close 4 Sessions")
	click("Cancel", 0)
	tt.Advance(300 * time.Millisecond)
	if len(ctrl.Tabs.Peek()) != 3 || len(st.OpenMonitorIDs.Peek()) != 2 || fc.Right.MachineID.Peek() != id {
		t.Fatal("cancel partially closed the selection")
	}
	menu("host-a", "Close 4 Sessions")
	late := sidebarTab(id, "late")
	ctrl.Tabs.Set([]*terminal.Tab{a, b, local, late})
	fc.Right.MachineID.Set(other)
	tt.Frame()
	click("Close", 0)
	tt.Advance(300 * time.Millisecond)
	if !slices.Equal(ctrl.Tabs.Peek(), []*terminal.Tab{local, late}) || !slices.Equal(st.OpenMonitorIDs.Peek(), []uuid.UUID{other}) || fc.Right.MachineID.Peek() != other {
		t.Fatal("close did not respect the original targets")
	}
	if st.ActiveRoute.Peek() != state.RouteTerminal || ctrl.ActiveTabID.Peek() != local.ID || st.ActiveSessionMachineID.Peek() != nil {
		t.Fatal("did not switch to surviving local terminal")
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked: %v", untracked)
	}
}

func TestSidebarQuickCloseAndCloseAll(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	ctrl := terminal.Shared(st)
	id, other := uuid.New(), uuid.New()
	a, b := sidebarTab(id, "a"), sidebarTab(id, "b")
	ctrl.Tabs.Set([]*terminal.Tab{a, b})
	ctrl.SelectTab(a.ID)
	st.OpenMonitorForMachine(other)
	prefs := st.Preferences.Peek()
	prefs.DisableConfirmation = true
	st.Preferences.Set(prefs)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	tt.HoldModifiers(ui.Cmd)
	if err := tt.Click("tab-b"); err != nil {
		t.Fatal(err)
	}
	tt.HoldModifiers(0)
	// Observe each posted update separately, just like the UI event loop.
	st.SetPostFn(func(f func()) {
		f()
		if mid := st.ActiveSessionMachineID.Peek(); mid == nil || *mid != other {
			t.Errorf("foreground monitor temporarily switched to %v", mid)
		}
	})
	if err := tt.Hover("tab-a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Close tab a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	st.SetPostFn(nil)
	if !slices.Equal(ctrl.Tabs.Peek(), []*terminal.Tab{b}) || st.ActiveRoute.Peek() != state.RouteMonitor || *st.ActiveSessionMachineID.Peek() != other {
		t.Fatal("quick close changed unrelated sessions")
	}
	if err := tt.Click("Close All Sessions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(ctrl.Tabs.Peek()) != 0 || len(st.OpenMonitorIDs.Peek()) != 0 || st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatal("close all left open sessions")
	}
}

func TestSidebarSingleCloseCancelAndReplacement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	ctrl := terminal.Shared(st)
	id := uuid.New()
	a, b := sidebarTab(id, "one"), sidebarTab(id, "two")
	ctrl.Tabs.Set([]*terminal.Tab{a, b})
	ctrl.SelectTab(b.ID)
	st.Navigate(state.RouteTerminal)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if suffix, ok := strings.CutPrefix(label, "Close tab "); ok {
			if err := tt.Hover("tab-" + suffix); err != nil {
				t.Fatal(err)
			}
		}
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	click("Close tab one")
	click("Cancel")
	if !slices.Equal(ctrl.Tabs.Peek(), []*terminal.Tab{a, b}) || ctrl.ActiveTabID.Peek() != b.ID {
		t.Fatal("cancel changed the active tab or closed a terminal")
	}
	click("Close tab one")
	ctrl.CloseTab(a.ID)
	tt.Frame()
	replacement := sidebarTab(id, a.ID)
	ctrl.Tabs.Set([]*terminal.Tab{b, replacement})
	tt.Frame()
	click("Close")
	if !slices.Equal(ctrl.Tabs.Peek(), []*terminal.Tab{b, replacement}) {
		t.Fatal("confirmed a different terminal after the original closed")
	}
	click("Close tab one")
	click("Close")
	if !slices.Equal(ctrl.Tabs.Peek(), []*terminal.Tab{b}) || ctrl.ActiveTabID.Peek() != b.ID {
		t.Fatal("single close did not target the requested tab")
	}
}

func TestSidebarCloseDoesNotTouchSameHostReplacements(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	ctrl, fc := terminal.Shared(st), files.Shared(st)
	id := uuid.New()
	tab := sidebarTab(id, "a")
	ctrl.Tabs.Set([]*terminal.Tab{tab})
	ctrl.SelectTab(tab.ID)
	fc.Right.Kind.Set(files.PaneRemote)
	fc.Right.MachineID.Set(id)
	fc.Right.SessionID.Set(uuid.New())
	st.OpenMonitorForMachine(id)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	if err := tt.Hover("host-a"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Close host-a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("Close 3 sessions? Open terminal connections will be closed.") {
		t.Fatal(tt.Texts())
	}
	// Disconnect and reconnect between frames while the confirmation is open.
	st.CloseMonitorForMachine(id)
	st.OpenMonitorForMachine(id)
	fc.DisconnectPane(fc.Right)
	fc.Right.SessionID.Set(uuid.New())
	fc.Right.MachineID.Set(id)
	tt.Frame()
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(ctrl.Tabs.Peek()) != 0 || fc.Right.MachineID.Peek() != id || st.ActiveRoute.Peek() != state.RouteMonitor || !slices.Equal(st.OpenMonitorIDs.Peek(), []uuid.UUID{id}) {
		t.Fatal("confirmation should close only the original terminal")
	}
}

func TestSidebarUsesFocusedFilePane(t *testing.T) {
	for _, batch := range []bool{false, true} {
		name := "background quick close"
		if batch {
			name = "modifier selection"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			st := newTestAppState(t)
			tc, fc := terminal.Shared(st), files.Shared(st)
			a, b, c := uuid.New(), uuid.New(), uuid.New()
			st.Machines.Set([]domain.Machine{{ID: a, Name: "server-A"}, {ID: b, Name: "server-B"}, {ID: c, Name: "server-C"}})
			tc.Tabs.Set([]*terminal.Tab{sidebarTab(c, "c")})
			tc.SelectTab("c")
			for pane, id := range map[*files.PaneState]uuid.UUID{fc.Right: a, fc.Left: b} {
				pane.Kind.Set(files.PaneRemote)
				pane.MachineID.Set(id)
				pane.SessionID.Set(uuid.New())
			}
			fc.Right.Entries.Set([]sftp.FileEntry{{Name: "file-A", Path: "/file-A"}})
			fc.ActivePaneID.Set("left")
			st.SetActiveSessionMachine(&b)
			st.Navigate(state.RouteFiles)
			pages := stubPages()
			pages.Files = files.Page
			tt := ui.NewTester(func() { st.SetPostFn(ui.Current().Post); app.Shell(st, pages) }, 1440, 840)
			defer tt.Close()
			defer st.SetPostFn(nil)
			tt.Frame()
			click := func(label string, mods ui.Modifiers) {
				t.Helper()
				tt.HoldModifiers(mods)
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.HoldModifiers(0)
				tt.Frame()
			}
			click("file-A", 0)
			if mid := st.ActiveSessionMachineID.Peek(); fc.ActivePane() != fc.Right || mid == nil || *mid != a {
				t.Fatal("file click did not focus A")
			}
			if batch {
				click("server-C", ui.Cmd)
				if err := tt.RightClick("server-C"); err != nil {
					t.Fatal(err)
				}
				if err := tt.ChooseMenuItem("Close 2 Sessions"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				click("Close", 0)
				if len(tc.Tabs.Peek()) != 0 || fc.Right.MachineID.Peek() != uuid.Nil || fc.Left.MachineID.Peek() != b {
					t.Fatal("batch must close A and C, preserving B")
				}
				if st.ActiveRoute.Peek() != state.RouteFiles || fc.ActivePane() != fc.Left {
					t.Fatal("remaining file pane did not receive focus")
				}
			} else {
				if err := tt.Hover("server-B"); err != nil {
					t.Fatal(err)
				}
				click("Close server-B", 0)
				if st.ActiveRoute.Peek() != state.RouteFiles || fc.Right.MachineID.Peek() != a || fc.Left.MachineID.Peek() != uuid.Nil {
					t.Fatal("background close must keep A in foreground")
				}
			}
		})
	}
}
