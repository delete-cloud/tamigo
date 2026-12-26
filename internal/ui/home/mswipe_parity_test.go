package home_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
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

func TestMSwipeParityHomeCompactNoSwipeContextAndBatch(t *testing.T) {
	app := newTestAppState(t)
	app.Locale.Set(i18n.LocaleEN)
	var alphaID uuid.UUID
	for _, m := range []domain.Machine{
		{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.0.0.1", RemotePort: "22", Group: "East"},
		{ID: uuid.New(), Name: "beta", RemoteAddress: "10.0.0.2", RemotePort: "22", Group: "East"},
	} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
		if m.Name == "alpha" {
			alphaID = m.ID
		}
	}
	tt := ui.NewTesterWith(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { home.Page(app) })
	}, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	// Home has no swipe buttons: left swipe leaves card geometry unchanged.
	connectBefore, ok := tt.Find("Connect to alpha")
	if !ok {
		t.Fatalf("Connect button missing: %v", tt.Texts())
	}
	swipeRowLeft(t, tt, "ALPHA")
	connectAfter, okAfter := tt.Find("Connect to alpha")
	if !okAfter || connectAfter.X != connectBefore.X || connectAfter.Y != connectBefore.Y || tt.HasExactText("Edit…") {
		t.Fatalf("Home card moved on swipe or revealed buttons: before=%+v after=%+v", connectBefore, connectAfter)
	}

	// Non-batch Connect opens a terminal and does not select inspector.
	mswipeParityClick(t, tt, "Connect to alpha")
	if len(app.ConsumeTerminalRequests()) != 1 || app.SelectedMachineID.Peek() != nil {
		t.Fatal("non-batch Connect contract broken")
	}

	// More menu keeps the 4 labels asserted by existing tests.
	mswipeParityClick(t, tt, "More actions for alpha")
	m := tt.Menu()
	for _, want := range []string{"Open Terminal", "Open Files", "Open Live Monitor", "Edit Server"} {
		if !slices.Contains(m, want) {
			t.Fatalf("More menu missing %q: %v", want, m)
		}
	}
	tt.CloseMenu()
	mswipeParitySettle(tt)

	// Long-press: strict Tamio 12-item prefix + separator + Tamigo extras; tap swallowed.
	longPressRow(t, tt, "ALPHA")
	if app.SelectedMachineID.Peek() != nil {
		t.Fatal("long-press leaked click into card selection")
	}
	want12 := []string{
		"Open Terminal", "Open Files", "Open Monitor", "New Terminal", "-",
		"Edit…", "Duplicate", "Copy Address", "Copy SSH Command", "Forget Host Key…", "-", "Delete…",
	}
	m = tt.Menu()
	if len(m) <= 12 || !slices.Equal(m[:12], want12) || m[12] != "-" {
		t.Fatalf("Home context menu Tamio prefix = %v", m)
	}
	if !slices.Contains(m, "Inspect") || !slices.Contains(m, "Toggle Selection") {
		t.Fatalf("Home context menu missing extras: %v", m)
	}
	mswipeParityChoose(t, tt, "Toggle Selection")
	// Spec §3.3: cardSelection.apply collapses a 1-item selection into single selection +
	// Inspector (SelectMachine). Compact Home renders Inspector for SelectedMachineID and
	// hides fleet cards, so 2-card batch cannot be formed via sequential card gestures here.
	if app.SelectedMachineID.Peek() == nil || *app.SelectedMachineID.Peek() != alphaID {
		t.Fatalf("Toggle Selection did not run cards.click toggle: SelectedMachineID=%v", app.SelectedMachineID.Peek())
	}
	if tt.HasExactText("2 selected") {
		t.Fatal("single toggle unexpectedly produced 2-selection batch bar")
	}
	if _, okBack := tt.Find("Back"); !okBack {
		t.Fatalf("single toggle did not open compact inspector: %v", tt.Texts())
	}

	// Back from compact inspector restores fleet; non-batch card tap still runs selectCard.
	mswipeParityClick(t, tt, "Back")
	if app.SelectedMachineID.Peek() != nil {
		t.Fatal("Back did not clear SelectedMachineID")
	}
	mswipeParityClick(t, tt, "ALPHA")
	if app.SelectedMachineID.Peek() == nil || *app.SelectedMachineID.Peek() != alphaID {
		t.Fatal("compact non-batch card tap did not run selectCard")
	}
	assertNoReactiveBugs(t, tt)
	mswipeParityAssertClean(t, tt)
}

func TestMSwipeParityHomeCompactContextMenuZH(t *testing.T) {
	app := newTestAppState(t)
	app.Locale.Set(i18n.LocaleZHCN)
	if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.0.0.1", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTesterWith(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { home.Page(app) })
	}, 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	longPressRow(t, tt, "ALPHA")
	wantZH12 := []string{
		"打开终端", "打开文件", "打开监控", "新建终端", "-",
		"编辑…", "复制", "拷贝地址", "拷贝 SSH 命令", "移除主机密钥…", "-", "删除…",
	}
	m := tt.Menu()
	if len(m) <= 12 || !slices.Equal(m[:12], wantZH12) || m[12] != "-" {
		t.Fatalf("Home ZH context menu prefix = %v", m)
	}
	mswipeParityChoose(t, tt, "拷贝地址")
	if tt.Clipboard() != "10.0.0.1" || app.Toast.Peek() == nil || app.Toast.Peek().Text != "已复制地址" {
		t.Fatalf("Home ZH Copy Address failed: clip=%q toast=%+v", tt.Clipboard(), app.Toast.Peek())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Tamio") {
			t.Fatalf("Tamio brand text rendered: %q", txt)
		}
	}
	assertNoReactiveBugs(t, tt)
}
