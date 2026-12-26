package home

import (
	"encoding/base64"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func parityTestApp(t *testing.T) (*state.AppState, *store.VaultStore) {
	t.Helper()
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })
	app, err := state.NewAppState(state.Options{Vault: vs})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app, vs
}

func parityRenderHome(app *state.AppState, w, h float32, dark bool) *ui.Tester {
	th := theme.Light()
	if dark {
		th = theme.Dark()
	}
	tt := ui.NewTesterWith(func() {
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { Page(app) })
	}, w, h, ui.TesterOptions{Dark: dark})
	for range 3 {
		tt.Frame()
	}
	return tt
}

func parityCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reactive reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func parityNoTamioBrand(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Tamio") {
			t.Fatalf("UI text contains forbidden brand \"Tamio\": %q", txt)
		}
	}
}

func parityClickMod(t *testing.T, tt *ui.Tester, label string, mods ui.Modifiers) {
	t.Helper()
	tt.HoldModifiers(mods)
	err := tt.Click(label)
	tt.HoldModifiers(0)
	if err != nil {
		t.Fatalf("Click(%q, %v): %v", label, mods, err)
	}
	tt.Frame()
}

func parityAccessAllNamed(tt *ui.Tester, name string) []ui.AccessInfo {
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Name == name {
			out = append(out, a)
		}
	}
	return out
}

func parityRectNear(a, b float32) bool { return math.Abs(float64(a-b)) < 0.5 }

func TestParityHomeGridColumnsMath(t *testing.T) {
	cols, itemW := homeGridColumns(1016)
	if cols != 4 || !parityRectNear(itemW, 245) {
		t.Fatalf("homeGridColumns(1016) = (%d, %v), want (4, 245)", cols, itemW)
	}
	cols, itemW = homeGridColumns(0)
	if cols < 1 || itemW <= 0 {
		t.Fatalf("homeGridColumns(0) fallback = (%d, %v)", cols, itemW)
	}
}

