package app_test

import (
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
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
