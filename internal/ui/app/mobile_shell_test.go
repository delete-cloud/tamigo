package app_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestMobileTabBarMakesRoom(t *testing.T) {
	st := newTestAppState(t)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 390, 844)
	defer tt.Close()
	shown := func() bool {
		tt.Frame()
		_, ok := tt.Find("Snippets")
		return ok
	}
	tt.SetInsets(47, 0, 34, 0)
	if !shown() {
		t.Fatalf("no tab bar at rest: %v", tt.Texts())
	}
	tt.SetInsets(47, 0, 336, 0)
	if shown() {
		t.Error("tab bar takes room above the keyboard")
	}
	tt.SetInsets(0, 47, 21, 47)
	tt.Resize(844, 390)
	if !shown() {
		t.Error("tab bar is missing sideways on a hub")
	}
	st.Navigate(state.RouteTerminal)
	if shown() {
		t.Error("tab bar takes height from a terminal sideways")
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func TestMobileToastStaysClearOfTabBar(t *testing.T) {
	for _, size := range []ui.Size{{Width: 360, Height: 740}, {Width: 430, Height: 932}, {Width: 844, Height: 390}} {
		st := newTestAppState(t)
		tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, size.Width, size.Height)
		tt.SetInsets(20, 0, 34, 0)
		tt.Frame()
		st.ShowToast("Connection to the server was closed by the remote host, 连接已被远程主机关闭", theme.ToneDanger)
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		toast, ok := tt.Find("Toast")
		tab, tabOK := tt.Find("Snippets")
		if !ok || !tabOK {
			t.Fatalf("%v: toast %v, tab bar %v", size, ok, tabOK)
		}
		if toast.Y+toast.H > tab.Y || toast.X < 0 || toast.X+toast.W > size.Width {
			t.Errorf("%v: toast %v covers the tabs at %v or leaves the screen", size, toast, tab)
		}
		tt.Close()
	}
}

// Android's Back and the header's chevron share one target: the page the
// user came from, never a second level inside the same page.
func TestMobileBackReturnsToOrigin(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	header := func(title string) func(*state.AppState) ui.Element {
		return func(*state.AppState) ui.Element {
			return theme.PageScaffold("", theme.ToolbarSpec{Compact: &theme.CompactBar{Title: func() string { return title }}}, true, nil, func() {})
		}
	}
	pages.Settings, pages.Terminal = header("SETTINGS"), header("TERMINAL")
	tt, click := mobileShell(t, st, pages)

	click("More")
	click("Settings")
	if !tt.HasText("SETTINGS") {
		t.Fatalf("settings did not open: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if tt.HasText("SETTINGS") || !tt.HasText("Port Forwards") {
		t.Fatalf("one Back should return to More: %v", tt.Texts())
	}

	click("Servers")
	st.Navigate(state.RouteTerminal)
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteServers {
		t.Fatalf("Back left the terminal for %v, want servers", st.ActiveRoute.Peek())
	}
}
