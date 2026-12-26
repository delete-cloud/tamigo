package app_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
)

func motionRect(t *testing.T, tt *ui.Tester, label string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("missing %s in %v", label, tt.Texts())
	}
	return r
}

func TestShellMotion(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  float32
		reduce bool
	}{
		{"desktop", 1280, false}, {"mobile", 390, false},
		{"desktopReduced", 1280, true}, {"mobileReduced", 390, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestAppState(t)
			tt := ui.NewTesterWith(func() { app.Shell(st, stubPages()) }, tc.width, 820, ui.TesterOptions{ReduceMotion: tc.reduce})
			defer tt.Close()
			at := func(label string) ui.Rect { return motionRect(t, tt, label) }
			first := at("PAGE_HOME_MARKER")
			tt.Advance(300 * time.Millisecond)
			if r := at("PAGE_HOME_MARKER"); r != first {
				t.Fatalf("home moved on mount %v -> %v", first, r)
			}
			tab := at("Servers")
			st.Navigate(state.RouteServers)
			tt.Frame()
			start := at("PAGE_SERVERS_MARKER")
			if r := at("Servers"); r != tab {
				t.Errorf("navigation moved %v -> %v", tab, r)
			}
			tt.Advance(45 * time.Millisecond)
			mid := at("PAGE_SERVERS_MARKER")
			tt.Advance(220 * time.Millisecond)
			end := at("PAGE_SERVERS_MARKER")
			switch {
			case tc.reduce:
				if start != end || mid != end {
					t.Errorf("motion despite preference %v %v %v", start, mid, end)
				}
			case tc.width < 600:
				if !(start.X > mid.X && mid.X > end.X && start.Y == end.Y) {
					t.Errorf("expected slide %v %v %v", start, mid, end)
				}
			default:
				if !(start.Y > mid.Y && mid.Y > end.Y && start.X == end.X) {
					t.Errorf("expected rise %v %v %v", start, mid, end)
				}
			}
			st.Navigate(state.RouteHome)
			tt.Frame()
			if !tc.reduce && tc.width < 600 && at("PAGE_HOME_MARKER").X >= first.X {
				t.Error("earlier tab must enter from the left")
			}
			st.Navigate(state.RouteTerminal)
			tt.Frame()
			term := at("PAGE_TERMINAL_MARKER")
			tt.Advance(300 * time.Millisecond)
			if r := at("PAGE_TERMINAL_MARKER"); r != term {
				t.Errorf("terminal inherited motion %v -> %v", term, r)
			}
			mnavParityTestAssertClean(t, tt)
		})
	}
}

func TestMobileMotionNestedBack(t *testing.T) {
	st := newTestAppState(t)
	tt, click := mobileShell(t, st, stubPages())
	click("More")
	if err := tt.Click("Identities"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	const marker = "PAGE_IDENTITIES_MARKER"
	enter := motionRect(t, tt, marker)
	mnavParityTestSettle(tt)
	rest := motionRect(t, tt, marker)
	st.Navigate(state.RouteSettings)
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	back := motionRect(t, tt, marker)
	mnavParityTestSettle(tt)
	if enter.X <= rest.X || back.X >= rest.X || motionRect(t, tt, marker) != rest {
		t.Errorf("push %v, rest %v, pop %v", enter, rest, back)
	}
}

// A tap and a back action can lead to exactly the same page, but should
// enter from opposite sides.
func TestMobileTabMotionVersusPop(t *testing.T) {
	for _, tc := range []struct {
		name   string
		from   state.Route
		tab    string
		marker string
		right  bool
	}{
		{"terminal-next", state.RouteTerminal, "Snippets", "PAGE_SNIPPETS_MARKER", true},
		{"files-next", state.RouteFiles, "Snippets", "PAGE_SNIPPETS_MARKER", true},
		{"files-prev", state.RouteFiles, "Home", "PAGE_HOME_MARKER", false},
		{"files-tab", state.RouteFiles, "More", "Source Code", true},
		{"files-back", state.RouteFiles, "", "Source Code", false},
		{"hub-prev", "", "Snippets", "PAGE_SNIPPETS_MARKER", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestAppState(t)
			tt, click := mobileShell(t, st, stubPages())
			if tc.from == state.RouteFiles {
				click("More")
				click("Files")
			} else if tc.from == "" {
				click("More")
			} else {
				st.Navigate(tc.from)
				mnavParityTestSettle(tt)
			}
			if tc.tab == "" {
				tt.Key(0, ui.KeyBack)
			} else if err := tt.Click(tc.tab); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			start := motionRect(t, tt, tc.marker)
			mnavParityTestSettle(tt)
			dx := start.X - motionRect(t, tt, tc.marker).X
			if dx == 0 || (dx > 0) != tc.right {
				t.Errorf("wrong direction for %s, offset %v", tc.name, dx)
			}
		})
	}
}

func TestSessionSwitchStaysStill(t *testing.T) {
	for _, w := range []float32{390, 1280} {
		st := newTestAppState(t)
		tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, w, 820)
		st.Navigate(state.RouteTerminal)
		mnavParityTestSettle(tt)
		for _, step := range []struct {
			route  state.Route
			marker string
		}{
			{state.RouteFiles, "PAGE_FILES_MARKER"},
			{state.RouteTerminal, "PAGE_TERMINAL_MARKER"},
		} {
			st.Navigate(step.route)
			tt.Frame()
			r := motionRect(t, tt, step.marker)
			mnavParityTestSettle(tt)
			if final := motionRect(t, tt, step.marker); r != final {
				t.Errorf("width %v: %s moved %v -> %v", w, step.route, r, final)
			}
		}
		tt.Close()
	}
}
