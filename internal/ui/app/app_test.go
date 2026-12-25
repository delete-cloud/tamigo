package app_test

import (
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/servers"
	"github.com/delete-cloud/tamigo/internal/ui/settings"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/ui/vault"
	"github.com/egoist/mygo/plugins/biometrics"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func newTestAppState(t *testing.T) *state.AppState {
	t.Helper()
	vs, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vs.Close() })

	st, err := state.NewAppState(state.Options{
		Vault:           vs,
		ApprovalTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() {
		terminal.CloseShared(st)
		files.CloseShared(st)
		_ = st.Close()
	})
	return st
}

func stubPages() app.Pages {
	mk := func(marker string) func(*state.AppState) ui.Element {
		return func(_ *state.AppState) ui.Element {
			return ui.Column().Style(theme.PageStyle).Children(func() {
				theme.PageTitle(marker, "Tamio-fidelity stub view")
			})
		}
	}
	return app.Pages{
		Home:        mk("PAGE_HOME_MARKER"),
		Servers:     mk("PAGE_SERVERS_MARKER"),
		Identities:  mk("PAGE_IDENTITIES_MARKER"),
		Snippets:    mk("PAGE_SNIPPETS_MARKER"),
		PortForward: mk("PAGE_FORWARDS_MARKER"),
		Terminal:    mk("PAGE_TERMINAL_MARKER"),
		Files:       mk("PAGE_FILES_MARKER"),
		Monitor: func(_ *state.AppState, id uuid.UUID) ui.Element {
			return ui.Column().Style(theme.PageStyle).Children(func() {
				ui.Text("PAGE_MONITOR_MARKER:" + id.String())
			})
		},
		Vault:    mk("PAGE_VAULT_MARKER"),
		Settings: mk("PAGE_SETTINGS_MARKER"),
		EditorHost: func(a *state.AppState) ui.Element {
			return ui.Box().Style(s.Width(0), s.Height(0)).Children(func() {
				ui.Show(func() bool { return a.EditorTarget.Get() != nil }, func() {
					ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.ZIndex(80)).Children(func() {
						ui.Text("EDITOR_HOST_OPEN_MARKER")
					})
				})
			})
		},
	}
}

