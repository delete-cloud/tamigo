package theme

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func mswipeParitySettle(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
}

// mswipeParitySwipeSteps drags label horizontally by totalDx. With settle=true
// it holds 60ms before lifting so velocity is 0 and Snap decides by position;
// with settle=false it lifts immediately so the fling branch sees velocity.
func mswipeParitySwipeSteps(t *testing.T, tt *ui.Tester, label string, totalDx float32, settle bool) {
	t.Helper()
	tt.SetReduceMotion(true)
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("swipe label %q not found in %v", label, tt.Texts())
	}
	startX := r.X + r.W*0.5
	if totalDx < 0 && startX < 280 {
		startX = 280
	}
	if totalDx > 0 && startX > 110 {
		startX = 110
	}
	p := ui.Point{X: startX, Y: r.Center().Y}
	end := ui.Point{X: startX + totalDx, Y: p.Y}
	tt.FingerDown(p)
	for i := 1; i <= 4; i++ {
		tt.Advance(16 * time.Millisecond)
		dx := totalDx * float32(i) / 4
		tt.FingerMove(ui.Point{X: p.X + dx, Y: p.Y})
		tt.Frame()
	}
	if settle {
		tt.Advance(60 * time.Millisecond)
	}
	tt.FingerUp(end)
	mswipeParitySettle(tt)
}

// swipeRowLeft opens the trailing strip partially (past half, short of full swipe).
func swipeRowLeft(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	mswipeParitySwipeSteps(t, tt, label, -120, true)
}

// swipeRowRight opens the leading strip partially.
func swipeRowRight(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	mswipeParitySwipeSteps(t, tt, label, 120, true)
}

// longPressRow holds a finger on label's row past longPressDelay (500ms).
func longPressRow(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("long-press label %q not found in %v", label, tt.Texts())
	}
	w := r.W
	if w > 120 {
		w = 120
	}
	p := ui.Point{X: r.X + w*0.5, Y: r.Center().Y}
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
}

func mswipeParityChoose(t *testing.T, tt *ui.Tester, path ...string) {
	t.Helper()
	if err := tt.ChooseMenuItem(path...); err != nil {
		t.Fatalf("ChooseMenuItem(%v): %v (menu=%v)", path, err, tt.Menu())
	}
	mswipeParitySettle(tt)
}

func mswipeParityClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("Click(%q): %v (texts=%v)", label, err, tt.Texts())
	}
	mswipeParitySettle(tt)
}

func mswipeParityAssertClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("untracked reactive reads: %v", u)
	}
	if sf := tt.StaticEffects(); len(sf) != 0 {
		t.Fatalf("static effects: %v", sf)
	}
}

func TestMSwipeRowParityPartialOpenHitTestAndTapCatcher(t *testing.T) {
	openRowID := ui.NewSignal("")
	disabled := ui.NewSignal(false)
	editA, delA, delB := 0, 0, 0

	tt := ui.NewTesterWith(func() {
		ui.Themed(Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
				MSwipeRow(MSwipeRowOptions{
					ID:        "row-a",
					OpenRowID: openRowID,
					Trailing: []MSwipeAction{
						{Label: "mswipe-a-del", Background: CDanger, Width: 88, OnTap: func() { delA++ }},
						{Label: "mswipe-a-edit", Background: CAccentSolid, Width: 88, OnTap: func() { editA++ }},
					},
					Disabled: func() bool { return disabled.Peek() },
					Content: func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(64), s.Align(s.Center), s.PaddingLeft(S4)).Children(func() {
							ui.Text("mswipe-a-body")
						})
					},
				})
				MSwipeRow(MSwipeRowOptions{
					ID:        "row-b",
					OpenRowID: openRowID,
					Trailing: []MSwipeAction{
						{Label: "mswipe-b-del", Background: CDanger, Width: 88, OnTap: func() { delB++ }},
					},
					Content: func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(64), s.Align(s.Center), s.PaddingLeft(S4)).Children(func() {
							ui.Text("mswipe-b-body")
						})
					},
				})
			})
		})
	}, 390, 300, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	// Closed rows expose no action nodes and Click on them fails hit-testing.
	if _, ok := tt.Find("mswipe-a-edit"); ok || tt.HasExactText("mswipe-a-edit") {
		t.Fatal("closed row mounted trailing Edit button")
	}
	if err := tt.Click("mswipe-a-edit"); err == nil {
		t.Fatal("Click reached an unmounted swipe button")
	}
	beforeA, _ := tt.Find("mswipe-a-body")

	// Partial left swipe past half snaps to -tw (-176) and reveals both buttons.
	swipeRowLeft(t, tt, "mswipe-a-body")
	if openRowID.Peek() != "row-a" {
		t.Fatalf("openRowID = %q, want row-a", openRowID.Peek())
	}
	editR, okEdit := tt.Find("mswipe-a-edit")
	delR, okDel := tt.Find("mswipe-a-del")
	afterA, okBody := tt.Find("mswipe-a-body")
	if !okEdit || !okDel || !okBody {
		t.Fatalf("open row missing buttons/body: %v %v %v", okEdit, okDel, okBody)
	}
	if editR.W != 88 || delR.W != 88 || editR.X+editR.W > delR.X+0.5 {
		t.Fatalf("trailing order/width wrong (want Edit left of Delete): edit=%+v del=%+v", editR, delR)
	}
	if editR.X < 0 || delR.X+delR.W > 390.5 {
		t.Fatalf("action buttons escaped clip bounds [0,390]: edit=%+v del=%+v", editR, delR)
	}
	if afterA.X >= beforeA.X-150 {
		t.Fatalf("foreground did not slide left: before=%+v after=%+v", beforeA, afterA)
	}

	// One tap on the visible foreground closes the row without firing an action.
	tt.ClickAt(ui.Point{X: editR.X - 40, Y: afterA.Center().Y})
	mswipeParitySettle(tt)
	if delA != 0 || editA != 0 || openRowID.Peek() != "" || tt.HasExactText("mswipe-a-del") {
		t.Fatalf("tap-to-close fired action or left row open: del=%d edit=%d open=%q", delA, editA, openRowID.Peek())
	}

	// Tapping a revealed button runs its callback once and closes the row.
	swipeRowLeft(t, tt, "mswipe-a-body")
	mswipeParityClick(t, tt, "mswipe-a-edit")
	if editA != 1 || openRowID.Peek() != "" || tt.HasExactText("mswipe-a-edit") {
		t.Fatalf("Edit button did not run once and close: edit=%d open=%q", editA, openRowID.Peek())
	}

	// Only one row open per shared signal; action Y band belongs to B's row.
	swipeRowLeft(t, tt, "mswipe-a-body")
	bBefore, _ := tt.Find("mswipe-b-body")
	swipeRowLeft(t, tt, "mswipe-b-body")
	if openRowID.Peek() != "row-b" || tt.HasExactText("mswipe-a-del") {
		t.Fatalf("opening B did not close A: open=%q", openRowID.Peek())
	}
	bDelR, okBDel := tt.Find("mswipe-b-del")
	if !okBDel {
		t.Fatal("B trailing button not mounted")
	}
	if dy := bDelR.Center().Y - bBefore.Center().Y; dy < -8 || dy > 8 {
		t.Fatalf("B button Y band mismatch: del=%+v body=%+v", bDelR, bBefore)
	}

	// External signal reset closes the open row; Disabled prevents opening.
	openRowID.Set("")
	mswipeParitySettle(tt)
	if tt.HasExactText("mswipe-b-del") {
		t.Fatal("external openRowID reset left buttons mounted")
	}
	disabled.Set(true)
	swipeRowLeft(t, tt, "mswipe-a-body")
	if openRowID.Peek() != "" || tt.HasExactText("mswipe-a-del") || delA != 0 {
		t.Fatalf("Disabled row opened on swipe: open=%q del=%d", openRowID.Peek(), delA)
	}
	_ = delB
	mswipeParityAssertClean(t, tt)
}

