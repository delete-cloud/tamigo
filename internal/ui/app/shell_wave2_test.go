package app_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/settings"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestShellSidebarCollapseAndSessionDirectClose(t *testing.T) {
	st := newTestAppState(t)
	pages := stubPages()

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "prod-edge-01",
		RemoteAddress: "10.10.0.1",
		RemotePort:    "22",
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	tt := ui.NewTester(func() { app.Shell(st, pages) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()

	// Sidebar starts expanded.
	if st.SidebarCollapsed.Peek() {
		t.Fatal("sidebar should start expanded")
	}
	expandedMarker, ok := tt.Find("PAGE_HOME_MARKER")
	if !ok {
		t.Fatal("home marker missing")
	}
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatalf("Click(Hide Sidebar): %v", err)
	}
	tt.Frame()
	if !st.SidebarCollapsed.Peek() {
		t.Fatal("sidebar should be collapsed after clicking Hide Sidebar")
	}
	// 0.24s slide: sidebar and detail are still transitioning mid-way.
	tt.Advance(80 * time.Millisecond)
	midMarker, ok := tt.Find("PAGE_HOME_MARKER")
	if !ok {
		t.Fatal("home marker unmounted during sidebar slide")
	}
	if midMarker.X <= expandedMarker.X-theme.SidebarSpan+1 || midMarker.X >= expandedMarker.X-1 {
		t.Fatalf("mid-slide detail X = %v, want strictly between %v and %v", midMarker.X, expandedMarker.X-theme.SidebarSpan, expandedMarker.X)
	}
	if _, ok := tt.Find("Settings"); !ok {
		t.Fatal("sidebar should stay mounted during slide")
	}
	tt.Advance(300 * time.Millisecond)
	if tt.HasText("Port Forwards") {
		t.Fatal("sidebar nav items should be hidden when sidebar is collapsed and settled")
	}
	collapsedMarker, _ := tt.Find("PAGE_HOME_MARKER")
	if diff := collapsedMarker.X - (expandedMarker.X - theme.SidebarSpan); diff > 0.5 || diff < -0.5 {
		t.Fatalf("settled detail X = %v, want %v", collapsedMarker.X, expandedMarker.X-theme.SidebarSpan)
	}

	// Floating Show Sidebar button brings it back.
	if err := tt.Click("Show Sidebar"); err != nil {
		t.Fatalf("Click(Show Sidebar): %v", err)
	}
	tt.Advance(300 * time.Millisecond)
	if st.SidebarCollapsed.Peek() {
		t.Fatal("sidebar should be expanded after clicking Show Sidebar")
	}
	if _, ok := tt.Find("Settings"); !ok {
		t.Fatal("sidebar should be mounted after expanding")
	}
	restoredMarker, _ := tt.Find("PAGE_HOME_MARKER")
	if diff := restoredMarker.X - expandedMarker.X; diff > 0.5 || diff < -0.5 {
		t.Fatalf("restored detail X = %v, want %v", restoredMarker.X, expandedMarker.X)
	}

	// Open a live monitor session -> hover close button closes it and returns Home.
	st.OpenMonitorForMachine(m.ID)
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteMonitor {
		t.Fatalf("ActiveRoute = %q, want monitor", st.ActiveRoute.Peek())
	}
	if len(st.OpenMonitorIDs.Peek()) != 1 {
		t.Fatalf("OpenMonitorIDs = %d, want 1", len(st.OpenMonitorIDs.Peek()))
	}

	if _, ok := tt.Find("Close " + m.Name); ok {
		t.Fatal("owner close button must not be shown at rest")
	}
	if err := tt.Hover(m.Name); err != nil {
		t.Fatalf("Hover(%s): %v", m.Name, err)
	}
	if err := tt.Click("Close " + m.Name); err != nil {
		t.Fatalf("Click(Close %s): %v", m.Name, err)
	}
	tt.Frame()
	if len(st.OpenMonitorIDs.Peek()) != 0 {
		t.Fatalf("OpenMonitorIDs after close = %d, want 0", len(st.OpenMonitorIDs.Peek()))
	}
	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("ActiveRoute after closing active session = %q, want home", st.ActiveRoute.Peek())
	}

	// Setting AvailableUpdate surfaces the sidebar update pill and clicking it opens Settings -> About.
	st.SetAvailableUpdate(&updater.ReleaseInfo{
		CurrentVersion:  "0.1.9",
		LatestVersion:   "0.1.10",
		UpdateAvailable: true,
		ReleaseURL:      "https://github.com/delete-cloud/tamigo/releases/tag/v0.1.10",
	})
	tt.Frame()
	if !tt.HasText("v0.1.10") {
		t.Fatalf("expected sidebar update pill showing v0.1.10, got %v", tt.Texts())
	}
	if err := tt.Click("Update Available"); err != nil {
		t.Fatalf("Click(Update Available): %v", err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "about" {
		t.Fatalf("route=%q tabReq=%q, want settings/about", st.ActiveRoute.Peek(), st.SettingsTabRequest.Peek())
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
}

func TestSidebarSyncAndMCPAreIndependent(t *testing.T) {
	st := newTestAppState(t)
	st.MCPState.Set(state.MCPStatusInfo{Supported: true, Running: true})
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1100, 740)
	defer tt.Close()

	checkInSidebar := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing badge %q; texts %v", label, tt.Texts())
		}
		if r.H != 20 || r.X < theme.SidebarInset || r.X+r.W > theme.SidebarInset+theme.SidebarWidth {
			t.Fatalf("badge %q rect %+v outside sidebar or wrong height (want H=20, X in [8,224])", label, r)
		}
		return r
	}
	checkClean := func(forbidden ...string) {
		t.Helper()
		tt.Frame()
		for _, label := range forbidden {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("normal/clean footer must not show badge %q", label)
			}
		}
		settingsRect, ok := tt.Find("Settings")
		if !ok {
			t.Fatal("Settings row missing from footer")
		}
		if settingsRect.X < theme.SidebarInset || settingsRect.X+settingsRect.W > theme.SidebarInset+theme.SidebarWidth {
			t.Fatalf("Settings row outside sidebar: %+v", settingsRect)
		}
	}

	checkClean("Sync off", "Synced", "MCP Running", "MCP Stopped", "MCP Failed", "MCP Approval")
	st.MCPState.Set(state.MCPStatusInfo{Supported: true})
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusSynced})
	checkClean("Synced", "MCP Stopped", "MCP Running")
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusSyncing})
	checkClean("Syncing…", "Syncing")
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusOff})
	checkClean("Sync off")

	for _, tc := range []struct {
		status domain.BackupSyncStatus
		label  string
	}{
		{domain.BackupStatusFailed, "Sync failed"},
		{domain.BackupStatusUnreadable, "Unreadable"},
		{domain.BackupStatusLocked, "Sync locked"},
	} {
		st.SyncStatus.Set(state.SyncStatusInfo{Status: tc.status})
		tt.Frame()
		checkInSidebar(tc.label)
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "backup" {
			t.Fatalf("click %q opened route %q tab %q, want settings/backup", tc.label, st.ActiveRoute.Peek(), st.SettingsTabRequest.Peek())
		}
		st.Navigate(state.RouteHome)
		tt.Frame()
	}
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusSynced})
	checkClean("Sync failed", "Unreadable", "Sync locked")

	st.MCPState.Set(state.MCPStatusInfo{Supported: true, Error: "listen tcp: address in use"})
	tt.Frame()
	mcpRect := checkInSidebar("MCP Failed")
	if err := tt.Click("MCP Failed"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "mcp" {
		t.Fatalf("click MCP Failed opened %q tab %q", st.ActiveRoute.Peek(), st.SettingsTabRequest.Peek())
	}
	st.Navigate(state.RouteHome)
	tt.Frame()

	// Both abnormal badges coexist stacked vertically without overlap or clipping.
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusFailed})
	tt.Frame()
	syncRect := checkInSidebar("Sync failed")
	mcpRect = checkInSidebar("MCP Failed")
	if syncRect.Y+syncRect.H > mcpRect.Y {
		t.Fatalf("badges overlap: sync %+v mcp %+v", syncRect, mcpRect)
	}

	// Pending approval takes precedence over MCP error label on the MCP slot.
	st.PendingApproval.Set(&domain.MCPApprovalRequest{ID: uuid.New(), Client: "test-client", Tool: "run_command"})
	tt.Frame()
	approvalRect, ok := tt.Find("MCP Approval")
	if !ok || approvalRect.H != 20 || approvalRect.X < theme.SidebarInset || approvalRect.X+approvalRect.W > theme.SidebarInset+theme.SidebarWidth {
		t.Fatalf("MCP Approval badge rect %+v ok=%v; texts %v", approvalRect, ok, tt.Texts())
	}
	if _, ok := tt.Find("MCP Failed"); ok {
		t.Fatal("approval badge should replace MCP Failed label while pending")
	}
	st.PendingApproval.Set(nil)
	tt.Frame()
	checkInSidebar("MCP Failed")

	// Localized labels.
	st.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	checkInSidebar("同步失败")
	checkInSidebar("MCP 启动失败")
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusLocked})
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusUnreadable})
	tt.Frame()
	checkInSidebar("无法解密")
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusLocked})
	tt.Frame()
	checkInSidebar("同步已锁定")

	// Back to normal hides all badges again.
	st.MCPState.Set(state.MCPStatusInfo{Supported: true, Running: true})
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusIdle})
	tt.Frame()
	for _, gone := range []string{"无法解密", "同步已锁定", "同步失败", "MCP 启动失败", "MCP 待审批"} {
		if _, ok := tt.Find(gone); ok {
			t.Fatalf("badge %q should disappear on recovery", gone)
		}
	}
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatal(reads)
	}
}

