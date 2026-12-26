package servers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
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

func mswipeParitySeedTwoServers(t *testing.T, app interface {
	SaveMachine(m domain.Machine) error
}) {
	t.Helper()
	for _, m := range []domain.Machine{
		{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.0.0.1", RemotePort: "22", Group: "East"},
		{ID: uuid.New(), Name: "beta", RemoteAddress: "10.0.0.2", RemotePort: "22", Group: "East"},
	} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMSwipeParityServersCompactSwipeMenuBatchAndRedaction(t *testing.T) {
	app := newTestApp(t)
	mswipeParitySeedTwoServers(t, app)
	tt := ui.NewTesterWith(mountServersWithHost(app), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	if tt.HasExactText("Edit") {
		t.Fatal("baseline compact list should not render swipe Edit")
	}
	alphaBefore, ok := tt.Find("Connect to alpha")
	if !ok {
		t.Fatalf("alpha label missing: %v", tt.Texts())
	}
	swipeRowLeft(t, tt, "alpha")
	editR, okE := tt.Find("Edit")
	delR, okD := tt.Find("Delete")
	if !okE || !okD || editR.W != 88 || delR.W != 88 || editR.X+editR.W > delR.X+0.5 {
		t.Fatalf("Servers trailing buttons wrong: edit=%+v(%v) del=%+v(%v)", editR, okE, delR, okD)
	}
	if dy := editR.Center().Y - alphaBefore.Center().Y; delR.X+delR.W > 390.5 || editR.X < 0 || dy < -8 || dy > 8 {
		t.Fatalf("revealed buttons out of bounds or wrong row: edit=%+v del=%+v alpha=%+v", editR, delR, alphaBefore)
	}

	// Tap foreground closes row; no terminal request and no swipe on Connect.
	tt.ClickAt(ui.Point{X: editR.X - 40, Y: editR.Center().Y})
	mswipeParitySettle(tt)
	if tt.HasExactText("Edit") || len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("tap-to-close failed or opened terminal")
	}

	// Only one Servers row stays open (Y band moves to beta's row).
	swipeRowLeft(t, tt, "alpha")
	betaLabel, _ := tt.Find("Connect to beta")
	swipeRowLeft(t, tt, "beta")
	editR, okE = tt.Find("Edit")
	if dy := editR.Center().Y - betaLabel.Center().Y; !okE || dy < -8 || dy > 8 {
		t.Fatalf("alpha did not close when beta opened: edit=%+v beta=%+v", editR, betaLabel)
	}
	tt.ClickAt(ui.Point{X: editR.X - 40, Y: editR.Center().Y})
	mswipeParitySettle(tt)

	// Full left swipe runs outermost Delete -> confirmation, never deletes directly.
	mswipeParitySwipeSteps(t, tt, "alpha", -260, false)
	if !tt.HasExactText("Delete alpha?") || !tt.HasExactText("Port forwards through it stop working.") {
		t.Fatalf("full swipe delete confirm missing: %v", tt.Texts())
	}
	if len(app.Machines.Peek()) != 2 {
		t.Fatal("delete happened before confirmation")
	}
	mswipeParityClick(t, tt, "Cancel")
	if len(app.Machines.Peek()) != 2 {
		t.Fatal("Cancel deleted server")
	}

	// Long-press context menu: strict 12-entry Tamio prefix then Tamigo extras.
	wantTamio12 := []string{
		"Open Terminal", "Open Files", "Open Monitor", "New Terminal", "-",
		"Edit…", "Duplicate", "Copy Address", "Copy SSH Command", "Forget Host Key…", "-", "Delete…",
	}
	longPressRow(t, tt, "alpha")
	m := tt.Menu()
	if len(m) <= len(wantTamio12) || !slices.Equal(m[:len(wantTamio12)], wantTamio12) || m[12] != "-" {
		t.Fatalf("context menu Tamio prefix mismatch: %v", m)
	}
	if !slices.Contains(m, "Toggle Selection") || !slices.Contains(m, "Select All") {
		t.Fatalf("context menu missing Tamigo extras after separator: %v", m)
	}
	mswipeParityChoose(t, tt, "Copy Address")
	if tt.Clipboard() != "10.0.0.1" {
		t.Fatalf("Copy Address clipboard = %q", tt.Clipboard())
	}
	if toast := app.Toast.Peek(); toast == nil || toast.Text != "Copied address" {
		t.Fatalf("generic copied-address toast missing: %+v", app.Toast.Peek())
	}

	// Batch selection via Tamigo extra: swipe disabled, selection bar intact, non-swipe reachable.
	longPressRow(t, tt, "alpha")
	mswipeParityChoose(t, tt, "Toggle Selection")
	if !tt.HasExactText("1 selected") || !tt.HasExactText("Clear") {
		t.Fatalf("selection bar not shown after Toggle Selection: %v", tt.Texts())
	}
	swipeRowLeft(t, tt, "alpha")
	if tt.HasExactText("Edit") {
		t.Fatal("swipe revealed Edit while batch selection active")
	}
	// Connect button in batch mode toggles selection off (never opens terminal).
	mswipeParityClick(t, tt, "Connect to alpha")
	if tt.HasExactText("1 selected") || len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("batch Connect did not exit selection cleanly")
	}

	// Redaction change closes any open swipe row via compactList's Watch.
	swipeRowLeft(t, tt, "alpha")
	if !tt.HasExactText("Edit") {
		t.Fatal("pre-redaction swipe did not open")
	}
	mswipeParityClick(t, tt, "List Options")
	mswipeParityChoose(t, tt, "Hide Names and Addresses")
	if tt.HasExactText("Edit") || tt.HasText("alpha") || tt.HasText("10.0.0.1") {
		t.Fatal("redaction left row open or exposed secret name/address")
	}
	assertHealthy(t, tt)
	mswipeParityAssertClean(t, tt)
}

func TestMSwipeParityServersSwipeEditOpensEditor(t *testing.T) {
	app := newTestApp(t)
	mswipeParitySeedTwoServers(t, app)
	tt := ui.NewTesterWith(mountServersWithHost(app), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	swipeRowLeft(t, tt, "beta")
	mswipeParityClick(t, tt, "Edit")
	if !tt.HasExactText("Server label") || !tt.HasExactText("Address") {
		t.Fatalf("swipe Edit did not open server editor: %v", tt.Texts())
	}
	mswipeParityAssertClean(t, tt)
}

func TestMSwipeParityServersCompactContextMenuZH(t *testing.T) {
	app := newTestApp(t)
	app.Locale.Set(i18n.LocaleZHCN)
	mswipeParitySeedTwoServers(t, app)
	tt := ui.NewTesterWith(mountServersWithHost(app), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	swipeRowLeft(t, tt, "alpha")
	if !tt.HasExactText("编辑") || !tt.HasExactText("删除") {
		t.Fatalf("ZH swipe buttons missing: %v", tt.Texts())
	}
	// Close via visible foreground before long-press.
	editR, _ := tt.Find("编辑")
	tt.ClickAt(ui.Point{X: editR.X - 40, Y: editR.Center().Y})
	mswipeParitySettle(tt)

	wantZH12 := []string{
		"打开终端", "打开文件", "打开监控", "新建终端", "-",
		"编辑…", "复制", "拷贝地址", "拷贝 SSH 命令", "移除主机密钥…", "-", "删除…",
	}
	longPressRow(t, tt, "alpha")
	m := tt.Menu()
	if !slices.Equal(m[:len(wantZH12)], wantZH12) || m[len(wantZH12)] != "-" {
		t.Fatalf("ZH context menu Tamio prefix = %v", m)
	}
	mswipeParityChoose(t, tt, "拷贝地址")
	if tt.Clipboard() != "10.0.0.1" || app.Toast.Peek() == nil || app.Toast.Peek().Text != "已复制地址" {
		t.Fatalf("ZH Copy Address failed: clip=%q toast=%+v", tt.Clipboard(), app.Toast.Peek())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Tamio") {
			t.Fatalf("Tamio brand text rendered: %q", txt)
		}
	}
	assertHealthy(t, tt)
}
