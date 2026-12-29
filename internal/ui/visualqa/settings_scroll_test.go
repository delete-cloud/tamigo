package visualqa_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func desktopAbout(t *testing.T) *ui.Tester {
	t.Helper()
	st, _, _ := newRichDemoState(t)
	st.Navigate(state.RouteSettings)
	st.SettingsTabRequest.Set("about")
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.Shell(st, allPages()) })
	}, 1311, 780)
	t.Cleanup(tt.Close)
	tt.SetScale(2)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()
	tt.Advance(time.Second)
	return tt
}

func TestDesktopAboutScrollbarLeavesLogButtonClickable(t *testing.T) {
	tt := desktopAbout(t)
	r, ok := tt.Find("View log")
	if !ok {
		t.Fatal(tt.Texts())
	}
	// The overlay scrollbar used to intercept the rightmost 12pt.
	edge := ui.Point{X: r.X + r.W - 1, Y: r.Center().Y}
	tt.MoveTo(r.Center())
	tt.ClickAt(edge)
	tt.Frame()
	if !tt.HasText("Copy visible log") {
		t.Fatal("right edge of the log button did not open the log")
	}
	// Scrolling the same pane must still move its contents.
	tt.Scroll(r.Center(), 0, 80)
	tt.Advance(300 * time.Millisecond)
	if after, ok := tt.Find("Hide log"); !ok || after.Y >= r.Y {
		t.Fatalf("details did not scroll: %v -> %v", r, after)
	}
	assertReactiveClean(t, "about", tt)
}

func TestDesktopSettingsCategoryStartsAtTop(t *testing.T) {
	for _, tc := range []struct{ category, control string }{
		{"OpenDAL Backup", "Sync Servers"},
		{"MCP & Approvals", "Start MCP Server"},
	} {
		t.Run(tc.category, func(t *testing.T) {
			tt := desktopAbout(t)
			switchTo := func(category string) {
				t.Helper()
				if err := tt.Click(category); err != nil {
					t.Fatal(err)
				}
				tt.Advance(time.Second)
			}
			y := func(label string) float32 {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("missing %q", label)
				}
				return r.Y
			}

			switchTo(tc.category)
			top := y(tc.control)
			switchTo("About")
			before := y("View log")
			tt.Scroll(ui.Point{X: 660, Y: 475}, 0, 1700)
			tt.Advance(time.Second)
			if y("View log") >= before {
				t.Fatal("About did not scroll")
			}
			switchTo(tc.category)
			if got := y(tc.control); got != top {
				t.Errorf("%s inherited the About scroll offset: y=%v, want %v", tc.control, got, top)
			}
			assertReactiveClean(t, tc.category, tt)
		})
	}
}