func TestSidebarStatusHitArea(t *testing.T) {
	for _, tc := range []struct {
		name, label, tab string
		dy               float32
	}{
		{"Sync Center", "Sync failed", "backup", 0},
		{"Sync SlopBelow", "Sync failed", "backup", 11},
		{"MCP Center", "MCP Failed", "mcp", 0},
		{"MCP SlopBelow", "MCP Failed", "mcp", 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestAppState(t)
			st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusFailed})
			st.MCPState.Set(state.MCPStatusInfo{Supported: true, Error: "listen tcp: address in use"})
			tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1100, 740)
			defer tt.Close()
			tt.Frame()
			label, ok := tt.Find(tc.label)
			if !ok {
				t.Fatalf("missing %q", tc.label)
			}
			p := label.Center()
			if tc.dy != 0 {
				p.Y += tc.dy
			}
			tt.MoveTo(p)
			tt.ClickAt(p)
			tt.Frame()
			if got := st.SettingsTabRequest.Peek(); got != tc.tab {
				t.Fatalf("click at %v opened %q, want %q", p, got, tc.tab)
			}
		})
	}
}

func TestSidebarMCPStartFailure(t *testing.T) {
	// A regular file cannot be the endpoint directory. Never bind the user's socket.
	dir := t.TempDir()
	file := filepath.Join(dir, "blocked")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"TAMIGO_MCP_SOCKET", "TAMIGO_MCP_ENDPOINT"} {
		t.Setenv(key, filepath.Join(file, "agent"))
	}
	st := newTestAppState(t)
	pages := stubPages()
	pages.Settings = settings.Page
	tt := ui.NewTester(func() { app.Shell(st, pages) }, 1100, 760)
	defer tt.Close()
	tt.Frame()
	if tt.HasText("MCP Stopped") || tt.HasText("MCP Failed") {
		t.Fatal("clean footer must not show MCP status capsule")
	}
	st.OpenSettingsTab("mcp")
	tt.Frame()
	if !tt.HasText("Stopped") || tt.HasText("MCP Stopped") {
		t.Fatalf("expected Stopped tag in Settings MCP tab and no sidebar MCP capsule: %v", tt.Texts())
	}
	if err := st.StartMCPServer(); err == nil {
		t.Fatal("expected start failure")
	}
	tt.Frame()
	if !tt.HasText("MCP Failed") || !tt.HasText("Failed to start") {
		t.Fatal(tt.Texts())
	}
	// Badge click deep-links to the MCP settings tab.
	st.OpenSettingsTab("backup")
	tt.Frame()
	if err := tt.Click("MCP Failed"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// settings.Page consumes SettingsTabRequest (resets to "") and switches to MCP tab.
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "" || !tt.HasText("MCP Server Control") || !tt.HasText("Failed to start") {
		t.Fatalf("MCP Failed badge did not open MCP settings tab: req=%q texts=%v", st.SettingsTabRequest.Peek(), tt.Texts())
	}
	if err := st.StopMCPServer(); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("MCP Failed") || tt.HasText("MCP Stopped") || !tt.HasText("Stopped") || tt.HasText("Failed to start") {
		t.Fatal(tt.Texts())
	}
}

func TestUpdateBadgeAccessibleNameFollowsLocale(t *testing.T) {
	st := newTestAppState(t)
	st.SetAvailableUpdate(&updater.ReleaseInfo{LatestVersion: "0.2.0", UpdateAvailable: true})
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1100, 760)
	defer tt.Close()
	tt.Frame()
	st.Locale.Set(i18n.LocaleZHCN)
	tt.Frame()
	for _, n := range tt.Access().Nodes {
		if n.Label == "Update Available" {
			t.Fatal("stale English badge name")
		}
		if n.Label == "发现新版本" {
			return
		}
	}
	t.Fatal("missing localized badge name")
}