func TestShellDesktopRouteSwitchingSessionsAndToast(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "JP Tokyo-01",
		RemoteAddress: "10.0.1.10",
		RemotePort:    "22",
		Group:         "Production",
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	tt := ui.NewTester(func() { app.Shell(st, pages) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()

	if !slices.Contains(tt.Texts(), "PAGE_HOME_MARKER") {
		t.Fatalf("initial desktop route should render Home, got %v", tt.Texts())
	}

	steps := []struct {
		clickLabel string
		wantRoute  state.Route
		wantMarker string
	}{
		{"Servers", state.RouteServers, "PAGE_SERVERS_MARKER"},
		{"Identities", state.RouteIdentities, "PAGE_IDENTITIES_MARKER"},
		{"Snippets", state.RouteSnippets, "PAGE_SNIPPETS_MARKER"},
		{"Port Forwards", state.RoutePortForward, "PAGE_FORWARDS_MARKER"},
		{"Settings", state.RouteSettings, "PAGE_SETTINGS_MARKER"},
		{"Home", state.RouteHome, "PAGE_HOME_MARKER"},
	}
	for _, step := range steps {
		if err := tt.Click(step.clickLabel); err != nil {
			t.Fatalf("Click(%q): %v", step.clickLabel, err)
		}
		tt.Frame()
		if st.ActiveRoute.Peek() != step.wantRoute {
			t.Fatalf("after clicking %q: ActiveRoute = %q, want %q", step.clickLabel, st.ActiveRoute.Peek(), step.wantRoute)
		}
		if !slices.Contains(tt.Texts(), step.wantMarker) {
			t.Fatalf("after clicking %q: missing %q in %v", step.clickLabel, step.wantMarker, tt.Texts())
		}
	}

	// Open a live Monitor session -> Sessions section appears in sidebar with server row.
	st.OpenMonitorForMachine(m.ID)
	tt.Frame()
	texts := tt.Texts()
	if !slices.Contains(texts, "Sessions") || !slices.Contains(texts, "🇯🇵 JP Tokyo-01") {
		t.Fatalf("expected Sessions section with server row, got %v", texts)
	}
	if !slices.Contains(texts, "PAGE_MONITOR_MARKER:"+m.ID.String()) {
		t.Fatalf("expected Monitor page mounted, got %v", texts)
	}

	// Global Server EditorHost overlay.
	st.OpenServerEditor(nil)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "EDITOR_HOST_OPEN_MARKER") {
		t.Fatalf("expected EditorHost overlay when EditorTarget is set, got %v", tt.Texts())
	}
	st.CloseServerEditor()
	tt.Frame()

	// Global Toast render & dismiss.
	st.ShowToast("Backup synced to R2", theme.ToneOK)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Backup synced to R2") {
		t.Fatalf("expected toast text in %v", tt.Texts())
	}
	if err := tt.Click("Dismiss"); err != nil {
		t.Fatalf("Click(Dismiss): %v", err)
	}
	tt.Frame()
	if st.Toast.Peek() != nil || slices.Contains(tt.Texts(), "Backup synced to R2") {
		t.Fatal("expected toast to clear after Dismiss")
	}

	// Optional 2x visual snapshot dump for lead review.
	if outDir := os.Getenv("TAMIGO_SHELL_SNAP_DIR"); outDir != "" {
		st.Navigate(state.RouteHome)
		tt.SetScale(2)
		tt.Frame()
		saveSnap(t, outDir, "shell-desktop-light.png", tt)
		tt.SetDark(true)
		tt.Frame()
		saveSnap(t, outDir, "shell-desktop-dark.png", tt)
		tt.SetDark(false)
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("desktop shell untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("desktop shell static effects: %v", static)
	}
}

func TestIdentityBadgesCountOnlySharedIdentities(t *testing.T) {
	for _, mode := range []string{"mobile", "desktop"} {
		t.Run(mode, func(t *testing.T) {
			st := newTestAppState(t)
			tt, click := mobileShell(t, st, stubPages())
			if mode == "mobile" {
				click("More")
			} else {
				tt.Resize(1280, 820)
				tt.Frame()
			}
			empty := tt.Texts()
			i := slices.Index(empty, "Identities")
			if i < 0 {
				t.Fatalf("missing Identities entry: %v", empty)
			}
			private := domain.RedactedIdentity{ID: uuid.New(), IsPrivate: true}
			shared := domain.RedactedIdentity{ID: uuid.New()}
			check := func(want string, ids ...domain.RedactedIdentity) {
				t.Helper()
				st.Identities.Set(ids)
				tt.Frame()
				expected := empty
				if want != "" {
					expected = slices.Insert(slices.Clone(empty), i+1, want)
				}
				if got := tt.Texts(); !slices.Equal(got, expected) {
					t.Errorf("expected identity badge %q, got %v", want, got)
				}
			}
			check("", private)
			check("1", private, shared)
			check("2", shared, private, domain.RedactedIdentity{ID: uuid.New()})
			check("1", shared)
			check("", private)
		})
	}
}

func TestMobileKeyboardToastPlacement(t *testing.T) {
	st := newTestAppState(t)
	st.Navigate(state.RouteServers)
	pages := stubPages()
	tt := ui.NewTester(func() { app.Shell(st, pages) }, 360, 800)
	defer tt.Close()
	tt.SetInsets(32, 0, 290, 0)
	tt.Frame()
	st.ShowToast("Saved", theme.ToneOK)
	tt.Frame()
	if r, ok := tt.Find("Toast"); !ok || r.Y < 380 || r.Y+r.H > 510 {
		t.Fatalf("expected toast above keyboard, clear of server search, got %v", r)
	}
	st.Navigate(state.RouteTerminal)
	tt.Frame()
	if r, ok := tt.Find("Toast"); !ok || r.Y < 52 || r.Y+r.H > 200 {
		t.Fatalf("expected toast below header, clear of terminal prompt, got %v", r)
	}
}

func TestMobileToastReplacement(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	tt := ui.NewTester(func() { app.Shell(st, pages) }, 800, 360)
	defer tt.Close()
	tt.Frame()
	st.ShowToast("Saved", theme.ToneOK)
	tt.Frame()
	tt.Advance(3 * time.Second)
	st.ShowToast("Copied", theme.ToneOK)
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !tt.HasExactText("Copied") {
		t.Fatal("earlier timeout dismissed a new confirmation")
	}
	tt.Advance(3 * time.Second)
	tt.Frame()
	if st.Toast.Peek() != nil {
		t.Fatal("confirmation still covers landscape content")
	}
	st.ShowToast("Connection failed", theme.ToneDanger)
	tt.Frame()
	tt.Advance(6 * time.Second)
	tt.Frame()
	if !tt.HasExactText("Connection failed") {
		t.Fatal("error should remain visible until dismissed")
	}
}

func TestShellMobileFiveTabNavigationAndResize(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	tt := ui.NewTester(func() { app.Shell(st, pages) }, 390, 844)
	defer tt.Close()
	tt.Frame()

	if !slices.Contains(tt.Texts(), "PAGE_HOME_MARKER") {
		t.Fatalf("mobile shell should render Home, got %v", tt.Texts())
	}

	// Direct bottom tabs: Servers, Snippets.
	for _, tc := range []struct {
		tab    string
		route  state.Route
		marker string
	}{
		{"Servers", state.RouteServers, "PAGE_SERVERS_MARKER"},
		{"Snippets", state.RouteSnippets, "PAGE_SNIPPETS_MARKER"},
	} {
		if err := tt.Click(tc.tab); err != nil {
			t.Fatalf("mobile Click(%q): %v", tc.tab, err)
		}
		tt.Frame()
		if st.ActiveRoute.Peek() != tc.route || !slices.Contains(tt.Texts(), tc.marker) {
			t.Fatalf("mobile tab %q failed: route=%q texts=%v", tc.tab, st.ActiveRoute.Peek(), tt.Texts())
		}
	}

	// Sessions hub -> Terminal.
	if err := tt.Click("Sessions"); err != nil {
		t.Fatalf("mobile Click(Sessions): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Terminal"); err != nil {
		t.Fatalf("mobile Click(Terminal from Sessions): %v", err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteTerminal || !slices.Contains(tt.Texts(), "PAGE_TERMINAL_MARKER") {
		t.Fatalf("mobile Sessions->Terminal failed: route=%q texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	// More hub -> Identities, Port Forwards, Files, Settings.
	if err := tt.Click("More"); err != nil {
		t.Fatalf("mobile Click(More): %v", err)
	}
	tt.Frame()
	if outDir := os.Getenv("TAMIGO_SHELL_SNAP_DIR"); outDir != "" {
		tt.SetScale(2)
		tt.Frame()
		saveSnap(t, outDir, "shell-mobile-more-light.png", tt)
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("mobile Click(Settings from More): %v", err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteSettings || !slices.Contains(tt.Texts(), "PAGE_SETTINGS_MARKER") {
		t.Fatalf("mobile More->Settings failed: route=%q texts=%v", st.ActiveRoute.Peek(), tt.Texts())
	}

	// Dynamic resize from mobile to desktop keeps active route intact.
	tt.Resize(1280, 820)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "PAGE_SETTINGS_MARKER") {
		t.Fatalf("resize to desktop lost active Settings view: %v", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("mobile shell untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("mobile shell static effects: %v", static)
	}
}

func TestShellMCPApprovalModalApproveAndDeny(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	tt := ui.NewTester(func() {
		uiCtx := ui.Current()
		st.SetPostFn(uiCtx.Post)
		app.Shell(st, pages)
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	req1 := domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    "claude-code",
		Tool:      "run_command",
		Summary:   "Run on 1 server",
		Detail:    "apt-get update",
		HostNames: []string{"prod-web-01"},
		CreatedAt: time.Now().UTC(),
	}
	decCh1 := make(chan domain.MCPApprovalDecision, 1)
	errCh1 := make(chan error, 1)
	go func() {
		dec, err := st.MCPBackend().Approver.Approve(context.Background(), req1)
		if err != nil {
			errCh1 <- err
			return
		}
		decCh1 <- dec
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if slices.Contains(tt.Texts(), "MCP Approval Required") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	texts := tt.Texts()
	for _, want := range []string{"MCP Approval Required", "run_command", "apt-get update", "prod-web-01"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("MCP modal missing %q in %v", want, texts)
		}
	}
	if err := tt.Click("Approve Once"); err != nil {
		t.Fatalf("Click(Approve Once): %v", err)
	}
	tt.Frame()

	select {
	case err := <-errCh1:
		t.Fatalf("RequestApproval 1 error: %v", err)
	case dec := <-decCh1:
		if !dec.Approved || dec.Scope != domain.ApprovalOnce || dec.RequestID != req1.ID {
			t.Fatalf("unexpected decision 1: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Approve Once decision")
	}

	req2 := domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    "codex",
		Tool:      "remove_host",
		Summary:   "Remove server db-01",
		Detail:    "10.0.0.5:22",
		HostNames: []string{"db-01"},
		CreatedAt: time.Now().UTC(),
	}
	decCh2 := make(chan domain.MCPApprovalDecision, 1)
	errCh2 := make(chan error, 1)
	go func() {
		dec, err := st.MCPBackend().Approver.Approve(context.Background(), req2)
		if err != nil {
			errCh2 <- err
			return
		}
		decCh2 <- dec
	}()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if slices.Contains(tt.Texts(), "remove_host") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tt.Click("Deny"); err != nil {
		t.Fatalf("Click(Deny): %v", err)
	}
	tt.Frame()

	select {
	case err := <-errCh2:
		t.Fatalf("RequestApproval 2 error: %v", err)
	case dec := <-decCh2:
		if dec.Approved || dec.RequestID != req2.ID {
			t.Fatalf("unexpected decision 2 (want Approved=false): %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Deny decision")
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("MCP modal untracked reads: %v", untracked)
	}
}

func TestShellMCPApprovalModalLongCommandKeepsActionsVisible(t *testing.T) {
	st := newTestAppState(t)
	if err := st.SetLocale(i18n.LocaleEN); err != nil {
		t.Fatalf("SetLocale(en): %v", err)
	}
	pages := stubPages()

	const winW, winH float32 = 960, 620
	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, pages)
	}, winW, winH)
	defer tt.Close()
	tt.Frame()

	var longCmd strings.Builder
	longCmd.WriteString("python3 -c '\nimport json, os, re, collections\n")
	for i := 1; i <= 80; i++ {
		longCmd.WriteString("print(\"line ")
		longCmd.WriteString(strings.Repeat("x", 40))
		longCmd.WriteString("\")\n")
	}
	longCmd.WriteString("'\n")

	req := domain.MCPApprovalRequest{
		ID:        uuid.New(),
		Client:    "antigravity-client",
		Tool:      "run_command",
		Summary:   "Run on 12 servers",
		Detail:    longCmd.String(),
		HostNames: []string{"kina-o6n", "a7a", "sg-edge-1", "sg-edge-2", "us-oci-arm-1", "us-oci-arm-2", "us-oci-arm-3", "chicago-1", "zhenjiang", "vm-23", "hk-core-1", "mumbai-oci-1"},
		CreatedAt: time.Now().UTC(),
	}
	decCh := make(chan domain.MCPApprovalDecision, 1)
	errCh := make(chan error, 1)
	go func() {
		dec, err := st.MCPBackend().Approver.Approve(context.Background(), req)
		if err != nil {
			errCh <- err
			return
		}
		decCh <- dec
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if slices.Contains(tt.Texts(), "MCP Approval Required") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	titleRect, ok := tt.Find("MCP Approval Required")
	if !ok {
		t.Fatal("MCP Approval Required title not found")
	}
	if titleRect.Y < 0 || titleRect.Y+titleRect.H > winH {
		t.Fatalf("modal title clipped outside viewport [0, %.0f]: %+v", winH, titleRect)
	}

	for _, label := range []string{"Deny", "Always Allow", "Approve 1 Hour", "Approve Once"} {
		rect, found := tt.Find(label)
		if !found {
			t.Fatalf("action button %q not found", label)
		}
		if rect.X < 0 || rect.X+rect.W > winW || rect.Y < 0 || rect.Y+rect.H > winH {
			t.Fatalf("action button %q clipped outside %.0fx%.0f viewport: %+v", label, winW, winH, rect)
		}
	}

	if err := tt.Click("Approve Once"); err != nil {
		t.Fatalf("Click(Approve Once) failed on long command modal: %v", err)
	}
	tt.Frame()

	select {
	case err := <-errCh:
		t.Fatalf("Approve error: %v", err)
	case dec := <-decCh:
		if !dec.Approved || dec.Scope != domain.ApprovalOnce || dec.RequestID != req.ID {
			t.Fatalf("unexpected decision: %+v", dec)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Approve Once decision")
	}
}

func TestShellBiometricLockOverlayGating(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	st.OpenServerEditor(nil) // verify open modal/editor state is preserved across lock/unlock
	st.SetLocked(true)

	var mode atomic.Int32 // 0 = fail biometric, 1 = ErrUnsupported, 2 = succeed
	authDone := make(chan struct{}, 4)

	authFn := func(_ context.Context, _ string) error {
		defer func() { authDone <- struct{}{} }()
		switch mode.Load() {
		case 0:
			return errors.New("biometric mismatch")
		case 1:
			return errors.ErrUnsupported
		default:
			return nil
		}
	}

	tt := ui.NewTester(func() { app.ShellWithAuth(st, pages, authFn) }, 390, 844)
	defer tt.Close()
	tt.Frame()

	texts := tt.Texts()
	if !slices.Contains(texts, "Tamigo Locked") {
		t.Fatalf("expected Tamigo Locked overlay, got %v", texts)
	}
	// Modal lock cover must block clicking underlying navigation tabs.
	if err := tt.Click("Servers"); err == nil && st.ActiveRoute.Peek() == state.RouteServers {
		t.Fatal("locked shell allowed clicking underlying Servers tab!")
	}

	// Attempt 1: biometric mismatch keeps app locked.
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("Click(Unlock) fail attempt: %v", err)
	}
	<-authDone
	for range 10 {
		tt.Frame()
		if slices.Contains(tt.Texts(), "Authentication failed: biometric mismatch") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !st.Locked.Peek() {
		t.Fatal("failed authentication must keep app locked")
	}
	if !slices.Contains(tt.Texts(), "Authentication failed: biometric mismatch") {
		t.Fatalf("expected failure badge in %v", tt.Texts())
	}

	// Attempt 2: errors.ErrUnsupported must NEVER silently unlock the app.
	mode.Store(1)
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("Click(Unlock) unsupported attempt: %v", err)
	}
	<-authDone
	for range 10 {
		tt.Frame()
		if slices.Contains(tt.Texts(), "Biometric authentication is not supported on this device") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !st.Locked.Peek() {
		t.Fatal("errors.ErrUnsupported must NOT unlock the app")
	}

	// Attempt 3: valid authentication unlocks and preserves open EditorHost.
	mode.Store(2)
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("Click(Unlock) success attempt: %v", err)
	}
	<-authDone
	for range 10 {
		tt.Frame()
		if !st.Locked.Peek() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	if st.Locked.Peek() {
		t.Fatal("expected app to unlock after successful authentication")
	}
	if !slices.Contains(tt.Texts(), "PAGE_HOME_MARKER") || !slices.Contains(tt.Texts(), "EDITOR_HOST_OPEN_MARKER") {
		t.Fatalf("expected Home page + preserved EditorHost after unlock, got %v", tt.Texts())
	}

	if app.BuildLockSupport() {
		t.Fatal("BuildLockSupport() must be false on desktop macOS")
	}
}

func TestBiometricLockStartupResumeFailsClosedOnProbeNoneAndErrors(t *testing.T) {
	st := newTestAppState(t)
	if err := st.SetBiometricLockEnabled(true); err != nil {
		t.Fatalf("SetBiometricLockEnabled: %v", err)
	}

	// 1. Probe returning (false, nil) (e.g. iOS Face ID temporarily locked out where MyGo
	// discards LAContext errors and returns None): MUST keep app LOCKED and MUST NOT
	// disable BiometricLock!
	locked := app.ApplyBiometricLockWithCheck(context.Background(), st, true, func(context.Context) (bool, error) { return false, nil })
	if !locked || !st.Locked.Peek() {
		t.Fatal("BiometricsAvailable returning (false, nil) MUST keep app LOCKED (fail closed)")
	}
	if !st.BiometricLockEnabled() {
		t.Fatal("BiometricsAvailable returning (false, nil) MUST NOT disable BiometricLock")
	}
	st.SetLocked(false)

	// 2. Probe returning (false, errors.ErrUnsupported): MUST still keep app LOCKED on startup/resume;
	// only Authenticate returning errors.ErrUnsupported offers explicit recovery in the lock overlay.
	locked = app.ApplyBiometricLockWithCheck(context.Background(), st, true, func(context.Context) (bool, error) { return false, errors.ErrUnsupported })
	if !locked || !st.Locked.Peek() {
		t.Fatal("BiometricsAvailable returning ErrUnsupported MUST keep app LOCKED until explicit Authenticate check")
	}
	if !st.BiometricLockEnabled() {
		t.Fatal("BiometricsAvailable returning ErrUnsupported MUST NOT silently disable BiometricLock")
	}
	st.SetLocked(false)

	// 3. Transient probe error (err != nil && !ErrUnsupported): MUST keep app lock engaged (fail closed)!
	locked = app.ApplyBiometricLockWithCheck(context.Background(), st, true, func(context.Context) (bool, error) {
		return false, errors.New("biometric subsystem temporarily busy")
	})
	if !locked || !st.Locked.Peek() {
		t.Fatal("transient biometric probe error MUST keep app lock engaged (never silently unlock!)")
	}
	if !st.BiometricLockEnabled() {
		t.Fatal("transient biometric probe error MUST NOT disable persisted BiometricLock setting")
	}
	st.SetLocked(false)

	// 4. When biometrics ARE available at runtime, startup/resume engages the lock overlay.
	locked = app.ApplyBiometricLockWithCheck(context.Background(), st, true, func(context.Context) (bool, error) { return true, nil })
	if !locked || !st.Locked.Peek() {
		t.Fatal("expected lock overlay engaged when biometrics are available")
	}

	// 5. Only if Authenticate itself explicitly returns errors.ErrUnsupported on a confirmed
	// unsupported device does the lock overlay display the unsupported notice + explicit
	// recovery button (never silent auto-unlock).
	pages := stubPages()
	authDone := make(chan struct{}, 2)
	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.ShellWithAuth(st, pages, func(context.Context, string) error {
			authDone <- struct{}{}
			return errors.ErrUnsupported
		})
	}, 390, 844)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("Click(Unlock): %v", err)
	}
	<-authDone
	for range 10 {
		tt.Frame()
		if slices.Contains(tt.Texts(), "Disable Biometric Lock & Continue") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !st.Locked.Peek() || !st.BiometricLockEnabled() {
		t.Fatal("Authenticate returning ErrUnsupported must keep app locked until user explicitly clicks recovery")
	}
	if !slices.Contains(tt.Texts(), "Disable Biometric Lock & Continue") {
		t.Fatalf("expected explicit safe recovery action on ErrUnsupported, got %v", tt.Texts())
	}
	if err := tt.Click("Disable Biometric Lock & Continue"); err != nil {
		t.Fatalf("Click(Disable Biometric Lock & Continue): %v", err)
	}
	tt.Frame()
	if st.Locked.Peek() || st.BiometricLockEnabled() {
		t.Fatal("expected safe recovery action to unlock and disable biometric lock")
	}
}

func TestShellZHCNLiveTranslationAcrossPages(t *testing.T) {
	st := newTestAppState(t)
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale(zh-CN): %v", err)
	}
	pages := app.Pages{
		Home:        home.Page,
		Servers:     servers.Page,
		Identities:  vault.IdentitiesPage,
		Snippets:    vault.SnippetsPage,
		PortForward: vault.ForwardsPage,
		Terminal:    terminal.Page,
		Files:       files.Page,
		Monitor:     home.MonitorPage,
		Vault:       vault.Page,
		Settings:    settings.Page,
		EditorHost:  servers.EditorHost,
	}

	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, pages)
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	// Home page + Sidebar in zh-CN.
	for _, want := range []string{"概览", "服务器", "设置", "新建服务器"} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("expected zh-CN Home/Sidebar text %q, got %v", want, tt.Texts())
		}
	}

	// Switch to Servers page in zh-CN.
	st.Navigate(state.RouteServers)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "导入 SSH 配置") {
		t.Fatalf("expected zh-CN Servers page text '导入 SSH 配置', got %v", tt.Texts())
	}

	// Switch to Settings page in zh-CN.
	st.Navigate(state.RouteSettings)
	tt.Frame()
	if !slices.Contains(tt.Texts(), "OpenDAL 加密备份") || !slices.Contains(tt.Texts(), "外观与语言") || !slices.Contains(tt.Texts(), "MCP 与审批") {
		t.Fatalf("expected zh-CN Settings text, got %v", tt.Texts())
	}

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("zh-CN shell untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("zh-CN shell static effects: %v", static)
	}
}

func saveSnap(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	p := filepath.Join(dir, name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create %s: %v", p, err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatalf("encode %s: %v", p, err)
	}
	_ = f.Close()
}

func TestPhoneLockSafeAreaAndCancel(t *testing.T) {
	st := newTestAppState(t)
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatal(err)
	}
	st.SetLocked(true)
	reason := make(chan string, 1)
	tt := ui.NewTester(func() {
		app.ShellWithAuth(st, stubPages(), func(_ context.Context, prompt string) error { reason <- prompt; return biometrics.ErrCanceled })
	}, 360, 800)
	defer tt.Close()
	tt.SetInsets(42, 0, 34, 0)
	tt.Frame()
	btn, ok := tt.Find("解锁")
	if !ok || btn.Center().Y < 600 || btn.Y+btn.H > 766 || btn.W < 280 {
		t.Fatalf("unlock outside thumb area: %v", btn)
	}
	if err := tt.Click("解锁"); err != nil {
		t.Fatal(err)
	}
	if got := <-reason; got != "解锁 Tamigo" {
		t.Fatal("unexpected prompt", got)
	}
	for range 30 {
		tt.Frame()
		if tt.HasExactText("解锁") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !st.Locked.Peek() || !tt.HasExactText("解锁") || strings.Contains(strings.Join(tt.Texts(), ""), "canceled") {
		t.Fatal("cancel must leave a clean, locked retry screen")
	}
	tt.Resize(800, 360)
	tt.SetInsets(0, 40, 20, 40)
	tt.Frame()
	if rect, ok := tt.Find("解锁"); !ok || rect.Y < 0 || rect.Y+rect.H > 340 {
		t.Fatalf("landscape unlock clipped: %v", rect)
	}
}
