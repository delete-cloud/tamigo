package servers

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func mountServersWithTheme(app *state.AppState, dark bool) func() {
	return func() {
		app.SetPostFn(ui.Current().Post)
		th := theme.Light()
		if dark {
			th = theme.Dark()
		}
		ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.ZStack().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Page(app)
				EditorHost(app)
			})
		})
	}
}

func assertNoBrandOrSecretLeak(t *testing.T, tt *ui.Tester, extraSecrets ...string) {
	t.Helper()
	for _, txt := range tt.Texts() {
		low := strings.ToLower(txt)
		if strings.Contains(low, "tamio") {
			t.Fatalf("brand leak %q in texts", txt)
		}
		for _, marker := range []string{"DEMO_SECRET", "PRIVATE KEY", "secret-password"} {
			if strings.Contains(txt, marker) {
				t.Fatalf("secret marker %q leaked in text %q", marker, txt)
			}
		}
		for _, sec := range extraSecrets {
			if sec != "" && strings.Contains(txt, sec) {
				t.Fatalf("secret value leaked in text %q", txt)
			}
		}
	}
}

func TestServersParityToolbarAndResponsiveColumns(t *testing.T) {
	app := newTestApp(t)
	privPEM, pubAuth, err := app.GenerateEd25519Key("ops@test")
	if err != nil {
		t.Fatal(err)
	}
	ident := domain.Identity{ID: uuid.New(), Username: "ops", PrivateKey: privPEM, PublicKey: pubAuth}
	ident.SetName("Ops Key")
	if err := app.SaveIdentity(ident); err != nil {
		t.Fatal(err)
	}
	sid := ident.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               "alpha",
		RemoteAddress:      "203.0.113.10",
		RemotePort:         "22",
		AssociatedIdentity: &sid,
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTesterWith(mountServersWithTheme(app, true), 1280, 820, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m.ID: {
			Processor:  domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 42}},
			Memory:     domain.MemoryInfo{MemTotal: 1000, PhyUsed: 780},
			FileSystem: domain.FileSystemInfo{Mounts: []domain.FileSystemMount{{MountPoint: "/", Percent: 91}}},
		},
	})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	for _, s := range []string{"New", "New Server", "Import SSH Config", "Hide Details", "Open Terminals…"} {
		if !tt.HasText(s) {
			t.Fatalf("toolbar missing %q: %v", s, tt.Texts())
		}
	}
	if err := tt.Click("New Server"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasExactText("New Server") {
		t.Fatalf("editor did not open from New Server: %v", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()

	hasAll := func(labels ...string) bool {
		for _, l := range labels {
			if !tt.HasExactText(l) {
				return false
			}
		}
		return true
	}
	hasNone := func(labels ...string) bool {
		for _, l := range labels {
			if tt.HasExactText(l) {
				return false
			}
		}
		return true
	}

	// Sidebar open at 1280: w = 984 -> CPU/Mem/Disk/Net visible; Identity & Last used hidden.
	if !hasAll("Name", "Address", "CPU", "Mem", "Disk", "Net ↑ ↓") || !hasNone("Identity", "Last used") {
		t.Fatalf("1280 sidebar-open columns wrong: %v", tt.Texts())
	}
	if !hasAll("42%", "78%", "91%") {
		t.Fatalf("metrics cells missing: %v", tt.Texts())
	}
	if tt.HasExactText("Actions") || tt.HasExactText("Select All Servers") {
		t.Fatal("old Actions header or Select All Servers checkbox present")
	}
	if _, ok := tt.Find("Select All Servers"); ok {
		t.Fatal("Select All Servers still findable")
	}

	// Sidebar collapsed at 1280: w = 1216 -> all columns visible.
	app.SidebarCollapsed.Set(true)
	tt.Frame()
	if !hasAll("CPU", "Mem", "Disk", "Net ↑ ↓", "Identity", "Last used") {
		t.Fatalf("1280 sidebar-collapsed should show Identity and Last used: %v", tt.Texts())
	}

	// 960 wide, sidebar collapsed: w = 896 -> room 112 after Disk; Net(150)/Identity(130)
	// skipped without decrementing room so Last used(110) still fits (native greedy fits).
	tt.Resize(960, 820)
	tt.Frame()
	if !hasAll("CPU", "Mem", "Disk", "Last used") || !hasNone("Net ↑ ↓", "Identity") {
		t.Fatalf("960 columns wrong: %v", tt.Texts())
	}

	// 740 wide (> 720 CompactBreakpoint -> desktop table), w = 676 -> only CPU visible.
	tt.Resize(740, 820)
	tt.Frame()
	if !hasAll("CPU") || !hasNone("Mem", "Disk", "Net ↑ ↓", "Identity", "Last used") {
		t.Fatalf("740 columns wrong: %v", tt.Texts())
	}

	tt.Resize(1280, 820)
	tt.Frame()
	assertHealthy(t, tt)
}

func TestServersParityDoubleClickAndSingleMenu(t *testing.T) {
	app := newTestApp(t)
	mAlpha := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "10.0.0.1", RemotePort: "22"}
	mBeta := domain.Machine{ID: uuid.New(), Name: "beta", RemoteAddress: "10.0.0.2", RemotePort: "22"}
	if err := app.SaveMachine(mAlpha); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveMachine(mBeta); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTesterWith(mountServersWithTheme(app, true), 1280, 820, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	r, ok := tt.Find("alpha")
	if !ok {
		t.Fatalf("alpha row not found: %v", tt.Texts())
	}
	tt.ClickCount(r.Center(), 2)
	tt.Frame()
	reqs := app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != mAlpha.ID {
		t.Fatalf("double-click terminal requests = %+v, want 1 for alpha", reqs)
	}

	wantSingleMenu := []string{
		"Open Terminal", "Open Files", "Open Monitor", "New Terminal", "-",
		"Edit…", "Duplicate", "Copy Address", "Copy SSH Command", "Forget Host Key…", "-", "Delete…",
	}
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	gotMenu := tt.Menu()
	if !slices.Equal(gotMenu, wantSingleMenu) {
		t.Fatalf("single menu = %v (%s), want %v", gotMenu, strings.Join(gotMenu, "|"), wantSingleMenu)
	}
	if slices.Contains(gotMenu, "Open SFTP") || slices.Contains(gotMenu, "Edit Server…") {
		t.Fatalf("legacy menu labels still present: %v", gotMenu)
	}
	tt.CloseMenu()
	tt.Frame()

	// Open Files from context menu.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Open Files"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("Open Files route = %v, want RouteFiles", app.ActiveRoute.Peek())
	}
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != mAlpha.ID {
		t.Fatalf("Open Files SFTP requests = %+v, want 1 for alpha", sftpReqs)
	}
	app.Navigate(state.RouteServers)
	tt.Frame()

	// Copy Address copies bare address.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Copy Address"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "10.0.0.1" {
		t.Fatalf("Copy Address clipboard = %q, want 10.0.0.1", got)
	}

	// Menu Open Terminal (reuse), row Terminal button, and menu New Terminal each enqueue 1 request.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Open Terminal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	reqs = app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != mAlpha.ID {
		t.Fatalf("menu Open Terminal requests = %d, want 1", len(reqs))
	}

	if err := tt.Click("Terminal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	reqs = app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != mAlpha.ID {
		t.Fatalf("row Terminal button requests = %d, want 1", len(reqs))
	}

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("New Terminal"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	reqs = app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != mAlpha.ID {
		t.Fatalf("menu New Terminal requests = %d, want 1", len(reqs))
	}

	// Monitor row action posts RouteMonitor and adds an open monitor ID.
	if err := tt.Click("Monitor"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteMonitor || !slices.Contains(app.OpenMonitorIDs.Peek(), mAlpha.ID) {
		t.Fatalf("Monitor button did not open monitor route/ID: route=%v ids=%v", app.ActiveRoute.Peek(), app.OpenMonitorIDs.Peek())
	}

	// Menu Bar pins section appears only once pins are installed and machine is eligible.
	pins, err := app.InstallMenuBarPins(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	privPEM, pubAuth, err := app.GenerateEd25519Key("ops@test")
	if err != nil {
		t.Fatal(err)
	}
	ident := domain.Identity{ID: uuid.New(), Username: "ops", PrivateKey: privPEM, PublicKey: pubAuth}
	if err := app.SaveIdentity(ident); err != nil {
		t.Fatal(err)
	}
	sid := ident.ID.String()
	mAlpha.AssociatedIdentity = &sid
	if err := app.SaveMachine(mAlpha); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	pinnedMenu := tt.Menu()
	if len(pinnedMenu) != 13 || pinnedMenu[3] != "New Terminal" || pinnedMenu[4] != "Show in Menu Bar" || pinnedMenu[5] != "-" {
		t.Fatalf("pinned menu wrong: %v", pinnedMenu)
	}
	if err := tt.ChooseMenuItem("Show in Menu Bar"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(pins.IDs(), mAlpha.ID) {
		t.Fatalf("expected alpha pinned in menu bar, got %v", pins.IDs())
	}
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Show in Menu Bar"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(pins.IDs(), mAlpha.ID) {
		t.Fatalf("expected alpha unpinned after second toggle, got %v", pins.IDs())
	}
	assertHealthy(t, tt)
}

func TestServersParityMultiMenuAndConfirmDialogs(t *testing.T) {
	app := newTestApp(t)
	mAlpha := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "alpha.test", RemotePort: "22"}
	mBeta := domain.Machine{ID: uuid.New(), Name: "beta", RemoteAddress: "beta.test", RemotePort: "22"}
	mGamma := domain.Machine{ID: uuid.New(), Name: "gamma", RemoteAddress: "gamma.test", RemotePort: "22"}
	for _, m := range []domain.Machine{mAlpha, mBeta, mGamma} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTesterWith(mountServersWithTheme(app, false), 1280, 820, ui.TesterOptions{Dark: false})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	// No groups -> group tabs hidden ("All" Leading tab absent).
	if tt.HasExactText("All") {
		t.Fatalf("unexpected All group tab for ungrouped servers: %v", tt.Texts())
	}

	clickMod := func(label string, mods ui.Modifiers) {
		t.Helper()
		tt.HoldModifiers(mods)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.HoldModifiers(0)
		tt.Frame()
	}

	clickMod("alpha", 0)
	clickMod("beta", ui.Cmd)
	if !tt.HasText("2 selected") {
		t.Fatalf("expected '2 selected' batch bar: %v", tt.Texts())
	}
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	wantMulti := []string{"Open Terminal (2)", "Copy Addresses (2)", "-", "Delete 2 Servers…", "-", "Deselect All"}
	if got := tt.Menu(); !slices.Equal(got, wantMulti) {
		t.Fatalf("multi menu = %v, want %v", got, wantMulti)
	}
	if err := tt.ChooseMenuItem("Copy Addresses (2)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	lines := strings.Split(tt.Clipboard(), "\n")
	slices.Sort(lines)
	if !slices.Equal(lines, []string{"alpha.test", "beta.test"}) {
		t.Fatalf("copied addresses = %q, want [alpha.test beta.test]", tt.Clipboard())
	}
	if !tt.HasText("2 selected") {
		t.Fatal("Copy Addresses must preserve multi-selection")
	}

	// Batch delete from multi menu opens inline Confirm Delete strip; Cancel dismisses without deleting.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Delete 2 Servers…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("Confirm Delete") {
		t.Fatalf("expected inline Confirm Delete strip: %v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasExactText("Confirm Delete") || len(app.Machines.Peek()) != 3 {
		t.Fatal("Cancel must dismiss inline strip without deleting servers")
	}

	// Deselect All from multi menu clears batch bar.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Deselect All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("2 selected") {
		t.Fatal("Deselect All did not clear selection")
	}

	// Duplicate confirm modal.
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Duplicate"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasExactText("Duplicate alpha?") {
		t.Fatalf("expected Duplicate alpha? title: %v", tt.Texts())
	}
	if len(app.Machines.Peek()) != 3 {
		t.Fatal("Duplicate must not run before confirmation")
	}
	if err := tt.Click("Duplicate"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	all := app.Machines.Peek()
	if len(all) != 4 {
		t.Fatalf("machine count after Duplicate = %d, want 4", len(all))
	}
	foundCopy := false
	for _, m := range all {
		if m.Name == "alpha Copy" {
			foundCopy = true
		}
	}
	if !foundCopy {
		t.Fatalf("alpha Copy machine missing after Duplicate: %+v", all)
	}

	// Forget Host Key confirm modal.
	if err := app.TrustHostKey(mAlpha.RemoteAddress, 22, "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey"); err != nil {
		t.Fatal(err)
	}
	if err := tt.RightClick("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Forget Host Key…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("Forget the host key of alpha?") || !tt.HasText("The key the server presents on the next connection") {
		t.Fatalf("forget host key modal text missing: %v", tt.Texts())
	}
	if len(app.Machines.Peek()) != 4 {
		t.Fatal("Forget Host Key must never delete the machine")
	}
	if err := tt.Click("Forget"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	removed, err := app.ForgetKnownHostForMachine(mAlpha)
	if err != nil || removed {
		t.Fatalf("expected host key already forgotten, got removed=%v err=%v", removed, err)
	}
	assertHealthy(t, tt)
}

func TestServersParityRedactionMenuBannerAndDialogs(t *testing.T) {
	app := newTestApp(t)
	privPEM, pubAuth, err := app.GenerateEd25519Key("ops@test")
	if err != nil {
		t.Fatal(err)
	}
	ident := domain.Identity{ID: uuid.New(), Username: "ops", PrivateKey: privPEM, PublicKey: pubAuth}
	ident.SetName("Ops Key")
	if err := app.SaveIdentity(ident); err != nil {
		t.Fatal(err)
	}
	sid := ident.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               "secret-host",
		RemoteAddress:      "203.0.113.99",
		RemotePort:         "22",
		AssociatedIdentity: &sid,
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	// Collapse sidebar so the Identity column is visible at 1280 width.
	app.SidebarCollapsed.Set(true)
	tt := ui.NewTesterWith(mountServersWithTheme(app, true), 1280, 820, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	if !tt.HasExactText("Ops Key") {
		t.Fatalf("expected Identity column to show Ops Key before redaction: %v", tt.Texts())
	}

	if err := tt.Click("Hide Details"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Menu(); !slices.Equal(got, []string{"Show All Details", "Hide Addresses", "Hide Names & Addresses"}) {
		t.Fatalf("redaction menu = %v", got)
	}
	if err := tt.ChooseMenuItem("Hide Addresses"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Screen-sharing mode: server details are hidden.") || !tt.HasText("Show Details") {
		t.Fatalf("redaction banner missing: %v", tt.Texts())
	}
	if tt.HasText("203.0.113.99") || !tt.HasText(redactedText) || !tt.HasText("secret-host") {
		t.Fatalf("RedactedSensitive visibility wrong: %v", tt.Texts())
	}
	if tt.HasText("Ops Key") {
		t.Fatal("Identity cell must be redacted when redaction != None")
	}

	// Full redaction masks name, address, and identity.
	if err := tt.Click("Hide Details"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Hide Names & Addresses"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("secret-host") || tt.HasText("203.0.113.99") || tt.HasText("Ops Key") {
		t.Fatalf("RedactedAll leaked fields: %v", tt.Texts())
	}

	// Delete confirmation under RedactedAll must not leak original name or address.
	if err := tt.RightClick(redactedText); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("Delete…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasExactText("Delete ••••••?") {
		t.Fatalf("expected redacted delete title, got: %v", tt.Texts())
	}
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "secret-host") || strings.Contains(joined, "203.0.113.99") {
		t.Fatalf("redacted delete dialog leaked secret host/address: %q", joined)
	}
	if len(app.Machines.Peek()) != 1 {
		t.Fatal("opening delete dialog deleted server")
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Show Details restores everything.
	if err := tt.Click("Show Details"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("secret-host") || !tt.HasText("203.0.113.99") || tt.HasText("Screen-sharing mode: server details are hidden.") {
		t.Fatalf("Show Details did not restore list: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	assertHealthy(t, tt)
}

func TestServersParityEditorGeometryAdvancedAndPasswordEye(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTesterWith(mountServersWithTheme(app, false), 1280, 820, ui.TesterOptions{Dark: false})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	OpenEditor(app, nil)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	r, ok := tt.Find("Address")
	if !ok {
		t.Fatalf("Address input not found: %v", tt.Texts())
	}
	if math.Abs(float64(r.W-500)) > 1.5 || math.Abs(float64(r.H-38)) > 1 {
		t.Fatalf("Address input rect = %+v, want W≈500 H≈38", r)
	}
	if r.X < 0 || r.X+r.W > 1280 {
		t.Fatalf("Address input outside window: %+v", r)
	}
	closeR, ok := tt.Find("Close")
	if !ok {
		t.Fatal("Close button not found")
	}
	saveR, ok := tt.Find("Save")
	if !ok {
		t.Fatal("Save button not found")
	}
	if saveR.Y+saveR.H-closeR.Y > 740 {
		t.Fatalf("editor card taller than 740: close=%+v save=%+v", closeR, saveR)
	}
	lastBannerLabel := app.TPeek(i18n.KeyServersLastBanner)
	if tt.HasExactText(lastBannerLabel) {
		t.Fatalf("Last banner label must be hidden on new server: %v", tt.Texts())
	}

	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("SFTP start folder") || !tt.HasText("%h is the address") || !tt.HasText("%p") {
		t.Fatalf("Advanced labels/notes missing %%h/%%p: %v", tt.Texts())
	}
	if strings.Contains(strings.Join(tt.Texts(), "\n"), "%!") {
		t.Fatalf("format verb leak in Advanced notes: %v", tt.Texts())
	}
	if tt.HasExactText(lastBannerLabel) {
		t.Fatal("Last banner must stay hidden for new server even with Advanced open")
	}
	saveR, _ = tt.Find("Save")
	if saveR.Y+saveR.H-closeR.Y > 740 || saveR.Y+saveR.H > 820 {
		t.Fatalf("editor exceeds max height after Advanced: %+v", saveR)
	}

	// Segments: SSH key (default), None, Agent, Password.
	if err := tt.Click("SSH key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("Key") || tt.HasExactText("Key / Identity") {
		t.Fatalf("Key row label wrong: %v", tt.Texts())
	}
	if err := tt.Click("None"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Tailscale SSH") || strings.Contains(strings.Join(tt.Texts(), "\n"), "%s") {
		t.Fatalf("None note formatting wrong: %v", tt.Texts())
	}
	if err := tt.Click("Agent"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("System agent (SSH_AUTH_SOCK)") {
		t.Fatalf("Agent preset picker missing: %v", tt.Texts())
	}
	if err := tt.Click("Password"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	if err := tt.Focus("Server password"); err != nil {
		t.Fatal(err)
	}
	info, ok := tt.AccessNamed("Server password")
	if !ok || !info.Password {
		t.Fatal("expected masked password field initially")
	}
	if info.Placeholder != "Required" {
		t.Fatalf("password placeholder = %q, want Required", info.Placeholder)
	}
	const secret = "pw-super-secret-xyz"
	tt.Type(secret)
	tt.Frame()
	assertNoBrandOrSecretLeak(t, tt, secret)

	if err := tt.Click("Show Password"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	info, ok = tt.AccessNamed("Server password")
	if !ok || info.Password {
		t.Fatal("Show Password should unmask field")
	}
	assertNoBrandOrSecretLeak(t, tt, secret)

	if err := tt.Click("Hide Password"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	info, ok = tt.AccessNamed("Server password")
	if !ok || !info.Password {
		t.Fatal("Hide Password should mask field again")
	}

	// Save server with password -> reopen editor and verify stored-password state.
	if err := tt.Focus("Address"); err != nil {
		t.Fatal(err)
	}
	tt.Type("198.51.100.77")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	machines := app.Machines.Peek()
	if len(machines) != 1 {
		t.Fatalf("expected 1 saved machine, got %d (%v)", len(machines), tt.Texts())
	}
	mid := machines[0].ID
	OpenEditor(app, &mid)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if !tt.HasText("Password stored (leave blank to keep)") || !tt.HasText("Kept with this server only.") {
		t.Fatalf("stored password texts missing: %v", tt.Texts())
	}
	info, ok = tt.AccessNamed("Server password")
	if !ok || !info.Password {
		t.Fatal("reopened password field must start masked")
	}
	if err := tt.Click("Advanced"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText(lastBannerLabel) || !tt.HasExactText(app.TPeek(i18n.KeyCommonNone)) {
		t.Fatalf("Last banner row / None fallback missing on existing server: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt, secret)

	if err := tt.Click("Close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	assertNoBrandOrSecretLeak(t, tt, secret)
	assertHealthy(t, tt)
}

func TestServersParityImportSheet680x540AndButtons(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	sshDir := filepath.Join(tmpHome, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte("Host home-web\n  HostName 203.0.113.50\n  User admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	app := newTestApp(t)
	tt := ui.NewTesterWith(mountServersWithTheme(app, false), 1280, 820, ui.TesterOptions{Dark: false})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	if err := tt.Click("Import SSH Config"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	if !tt.HasExactText("Import from SSH Config") || !tt.HasExactText("No changes until confirmed") {
		t.Fatalf("import header/footer text wrong: %v", tt.Texts())
	}
	if !tt.HasText("Discover existing OpenSSH hosts and choose what to import.") {
		t.Fatalf("import lead text missing: %v", tt.Texts())
	}
	if !tt.HasText("Use ~/.ssh/config") || !tt.HasText("Preview") {
		t.Fatalf("import buttons missing: %v", tt.Texts())
	}
	for _, old := range []string{"Load ~/.ssh/config", "Preview Hosts", "Choose another config file…"} {
		if tt.HasText(old) {
			t.Fatalf("old import label %q still shown", old)
		}
	}

	ta, ok := tt.Find("SSH Config")
	if !ok {
		t.Fatalf("SSH Config TextArea not found: %v", tt.Texts())
	}
	if math.Abs(float64(ta.W-640)) > 1.5 {
		t.Fatalf("SSH Config TextArea width = %.2f, want ~640", ta.W)
	}
	if math.Abs(float64(ta.X-20-300)) > 1.5 || math.Abs(float64(ta.X+ta.W+20-980)) > 1.5 {
		t.Fatalf("import card horizontal bounds = (%.2f, %.2f), want (300, 980)", ta.X-20, ta.X+ta.W+20)
	}
	h, ok := tt.Find("Import from SSH Config")
	if !ok {
		t.Fatal("import header rect not found")
	}
	f, ok := tt.Find("No changes until confirmed")
	if !ok {
		t.Fatal("import footer note rect not found")
	}
	t.Logf("import header-to-footer Y distance = %.2f (panel 540)", f.Y-h.Y)
	if f.Y-h.Y < 460 || f.Y-h.Y > 525 {
		t.Fatalf("import header-to-footer Y distance = %.2f, want 460..525", f.Y-h.Y)
	}
	if h.X < 24 || h.X+680 > 1280-24 {
		t.Fatalf("import header X out of centered bounds: %+v", h)
	}

	// Load ~/.ssh/config -> preview parsed immediately.
	if err := tt.Click("Use ~/.ssh/config"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("home-web") || !tt.HasExactText("Ready") || !tt.HasText("Parsed 1 host(s) · 1 selected") {
		t.Fatalf("Use ~/.ssh/config preview wrong: %v", tt.Texts())
	}

	// Pre-save matching server so next load marks Already exists.
	if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: "home-web", RemoteAddress: "203.0.113.50", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Use ~/.ssh/config"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Already exists") {
		t.Fatalf("expected Already exists status for existing host: %v", tt.Texts())
	}

	// Paste multi-host config (with ProxyCommand) via Focus + Cmd+A + Type.
	pasted := "Host jump-box\n  HostName 203.0.113.60\n  ProxyCommand ssh -W %h:%p bastion\n\nHost web-two\n  HostName 203.0.113.61\n"
	if err := tt.Focus("SSH Config"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Command("selectAll")
	tt.Type(pasted)
	tt.Frame()
	if err := tt.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Parsed 2 host(s) · 2 selected") {
		t.Fatalf("Preview did not parse 2 pasted hosts: %v", tt.Texts())
	}

	// Scroll until ProxyCommand consent checkbox is clickable, then consent.
	clickedConsent := false
	for i := 0; i < 10 && !clickedConsent; i++ {
		if err := tt.Click("Allow this command when connecting"); err == nil {
			clickedConsent = true
			break
		}
		pv, ok := tt.Find("Preview")
		if ok {
			tt.Scroll(pv.Center(), 0, 180)
		}
	}
	if !clickedConsent {
		t.Fatalf("could not click ProxyCommand consent checkbox: %v", tt.Texts())
	}
	tt.Frame()

	if err := tt.Click("Import Selected"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	machines := app.Machines.Peek()
	if len(machines) != 3 {
		t.Fatalf("expected 3 machines after import (1 pre-existing + 2 imported), got %d: %v", len(machines), tt.Texts())
	}
	if tt.HasText("Discover existing OpenSSH hosts") || tt.HasExactText("Import from SSH Config") {
		t.Fatalf("import sheet did not close after Import Selected: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	assertHealthy(t, tt)
}

func TestServersParityZhCNAndBrandingNoTamio(t *testing.T) {
	app := newTestApp(t)
	app.Locale.Set(i18n.LocaleZHCN)
	if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "203.0.113.10", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTesterWith(mountServersWithTheme(app, false), 1280, 820, ui.TesterOptions{Dark: false})
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	checkZhToolbar := func(stage string) {
		t.Helper()
		for _, s := range []string{"导入 SSH 配置", "新建服务器", "新建"} {
			if !slices.Contains(tt.Texts(), s) {
				t.Fatalf("[%s] missing exact text %q in %v", stage, s, tt.Texts())
			}
		}
		if !tt.HasText("隐藏详情") {
			t.Fatalf("[%s] missing 隐藏详情 label: %v", stage, tt.Texts())
		}
		for _, hdr := range []string{"名称", "地址", "网络 ↑ ↓", "内存", "磁盘"} {
			if !tt.HasExactText(hdr) {
				t.Fatalf("[%s] missing ZH header %q: %v", stage, hdr, tt.Texts())
			}
		}
		assertNoBrandOrSecretLeak(t, tt)
	}

	checkZhToolbar("initial zh-CN")

	// Open editor -> Advanced -> SSH key segment -> Key label -> Close.
	if err := tt.Click("新建服务器"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("新建服务器") {
		t.Fatalf("ZH editor title missing: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	if err := tt.Click("高级设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("SFTP 起始目录") {
		t.Fatalf("ZH SFTP start folder label missing: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	if err := tt.Click("SSH 密钥"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("密钥") {
		t.Fatalf("ZH Key row label missing: %v", tt.Texts())
	}
	if err := tt.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	// Open import -> ZH title/lead -> Cancel.
	if err := tt.Click("导入 SSH 配置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("从 SSH 配置导入") || !tt.HasText("发现已有的 OpenSSH 主机") {
		t.Fatalf("ZH import sheet text missing: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	if err := tt.Click(app.TPeek(i18n.KeyCommonCancel)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	// Switch locale after mount -> toolbar updates reactively.
	app.Locale.Set(i18n.LocaleEN)
	tt.Frame()
	if !tt.HasExactText("Name") || !tt.HasExactText("Net ↑ ↓") || !slices.Contains(tt.Texts(), "Import SSH Config") {
		t.Fatalf("locale switch to EN after mount not reactive: %v", tt.Texts())
	}
	assertNoBrandOrSecretLeak(t, tt)
	app.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	checkZhToolbar("switched back to zh-CN after mount")

	assertHealthy(t, tt)
}

// TestServersParityCaptureShots is env-gated so normal `go test` never writes files.
func TestServersParityCaptureShots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("TAMIO_PARITY_SHOT_DIR"))
	if dir == "" {
		t.Skip("TAMIO_PARITY_SHOT_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	save := func(t *testing.T, tt *ui.Tester, names ...string) {
		t.Helper()
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		if img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 820 {
			t.Fatalf("shot size = %dx%d, want 1280x820", img.Bounds().Dx(), img.Bounds().Dy())
		}
		assertNoBrandOrSecretLeak(t, tt)
		for _, name := range names {
			p := filepath.Join(dir, name)
			f, err := os.Create(p)
			if err != nil {
				t.Fatalf("create %s: %v", p, err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatalf("encode %s: %v", p, err)
			}
			_ = f.Close()
		}
	}

	seedFive := func(t *testing.T, app *state.AppState) uuid.UUID {
		t.Helper()
		privPEM, pubAuth, err := app.GenerateEd25519Key("deploy@example.com")
		if err != nil {
			t.Fatal(err)
		}
		ident := domain.Identity{ID: uuid.New(), Username: "deploy", PrivateKey: privPEM, PublicKey: pubAuth}
		ident.SetName("Ops Key")
		if err := app.SaveIdentity(ident); err != nil {
			t.Fatal(err)
		}
		sid := ident.ID.String()
		specs := []struct {
			name, addr string
		}{
			{"web-01", "203.0.113.10"},
			{"web-02", "203.0.113.11"},
			{"db-primary", "198.51.100.20"},
			{"build-runner", "ci.example.com"},
			{"homelab-pi", "10.2.2.50"},
		}
		var web01 uuid.UUID
		for _, sp := range specs {
			m := domain.Machine{ID: uuid.New(), Name: sp.name, RemoteAddress: sp.addr, RemotePort: "22"}
			if sp.name == "web-01" {
				web01 = m.ID
				m.AssociatedIdentity = &sid
			}
			if err := app.SaveMachine(m); err != nil {
				t.Fatal(err)
			}
		}
		app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
			web01: {
				Processor:  domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 42}},
				Memory:     domain.MemoryInfo{MemTotal: 1000, PhyUsed: 780},
				FileSystem: domain.FileSystemInfo{Mounts: []domain.FileSystemMount{{MountPoint: "/", Percent: 91}}},
			},
		})
		return web01
	}

	type combo struct {
		loc  i18n.Locale
		ltag string
		dark bool
		dtag string
	}
	combos := []combo{
		{i18n.LocaleEN, "en", false, "light"},
		{i18n.LocaleEN, "en", true, "dark"},
		{i18n.LocaleZHCN, "zh-CN", false, "light"},
		{i18n.LocaleZHCN, "zh-CN", true, "dark"},
	}

	for _, cb := range combos {
		base := "servers-" + cb.ltag + "-" + cb.dtag + ".png"
		redBase := "servers-redacted-" + cb.ltag + "-" + cb.dtag + ".png"
		newBase := "editor-new-" + cb.ltag + "-" + cb.dtag + ".png"
		editBase := "editor-edit-" + cb.ltag + "-" + cb.dtag + ".png"
		editAdvBase := "editor-edit-advanced-" + cb.ltag + "-" + cb.dtag + ".png"
		impBase := "import-sheet-" + cb.ltag + "-" + cb.dtag + ".png"

		t.Run("list-"+cb.ltag+"-"+cb.dtag, func(t *testing.T) {
			app := newTestApp(t)
			seedFive(t, app)
			app.Locale.Set(cb.loc)
			tt := ui.NewTesterWith(mountServersWithTheme(app, cb.dark), 1280, 820, ui.TesterOptions{Dark: cb.dark})
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(cb.dark)
			tt.SetSystemMenus(true)
			tt.Frame()

			names := []string{base}
			if cb.loc == i18n.LocaleEN {
				names = append(names, "servers-"+cb.dtag+".png")
			}
			save(t, tt, names...)

			if err := tt.Click(app.TPeek("servers.parity.redactMenuLabel")); err != nil {
				t.Fatal(err)
			}
			if err := tt.ChooseMenuItem(app.TPeek("servers.parity.redactHideNamesAddresses")); err != nil {
				t.Fatal(err)
			}
			save(t, tt, redBase)
			assertHealthy(t, tt)
		})

		t.Run("editor-new-"+cb.ltag+"-"+cb.dtag, func(t *testing.T) {
			app := newTestApp(t)
			seedFive(t, app)
			app.Locale.Set(cb.loc)
			tt := ui.NewTesterWith(mountServersWithTheme(app, cb.dark), 1280, 820, ui.TesterOptions{Dark: cb.dark})
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(cb.dark)
			tt.SetSystemMenus(true)
			tt.Frame()
			OpenEditor(app, nil)
			save(t, tt, newBase)
			assertHealthy(t, tt)
		})

		t.Run("editor-edit-"+cb.ltag+"-"+cb.dtag, func(t *testing.T) {
			app := newTestApp(t)
			web01 := seedFive(t, app)
			app.Locale.Set(cb.loc)
			tt := ui.NewTesterWith(mountServersWithTheme(app, cb.dark), 1280, 820, ui.TesterOptions{Dark: cb.dark})
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(cb.dark)
			tt.SetSystemMenus(true)
			tt.Frame()
			OpenEditor(app, &web01)
			save(t, tt, editBase)
			if err := tt.Click(app.TPeek(i18n.KeyServersSecAdvanced)); err != nil {
				t.Fatal(err)
			}
			save(t, tt, editAdvBase)
			assertHealthy(t, tt)
		})

		t.Run("import-"+cb.ltag+"-"+cb.dtag, func(t *testing.T) {
			app := newTestApp(t)
			seedFive(t, app)
			app.Locale.Set(cb.loc)
			tt := ui.NewTesterWith(mountServersWithTheme(app, cb.dark), 1280, 820, ui.TesterOptions{Dark: cb.dark})
			defer tt.Close()
			tt.SetScale(1)
			tt.SetDark(cb.dark)
			tt.SetSystemMenus(true)
			tt.Frame()
			if err := tt.Click(app.TPeek(i18n.KeyServersImportSSHConfig)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Focus("SSH Config"); err != nil {
				t.Fatal(err)
			}
			tt.Type("Host prod-web-01\n  HostName 203.0.113.10\n  User deploy\n  Port 22\n\nHost db-replica\n  HostName 198.51.100.21\n  User root\n")
			if err := tt.Click(app.TPeek("servers.parity.importPreview")); err != nil {
				t.Fatal(err)
			}
			if ta, ok := tt.Find("SSH Config"); ok {
				tt.Scroll(ta.Center(), 0, -2000)
			}
			tt.Frame()
			names := []string{impBase}
			if cb.loc == i18n.LocaleEN {
				names = append(names, "import-sheet-"+cb.dtag+".png")
			}
			save(t, tt, names...)
			assertHealthy(t, tt)
		})
	}
}
