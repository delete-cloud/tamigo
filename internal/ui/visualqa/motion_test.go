package visualqa_test

import (
	"math"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
		tt.Advance(65 * time.Millisecond)
		midCard, midway := tt.Find("SG EDGE-03")
		tt.Advance(175 * time.Millisecond)
		if rest, ok := tt.Find("SG EDGE-03"); !present || !ok || !midway || (reduce && firstCard != rest) || (!reduce && !(firstCard.W < midCard.W && midCard.W < rest.W)) || rest.W <= 0 || rest.X+rest.W > 1180 {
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

func TestInspectorSheetDetentsAndDismiss(t *testing.T) {
	st, id, _ := newRichDemoState(t)
	tt := ui.NewTester(func() { app.Shell(st, allPages()) }, 390, 844)
	defer tt.Close()
	st.Navigate(state.RouteHome)
	tt.Frame()
	st.SelectMachine(&id)
	settle := func() {
		for range 50 {
			tt.Frame()
		}
	}
	settle()
	half, ok := tt.Find("Overview")
	if !ok || half.Y < 345 {
		t.Fatalf("expected partial-height inspector: %v", half)
	}
	drag := func(y, dy float32) {
		p := ui.Point{X: 193, Y: y}
		tt.FingerDown(p)
		tt.Frame()
		for i := 1; i <= 24; i++ {
			p.Y = y + dy*float32(i)/24
			tt.FingerMove(p)
			tt.Frame()
		}
		tt.FingerUp(p)
		settle()
	}
	drag(358, -271)
	full, ok := tt.Find("Overview")
	if !ok || full.Y >= half.Y-200 {
		t.Fatalf("sheet did not expand %v -> %v", half, full)
	}
	drag(54, 680)
	if st.SelectedMachineID.Peek() != nil || tt.HasExactText("Overview") {
		t.Fatal("dismiss failed to clear the selected machine")
	}
	assertReactiveClean(t, "sheet", tt)
}

// Exercise the navigation route that bypasses the card click handler.
// Activity needs no network access. An old Processes/Containers tab would
// otherwise carry its pending actions into the newly selected host.
func TestPaletteTargetInspector(t *testing.T) {
	st, jp, us := newRichDemoState(t)
	st.Navigate(state.RouteHome)
	tt := ui.NewTester(func() { app.Shell(st, allPages()) }, 1280, 820)
	defer tt.Close()
	settle := func() { tt.Frame(); tt.Advance(500 * time.Millisecond) }
	settle()
	st.SelectMachine(&jp)
	settle()
	if err := tt.Click("Activity"); err != nil {
		t.Fatal(err)
	}
	settle()
	if tt.HasExactText("UPTIME") {
		t.Fatal("Activity did not replace Overview")
	}
	tt.KeyPress(ui.Cmd, ui.KeyK)
	settle()
	tt.Type("US GPU-01")
	tt.Frame()
	tt.KeyPress(0, ui.KeyEnter)
	settle()
	if sel := st.SelectedMachineID.Peek(); sel == nil || *sel != us {
		t.Fatal("wrong selection")
	}
	if !tt.HasExactText("UPTIME") || !tt.HasText("gpu-us-01") {
		t.Fatal("new host did not open its own overview")
	}
	if len(st.TerminalRequests.Peek()) != 0 {
		t.Fatal("navigation created a terminal request")
	}
	assertReactiveClean(t, "palette inspector", tt)
}

func TestPalettePreservesSearchInput(t *testing.T) {
	st, _, _ := newRichDemoState(t)
	st.Navigate(state.RouteServers)
	tt := ui.NewTester(func() { app.Shell(st, allPages()) }, 1280, 820)
	defer tt.Close()
	tt.Advance(time.Second)
	theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
	tt.Frame()
	tt.Type("Frank")
	tt.Frame()
	if !tt.HasText("Frankfurt") {
		t.Fatal("failed to focus server search")
	}
	tt.KeyPress(ui.Cmd, ui.KeyK)
	tt.Advance(300 * time.Millisecond)
	// Both search fields have a "No matches" label. Appending to
	// Frankfurt must hide its row, and must not reveal a Settings hit.
	tt.Type("General")
	tt.Frame()
	if tt.HasText("Frankfurt") || tt.HasExactText("General") || !tt.HasExactText("No matches") {
		t.Fatalf("shortcut stole text input: %v", tt.Texts())
	}
}

func TestInspectorSelectionRedirect(t *testing.T) {
	st, id, _ := newRichDemoState(t)
	tt := ui.NewTester(func() { st.SetPostFn(ui.Current().Post); app.Shell(st, allPages()) }, 1280, 820)
	defer tt.Close()
	settle := func() { tt.Frame(); tt.Advance(500 * time.Millisecond) }
	st.Navigate(state.RouteHome)
	st.SelectMachine(&id)
	settle()
	original, _ := st.MachineByID(id)
	for _, address := range []string{"192.0.2.55", original.RemoteAddress} {
		if err := tt.Click("Activity"); err != nil {
			t.Fatal(err)
		}
		settle()
		if tt.HasExactText("UPTIME") {
			t.Fatal("activity did not open")
		}
		d, err := st.NewServerDraft(id)
		if err != nil {
			t.Fatal(err)
		}
		d.Machine.LastBanner = "connected"
		if err := st.SaveMachine(d.Machine); err != nil {
			t.Fatal(err)
		}
		settle()
		if tt.HasExactText("UPTIME") {
			t.Fatal("banner update reset the inspector")
		}
		d, err = st.NewServerDraft(id)
		if err != nil {
			t.Fatal(err)
		}
		d.Machine.RemoteAddress = address
		if err := st.SaveServerDraft(d); err != nil {
			t.Fatal(err)
		}
		settle()
		if !tt.HasExactText("UPTIME") {
			t.Fatal("stale inspector survived server redirect")
		}
	}
	assertReactiveClean(t, "redirect", tt)
}
