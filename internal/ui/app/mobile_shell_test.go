package app_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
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

func TestMobileTabSelectionIncludesLabel(t *testing.T) {
	st := newTestAppState(t)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 320, 640)
	defer tt.Close()
	for _, glass := range []bool{true, false} {
		if err := st.SetMobileGlass(glass); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, label := range []string{"Snippets", "Servers", "Home"} {
			r, ok := tt.Find(label)
			if !ok || r.W < theme.TouchTarget || r.H < theme.TouchTarget {
				t.Fatalf("invalid tab target for %s: %v", label, r)
			}
			// Tap below the icon highlight, on the label.
			tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H - 10})
			tt.Frame()
			for _, tab := range []string{"Home", "Servers", "Sessions", "Snippets", "More"} {
				if tt.Checked(tab) != (tab == label) {
					t.Fatalf("glass=%v: unexpected selection for %s after tapping %s", glass, tab, label)
				}
			}
		}
	}
}

func TestMobileTabSelectionAfterRotation(t *testing.T) {
	st := newTestAppState(t)
	st.Navigate(state.RouteSnippets)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 390, 844)
	defer tt.Close()
	tt.Frame()
	for _, size := range []ui.Size{{Width: 844, Height: 390}, {Width: 568, Height: 320}, {Width: 510, Height: 320}, {Width: 390, Height: 844}} {
		tt.Resize(size.Width, size.Height)
		tt.Frame()
		if !tt.Checked("Snippets") {
			t.Fatalf("lost active tab at %v", size)
		}
		for _, label := range []string{"Servers", "Snippets"} {
			r, ok := tt.Find(label)
			if !ok || r.H < theme.TouchTarget || r.W < theme.TouchTarget {
				t.Fatalf("%s at %v: invalid target %v", label, size, r)
			}
			// The slot stays tappable even outside the inset highlight.
			tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + 2})
			tt.Frame()
			if !tt.Checked(label) {
				t.Fatalf("%s missed an edge tap at %v", label, size)
			}
		}
	}
}

func TestMobileGlassFollowsDeviceAndAccessibility(t *testing.T) {
	st := newTestAppState(t)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 360, 740)
	defer tt.Close()
	margin := func() float32 {
		tt.Frame()
		tab, ok := tt.Find("More")
		if !ok {
			t.Fatal("More tab missing")
		}
		return 360 - tab.X - tab.W
	}
	glass := margin()
	tt.SetPreferences(ui.Preferences{ReduceTransparency: true})
	solid := margin()
	if glass <= solid {
		t.Fatalf("expected inset glass navigation, got %v vs %v", glass, solid)
	}
	tt.SetPreferences(ui.Preferences{HighContrast: true})
	if margin() != solid {
		t.Fatal("high contrast should disable glass")
	}
	tt.SetPreferences(ui.Preferences{})
	if margin() != glass {
		t.Fatal("glass was not restored")
	}
	if err := st.SetMobileGlass(false); err != nil {
		t.Fatal(err)
	}
	if margin() != solid {
		t.Fatal("local override ignored")
	}
	if err := st.SetMobileGlass(true); err != nil {
		t.Fatal(err)
	}
	if margin() != glass {
		t.Fatal("glass toggle failed")
	}
}

// A command can run on a single tap. Even the gaps outside the capsule
// must intercept taps instead of passing them through to the list.
func TestMobileGlassBarShieldsUnderlyingActions(t *testing.T) {
	st := newTestAppState(t)
	st.Navigate(state.RouteSnippets)
	pages := stubPages()
	taps := 0
	pages.Snippets = func(*state.AppState) ui.Element {
		return ui.ButtonBase().Label("Underlying action").Style(s.Width(s.Fill), s.Height(s.Fill)).OnClick(func() { taps++ })
	}
	tt := ui.NewTester(func() { app.Shell(st, pages) }, 360, 740)
	defer tt.Close()
	tt.Frame()
	tt.ClickAt(ui.Point{X: 180, Y: 500})
	if taps != 1 {
		t.Fatal("test action is not reachable")
	}
	for _, p := range []ui.Point{{X: 5, Y: 700}, {X: 160, Y: 736}, {X: 355, Y: 700}} {
		tt.ClickAt(p)
	}
	if taps != 1 {
		t.Fatal("tap outside capsule reached an underlying action")
	}
	if err := tt.Click("Servers"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteServers || taps != 1 {
		t.Fatal("navigation tap did not reach the tab exclusively")
	}
}
