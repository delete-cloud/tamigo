package app_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/servers"
	"github.com/delete-cloud/tamigo/internal/ui/settings"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func mnavParityTestHeader(title string) func(*state.AppState) ui.Element {
	return func(_ *state.AppState) ui.Element {
		tb := theme.ToolbarSpec{Compact: &theme.CompactBar{Title: func() string { return title }}}
		return theme.PageScaffold("", tb, false, nil, nil)
	}
}

func mnavParityTestSettle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

func mnavParityTestAssertClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("untracked signal reads: %v", u)
	}
	if s := tt.StaticEffects(); len(s) > 0 {
		t.Errorf("static effects: %v", s)
	}
}

func mnavParityTestNewShell(t *testing.T, st *state.AppState, pages app.Pages, w, h float32, top, bottom float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, pages)
	}, w, h)
	t.Cleanup(func() {
		st.SetPostFn(nil)
		tt.Close()
	})
	tt.Frame()
	if top != 0 || bottom != 0 {
		tt.SetInsets(top, 0, bottom, 0)
		tt.Frame()
	}
	return tt
}

func mnavParityTestSwipe(tt *ui.Tester, x0, y0, dx, dy float32, cancel bool) {
	tt.FingerDown(ui.Point{X: x0, Y: y0})
	tt.Frame()
	for i := 1; i <= 6; i++ {
		f := float32(i) / 6
		tt.FingerMove(ui.Point{X: x0 + dx*f, Y: y0 + dy*f})
		tt.Frame()
	}
	if cancel {
		tt.FingerCancel()
	} else {
		tt.FingerUp(ui.Point{X: x0 + dx, Y: y0 + dy})
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// mnavParityTestTapTopBar taps the first match of label only if it sits in the
// top bar (never the bottom tab bar's identically labeled More button).
func mnavParityTestTapTopBar(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("top bar target %q not found; texts=%v", label, tt.Texts())
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	if cy >= 140 || cx >= 220 {
		t.Fatalf("target %q rect %+v is not in the top-left bar", label, r)
	}
	tt.ClickAt(ui.Point{X: cx, Y: cy})
	mnavParityTestSettle(tt)
}

func mnavParityTestCountText(tt *ui.Tester, want string) int {
	n := 0
	for _, x := range tt.Texts() {
		if x == want {
			n++
		}
	}
	return n
}

func TestMNavParityTabOrderLabelsENAndZH(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Home = mnavParityTestHeader("HOME_ROOT")
	tt, _ := mobileShell(t, st, pages)
	mnavParityTestSettle(tt)

	checkOrder := func(labels [5]string, active string) {
		prevRight := float32(-1)
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok {
				t.Fatalf("missing tab label %q; texts=%v", label, tt.Texts())
			}
			if r.X < prevRight {
				t.Fatalf("tab %q at X=%.1f overlaps or precedes previous right edge %.1f", label, r.X, prevRight)
			}
			if r.W > 390/5+4 {
				t.Fatalf("tab %q width %.1f exceeds 1/5 slot", label, r.W)
			}
			if r.H < theme.TouchTarget {
				t.Fatalf("tab %q height %.1f below touch target", label, r.H)
			}
			prevRight = r.X + r.W
		}
		if !tt.Checked(active) {
			t.Fatalf("active tab %q not marked checked", active)
		}
	}

	st.Locale.Set(i18n.LocaleEN)
	mnavParityTestSettle(tt)
	checkOrder([5]string{"Home", "Servers", "Sessions", "Snippets", "More"}, "Home")

	st.Locale.Set(i18n.LocaleZHCN)
	mnavParityTestSettle(tt)
	checkOrder([5]string{"概览", "服务器", "会话", "命令片段", "更多"}, "概览")
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityInlineTitleAndPlainPrimary(t *testing.T) {
	st := newTestAppState(t)
	created := 0
	pages := stubPages()
	pages.Home = func(_ *state.AppState) ui.Element {
		tb := theme.ToolbarSpec{
			Primary: &theme.ToolbarAction{Title: "New Server", Icon: theme.IconPlus, OnClick: func() { created++ }},
			Compact: &theme.CompactBar{Title: func() string { return "HomeTitle" }},
		}
		return theme.PageScaffold("", tb, false, nil, nil)
	}
	tt := mnavParityTestNewShell(t, st, pages, 390, 844, 47, 34)

	if got := mnavParityTestCountText(tt, "HomeTitle"); got != 1 {
		t.Fatalf("expected exactly one inline title HomeTitle, got %d; texts=%v", got, tt.Texts())
	}
	r, ok := tt.Find("New Server")
	if !ok {
		t.Fatalf("plain primary button not found; texts=%v", tt.Texts())
	}
	if r.W < theme.TouchTarget || r.H < theme.TouchTarget {
		t.Fatalf("plain primary hit target too small: %+v", r)
	}
	if r.W > 48 {
		t.Fatalf("plain primary should be icon-width rather than capsule: %+v", r)
	}
	if r.Y < 47 || r.Y+r.H > 47+theme.MobileBarHeight {
		t.Fatalf("plain primary outside header bar below safe area: %+v", r)
	}
	if err := tt.Click("New Server"); err != nil {
		t.Fatalf("click plain primary: %v", err)
	}
	mnavParityTestSettle(tt)
	if created != 1 {
		t.Fatalf("plain primary OnClick ran %d times, want 1", created)
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityMultiLevelPushAndPop(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Identities = mnavParityTestHeader("IDENTITIES")
	pages.Settings = mnavParityTestHeader("SETTINGS")
	tt, click := mobileShell(t, st, pages)

	click("More")
	mnavParityTestSettle(tt)
	if !tt.HasText("Manage") || !tt.HasText("Source Code") {
		t.Fatalf("More hub not shown: %v", tt.Texts())
	}
	click("Identities")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasExactText("IDENTITIES") {
		t.Fatalf("expected pushed Identities route, got %v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestTapTopBar(t, tt, "More")
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasText("Source Code") {
		t.Fatalf("chevron More did not pop to More hub: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	click("Identities")
	mnavParityTestSettle(tt)
	st.Navigate(state.RouteSettings)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") {
		t.Fatalf("expected two-level push Settings, got route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasExactText("IDENTITIES") || tt.HasExactText("SETTINGS") {
		t.Fatalf("first KeyBack did not return to Identities: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if !tt.HasText("Port Forwards") || !tt.HasText("Manage") || tt.HasExactText("IDENTITIES") {
		t.Fatalf("second KeyBack did not return to More hub: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityTabSwitchAndReselectReset(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Home = mnavParityTestHeader("HOME_TAB")
	pages.Servers = mnavParityTestHeader("SERVERS_TAB")
	pages.Settings = mnavParityTestHeader("SETTINGS")

	tt, click := mobileShell(t, st, pages)
	click("More")
	click("Settings")
	if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") {
		t.Fatalf("expected pushed Settings from More hub: %v", tt.Texts())
	}

	click("Servers")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteServers || !tt.HasExactText("SERVERS_TAB") {
		t.Fatalf("tab switch to Servers failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteServers || !tt.HasExactText("SERVERS_TAB") {
		t.Fatalf("KeyBack after tab switch must stay on Servers root: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	st.Navigate(state.RouteSettings)
	mnavParityTestSettle(tt)
	if !tt.HasExactText("SETTINGS") {
		t.Fatalf("expected external push to Settings: %v", tt.Texts())
	}
	click("Home")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteHome || !tt.HasExactText("HOME_TAB") {
		t.Fatalf("tab switch to Home failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("history not cleared by Home tab switch: route=%v", st.ActiveRoute.Peek())
	}

	st.Navigate(state.RouteSettings)
	mnavParityTestSettle(tt)
	click("Home")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteHome || !tt.HasExactText("HOME_TAB") {
		t.Fatalf("reselect/switch while pushed failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("reselect Home left stale history behind: route=%v", st.ActiveRoute.Peek())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityEdgeSwipePopsPushedPage(t *testing.T) {
	st := newTestAppState(t)
	edgeClicks := 0
	pages := stubPages()
	pages.Home = func(_ *state.AppState) ui.Element {
		tb := theme.ToolbarSpec{Compact: &theme.CompactBar{Title: func() string { return "HomeRoot" }}}
		return ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			theme.PageScaffold("", tb, false, nil, nil)
			ui.ButtonBase().Label("EdgeUnder").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(160), s.Width(20), s.Height(44),
			).OnClick(func() { edgeClicks++ }).Children(func() {
				ui.Text("E")
			})
		})
	}
	pages.Servers = mnavParityTestHeader("SERVERS_TAB")
	pages.Terminal = mnavParityTestHeader("TERMINAL")
	tt := mnavParityTestNewShell(t, st, pages, 390, 844, 47, 34)

	st.Navigate(state.RouteServers)
	mnavParityTestSettle(tt)
	st.Navigate(state.RouteTerminal)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteTerminal || !tt.HasExactText("TERMINAL") {
		t.Fatalf("setup push to Terminal failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	mnavParityTestSwipe(tt, 6, 300, 234, 4, false)
	if st.ActiveRoute.Peek() != state.RouteServers || tt.HasExactText("TERMINAL") || !tt.HasExactText("SERVERS_TAB") {
		t.Fatalf("edge swipe did not pop to Servers: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	st.Navigate(state.RouteHome)
	mnavParityTestSettle(tt)
	mnavParityTestSwipe(tt, 6, 300, 234, 0, false)
	if st.ActiveRoute.Peek() != state.RouteHome || !tt.HasExactText("HomeRoot") {
		t.Fatalf("root route must not pop on edge swipe: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	if err := tt.Click("EdgeUnder"); err != nil {
		t.Fatalf("left 16pt zone on root should not be covered by an edge strip: %v", err)
	}
	mnavParityTestSettle(tt)
	if edgeClicks != 1 {
		t.Fatalf("underlying left-edge button clicks = %d, want 1", edgeClicks)
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityEdgeSwipeRejectsCenterVerticalShortAndCancel(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Servers = mnavParityTestHeader("SERVERS_TAB")
	pages.Terminal = mnavParityTestHeader("TERMINAL")
	tt := mnavParityTestNewShell(t, st, pages, 390, 844, 47, 34)

	st.Navigate(state.RouteServers)
	mnavParityTestSettle(tt)
	st.Navigate(state.RouteTerminal)
	mnavParityTestSettle(tt)

	cases := []struct {
		name           string
		x0, y0, dx, dy float32
		cancel         bool
	}{
		{"center start", 80, 300, 240, 0, false},
		{"vertical drift dominates", 6, 300, 30, 220, false},
		{"short distance no fling", 6, 300, 40, 0, false},
		{"pointer cancel", 6, 300, 200, 0, true},
		{"right to left", 40, 300, -40, 0, false},
	}
	for _, tc := range cases {
		mnavParityTestSwipe(tt, tc.x0, tc.y0, tc.dx, tc.dy, tc.cancel)
		if st.ActiveRoute.Peek() != state.RouteTerminal || !tt.HasExactText("TERMINAL") {
			t.Fatalf("%s: pushed page unexpectedly popped: route=%v texts=%v", tc.name, st.ActiveRoute.Peek(), tt.Texts())
		}
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityEscBackAndChevronShareOnePop(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Identities = mnavParityTestHeader("IDENTITIES")
	pages.Settings = mnavParityTestHeader("SETTINGS")
	tt, click := mobileShell(t, st, pages)

	pushTwoLevels := func() {
		st.Navigate(state.RouteHome)
		mnavParityTestSettle(tt)
		click("More")
		click("Identities")
		st.Navigate(state.RouteSettings)
		mnavParityTestSettle(tt)
		if !tt.HasExactText("SETTINGS") {
			t.Fatalf("setup failed to reach Settings level: %v", tt.Texts())
		}
	}

	// Chevron label is parent name "Identities", which has no bottom tab twin.
	pushTwoLevels()
	mnavParityTestTapTopBar(t, tt, "Identities")
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasExactText("IDENTITIES") || tt.HasExactText("SETTINGS") {
		t.Fatalf("chevron did not pop exactly one level: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	st.Navigate(state.RouteSettings)
	mnavParityTestSettle(tt)
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasExactText("IDENTITIES") || tt.HasExactText("SETTINGS") {
		t.Fatalf("KeyBack did not pop exactly one level: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	st.Navigate(state.RouteSettings)
	mnavParityTestSettle(tt)
	tt.Key(0, ui.KeyEscape)
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteIdentities || !tt.HasExactText("IDENTITIES") || tt.HasExactText("SETTINGS") {
		t.Fatalf("KeyEscape did not pop exactly one level: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if !tt.HasText("Port Forwards") || tt.HasExactText("IDENTITIES") {
		t.Fatalf("final KeyBack to More hub failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	tt.Key(0, ui.KeyEscape)
	mnavParityTestSettle(tt)
	if !tt.HasText("Port Forwards") || !tt.HasText("Manage") {
		t.Fatalf("back on More hub should stay on More hub: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParitySettingsDrilldownBackAllPaths(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Settings = settings.Page
	tt, click := mobileShell(t, st, pages)
	tt.SetInsets(47, 0, 34, 0)
	mnavParityTestSettle(tt)

	click("More")
	click("Settings")
	if !tt.HasText("Preferences") || !tt.HasText("Connections & data") {
		t.Fatalf("Settings category root not shown: %v", tt.Texts())
	}

	backMethods := []struct {
		name string
		run  func()
	}{
		{"inner back button", func() {
			mnavParityTestTapTopBar(t, tt, "Settings")
		}},
		{"KeyBack", func() { tt.Key(0, ui.KeyBack) }},
		{"edge swipe", func() { mnavParityTestSwipe(tt, 6, 300, 234, 0, false) }},
		{"KeyEscape", func() { tt.Key(0, ui.KeyEscape) }},
	}

	for _, bm := range backMethods {
		if err := tt.Click("Appearance"); err != nil {
			t.Fatalf("%s: open Appearance detail: %v", bm.name, err)
		}
		mnavParityTestSettle(tt)
		if tt.HasText("Connections & data") || !tt.HasExactText("Appearance") {
			t.Fatalf("%s: Appearance detail not open; texts=%v", bm.name, tt.Texts())
		}
		bm.run()
		mnavParityTestSettle(tt)
		if !tt.HasText("Preferences") || !tt.HasText("Connections & data") {
			t.Fatalf("%s: did not return to Settings category root (popped shell instead?); texts=%v", bm.name, tt.Texts())
		}
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if !tt.HasText("Port Forwards") || !tt.HasText("Source Code") {
		t.Fatalf("shell back from Settings root did not return to More hub: %v", tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParitySettingsDirectOriginBack(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Settings = settings.Page
	tt, click := mobileShell(t, st, pages)
	tt.SetInsets(47, 0, 34, 0)
	mnavParityTestSettle(tt)

	click("More")
	click("Backup & Restore")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteSettings || tt.HasText("Connections & data") {
		t.Fatalf("direct Backup & Restore detail not opened: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	r, ok := tt.Find("More")
	if !ok || r.Y >= 140 {
		t.Fatalf("expected shell back label More at top of direct detail, got ok=%v r=%+v texts=%v", ok, r, tt.Texts())
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if !tt.HasText("Port Forwards") || !tt.HasText("Manage") || tt.HasText("Connections & data") {
		t.Fatalf("direct origin KeyBack did not return to More hub: %v", tt.Texts())
	}

	click("Backup & Restore")
	mnavParityTestSettle(tt)
	if st.ActiveRoute.Peek() != state.RouteSettings || tt.HasText("Connections & data") {
		t.Fatalf("second direct Backup & Restore open failed: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestSwipe(tt, 6, 300, 234, 0, false)
	if !tt.HasText("Port Forwards") || !tt.HasText("Manage") {
		t.Fatalf("direct origin edge swipe did not return to More hub: %v", tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityTerminalDoneReturnsWithoutKillingTab(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Home = mnavParityTestHeader("HOME_TAB")
	pages.Terminal = mnavParityTestHeader("TERMINAL")
	tc := terminal.Shared(st)
	tab := sidebarTab(uuid.New(), "keep-me")
	tc.Tabs.Set([]*terminal.Tab{tab})
	tc.SelectTab(tab.ID)

	tt, click := mobileShell(t, st, pages)
	st.Navigate(state.RouteHome)
	mnavParityTestSettle(tt)

	backMethods := []struct {
		name string
		run  func()
	}{
		{"Done button", func() {
			if err := tt.Click("Done"); err != nil {
				t.Fatalf("click Done: %v", err)
			}
		}},
		{"edge swipe", func() { mnavParityTestSwipe(tt, 6, 300, 234, 0, false) }},
		{"KeyBack", func() { tt.Key(0, ui.KeyBack) }},
	}
	for _, bm := range backMethods {
		st.Navigate(state.RouteHome)
		mnavParityTestSettle(tt)
		st.Navigate(state.RouteTerminal)
		mnavParityTestSettle(tt)
		r, ok := tt.Find("Done")
		if !ok || !tt.HasExactText("Done") {
			t.Fatalf("%s: expected plain Done back label on Terminal from Home; texts=%v", bm.name, tt.Texts())
		}
		if r.H < theme.TouchTarget {
			t.Fatalf("Done touch target too short: %+v", r)
		}
		bm.run()
		mnavParityTestSettle(tt)
		if st.ActiveRoute.Peek() != state.RouteHome || tt.HasExactText("TERMINAL") || !tt.HasExactText("HOME_TAB") {
			t.Fatalf("%s: did not return to Home: route=%v texts=%v", bm.name, st.ActiveRoute.Peek(), tt.Texts())
		}
		if len(tc.Tabs.Peek()) != 1 || tc.Tabs.Peek()[0] != tab {
			t.Fatalf("%s: Done/back killed or replaced terminal tabs: %v", bm.name, tc.Tabs.Peek())
		}
	}

	click("Sessions")
	mnavParityTestSettle(tt)
	if err := tt.Click("tab-keep-me"); err != nil {
		t.Fatalf("open tab from Sessions hub: %v", err)
	}
	mnavParityTestSettle(tt)
	if !tt.HasExactText("TERMINAL") || tt.HasText("Done") {
		t.Fatalf("Terminal opened from Sessions hub should show Sessions origin, not Done: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if tt.HasExactText("TERMINAL") || !tt.HasText("tab-keep-me") {
		t.Fatalf("back from Sessions-origin Terminal did not return to Sessions hub: %v", tt.Texts())
	}
	if len(tc.Tabs.Peek()) != 1 || tc.Tabs.Peek()[0] != tab {
		t.Fatal("Sessions-origin back closed terminal tab")
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityBackPriorityDrawerModalAndDirtyGuard(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Settings = mnavParityTestHeader("SETTINGS")
	pages.EditorHost = servers.EditorHost
	tt := mnavParityTestNewShell(t, st, pages, 390, 844, 47, 34)
	tc := terminal.Shared(st)

	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
		mnavParityTestSettle(tt)
	}

	// (a) SnippetDrawer outranks route pop for both KeyBack and KeyEscape.
	click("More")
	click("Settings")
	if !tt.HasExactText("SETTINGS") || st.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("setup push to Settings failed: %v", tt.Texts())
	}
	for _, key := range []ui.Key{ui.KeyBack, ui.KeyEscape} {
		tc.SnippetDrawer.Set(true)
		tt.Frame()
		tt.Key(0, key)
		mnavParityTestSettle(tt)
		if tc.SnippetDrawer.Peek() {
			t.Fatalf("key %v did not close open SnippetDrawer", key)
		}
		if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") || tt.HasText("Source Code") {
			t.Fatalf("key %v popped route while closing SnippetDrawer: route=%v texts=%v", key, st.ActiveRoute.Peek(), tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEscape)
	mnavParityTestSettle(tt)
	if !tt.HasText("Source Code") || !tt.HasText("Manage") {
		t.Fatalf("KeyEscape with drawer closed did not pop Settings to More hub: %v", tt.Texts())
	}

	// (b) Server Editor modal blocks KeyBack and route pop; dirty guard survives Esc.
	click("Settings")
	if !tt.HasExactText("SETTINGS") {
		t.Fatalf("re-push Settings failed: %v", tt.Texts())
	}
	st.OpenServerEditor(nil)
	mnavParityTestSettle(tt)
	if st.EditorTarget.Peek() == nil {
		t.Fatal("OpenServerEditor did not set EditorTarget")
	}
	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.EditorTarget.Peek() == nil || st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") || tt.HasText("Source Code") {
		t.Fatalf("KeyBack leaked past open editor modal: targetNil=%v route=%v texts=%v", st.EditorTarget.Peek() == nil, st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestSwipe(tt, 6, 300, 234, 0, false)
	if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") || tt.HasText("Source Code") {
		t.Fatalf("edge swipe popped underlying route under modal: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	if st.EditorTarget.Peek() == nil {
		st.OpenServerEditor(nil)
		mnavParityTestSettle(tt)
	}
	if err := tt.Focus("Server label"); err != nil {
		t.Fatalf("focus Server label input: %v", err)
	}
	tt.Type("dirty-unsaved-edit")
	mnavParityTestSettle(tt)

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if st.EditorTarget.Peek() == nil || st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") {
		t.Fatalf("KeyBack bypassed dirty editor modal: targetNil=%v route=%v texts=%v", st.EditorTarget.Peek() == nil, st.ActiveRoute.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	mnavParityTestSettle(tt)
	discardPrompt := st.T(i18n.KeyServersDiscardPrompt)
	if st.EditorTarget.Peek() == nil || !tt.HasText(discardPrompt) {
		t.Fatalf("dirty Esc must keep editor open and show discard prompt: targetNil=%v promptShown=%v texts=%v",
			st.EditorTarget.Peek() == nil, tt.HasText(discardPrompt), tt.Texts())
	}
	if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") || tt.HasText("Source Code") {
		t.Fatalf("dirty Esc popped underlying Settings route: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	if err := tt.Click(st.T(i18n.KeyServersDiscard)); err != nil {
		t.Fatalf("click Discard confirmation: %v", err)
	}
	mnavParityTestSettle(tt)
	if st.EditorTarget.Peek() != nil {
		t.Fatal("Discard button did not close server editor")
	}
	if st.ActiveRoute.Peek() != state.RouteSettings || !tt.HasExactText("SETTINGS") {
		t.Fatalf("closing dirty modal changed underlying route: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityBackBlockedByPopoverMenu(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	pages.Settings = func(_ *state.AppState) ui.Element {
		tb := theme.ToolbarSpec{Compact: &theme.CompactBar{Title: func() string { return "SETTINGS" }}}
		return theme.PageScaffold("", tb, false, nil, func() {
			ui.PopoverMenuButton("Test Menu", func(m *ui.Menu) {
				m.Item("Menu Item 1")
				m.Item("Menu Item 2")
			})
		})
	}
	tt, click := mobileShell(t, st, pages)
	tt.SetInsets(47, 0, 34, 0)
	mnavParityTestSettle(tt)

	click("More")
	click("Settings")
	if !tt.HasExactText("SETTINGS") || st.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("setup push to Settings failed: %v", tt.Texts())
	}
	if err := tt.Click("Test Menu"); err != nil {
		t.Fatalf("open popover menu: %v", err)
	}
	mnavParityTestSettle(tt)
	if !tt.HasText("Menu Item 1") {
		t.Fatalf("popover menu did not open: %v", tt.Texts())
	}

	tt.Key(0, ui.KeyBack)
	mnavParityTestSettle(tt)
	if !tt.HasText("Menu Item 1") {
		t.Fatalf("KeyBack should leave popover menu open when blocked by its guard: %v", tt.Texts())
	}
	if !tt.HasExactText("SETTINGS") || tt.HasText("Port Forwards") || st.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("KeyBack popped route while popover menu open: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}
	mnavParityTestSwipe(tt, 6, 300, 234, 0, false)
	if !tt.HasExactText("SETTINGS") || tt.HasText("Port Forwards") || st.ActiveRoute.Peek() != state.RouteSettings {
		t.Fatalf("edge swipe popped route while popover menu open: route=%v texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	if tt.HasText("Menu Item 1") {
		tt.Key(0, ui.KeyEscape)
		mnavParityTestSettle(tt)
	}
	if tt.HasText("Menu Item 1") {
		t.Fatalf("Escape failed to close popover menu: %v", tt.Texts())
	}
	if !tt.HasExactText("SETTINGS") {
		t.Fatalf("closing menu should leave Settings pushed: %v", tt.Texts())
	}
	mnavParityTestSwipe(tt, 6, 300, 234, 0, false)
	if !tt.HasText("Port Forwards") || !tt.HasText("Source Code") {
		t.Fatalf("edge swipe after closing menu did not pop Settings to More hub: %v", tt.Texts())
	}
	mnavParityTestAssertClean(t, tt)
}

func TestMNavParityPolicyServersOpenTerminalsAndMoreRows(t *testing.T) {
	t.Run("header policy geometry", func(t *testing.T) {
		st := newTestAppState(t)
		st.Machines.Set([]domain.Machine{{ID: uuid.New(), Name: "m1"}})
		created := 0
		pages := stubPages()
		withPrimary := func(title string) func(*state.AppState) ui.Element {
			return func(_ *state.AppState) ui.Element {
				tb := theme.ToolbarSpec{
					Primary: &theme.ToolbarAction{Title: "New Server", Icon: theme.IconPlus, OnClick: func() { created++ }},
					Compact: &theme.CompactBar{Title: func() string { return title }},
				}
				return theme.PageScaffold("", tb, false, nil, nil)
			}
		}
		pages.Servers = withPrimary("Servers")
		pages.Home = withPrimary("Home")

		tt := mnavParityTestNewShell(t, st, pages, 390, 844, 47, 34)
		st.Navigate(state.RouteServers)
		mnavParityTestSettle(tt)

		ot, ok := tt.Find("Open Terminals")
		if !ok {
			t.Fatalf("Servers header missing Open Terminals button: %v", tt.Texts())
		}
		if ot.W < theme.TouchTarget || ot.H < theme.TouchTarget {
			t.Fatalf("Open Terminals below 44pt touch target: %+v", ot)
		}
		plus, ok := tt.Find("New Server")
		if !ok {
			t.Fatal("Servers header missing primary button")
		}
		if plus.W < theme.TouchTarget || plus.H < theme.TouchTarget {
			t.Fatalf("Servers plain primary below 44pt touch target: %+v", plus)
		}
		if ot.X >= plus.X {
			t.Fatalf("BeforePrimary Open Terminals (X=%.1f) must sit left of Primary (X=%.1f)", ot.X, plus.X)
		}
		if err := tt.Click("New Server"); err != nil {
			t.Fatalf("click plain primary: %v", err)
		}
		mnavParityTestSettle(tt)
		if created != 1 {
			t.Fatalf("plain primary clicked %d times, want 1", created)
		}

		st.Navigate(state.RouteHome)
		mnavParityTestSettle(tt)
		if _, ok := tt.Find("Open Terminals"); ok {
			t.Fatal("Open Terminals button must not be added on Home policy")
		}
		mnavParityTestAssertClean(t, tt)
	})

	t.Run("real servers page and More rows EN/ZH", func(t *testing.T) {
		st := newTestAppState(t)
		st.Machines.Set([]domain.Machine{{ID: uuid.New(), Name: "m1"}})
		pages := stubPages()
		pages.Servers = servers.Page
		tt, click := mobileShell(t, st, pages)

		click("Servers")
		mnavParityTestSettle(tt)
		ot, ok := tt.Find("Open Terminals")
		if !ok || ot.W < theme.TouchTarget || ot.H < theme.TouchTarget {
			t.Fatalf("real servers.Page missing Open Terminals target: ok=%v r=%+v", ok, ot)
		}
		if _, ok := tt.Find("List Options"); !ok {
			t.Fatalf("real servers.Page compact List Options menu missing: %v", tt.Texts())
		}

		st.Machines.Set(nil)
		mnavParityTestSettle(tt)
		if _, ok := tt.Find("Open Terminals"); ok {
			t.Fatal("Open Terminals should be hidden when no machines are saved")
		}

		click("More")
		mnavParityTestSettle(tt)
		for _, want := range []string{"Manage", "Port Forwards", "Identities", "Source Code", "Settings"} {
			if !tt.HasExactText(want) {
				t.Fatalf("More hub missing %q: %v", want, tt.Texts())
			}
		}
		if !tt.HasExactText("App") {
			t.Fatalf("More hub missing App section caption: %v", tt.Texts())
		}
		if tt.HasText("Library") {
			t.Fatalf("More hub shows legacy Library group: %v", tt.Texts())
		}
		if err := tt.Click("Source Code"); err != nil {
			t.Fatalf("click Source Code row: %v", err)
		}
		mnavParityTestSettle(tt)
		urls := tt.OpenedURLs()
		if len(urls) != 1 || urls[0] != "https://github.com/delete-cloud/tamigo" {
			t.Fatalf("Source Code opened URLs %v, want [https://github.com/delete-cloud/tamigo]", urls)
		}
		if !tt.HasExactText("Source Code") || !tt.HasText("Manage") {
			t.Fatalf("Source Code click navigated away from More hub: %v", tt.Texts())
		}

		st.Locale.Set(i18n.LocaleZHCN)
		mnavParityTestSettle(tt)
		for _, want := range []string{"管理", "应用", "源代码"} {
			if !tt.HasExactText(want) {
				t.Fatalf("ZH More hub missing %q: %v", want, tt.Texts())
			}
		}
		mnavParityTestAssertClean(t, tt)
	})
}
