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

func TestDesktopAboutScrollbarLeavesLogButtonClickable(t *testing.T) {
	st, _, _ := newRichDemoState(t)
	st.Navigate(state.RouteSettings)
	st.SettingsTabRequest.Set("about")
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { app.Shell(st, allPages()) })
	}, 1311, 780)
	defer tt.Close()
	tt.SetScale(2)
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()
	tt.Advance(time.Second)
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
