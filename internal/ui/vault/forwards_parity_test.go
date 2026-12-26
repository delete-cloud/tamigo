package vault

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestForwardsParityDesktopTableColumnsMenuAndFilter(t *testing.T) {
	app := newTestApp(t, nil)
	m := domain.Machine{ID: uuid.New(), Name: "pg-bastion", RemoteAddress: "10.10.0.5", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           8080,
		TargetHost:         "127.0.0.1",
		TargetPort:         80,
		UsingMachine:       &m.ID,
	}
	if err := app.SavePortForward(pf); err != nil {
		t.Fatal(err)
	}
	ruleID := pf.ID

	c := newForwardsController(app)
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1280, 820)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	for _, h := range []string{"Direction", "Bind", "Through", "Target", "Status"} {
		if !tt.HasExactText(h) {
			t.Fatalf("missing exact header %q in %v", h, tt.Texts())
		}
	}
	if tt.HasExactText("DIRECTION") {
		t.Fatal("header must be normal case")
	}
	for _, cell := range []string{"Local", ":8080", "pg-bastion", "127.0.0.1:80", "Off"} {
		if !tt.HasText(cell) {
			t.Fatalf("missing cell %q in %v", cell, tt.Texts())
		}
	}
	if tt.HasExactText("Start") || tt.HasExactText("Stop") {
		t.Fatalf("desktop row must not have Start/Stop buttons: %v", tt.Texts())
	}

	rDir, okDir := tt.Find("Direction")
	rBind, okBind := tt.Find("Bind")
	rThru, okThru := tt.Find("Through")
	rTgt, okTgt := tt.Find("Target")
	if !okDir || !okBind || !okThru || !okTgt {
		t.Fatal("header rects not found")
	}
	if math.Abs(float64((rBind.X-rDir.X)-120)) > 1 || math.Abs(float64((rThru.X-rBind.X)-90)) > 1 || math.Abs(float64((rTgt.X-rThru.X)-180)) > 1 {
		t.Fatalf("header X deltas wrong: dir=%v bind=%v thru=%v tgt=%v", rDir.X, rBind.X, rThru.X, rTgt.X)
	}
	rVal, okVal := tt.Find(":8080")
	if !okVal || math.Abs(float64(rVal.X-rBind.X)) > 1 {
		t.Fatalf("cell :8080 X=%v not aligned with Bind header X=%v", rVal.X, rBind.X)
	}

	if err := tt.Click(":8080"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.selectedID.Peek() != ruleID {
		t.Fatal("clicking row did not select rule")
	}

	if err := tt.RightClick(":8080"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Equal(got, []string{"Edit…", "Duplicate", "Copy SSH Command", "-", "Delete…"}) {
		t.Fatalf("forward menu = %v", got)
	}
	if err := tt.ChooseMenuItem("Copy SSH Command"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Clipboard(); !strings.HasPrefix(got, "ssh -L 8080:127.0.0.1:80 ") || strings.Contains(got, "-N") {
		t.Fatalf("copied ssh command = %q", got)
	}

	if err := tt.RightClick(":8080"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Duplicate"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.PortForwards.Peek()) != 2 {
		t.Fatalf("expected 2 rules after duplicate, got %d", len(app.PortForwards.Peek()))
	}
	var dupID uuid.UUID
	for _, r := range app.PortForwards.Peek() {
		if r.ID != ruleID {
			dupID = r.ID
		}
	}
	if err := app.DeletePortForward(dupID); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	app.ForwardStatuses.Set(map[uuid.UUID]tunnel.TunnelStatus{
		ruleID: {ID: ruleID, State: tunnel.StateActive, ListenAddr: "127.0.0.1:8080"},
	})
	tt.Frame()
	if !tt.HasText("Active") {
		t.Fatalf("expected Active status, got %v", tt.Texts())
	}
	if err := tt.RightClick(":8080"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Edit…"); err == nil {
		t.Fatal("Edit… should be disabled while running")
	}
	tt.CloseMenu()
	if err := tt.RightClick(":8080"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Copy SSH Command"); err != nil {
		t.Fatalf("Copy SSH Command must stay enabled while running: %v", err)
	}
	app.ForwardStatuses.Set(map[uuid.UUID]tunnel.TunnelStatus{})
	tt.Frame()

	c.query.Set("local")
	tt.Frame()
	if tt.HasText(":8080") || !tt.HasText(app.T(i18n.KeyCommonNoMatches)) {
		t.Fatalf("direction word must not match filter: %v", tt.Texts())
	}
	c.query.Set("8080")
	tt.Frame()
	if !tt.HasText(":8080") {
		t.Fatal("port filter must match")
	}
	c.query.Set("")
	tt.Frame()
	if !tt.HasText(":8080") {
		t.Fatal("clearing filter must restore row")
	}

	if err := tt.Click(":8080"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyBackspace)
	tt.Frame()
	if !tt.HasText("Delete the forward on port 8080?") {
		t.Fatalf("expected shortcut delete confirm, got %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if len(app.PortForwards.Peek()) != 1 {
		t.Fatal("cancel must keep rule")
	}
	if err := tt.Click(":8080"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyBackspace)
	tt.Frame()
	tap(t, tt, "Delete")
	tt.Frame()
	if len(app.PortForwards.Peek()) != 0 || !tt.HasText("No port forwards") {
		t.Fatalf("expected rule deleted and empty state, got count=%d texts=%v", len(app.PortForwards.Peek()), tt.Texts())
	}

	assertHealthy(t, tt)
}

func TestForwardsParityEditorValidationPreviewAndOrientation(t *testing.T) {
	app := newTestApp(t, nil)
	m := domain.Machine{ID: uuid.New(), Name: "pg-bastion", RemoteAddress: "10.10.0.5", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}

	c := newForwardsController(app)
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1280, 820)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	tap(t, tt, "New Port Forward")
	if !tt.HasText("New Port Forward") || !tt.HasText("This Mac :port → server → target") {
		t.Fatalf("expected editor title and local lead, got %v", tt.Texts())
	}
	for _, cap := range []string{"BIND PORT", "FORWARD THROUGH", "TARGET HOST", "TARGET PORT", "EQUIVALENT COMMAND"} {
		if !tt.HasText(cap) {
			t.Fatalf("missing caption %q in %v", cap, tt.Texts())
		}
	}
	if !tt.HasExactText("Listen local") || !tt.HasExactText("Listen remote") || !tt.HasExactText("Choose a server") {
		t.Fatalf("missing tabs or picker placeholder: %v", tt.Texts())
	}
	if err := tt.Focus("Bind Port"); err != nil {
		t.Fatal(err)
	}

	_ = tt.Click("Save")
	tt.Frame()
	if len(app.PortForwards.Peek()) != 0 {
		t.Fatal("Save must be disabled before server and ports chosen")
	}

	choose(t, tt, "Choose a server", "pg-bastion")
	if err := tt.Focus("Bind Port"); err != nil {
		t.Fatal(err)
	}
	tt.Type("0")
	if err := tt.Focus("Target Port"); err != nil {
		t.Fatal(err)
	}
	tt.Type("80")
	tt.Frame()
	_ = tt.Click("Save")
	tt.Frame()
	if len(app.PortForwards.Peek()) != 0 {
		t.Fatal("port 0 must not be accepted")
	}
	if tt.HasText("ssh -L 0:") {
		t.Fatalf("preview must be empty for port 0: %v", tt.Texts())
	}

	if err := tt.Focus("Bind Port"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("5433")
	tt.Frame()
	if !tt.HasText("ssh -L 5433:127.0.0.1:80") || strings.Contains(strings.Join(tt.Texts(), "\n"), "ssh -N") {
		t.Fatalf("expected local ssh command preview without -N, got %v", tt.Texts())
	}

	tap(t, tt, "Listen remote")
	if !tt.HasText("Server :port → this Mac → target") || !tt.HasText("ssh -R 5433:127.0.0.1:80") {
		t.Fatalf("expected remote lead and -R preview, got %v", tt.Texts())
	}
	tap(t, tt, "Listen local")
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	rules := app.PortForwards.Peek()
	if len(rules) != 1 {
		t.Fatalf("expected 1 saved rule, got %d: %v", len(rules), tt.Texts())
	}
	r := rules[0]
	if r.BindPort != 5433 || r.TargetPort != 80 || r.ForwardOrientation != domain.ForwardLocal || r.TargetHost != "127.0.0.1" || r.UsingMachine == nil || *r.UsingMachine != m.ID {
		t.Fatalf("unexpected saved rule: %+v", r)
	}

	assertHealthy(t, tt)
}

func TestForwardsParityZHLocaleLiveSwitch(t *testing.T) {
	app := newTestApp(t, nil)
	m := domain.Machine{ID: uuid.New(), Name: "pg-bastion", RemoteAddress: "10.10.0.5", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	if err := app.SavePortForward(domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           8080,
		TargetHost:         "127.0.0.1",
		TargetPort:         80,
		UsingMachine:       &m.ID,
	}); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(mountPage(app, ForwardsPage), 1280, 820)
	defer tt.Close()
	tt.Frame()

	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	for _, want := range []string{"端口转发", "新建端口转发", "本地", "关闭", "绑定", "目标", "状态", "方向"} {
		if !tt.HasText(want) {
			t.Fatalf("missing zh text %q in %v", want, tt.Texts())
		}
	}

	app.Locale.Set(i18n.LocaleEN)
	tt.Frame()
	if !tt.HasExactText("Direction") || !tt.HasText("Off") {
		t.Fatalf("switch back to EN failed: %v", tt.Texts())
	}

	assertHealthy(t, tt)
}
