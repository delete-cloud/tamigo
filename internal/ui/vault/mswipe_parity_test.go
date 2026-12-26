package vault

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/tunnel"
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

func TestMSwipeParityIdentitiesStrictMenusAndTamigoDelete(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleEN)
	const secretPW = "s3cr3t-pw-xyz"
	keyIdent := domain.Identity{
		ID: uuid.New(), Username: "deploy", Password: secretPW,
		PublicKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestPubOnly", Group: "Ops",
	}
	keyIdent.SetName("Key Alpha")
	if err := app.SaveIdentity(keyIdent); err != nil {
		t.Fatal(err)
	}
	// Domain validation requires password/privateKey/agent on SaveIdentity; seed the
	// credential-less RedactedIdentity directly into the UI signal (hasCreds=false).
	bareRed := domain.RedactedIdentity{ID: uuid.New(), Name: "Bare Identity", DisplayName: "Bare Identity"}
	m, okM := app.MachineByID(ids[0])
	if !okM {
		t.Fatal("machine ids[0] missing")
	}
	idKey := keyIdent.ID.String()
	m.AssociatedIdentity = &idKey
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	app.Identities.Set(append(app.Identities.Peek(), bareRed))

	tt := ui.NewTesterWith(mountPage(app, IdentitiesPage), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	if !tt.HasExactText("Ops") || tt.HasExactText("Ungrouped") {
		t.Fatalf("identity group headers wrong: %v", tt.Texts())
	}

	// Key identity with public key: exact flat 3 items, zero separators, no Edit.
	longPressRow(t, tt, "Key Alpha")
	if got := tt.Menu(); !slices.Equal(got, []string{"Duplicate", "Copy Public Key", "Delete…"}) {
		t.Fatalf("identity context menu = %v", got)
	}
	mswipeParityChoose(t, tt, "Copy Public Key")
	if tt.Clipboard() == "" || strings.Contains(tt.Clipboard(), secretPW) {
		t.Fatalf("Copy Public Key clipboard wrong: %q", tt.Clipboard())
	}

	// Bare identity (no creds): Duplicate disabled, Copy Public Key omitted, menu stays clean after error.
	longPressRow(t, tt, "Bare Identity")
	if got := tt.Menu(); !slices.Equal(got, []string{"Duplicate", "Delete…"}) {
		t.Fatalf("bare identity context menu = %v", got)
	}
	if err := tt.ChooseMenuItem("Duplicate"); err == nil {
		t.Fatal("Duplicate should be disabled for credential-less identity")
	}
	tt.CloseMenu()
	mswipeParitySettle(tt)
	if len(app.Identities.Peek()) != 2 {
		t.Fatal("disabled Duplicate changed identities")
	}

	// Context Delete… uses Tamio informative confirm (1 server uses it); Cancel keeps it.
	longPressRow(t, tt, "Key Alpha")
	mswipeParityChoose(t, tt, "Delete…")
	if !tt.HasExactText("Delete identity Key Alpha?") || !tt.HasExactText("1 server uses it and will try automatic identities instead.") {
		t.Fatalf("Tamio identity delete confirm text wrong: %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if _, ok := app.IdentityByID(keyIdent.ID); !ok {
		t.Fatal("Cancel deleted identity")
	}

	// More menu exact order and legacy exact "Delete" item flow.
	mswipeParityClick(t, tt, "More actions for Key Alpha")
	wantMore := []string{"Duplicate", "Copy Public Key", "Delete…", "-", "Edit", "Delete"}
	if got := tt.Menu(); !slices.Equal(got, wantMore) {
		t.Fatalf("identity More menu = %v, want %v", got, wantMore)
	}
	tt.CloseMenu()
	mswipeParitySettle(tt)
	choose(t, tt, "More actions for Key Alpha", "Delete")
	if !tt.HasExactText("Delete identity Key Alpha?") || !tt.HasExactText("1 server uses it and will try automatic identities instead.") {
		t.Fatalf("legacy More Delete confirm wrong: %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if len(app.Identities.Peek()) != 2 {
		t.Fatal("Cancel of More Delete removed identity")
	}
	assertNoSecretInTexts(t, tt, secretPW)
	assertHealthy(t, tt)
}

func TestMSwipeParitySnippetsContextMenuRunAndZH(t *testing.T) {
	app, _ := phoneVault(t, i18n.LocaleEN)
	if err := app.SaveSnippet(domain.Snippet{ID: uuid.New(), Name: "Uptime Probe", Group: "Ops", Code: "uptime -s"}); err != nil {
		t.Fatal(err)
	}
	// SaveSnippet rejects empty/whitespace code; seed blank snippet in UI signal for Run… guard test.
	app.Snippets.Set(append(app.Snippets.Peek(), domain.Snippet{ID: uuid.New(), Name: "Blank Snippet", Group: "Ops", Code: "   "}))
	tt := ui.NewTesterWith(mountPage(app, SnippetsPage), 390, 844, ui.TesterOptions{ReduceMotion: true})
	tt.SetSystemMenus(true)
	tt.Frame()

	longPressRow(t, tt, "Uptime Probe")
	wantCtx := []string{"Run…", "Edit…", "Duplicate", "Copy Command", "Delete…", "-", "Run in Terminal", "Batch Run"}
	if got := tt.Menu(); !slices.Equal(got, wantCtx) {
		t.Fatalf("snippet context menu = %v, want %v", got, wantCtx)
	}
	mswipeParityChoose(t, tt, "Copy Command")
	if tt.Clipboard() != "uptime -s" {
		t.Fatalf("Copy Command clipboard = %q", tt.Clipboard())
	}

	// Non-empty context Run… really requests a run via runInTerminal on the target machine.
	longPressRow(t, tt, "Uptime Probe")
	mswipeParityChoose(t, tt, "Run…")
	if got := tt.Menu(); len(got) != 0 {
		t.Fatalf("Run… left a menu open: %v", got)
	}
	if reqs := app.ConsumeTerminalRequests(); len(reqs) != 1 || reqs[0].SnippetCode != "uptime -s" || reqs[0].MachineID != app.Machines.Peek()[0].ID {
		t.Fatalf("context Run… terminal requests = %+v", reqs)
	}

	// Empty snippet Run… shows generic toast and starts nothing.
	longPressRow(t, tt, "Blank Snippet")
	mswipeParityChoose(t, tt, "Run…")
	if app.Toast.Peek() == nil || app.Toast.Peek().Text != "This snippet has no command to run." || len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatalf("empty snippet run behavior wrong: toast=%+v", app.Toast.Peek())
	}

	// More menu keeps exact "Delete" contract and existing confirmDelete.
	mswipeParityClick(t, tt, "More actions for Uptime Probe")
	wantMore := []string{"Run…", "Edit…", "Duplicate", "Copy Command", "Delete", "-", "Batch Run"}
	if got := tt.Menu(); !slices.Equal(got, wantMore) {
		t.Fatalf("snippet More menu = %v, want %v", got, wantMore)
	}
	mswipeParityChoose(t, tt, "Delete")
	if !tt.HasText("Delete “Uptime Probe”?") || len(app.Snippets.Peek()) != 2 {
		t.Fatalf("snippet delete confirm missing: %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	assertHealthy(t, tt)
	tt.Close()

	// ZH locale: exact context labels and official empty-snippet toast.
	appZH, _ := phoneVault(t, i18n.LocaleZHCN)
	appZH.Snippets.Set(append(appZH.Snippets.Peek(), domain.Snippet{ID: uuid.New(), Name: "空白片段", Group: "Ops", Code: ""}))
	ttZH := ui.NewTesterWith(mountPage(appZH, SnippetsPage), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer ttZH.Close()
	ttZH.SetSystemMenus(true)
	ttZH.Frame()
	longPressRow(t, ttZH, "空白片段")
	wantZH := []string{"运行…", "编辑…", "复制", "拷贝命令", "删除…", "-", "在终端运行", "批量执行"}
	if got := ttZH.Menu(); !slices.Equal(got, wantZH) {
		t.Fatalf("ZH snippet context menu = %v", got)
	}
	mswipeParityChoose(t, ttZH, "运行…")
	if appZH.Toast.Peek() == nil || appZH.Toast.Peek().Text != "此代码片段没有可运行的命令。" || len(appZH.ConsumeTerminalRequests()) != 0 {
		t.Fatalf("ZH empty snippet run toast missing: %+v", appZH.Toast.Peek())
	}
	assertHealthy(t, ttZH)
}

func TestMSwipeParityForwardsContextMenuSwitchAndDelete(t *testing.T) {
	app, ids := phoneVault(t, i18n.LocaleEN)
	rule := domain.PortForward{
		ID: uuid.New(), ForwardOrientation: domain.ForwardLocal,
		BindPort: 8080, TargetHost: "127.0.0.1", TargetPort: 80, UsingMachine: &ids[0],
	}
	if err := app.SavePortForward(rule); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTesterWith(mountPage(app, ForwardsPage), 390, 844, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	// Stopped context menu: flat 4 items, no separator, no Edit-swipe; tapArea not fired by long-press.
	longPressRow(t, tt, "Edit Port Forward :8080")
	if got := tt.Menu(); !slices.Equal(got, []string{"Edit…", "Duplicate", "Copy SSH Command", "Delete…"}) {
		t.Fatalf("forward context menu = %v", got)
	}
	if tt.HasExactText("Bind Port") {
		t.Fatal("long-press leaked a tap into Edit tapArea")
	}
	mswipeParityChoose(t, tt, "Copy SSH Command")
	if !strings.HasPrefix(tt.Clipboard(), "ssh -L 8080:") {
		t.Fatalf("forward Copy SSH Command clipboard = %q", tt.Clipboard())
	}

	// Reactive status drives Switch label and 44x44 rect without invoking OnChange dial.
	app.ForwardStatuses.Set(map[uuid.UUID]tunnel.TunnelStatus{
		rule.ID: {ID: rule.ID, Forward: rule, State: tunnel.StateActive, ListenAddr: "127.0.0.1:8080"},
	})
	tt.Frame()
	stopR, okStop := tt.Find("Stop")
	if !tt.HasExactText("Stop") || !okStop || stopR.W != 44 || stopR.H != 44 {
		t.Fatalf("running Switch label/rect wrong: stop=%+v ok=%v texts=%v", stopR, okStop, tt.Texts())
	}
	longPressRow(t, tt, "Edit Port Forward :8080")
	if err := tt.ChooseMenuItem("Edit…"); err == nil {
		t.Fatal("running forward Edit… must be disabled")
	}
	tt.CloseMenu()
	mswipeParitySettle(tt)
	// Running row tapArea is a no-op (never opens editor).
	tap(t, tt, "Edit Port Forward :8080")
	if tt.HasExactText("Bind Port") {
		t.Fatal("running forward tapArea opened editor")
	}
	if app.ForwardStatuses.Peek()[rule.ID].State != tunnel.StateActive {
		t.Fatal("programmatic status update triggered forward toggle")
	}

	// Context Delete… asks Tamio confirm then really deletes rule.
	longPressRow(t, tt, "Edit Port Forward :8080")
	mswipeParityChoose(t, tt, "Delete…")
	if !tt.HasExactText("Delete the forward on port 8080?") {
		t.Fatalf("forward delete confirm title missing: %v", tt.Texts())
	}
	mswipeParityClick(t, tt, "Delete")
	if len(app.PortForwards.Peek()) != 0 {
		t.Fatalf("confirmed forward delete left %d rules", len(app.PortForwards.Peek()))
	}
	assertHealthy(t, tt)
}