func TestMSwipeRowParityFullSwipeLeadingRightAndContextMenu(t *testing.T) {
	openRowID := ui.NewSignal("")
	delC, pinC, ctxC := 0, 0, 0

	tt := ui.NewTesterWith(func() {
		ui.Themed(Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			MSwipeRow(MSwipeRowOptions{
				ID:        "row-c",
				OpenRowID: openRowID,
				Leading: []MSwipeAction{
					{Label: "mswipe-c-pin", Background: CAccentSolid, Width: 88, OnTap: func() { pinC++ }},
				},
				Trailing: []MSwipeAction{
					{Label: "mswipe-c-del", Background: CDanger, Width: 88, OnTap: func() { delC++ }},
					{Label: "mswipe-c-edit", Background: CAccentSolid, Width: 88, OnTap: func() {}},
				},
				FullSwipe:   true,
				ContextMenu: func(m *ui.Menu) { m.Item("mswipe-c-ctx").OnClick(func() { ctxC++ }) },
				Content: func() {
					ui.Row().Style(s.Width(s.Fill), s.Height(64), s.Align(s.Center), s.PaddingLeft(S4)).Children(func() {
						ui.Text("mswipe-c-body")
					})
				},
			})
		})
	}, 390, 300, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	// Full left fling triggers Trailing[0] (outermost Delete) and snaps closed.
	mswipeParitySwipeSteps(t, tt, "mswipe-c-body", -260, false)
	if delC != 1 || pinC != 0 || openRowID.Peek() != "" || tt.HasExactText("mswipe-c-del") {
		t.Fatalf("left full swipe wrong: del=%d pin=%d open=%q", delC, pinC, openRowID.Peek())
	}

	// Leading partial swipe reveals leading strip on the left edge (not outermost action).
	swipeRowRight(t, tt, "mswipe-c-body")
	pinR, okPin := tt.Find("mswipe-c-pin")
	if !okPin || openRowID.Peek() != "row-c" {
		t.Fatalf("right partial swipe did not open leading strip: ok=%v open=%q", okPin, openRowID.Peek())
	}
	if pinR.X < 0 || pinR.X+pinR.W > 90 {
		t.Fatalf("leading strip not at left edge: %+v", pinR)
	}
	openRowID.Set("")
	mswipeParitySettle(tt)
	if tt.HasExactText("mswipe-c-pin") || pinC != 0 {
		t.Fatalf("closing leading row fired pin or kept button: pin=%d", pinC)
	}

	// Full right fling triggers Leading[0].
	mswipeParitySwipeSteps(t, tt, "mswipe-c-body", 260, false)
	if pinC != 1 || openRowID.Peek() != "" {
		t.Fatalf("right full swipe wrong: pin=%d open=%q", pinC, openRowID.Peek())
	}

	// Long-press opens context menu without opening swipe buttons.
	longPressRow(t, tt, "mswipe-c-body")
	if got := tt.Menu(); !slices.Equal(got, []string{"mswipe-c-ctx"}) {
		t.Fatalf("context menu = %v", got)
	}
	mswipeParityChoose(t, tt, "mswipe-c-ctx")
	if ctxC != 1 || tt.HasExactText("mswipe-c-del") {
		t.Fatalf("context action count=%d, swipe button visible=%v", ctxC, tt.HasExactText("mswipe-c-del"))
	}
	mswipeParityAssertClean(t, tt)
}
