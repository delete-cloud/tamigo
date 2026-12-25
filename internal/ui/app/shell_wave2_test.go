package app_test

import (
	"os"
	"path/filepath"
	"testing"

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
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatalf("Click(Hide Sidebar): %v", err)
	}
	tt.Frame()
	if !st.SidebarCollapsed.Peek() {
		t.Fatal("sidebar should be collapsed after clicking Hide Sidebar")
	}
	if tt.HasText("Port Forwards") {
		t.Fatal("sidebar nav items should be hidden when sidebar is collapsed")
	}

	// Floating Show Sidebar button brings it back.
	if err := tt.Click("Show Sidebar"); err != nil {
		t.Fatalf("Click(Show Sidebar): %v", err)
	}
	tt.Frame()
	if st.SidebarCollapsed.Peek() {
		t.Fatal("sidebar should be expanded after clicking Show Sidebar")
	}

	// Open a live monitor session -> direct close button closes it and returns Home.
	st.OpenMonitorForMachine(m.ID)
	tt.Frame()
	if st.ActiveRoute.Peek() != state.RouteMonitor {
		t.Fatalf("ActiveRoute = %q, want monitor", st.ActiveRoute.Peek())
	}
	if len(st.OpenMonitorIDs.Peek()) != 1 {
		t.Fatalf("OpenMonitorIDs = %d, want 1", len(st.OpenMonitorIDs.Peek()))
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
	check := func(sync, mcp string) {
		t.Helper()
		tt.Frame()
		left, l := tt.Find(sync)
		right, r := tt.Find(mcp)
		if !l || !r || left.X+left.W >= right.X || right.X+right.W > theme.SidebarWidth+theme.SidebarInset {
			t.Fatalf("want separate sidebar labels %q %q, got %v %v, texts %v", sync, mcp, left, right, tt.Texts())
		}
	}
	check("Sync off", "MCP Running")
	for _, target := range []struct{ label, tab string }{
		{"MCP Running", "mcp"}, {"Sync off", "backup"},
	} {
		if err := tt.Click(target.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != target.tab {
			t.Fatalf("click %q opened %q, want %q", target.label, st.SettingsTabRequest.Peek(), target.tab)
		}
	}
	st.MCPState.Set(state.MCPStatusInfo{Supported: true})
	check("Sync off", "MCP Stopped")
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusSynced})
	check("Synced", "MCP Stopped")
	st.Locale.Set(i18n.LocaleZHCN)
	check("已同步", "MCP 已停止")
	st.MCPState.Set(state.MCPStatusInfo{Supported: true, Running: true})
	st.SyncStatus.Set(state.SyncStatusInfo{Status: domain.BackupStatusOff})
	check("同步已关闭", "MCP 运行中")
	st.PendingApproval.Set(&domain.MCPApprovalRequest{ID: uuid.New()})
	check("同步已关闭", "MCP 待审批")
	st.PendingApproval.Set(nil)
	check("同步已关闭", "MCP 运行中")
	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatal(reads)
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
	if err := tt.Click("MCP Stopped"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := st.StartMCPServer(); err == nil {
		t.Fatal("expected start failure")
	}
	tt.Frame()
	if !tt.HasText("MCP Failed") || !tt.HasText("Failed to start") {
		t.Fatal(tt.Texts())
	}
	if err := st.StopMCPServer(); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("MCP Stopped") || !tt.HasText("Stopped") || tt.HasText("Failed to start") {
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