func TestParityHomeFourColumnGeometryAndCleanCardFace(t *testing.T) {
	app, _ := parityTestApp(t)
	names := []string{"alpha-node", "beta-node", "gamma-node", "delta-node", "build-runner"}
	groups := []string{"Edge", "Edge", "Edge", "", ""}
	for i, n := range names {
		m := domain.Machine{ID: uuid.New(), Name: n, RemoteAddress: "10.1.0." + string(rune('1'+i)), RemotePort: "22", Group: groups[i]}
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}

	// Standalone Page at width 1048 gives inner grid content width 1016 -> 4 columns of 245pt.
	tt := parityRenderHome(app, 1048, 800, false)
	defer tt.Close()

	uppers := []string{"ALPHA-NODE", "BETA-NODE", "GAMMA-NODE", "DELTA-NODE", "BUILD-RUNNER"}
	rects := make([]ui.Rect, len(uppers))
	for i, u := range uppers {
		r, ok := tt.Find(u)
		if !ok {
			t.Fatalf("missing card %q", u)
		}
		rects[i] = r
		if !parityRectNear(r.H, 114) {
			t.Fatalf("card %q height = %v, want 114pt (rect %+v)", u, r.H, r)
		}
		if !parityRectNear(r.W, 245) {
			t.Fatalf("card %q width = %v, want 245pt", u, r.W)
		}
	}
	for i := 1; i < 4; i++ {
		if !parityRectNear(rects[i].Y, rects[0].Y) {
			t.Fatalf("row-1 card %d Y = %v != %v", i, rects[i].Y, rects[0].Y)
		}
		wantX := rects[i-1].X + rects[i-1].W + 12
		if !parityRectNear(rects[i].X, wantX) {
			t.Fatalf("card %d X = %v, want %v (12pt stride gap, no overlap)", i, rects[i].X, wantX)
		}
	}
	// 5th card wraps to row 2 with 126pt vertical stride and same width.
	if !parityRectNear(rects[4].Y-rects[0].Y, 126) {
		t.Fatalf("row-2 Y stride = %v, want 126pt", rects[4].Y-rects[0].Y)
	}
	if !parityRectNear(rects[4].W, rects[0].W) {
		t.Fatalf("row-2 partial card width %v != row-1 width %v", rects[4].W, rects[0].W)
	}
	if !parityRectNear(rects[4].X, rects[0].X) {
		t.Fatalf("row-2 first card X %v != row-1 first card X %v", rects[4].X, rects[0].X)
	}

	// BUILD-RUNNER must be full readable and must not collide with header buttons.
	nameFound := false
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleText && a.Name == "BUILD-RUNNER" && a.Bounds.W > 0 {
			nameFound = true
			// Inner text rect width well under available header space.
			if a.Bounds.W < 80 {
				t.Fatalf("BUILD-RUNNER text squeezed to width %v", a.Bounds.W)
			}
		}
	}
	if !nameFound {
		t.Fatal("BUILD-RUNNER inner text not found in accessibility tree")
	}
	cardRect := rects[4]
	termFound := false
	for _, a := range parityAccessAllNamed(tt, app.T(i18n.KeyHomeOpenTerminal)) {
		if a.Bounds.X >= cardRect.X && a.Bounds.X+a.Bounds.W <= cardRect.X+cardRect.W+1 {
			termFound = true
			// Terminal button starts well to the right of the 12pt pad + dot + ~95pt name.
			if a.Bounds.X < cardRect.X+120 {
				t.Fatalf("Terminal button X %v overlaps BUILD-RUNNER name space in card %+v", a.Bounds.X, cardRect)
			}
		}
	}
	if !termFound {
		t.Fatal("BUILD-RUNNER card Terminal button not found inside card bounds")
	}

	// Clean card face: no GPU strip / workload / Inspect labels on face.
	for _, bad := range []string{"Inspect", "GPU ×4", "train-dread-r6"} {
		if tt.HasExactText(bad) {
			t.Fatalf("clean desktop card face must not show %q", bad)
		}
	}

	// State A hints (no metrics, live monitor on by default).
	if !tt.HasExactText(app.T(i18n.KeyHomeNoCredsHint)) {
		t.Fatalf("State A missing hint %q", app.T(i18n.KeyHomeNoCredsHint))
	}
	if !tt.HasExactText(app.T(i18n.KeyHomeEditServer)) {
		t.Fatal("State A with live monitor on must show Edit Server")
	}
	editCount := len(parityAccessAllNamed(tt, app.T(i18n.KeyHomeEditServer)))
	if editCount != len(names) {
		t.Fatalf("expected one Edit Server button per card (%d), got %d", len(names), editCount)
	}
	parityCleanReactivity(t, tt)
	parityNoTamioBrand(t, tt)

	// Light and Dark both mount cleanly.
	darkTT := parityRenderHome(app, 1048, 800, true)
	darkTT.SetDark(true)
	darkTT.Frame()
	if !darkTT.HasExactText("BUILD-RUNNER") {
		t.Fatal("dark Home missing BUILD-RUNNER")
	}
	parityCleanReactivity(t, darkTT)
	darkTT.Close()

	// zh-CN locale switches labels reactively.
	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	tt.Frame()
	if !tt.HasExactText(app.T(i18n.Key("common.new"))) {
		t.Fatalf("zh-CN Home missing %q (New)", app.T(i18n.Key("common.new")))
	}
	if r, ok := tt.Find(app.T(i18n.KeyHomeNewServer)); !ok || r.Empty() {
		t.Fatalf("zh-CN New Server button not findable (%q)", app.T(i18n.KeyHomeNewServer))
	}
	if !tt.HasExactText(app.T(i18n.KeyHomeNoCredsHint)) {
		t.Fatalf("zh-CN State A hint missing: %v", tt.Texts())
	}
	app.Locale.Set(i18n.LocaleEN)
	tt.Frame()
	parityCleanReactivity(t, tt)
}

