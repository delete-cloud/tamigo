package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func mobileShell(t *testing.T, st *state.AppState, pages app.Pages) (*ui.Tester, func(string)) {
	t.Helper()
	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, pages)
	}, 390, 844)
	t.Cleanup(func() {
		st.SetPostFn(nil)
		tt.Close()
	})
	tt.Frame()
	return tt, func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
}

func mobilePane(p *files.PaneState, id uuid.UUID) {
	p.Kind.Set(files.PaneRemote)
	p.MachineID.Set(id)
	p.SessionID.Set(uuid.New())
}

func TestMobileSessionsSameHost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	tc, fc := terminal.Shared(st), files.Shared(st)
	id := uuid.New()
	st.Machines.Set([]domain.Machine{{ID: id, Name: "box"}})
	a, b := sidebarTab(id, "a"), sidebarTab(id, "b")
	tc.Tabs.Set([]*terminal.Tab{a, b})
	tc.SelectTab(a.ID)
	st.OpenMonitorForMachine(id)
	mobilePane(fc.Left, id)
	mobilePane(fc.Right, id)
	pages := stubPages()
	pages.Files = files.Page
	tt, click := mobileShell(t, st, pages)
	click("Sessions")
	for _, label := range []string{"Terminals", "tab-a", "tab-b", "Monitors", "File Transfers", "Left Pane", "Right Pane"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
	}
	b.Title.Set("renamed")
	tt.Frame()
	click("renamed")
	if st.ActiveRoute.Peek() != state.RouteTerminal || tc.ActiveTab() != b {
		t.Fatal("did not open second terminal")
	}
	click("Sessions")
	click("box")
	if st.ActiveRoute.Peek() != state.RouteMonitor || !tt.HasText("PAGE_MONITOR_MARKER:"+id.String()) {
		t.Fatal("did not open monitor")
	}
	for _, p := range []*files.PaneState{fc.Left, fc.Right} {
		click("Sessions")
		if p == fc.Left {
			click("Left Pane")
		} else {
			click("Right Pane")
		}
		if st.ActiveRoute.Peek() != state.RouteFiles || fc.ActivePane() != p || *st.ActiveSessionMachineID.Peek() != id {
			t.Fatalf("did not focus %s", p.ID)
		}
	}
	click("Sessions")
	swipeOpenRow := func(anchor string) {
		t.Helper()
		tt.SetReduceMotion(true)
		r, ok := tt.Find(anchor)
		if !ok {
			t.Fatalf("session row anchor %q missing", anchor)
		}
		startX := r.X + r.W*0.5
		if startX < 280 {
			startX = 280
		}
		p := ui.Point{X: startX, Y: r.Center().Y}
		tt.FingerDown(p)
		for i := 1; i <= 4; i++ {
			tt.Advance(16 * time.Millisecond)
			tt.FingerMove(ui.Point{X: p.X - 120*float32(i)/4, Y: p.Y})
			tt.Frame()
		}
		tt.Advance(60 * time.Millisecond)
		tt.FingerUp(ui.Point{X: p.X - 120, Y: p.Y})
		mnavParityTestSettle(tt)
	}
	swipeOpenRow("Right Pane")
	click("Close")
	swipeOpenRow("box")
	click("Close")
	swipeOpenRow("tab-a")
	click("Close")
	click("Close")
	if !slices.Equal(tc.Tabs.Peek(), []*terminal.Tab{b}) || len(st.OpenMonitorIDs.Peek()) != 0 ||
		fc.Right.MachineID.Peek() != uuid.Nil || fc.Left.MachineID.Peek() != id {
		t.Fatal("individual actions closed the wrong sessions")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestMobileSessionsCloseAllSnapshot(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	tc, fc := terminal.Shared(st), files.Shared(st)
	id := uuid.New()
	a, b := sidebarTab(id, "a"), sidebarTab(uuid.Nil, "local")
	a.Status.Set(terminal.StatusConnecting)
	b.Status.Set(terminal.StatusDisconnected)
	tc.Tabs.Set([]*terminal.Tab{a, b})
	tc.SelectTab(a.ID)
	st.OpenMonitorForMachine(id)
	mobilePane(fc.Left, id)
	mobilePane(fc.Right, id)
	tt, click := mobileShell(t, st, stubPages())
	click("Sessions")
	click("Close All")
	if !tt.HasText("Close 5 sessions? Open terminal connections will be closed.") {
		t.Fatal(tt.Texts())
	}
	click("Cancel")
	if len(tc.Tabs.Peek()) != 2 || len(st.OpenMonitorIDs.Peek()) != 1 || fc.Left.MachineID.Peek() != id || fc.Right.MachineID.Peek() != id {
		t.Fatal("cancel closed sessions")
	}
	click("Close All")
	tc.CloseTab(a.ID)
	replacement := sidebarTab(id, a.ID)
	tc.Tabs.Set([]*terminal.Tab{b, replacement})
	fc.DisconnectPane(fc.Right)
	mobilePane(fc.Right, id)
	st.CloseMonitorForMachine(id)
	st.OpenMonitorForMachine(id)
	tt.Frame()
	click("Close")
	if !slices.Equal(tc.Tabs.Peek(), []*terminal.Tab{replacement}) || fc.Left.MachineID.Peek() != uuid.Nil ||
		fc.Right.MachineID.Peek() != id || !slices.Equal(st.OpenMonitorIDs.Peek(), []uuid.UUID{id}) {
		t.Fatal("close all did not respect the displayed snapshot")
	}
}

func TestMobileSessionsCloseAllWithoutPrompt(t *testing.T) {
	for _, disable := range []bool{false, true} {
		t.Run(map[bool]string{true: "confirmation disabled", false: "no terminals"}[disable], func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			st := newTestAppState(t)
			tc, fc := terminal.Shared(st), files.Shared(st)
			id := uuid.New()
			if disable {
				p := st.Preferences.Peek()
				p.DisableConfirmation = true
				st.Preferences.Set(p)
				tc.Tabs.Set([]*terminal.Tab{sidebarTab(id, "connected")})
			}
			st.OpenMonitorForMachine(id)
			mobilePane(fc.Right, id)
			tt, click := mobileShell(t, st, stubPages())
			click("Sessions")
			click("Close All")
			if len(tc.Tabs.Peek()) != 0 || len(st.OpenMonitorIDs.Peek()) != 0 || fc.Right.MachineID.Peek() != uuid.Nil ||
				!tt.HasText(st.TPeek(i18n.KeyShellNoActiveSessions)) || tt.HasText("Close All") {
				t.Fatalf("expected empty hub, got %v", tt.Texts())
			}
		})
	}
}

func TestMobileLastTerminalPopsToSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	tc := terminal.Shared(st)
	id := uuid.New()
	a, b := sidebarTab(id, "a"), sidebarTab(id, "b")
	for _, tab := range []*terminal.Tab{a, b} {
		tab.StatusMessage = ui.NewSignal("")
		tab.CurrentDir = ui.NewSignal("")
		tab.HostKeyPrompt = ui.NewSignal[*terminal.HostKeyPrompt](nil)
	}
	tc.Tabs.Set([]*terminal.Tab{a, b})
	tc.SelectTab(a.ID)
	st.Navigate(state.RouteTerminal)
	pages := stubPages()
	pages.Terminal = terminal.Page
	tt, click := mobileShell(t, st, pages)
	click("Close Session")
	if st.ActiveRoute.Peek() != state.RouteTerminal || tc.ActiveTab() != b {
		t.Fatal("first close did not keep the remaining terminal")
	}
	tc.RequestCloseTab(b.ID)
	tt.Frame()
	if !tt.HasText("Close Active Session?") || st.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatal("terminal should remain until confirmation")
	}
	if err := tt.Click("Close Session"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() == state.RouteTerminal || st.ActiveSessionMachineID.Peek() != nil ||
		!tt.HasText(st.TPeek(i18n.KeyShellNoActiveSessions)) || tt.HasText(st.TPeek(i18n.KeyTerminalNoActive)) {
		t.Fatalf("last close did not immediately pop: %v %v", st.ActiveRoute.Peek(), tt.Texts())
	}
	click("Terminal")
	if !tt.HasText(st.TPeek(i18n.KeyTerminalNoActive)) {
		t.Fatal("intentional quick connect should stay open")
	}
}

func TestMobileSessionsProtectEditorAndLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	st.Locale.Set(i18n.LocaleZHCN)
	tc, fc := terminal.Shared(st), files.Shared(st)
	id := uuid.New()
	tc.Tabs.Set([]*terminal.Tab{sidebarTab(id, "a")})
	mobilePane(fc.Right, id)
	fc.Editor.Open.Set(true)
	fc.Editor.MachineID.Set(id)
	tt, click := mobileShell(t, st, stubPages())
	click("会话")
	click("全部关闭")
	if !tt.HasText("请先在文件页关闭编辑器。") || len(tc.Tabs.Peek()) != 1 || fc.Right.MachineID.Peek() != id {
		t.Fatal("file editor was not protected", tt.Texts())
	}
	st.DismissToast()
	fc.Editor.Open.Set(false)
	tt.Frame()
	click("全部关闭")
	prompt := st.TfPeek(i18n.KeyShellConfirmCloseSessions, 2)
	if !tt.HasText(prompt) {
		t.Fatal(tt.Texts())
	}
	st.SetLocked(true)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	st.SetLocked(false)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if tt.HasText(prompt) || len(tc.Tabs.Peek()) != 1 || fc.Right.MachineID.Peek() != id {
		t.Fatal("lock must cancel the pending close")
	}
	click("全部关闭")
	click("关闭")
	if !tt.HasText("暂无活动会话") || len(tc.Tabs.Peek()) != 0 || fc.Right.MachineID.Peek() != uuid.Nil {
		t.Fatal(tt.Texts())
	}
}

func TestMobileCloseWatcherUnmountsOnResize(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	tc := terminal.Shared(st)
	tc.Tabs.Set([]*terminal.Tab{sidebarTab(uuid.Nil, "local")})
	tc.SelectTab("local")
	st.Navigate(state.RouteTerminal)
	tt, _ := mobileShell(t, st, stubPages())
	tt.Resize(1200, 800)
	tt.Frame()
	tc.CloseTab("local")
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteTerminal || !tt.HasText("PAGE_TERMINAL_MARKER") {
		t.Fatal("compact pop behavior leaked to desktop")
	}
}
