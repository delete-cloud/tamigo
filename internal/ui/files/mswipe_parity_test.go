package files

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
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

func TestMSwipeParityFilesFileContextMenuAndMore(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleEN, 390, 844)
	pane := ctrl.Right

	longPressRow(t, tt, "a.txt")
	m := tt.Menu()
	want7 := []string{"Edit", "Copy Name", "Copy Path", "Rename", "Download", "Delete", "-"}
	if len(m) < len(want7) || !slices.Equal(m[:len(want7)], want7) {
		t.Fatalf("file context menu Tamio prefix = %v", m)
	}
	mswipeParityChoose(t, tt, "Copy Name")
	if tt.Clipboard() != "a.txt" || ctrl.app.Toast.Peek() == nil || ctrl.app.Toast.Peek().Text != "Copied name" {
		t.Fatalf("Copy Name result clip=%q toast=%+v", tt.Clipboard(), ctrl.app.Toast.Peek())
	}

	longPressRow(t, tt, "a.txt")
	mswipeParityChoose(t, tt, "Copy Path")
	if tt.Clipboard() != "/srv/www/a.txt" || ctrl.app.Toast.Peek() == nil || ctrl.app.Toast.Peek().Text != "Copied path" {
		t.Fatalf("Copy Path result clip=%q toast=%+v", tt.Clipboard(), ctrl.app.Toast.Peek())
	}

	// Plain tap still multi-selects (batch selection flow unbroken).
	tap(t, tt, "a.txt")
	if !pane.SelectedPaths.Peek()["/srv/www/a.txt"] {
		t.Fatalf("tapping row did not select it: %v", pane.SelectedPaths.Peek())
	}

	// Context Delete uses MSwipeConfirm with Continue action; Cancel keeps entries.
	longPressRow(t, tt, "a.txt")
	mswipeParityChoose(t, tt, "Delete")
	if !tt.HasExactText("Are you sure you want to delete /srv/www/a.txt?") || !tt.HasExactText("Continue") {
		t.Fatalf("file delete MSwipeConfirm missing: %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if len(pane.Entries.Peek()) != 3 {
		t.Fatal("Cancel deleted file entries")
	}

	// Oversized file: first item becomes disabled "Too Large to Edit".
	longPressRow(t, tt, longFile)
	m = tt.Menu()
	if len(m) == 0 || m[0] != "Too Large to Edit" {
		t.Fatalf("oversized file first item = %v", m)
	}
	if err := tt.ChooseMenuItem("Too Large to Edit"); err == nil {
		t.Fatal("Too Large to Edit should be disabled")
	}
	tt.CloseMenu()
	mswipeParitySettle(tt)

	// More menu keeps exact "Rename…" / "Delete…" and legacy inline bars.
	mswipeParityClick(t, tt, "More actions for a.txt")
	m = tt.Menu()
	if !slices.Contains(m, "Rename…") || !slices.Contains(m, "Delete…") || slices.Contains(m, "Rename") {
		t.Fatalf("More menu labels regressed: %v", m)
	}
	mswipeParityChoose(t, tt, "Rename…")
	if pane.RenameTarget.Peek() != "/srv/www/a.txt" || pane.RenameName.Peek() != "a.txt" {
		t.Fatalf("More Rename… did not start rename: target=%q name=%q", pane.RenameTarget.Peek(), pane.RenameName.Peek())
	}
	pane.RenameTarget.Set("")
	pane.RenameName.Set("")
	tt.Frame()
	mswipeParityClick(t, tt, "More actions for a.txt")
	mswipeParityChoose(t, tt, "Delete…")
	if len(pane.ConfirmDelete.Peek()) == 0 {
		t.Fatal("More Delete… did not open legacy inline ConfirmDelete bar")
	}
	pane.ConfirmDelete.Set(nil)
	tt.Frame()
	mswipeParityAssertClean(t, tt)
}

func TestMSwipeParityFilesDirOpenAndZHContextMenu(t *testing.T) {
	ctrl, tt := compactFiles(t, i18n.LocaleZHCN, 390, 844)
	pane := ctrl.Right

	longPressRow(t, tt, "a.txt")
	m := tt.Menu()
	wantZH7 := []string{"编辑", "拷贝名称", "拷贝路径", "重命名", "下载", "删除", "-"}
	if len(m) < len(wantZH7) || !slices.Equal(m[:len(wantZH7)], wantZH7) {
		t.Fatalf("ZH file context menu prefix = %v", m)
	}
	mswipeParityChoose(t, tt, "拷贝路径")
	if tt.Clipboard() != "/srv/www/a.txt" {
		t.Fatalf("ZH 拷贝路径 clipboard = %q", tt.Clipboard())
	}

	// Directory menu slot 1 is Open (not Edit) and pushes BackStack synchronously.
	longPressRow(t, tt, "logs")
	m = tt.Menu()
	if len(m) == 0 || m[0] != "打开" || m[1] != "拷贝名称" {
		t.Fatalf("dir context menu first items = %v", m)
	}
	mswipeParityChoose(t, tt, "打开")
	if !slices.Contains(pane.BackStack.Peek(), "/srv/www") {
		t.Fatalf("dir Open did not navigate via Navigate/BackStack: %v", pane.BackStack.Peek())
	}
}