func TestParityHomeStateALiveOffPersistenceAndGPUCleanFace(t *testing.T) {
	app, _ := parityTestApp(t)
	m := domain.Machine{ID: uuid.New(), Name: "build-runner", RemoteAddress: "10.2.0.1", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m.ID: {
			MachineID: m.ID.String(),
			Scope:     domain.MonitorScopeFull,
			Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 20}},
			Memory:    domain.MemoryInfo{MemTotal: 1000, PhyUsed: 500},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Percent: 30}},
			},
			Graphics: &domain.GraphicsInfo{
				CUDAVersion: "12.6",
				Units: []domain.GPUUnit{{
					UUID: "GPU-0", Name: "NVIDIA H100", UtilizationKnown: true,
					Utilization: domain.GPUUtilization{GPUUtil: 88},
				}},
			},
			Workloads: []domain.Workload{{Name: "train-secret-run", State: "running", Done: 5, Total: 10, CountKnown: true}},
		},
	})

	tt := parityRenderHome(app, 1048, 800, false)
	defer tt.Close()

	// Card with metrics renders clean State D rings, no GPU/workload strips on card face.
	for _, want := range []string{"CPU", "MEM", "DISK"} {
		if !tt.HasExactText(want) {
			t.Fatalf("State D card missing ring caption %q", want)
		}
	}
	if tt.HasText("GPU ×") || tt.HasExactText("train-secret-run") {
		t.Fatalf("GPU/workload strips must not render on desktop card face: %v", tt.Texts())
	}

	// Selecting card shows GPU and workload in Inspector Overview (enhancement preserved).
	if err := tt.Click("BUILD-RUNNER"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("train-secret-run") {
		t.Fatal("Inspector Overview must preserve GPU/workload enhancement for selected host")
	}
	app.SelectMachine(nil)
	tt.Frame()

	// Clear metrics so card is in State A, then LiveMonitorEnabled off switches to LiveOff hint.
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{})
	tt.Frame()
	if !tt.HasExactText(app.T(i18n.KeyHomeNoCredsHint)) {
		t.Fatalf("cleared-metrics card should be in State A: %v", tt.Texts())
	}
	if err := app.UpdatePreferences(func(p *domain.Preferences) { p.LiveMonitorEnabled = false }); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.Vault().Preferences().LiveMonitorEnabled {
		t.Fatal("LiveMonitorEnabled=false not persisted to vault")
	}
	if !tt.HasExactText(app.T(i18n.KeyHomeLiveOffHint)) {
		t.Fatalf("LiveOff hint missing: %v", tt.Texts())
	}
	if len(parityAccessAllNamed(tt, app.T(i18n.KeyHomeEditServer))) != 0 {
		t.Fatal("LiveOff State A must not render Edit Server button")
	}
	parityCleanReactivity(t, tt)
}

func TestParityHomeGroupTabsEdgeFilterAndTooltips(t *testing.T) {
	app, _ := parityTestApp(t)
	for _, spec := range []struct{ name, group string }{
		{"alpha-edge", "Edge"},
		{"beta-edge", "Edge"},
		{"gamma-prod", "Prod"},
		{"delta-solo", ""},
	} {
		if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: spec.name, RemoteAddress: "10.3.0.1", RemotePort: "22", Group: spec.group}); err != nil {
			t.Fatal(err)
		}
	}

	tt := parityRenderHome(app, 1048, 800, false)
	defer tt.Close()

	for _, tab := range []string{"All", "Edge", "Prod"} {
		if _, ok := tt.AccessNamed(tab); !ok {
			t.Fatalf("group tab %q missing from accessibility", tab)
		}
	}
	if tt.HasExactText("Ungrouped") || len(parityAccessAllNamed(tt, "Ungrouped")) > 0 {
		t.Fatal("Tamio group strip must not contain an Ungrouped tab")
	}
	edgeInfo, ok := tt.AccessNamed("Edge")
	if !ok {
		t.Fatal("AccessNamed(Edge) failed")
	}
	wantTip := app.Tf("home.parity.server_count_many", 2)
	if edgeInfo.Description != wantTip {
		t.Fatalf("Edge tab tooltip Description = %q, want %q", edgeInfo.Description, wantTip)
	}

	if err := tt.Click("Edge"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	texts := tt.Texts()
	if !slices.Contains(texts, "ALPHA-EDGE") || !slices.Contains(texts, "BETA-EDGE") {
		t.Fatalf("Edge filter hid Edge cards: %v", texts)
	}
	if slices.Contains(texts, "GAMMA-PROD") || slices.Contains(texts, "DELTA-SOLO") {
		t.Fatalf("Edge filter leaked non-Edge cards: %v", texts)
	}

	// Narrow (<820pt) switches strip to Picker without losing cards or reactivity.
	tt.Resize(700, 800)
	tt.Frame()
	tt.Frame()
	if len(parityAccessAllNamed(tt, "All")) == 0 {
		t.Fatal("narrow Home must render Picker showing All")
	}
	parityCleanReactivity(t, tt)
}

