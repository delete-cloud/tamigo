package app_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/app"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func stubPages() app.Pages {
	mk := func(marker string) func(*state.AppState) ui.Element {
		return func(_ *state.AppState) ui.Element {
			return ui.Box().Children(func() {
				ui.Text(marker)
			})
		}
	}
	return app.Pages{
		Home:     mk("PAGE_HOME_MARKER"),
		Servers:  mk("PAGE_SERVERS_MARKER"),
		Terminal: mk("PAGE_TERMINAL_MARKER"),
		Files:    mk("PAGE_FILES_MARKER"),
		Vault:    mk("PAGE_VAULT_MARKER"),
		Settings: mk("PAGE_SETTINGS_MARKER"),
	}
}

func TestShellDesktopRouteSwitchingAndToast(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	tt := ui.NewTester(func() { app.Shell(st, pages) }, 1280, 800)
	defer tt.Close()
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
		{"Terminal", state.RouteTerminal, "PAGE_TERMINAL_MARKER"},
		{"Files", state.RouteFiles, "PAGE_FILES_MARKER"},
		{"Vault", state.RouteVault, "PAGE_VAULT_MARKER"},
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

	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("desktop shell untracked reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("desktop shell static effects: %v", static)
	}
}

func TestShellMobileCompactBottomTabsAndResize(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	tt := ui.NewTester(func() { app.Shell(st, pages) }, 390, 844)
	defer tt.Close()
	tt.Frame()

	if !slices.Contains(tt.Texts(), "PAGE_HOME_MARKER") {
		t.Fatalf("mobile shell should render Home, got %v", tt.Texts())
	}
	for _, tc := range []struct {
		tab    string
		route  state.Route
		marker string
	}{
		{"Servers", state.RouteServers, "PAGE_SERVERS_MARKER"},
		{"Terminal", state.RouteTerminal, "PAGE_TERMINAL_MARKER"},
		{"Files", state.RouteFiles, "PAGE_FILES_MARKER"},
		{"Vault", state.RouteVault, "PAGE_VAULT_MARKER"},
		{"Settings", state.RouteSettings, "PAGE_SETTINGS_MARKER"},
	} {
		if err := tt.Click(tc.tab); err != nil {
			t.Fatalf("mobile Click(%q): %v", tc.tab, err)
		}
		tt.Frame()
		if st.ActiveRoute.Peek() != tc.route || !slices.Contains(tt.Texts(), tc.marker) {
			t.Fatalf("mobile tab %q failed: route=%q texts=%v", tc.tab, st.ActiveRoute.Peek(), tt.Texts())
		}
	}

	// Dynamic resize from mobile to desktop keeps active route intact.
	tt.Resize(1280, 800)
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
	}, 1280, 800)
	defer tt.Close()
	tt.Frame()

	// Case 1: Approve Once.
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

	// Pump frames so uiCtx.Post delivers PendingApproval on the UI thread.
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

	// Case 2: Deny.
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

func TestShellBiometricLockOverlayGating(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()
	st.SetLocked(true)

	var shouldFail atomic.Bool
	shouldFail.Store(true)
	authDone := make(chan struct{}, 2)

	authFn := func(_ context.Context, _ string) error {
		defer func() { authDone <- struct{}{} }()
		if shouldFail.Load() {
			return errors.New("biometric mismatch")
		}
		return nil
	}

	tt := ui.NewTester(func() { app.ShellWithAuth(st, pages, authFn) }, 390, 844)
	defer tt.Close()
	tt.Frame()

	// While locked: lock cover shows and underlying Home content MUST NOT render.
	texts := tt.Texts()
	if !slices.Contains(texts, "Tamio Locked") {
		t.Fatalf("expected Tamio Locked overlay, got %v", texts)
	}
	if slices.Contains(texts, "PAGE_HOME_MARKER") {
		t.Fatal("locked shell leaked underlying page content!")
	}

	// Failed biometric auth keeps app locked and surfaces error message.
	if err := tt.Click("Unlock"); err != nil {
		t.Fatalf("Click(Unlock) fail attempt: %v", err)
	}
	<-authDone
	// Allow uiCtx.Post to execute on next Frame.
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

	// Successful biometric auth unlocks and reveals Home page.
	shouldFail.Store(false)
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
	if !slices.Contains(tt.Texts(), "PAGE_HOME_MARKER") {
		t.Fatalf("expected Home page to appear after unlock, got %v", tt.Texts())
	}

	// Verify desktop BuildLockSupport returns false on host macOS test run.
	if app.BuildLockSupport() {
		t.Fatal("BuildLockSupport() must be false on desktop macOS")
	}
}
