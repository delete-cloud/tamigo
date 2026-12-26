package visualqa_test

import (
	"math"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
)

func TestHomeFirstFrameGrid(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		st, jp, _ := newRichDemoState(t)
		pages := allPages()
		tt := ui.NewTesterWith(func() { app.Shell(st, pages) }, 1180, 800, ui.TesterOptions{ReduceMotion: reduce})
		for _, collapsed := range []bool{false, true} {
			st.Navigate(state.RouteServers)
			st.SidebarCollapsed.Set(collapsed)
			tt.Frame()
			tt.Advance(350 * time.Millisecond)
			st.Navigate(state.RouteHome)
			tt.Frame()
			first, ok := tt.Find("SG EDGE-03")
			tt.Advance(300 * time.Millisecond)
			rest, visible := tt.Find("SG EDGE-03")
			if !ok || !visible || first.W <= 0 || first.H <= 0 || math.Abs(float64(first.X-rest.X)) > 0.1 || math.Abs(float64(first.W-rest.W)) > 0.1 || math.Abs(float64(first.Y-rest.Y)) > 5 {
				t.Errorf("collapsed=%v reduce=%v fourth card first=%v rest=%v", collapsed, reduce, first, rest)
			}
		}
		st.SidebarCollapsed.Set(false)
		tt.Frame()
		tt.Advance(350 * time.Millisecond)
		st.SelectMachine(&jp)
		tt.Frame()
		firstCard, present := tt.Find("SG EDGE-03")
		tt.Advance(240 * time.Millisecond)
		if rest, ok := tt.Find("SG EDGE-03"); !present || !ok || firstCard != rest {
			t.Errorf("grid lagged behind inspector: %v -> %v", firstCard, rest)
		}
		end, ok := tt.Find("Activity")
		tt.Advance(400 * time.Millisecond)
		if later, visible := tt.Find("Activity"); !ok || !visible || end != later {
			t.Errorf("inspector still moving after 240 ms: %v -> %v", end, later)
		}
		tt.Close()
	}
}