func TestParityHomeSelectionShortcutsDoubleClickAndContextMenus(t *testing.T) {
	app, _ := parityTestApp(t)
	m1 := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.0.0.1", RemotePort: "22", Group: "Edge"}
	m2 := domain.Machine{ID: uuid.New(), Name: "beta", RemoteAddress: "10.0.0.2", RemotePort: "22", Group: "Edge"}
	for _, m := range []domain.Machine{m1, m2} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}

	tt := parityRenderHome(app, 1280, 800, false)
	defer tt.Close()

	// Single click selects card into inspector; Escape clears inspector too.
	parityClickMod(t, tt, "ALPHA", 0)
	if id := app.SelectedMachineID.Peek(); id == nil || *id != m1.ID {
		t.Fatalf("single click SelectedMachineID = %v, want %s", id, m1.ID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if app.SelectedMachineID.Peek() != nil {
		t.Fatal("Escape must clear single selection and inspector")
	}

	// Cmd-click toggles to multi selection and batch action bar.
	parityClickMod(t, tt, "ALPHA", ui.Cmd)
	parityClickMod(t, tt, "BETA", ui.Cmd)
	if !slices.Contains(tt.Texts(), app.Tf(i18n.KeyHomeSelectedCount, 2)) {
		t.Fatalf("expected 2-selected batch bar, got %v", tt.Texts())
	}

	// Right-click inside multi-selection shows multi menu and copies ordered addresses.
	tt.SetSystemMenus(true)
	if err := tt.RightClick("BETA"); err != nil {
		t.Fatal(err)
	}
	menu := tt.Menu()
	for _, want := range []string{
		app.Tf("home.parity.open_terminal_n", 2),
		app.Tf("home.parity.copy_addresses_n", 2),
		app.Tf("home.parity.delete_servers_n", 2),
	} {
		if !slices.Contains(menu, want) {
			t.Fatalf("multi context menu missing %q: %v", want, menu)
		}
	}
	if err := tt.ChooseMenuItem(app.Tf("home.parity.copy_addresses_n", 2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "10.0.0.1\n10.0.0.2" {
		t.Fatalf("Copy Addresses (2) clipboard = %q", got)
	}

	// Escape clears multi selection; right-click on single card shows single menu and Copy Address.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.RightClick("ALPHA"); err != nil {
		t.Fatal(err)
	}
	singleMenu := tt.Menu()
	for _, want := range []string{
		app.T(i18n.KeyHomeOpenTerminal),
		app.T(i18n.KeyHomeOpenFiles),
		"New Terminal",
		"Edit…",
		app.T(i18n.KeyCommonDuplicate),
		"Copy Address",
		"Copy SSH Command",
		"Forget Host Key…",
		"Delete…",
		app.T("home.parity.open_monitor"),
	} {
		if !slices.Contains(singleMenu, want) {
			t.Fatalf("single context menu missing %q: %v", want, singleMenu)
		}
	}
	if err := tt.ChooseMenuItem("Copy Address"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Clipboard() != "10.0.0.1" {
		t.Fatalf("Copy Address clipboard = %q", tt.Clipboard())
	}

	// Shift-click extends selection.
	parityClickMod(t, tt, "BETA", ui.Shift)
	if !slices.Contains(tt.Texts(), app.Tf(i18n.KeyHomeSelectedCount, 2)) {
		t.Fatalf("Shift-click did not extend selection: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Double-click (native Clicks:2) opens terminal for that machine without Cmd/Shift.
	app.ConsumeTerminalRequests()
	r, ok := tt.Find("BETA")
	if !ok {
		t.Fatal("missing BETA card for double-click")
	}
	tt.ClickCount(r.Center(), 2)
	tt.Frame()
	reqs := app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != m2.ID {
		t.Fatalf("double-click terminal requests = %+v, want one for %s", reqs, m2.ID)
	}
	parityCleanReactivity(t, tt)
}

func TestParityHomeMoreMenuPinsDuplicateAndForgetHostKey(t *testing.T) {
	app, vs := parityTestApp(t)
	dataDir := t.TempDir()
	pins, err := app.InstallMenuBarPins(dataDir)
	if err != nil {
		t.Fatalf("InstallMenuBarPins: %v", err)
	}
	m := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.9.0.5", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}

	// Seed a real known_hosts entry for this host:port.
	pubB64 := base64.StdEncoding.EncodeToString([]byte("test-ed25519-public-key-bytes"))
	khName := domain.KnownHostName(m.RemoteAddress, 22)
	if err := vs.UpsertKnownHost(domain.NewKnownHost(khName, "ssh-ed25519 "+pubB64)); err != nil {
		t.Fatalf("UpsertKnownHost: %v", err)
	}
	if len(vs.KnownHosts()) != 1 {
		t.Fatal("expected 1 seeded known host")
	}

	tt := parityRenderHome(app, 1280, 800, false)
	defer tt.Close()
	tt.SetSystemMenus(true)

	openMore := func() {
		t.Helper()
		cardRect, ok := tt.Find("ALPHA")
		if !ok {
			t.Fatal("ALPHA card missing")
		}
		var moreRect ui.Rect
		found := false
		for _, a := range parityAccessAllNamed(tt, app.T("home.more_actions")) {
			b := a.Bounds
			if b.X >= cardRect.X && b.X+b.W <= cardRect.X+cardRect.W+1 && b.Y >= cardRect.Y && b.Y+b.H <= cardRect.Y+cardRect.H+1 {
				moreRect = b
				found = true
			}
		}
		if !found {
			t.Fatalf("More button not found inside ALPHA card %+v; all=%v", cardRect, parityAccessAllNamed(tt, app.T("home.more_actions")))
		}
		tt.ClickAt(moreRect.Center())
		tt.Frame()
	}

	// 1. Menu bar pin toggles and persists to disk (and restores from disk).
	openMore()
	if !slices.Contains(tt.Menu(), "Show in Menu Bar") {
		t.Fatalf("More menu missing Show in Menu Bar: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Show in Menu Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !slices.Contains(pins.IDs(), m.ID) {
		t.Fatalf("pin toggle on did not update pins.IDs: %v", pins.IDs())
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "menubar-machines.json"))
	if err != nil || !strings.Contains(string(raw), m.ID.String()) {
		t.Fatalf("pins file not persisted: err=%v raw=%s", err, raw)
	}
	reloaded, err := app.InstallMenuBarPins(dataDir)
	if err != nil || !slices.Contains(reloaded.IDs(), m.ID) {
		t.Fatalf("reloaded pins from disk = %v, err=%v", reloaded, err)
	}

	openMore()
	if err := tt.ChooseMenuItem("Show in Menu Bar"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if slices.Contains(app.MenuBarPins().IDs(), m.ID) {
		t.Fatalf("pin toggle off did not remove pin: %v", app.MenuBarPins().IDs())
	}

	// 2. Duplicate confirm modal: Cancel is a no-op, Duplicate creates "<name> copy".
	openMore()
	if err := tt.ChooseMenuItem(app.T(i18n.KeyCommonDuplicate)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText(app.Tf("home.parity.duplicate_title", m.Name)) {
		t.Fatalf("duplicate confirm title missing: %v", tt.Texts())
	}
	if err := tt.Click(app.T(i18n.KeyCommonCancel)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 1 {
		t.Fatal("Cancel on Duplicate must not create a machine")
	}

	openMore()
	if err := tt.ChooseMenuItem(app.T(i18n.KeyCommonDuplicate)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(app.T(i18n.KeyCommonDuplicate)); err != nil {
		t.Fatalf("Click modal Duplicate: %v", err)
	}
	tt.Frame()
	if got := len(app.Machines.Peek()); got != 2 {
		t.Fatalf("Duplicate confirm produced %d machines, want 2", got)
	}
	foundCopy := false
	for _, mm := range app.Machines.Peek() {
		if mm.ID != m.ID && mm.Name == "alpha copy" {
			foundCopy = true
		}
	}
	if !foundCopy {
		t.Fatalf("duplicated machine name not 'alpha copy': %+v", app.Machines.Peek())
	}

	// 3. Forget Host Key confirm modal: Cancel preserves known_hosts; Forget deletes from vault.
	openMore()
	if err := tt.ChooseMenuItem("Forget Host Key…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText(app.Tf("home.parity.forget_title", m.Name)) {
		t.Fatalf("forget host key title missing: %v", tt.Texts())
	}
	if err := tt.Click(app.T(i18n.KeyCommonCancel)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(vs.KnownHosts()) != 1 {
		t.Fatal("Cancel on Forget Host Key must not delete known host")
	}

	openMore()
	if err := tt.ChooseMenuItem("Forget Host Key…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(app.T("home.parity.forget_action")); err != nil {
		t.Fatalf("Click modal Forget: %v", err)
	}
	tt.Frame()
	if len(vs.KnownHosts()) != 0 {
		t.Fatalf("Forget Host Key confirm did not delete known host: %v", vs.KnownHosts())
	}
	parityCleanReactivity(t, tt)
}

func TestParityHomeNoMatchAndEmptyDesktopCards(t *testing.T) {
	app, _ := parityTestApp(t)
	for _, n := range []string{"alpha", "beta"} {
		if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: n, RemoteAddress: "10.4.0.1", RemotePort: "22", Group: "Edge"}); err != nil {
			t.Fatal(err)
		}
	}

	tt := parityRenderHome(app, 1280, 800, false)
	defer tt.Close()

	if err := tt.Click("Edge"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	var searchBox ui.Rect
	searchFound := false
	for _, a := range tt.AccessAll() {
		if a.Search && a.Bounds.W > 0 {
			searchBox = a.Bounds
			searchFound = true
		}
	}
	if !searchFound {
		t.Fatal("toolbar search field not found via accessibility Search flag")
	}
	tt.ClickAt(searchBox.Center())
	tt.Type("zzz")
	tt.Frame()
	tt.Frame()

	wantNoMatch := app.Tf("home.parity.no_match_group", "Edge", "zzz")
	if !tt.HasExactText(wantNoMatch) {
		t.Fatalf("group no-match text %q missing: %v", wantNoMatch, tt.Texts())
	}
	if tt.HasText(app.T(i18n.KeyCommonResetFilters)) || tt.HasText("Reset Filters") {
		t.Fatal("Tamio desktop no-match card must not render Reset Filters")
	}
	if slices.Contains(tt.Texts(), app.T(i18n.KeyHomeNoMatchingDesc)) {
		t.Fatal("Tamio desktop no-match card must not render description text")
	}
	parityCleanReactivity(t, tt)
	tt.Close()

	// Empty store: 240pt card with message and working primary button below toolbar.
	appEmpty, _ := parityTestApp(t)
	et := parityRenderHome(appEmpty, 1280, 800, false)
	defer et.Close()
	if !et.HasExactText(appEmpty.T("home.parity.empty_message")) {
		t.Fatalf("desktop empty card missing message: %v", et.Texts())
	}
	clickedCardButton := false
	for _, a := range et.AccessAll() {
		if a.Name == appEmpty.T(i18n.KeyHomeNewServer) && a.Bounds.W > 0 && a.Bounds.Y > 100 {
			et.ClickAt(a.Bounds.Center())
			et.Frame()
			clickedCardButton = true
			break
		}
	}
	if !clickedCardButton {
		t.Fatalf("empty card primary button %q not found below toolbar: %+v", appEmpty.T(i18n.KeyHomeNewServer), et.AccessAll())
	}
	if appEmpty.EditorTarget.Peek() == nil {
		t.Fatal("empty card New Server button did not open server editor")
	}
	appEmpty.CloseServerEditor()
	et.Frame()
	if appEmpty.EditorTarget.Peek() != nil {
		t.Fatal("CloseServerEditor failed")
	}
	parityCleanReactivity(t, et)
}
