package main

import (
	"bytes"
	"context"
	"image/png"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/mcp"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestHandleMainWindowClose(t *testing.T) {
	tests := []struct {
		name        string
		quitting    bool
		keepAlive   bool
		wantHidden  bool
		wantPrevent bool
	}{
		{
			name:        "non-quitting desktop close hides window",
			quitting:    false,
			keepAlive:   true,
			wantHidden:  true,
			wantPrevent: true,
		},
		{
			name:        "Cmd+Q quitting allows window close",
			quitting:    true,
			keepAlive:   true,
			wantHidden:  false,
			wantPrevent: false,
		},
		{
			name:        "non-keepalive platform allows window close",
			quitting:    false,
			keepAlive:   false,
			wantHidden:  false,
			wantPrevent: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prevented := false
			hidden := false
			got := handleMainWindowClose(
				tc.quitting,
				tc.keepAlive,
				func() { prevented = true },
				func() { hidden = true },
			)
			if got != tc.wantHidden {
				t.Fatalf("handleMainWindowClose() = %v, want %v", got, tc.wantHidden)
			}
			if prevented != tc.wantPrevent {
				t.Fatalf("preventDefault called = %v, want %v", prevented, tc.wantPrevent)
			}
			if hidden != tc.wantHidden {
				t.Fatalf("hide called = %v, want %v", hidden, tc.wantHidden)
			}
		})
	}
}

func TestShouldKeepAliveOnClose(t *testing.T) {
	if !shouldKeepAliveOnClose("darwin", false) {
		t.Fatal("macOS must keep alive on close even without tray")
	}
	if !shouldKeepAliveOnClose("darwin", true) {
		t.Fatal("macOS must keep alive on close with tray")
	}
	if shouldKeepAliveOnClose("ios", true) || shouldKeepAliveOnClose("android", true) {
		t.Fatal("mobile platforms must never keep alive on close")
	}
	if !shouldKeepAliveOnClose("linux", true) || !shouldKeepAliveOnClose("windows", true) {
		t.Fatal("desktop platforms with active tray should keep alive on close")
	}
	if shouldKeepAliveOnClose("linux", false) || shouldKeepAliveOnClose("windows", false) {
		t.Fatal("non-macOS desktop without active tray must not hide window permanently")
	}
}

func TestTrayIconPNG(t *testing.T) {
	raw := trayIconPNG()
	if len(raw) == 0 {
		t.Fatal("trayIconPNG() returned empty slice")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("png.Decode(trayIconPNG): %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("tray icon size = %dx%d, want 32x32", b.Dx(), b.Dy())
	}
	var transparent, opaqueBlack int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a == 0 {
				transparent++
				continue
			}
			if r != 0 || g != 0 || bl != 0 {
				t.Fatalf("template icon pixel (%d,%d) has non-black RGB (%d,%d,%d,a=%d)", x, y, r, g, bl, a)
			}
			opaqueBlack++
		}
	}
	if transparent == 0 || opaqueBlack == 0 {
		t.Fatalf("expected both transparent (%d) and opaque black (%d) pixels", transparent, opaqueBlack)
	}
}

func TestTrayMCPStartFailure(t *testing.T) {
	for loc, want := range map[i18n.Locale]string{i18n.LocaleEN: "MCP Server: Failed to start", i18n.LocaleZHCN: "MCP 服务：启动失败"} {
		items := buildTrayMenuItems(traySnapshot{Locale: loc, MCP: state.MCPStatusInfo{Error: "private endpoint details"}}, trayCallbacks{})
		if items[3].Label != want {
			t.Fatalf("got %q, want %q", items[3].Label, want)
		}
	}
}

func TestBuildTrayMenuItems(t *testing.T) {
	var showed, openedLocal, openedSettings, checkedUpdates int
	var selectedTab string
	var openedServer uuid.UUID
	srvID := uuid.New()

	itemsEN := buildTrayMenuItems(
		traySnapshot{
			Locale:        i18n.LocaleEN,
			MCP:           state.MCPStatusInfo{Running: true},
			UpdateVersion: "0.2.0",
			Machines: []domain.Machine{
				{ID: srvID, Name: "prod-sg", RemoteAddress: "10.0.0.1", RemotePort: "22"},
			},
			Sessions: []traySessionEntry{
				{TabID: "tab-1", Title: "Local"},
			},
		},
		trayCallbacks{
			onShow:             func() { showed++ },
			onNewLocalTerminal: func() { openedLocal++ },
			onSelectSession:    func(tabID string) { selectedTab = tabID },
			onOpenServer:       func(machineID uuid.UUID) { openedServer = machineID },
			onOpenSettings:     func() { openedSettings++ },
			onCheckUpdates:     func() { checkedUpdates++ },
		},
	)
	if len(itemsEN) != 11 {
		t.Fatalf("len(itemsEN) = %d, want 11", len(itemsEN))
	}
	if itemsEN[0].Label != "Show Tamigo" {
		t.Fatalf("itemsEN[0].Label = %q, want %q", itemsEN[0].Label, "Show Tamigo")
	}
	if itemsEN[1].Label != "New Local Terminal" {
		t.Fatalf("itemsEN[1].Label = %q, want %q", itemsEN[1].Label, "New Local Terminal")
	}
	if itemsEN[3].Label != "Active Sessions (1)" || len(itemsEN[3].Submenu) != 1 {
		t.Fatalf("itemsEN[3] = {Label:%q, Submenu:%d}, want Active Sessions (1) + 1 item", itemsEN[3].Label, len(itemsEN[3].Submenu))
	}
	if itemsEN[4].Label != "Servers (1)" || len(itemsEN[4].Submenu) != 1 {
		t.Fatalf("itemsEN[4] = {Label:%q, Submenu:%d}, want Servers (1) + 1 item", itemsEN[4].Label, len(itemsEN[4].Submenu))
	}
	if itemsEN[6].Label != "MCP Server: Running" || !itemsEN[6].Disabled {
		t.Fatalf("itemsEN[6] = {Label:%q, Disabled:%v}, want Running + Disabled", itemsEN[6].Label, itemsEN[6].Disabled)
	}
	if itemsEN[7].Label != "Settings…" {
		t.Fatalf("itemsEN[7].Label = %q, want %q", itemsEN[7].Label, "Settings…")
	}
	if itemsEN[8].Label != "Update Available (v0.2.0)…" {
		t.Fatalf("itemsEN[8].Label = %q, want %q", itemsEN[8].Label, "Update Available (v0.2.0)…")
	}
	if itemsEN[10].Role != mygo.RoleQuit {
		t.Fatalf("itemsEN[10].Role = %q, want %q", itemsEN[10].Role, mygo.RoleQuit)
	}

	itemsEN[0].Click(itemsEN[0], nil)
	itemsEN[1].Click(itemsEN[1], nil)
	itemsEN[3].Submenu[0].Click(itemsEN[3].Submenu[0], nil)
	itemsEN[4].Submenu[0].Click(itemsEN[4].Submenu[0], nil)
	itemsEN[7].Click(itemsEN[7], nil)
	itemsEN[8].Click(itemsEN[8], nil)
	if showed != 1 || openedLocal != 1 || openedSettings != 1 || checkedUpdates != 1 || selectedTab != "tab-1" || openedServer != srvID {
		t.Fatalf("callbacks: showed=%d local=%d settings=%d updates=%d tab=%q srv=%s", showed, openedLocal, openedSettings, checkedUpdates, selectedTab, openedServer)
	}

	itemsZH := buildTrayMenuItems(traySnapshot{
		Locale: i18n.LocaleZHCN,
	}, trayCallbacks{})
	if len(itemsZH) != 8 {
		t.Fatalf("len(itemsZH) without sessions/servers = %d, want 8", len(itemsZH))
	}
	if itemsZH[0].Label != "显示 Tamigo" {
		t.Fatalf("itemsZH[0].Label = %q, want %q", itemsZH[0].Label, "显示 Tamigo")
	}
	if itemsZH[1].Label != "新建本地终端" {
		t.Fatalf("itemsZH[1].Label = %q, want %q", itemsZH[1].Label, "新建本地终端")
	}
	if itemsZH[3].Label != "MCP 服务：已停止" || !itemsZH[3].Disabled {
		t.Fatalf("itemsZH[3] = {Label:%q, Disabled:%v}, want 已停止 + Disabled", itemsZH[3].Label, itemsZH[3].Disabled)
	}
	if itemsZH[5].Label != "检查更新…" {
		t.Fatalf("itemsZH[5].Label = %q, want %q", itemsZH[5].Label, "检查更新…")
	}
}

func TestBuildDesktopAppMenu(t *testing.T) {
	var localCalls, newServerCalls, settingsCalls, updateCalls, sidebarCalls, closeCalls int
	var navigated []state.Route
	cb := appMenuCallbacks{
		onNewLocalTerminal: func() { localCalls++ },
		onNewServer:        func() { newServerCalls++ },
		onOpenSettings:     func() { settingsCalls++ },
		onCheckUpdates:     func() { updateCalls++ },
		onToggleSidebar:    func() { sidebarCalls++ },
		onNavigate:         func(route state.Route) { navigated = append(navigated, route) },
		onCloseTabOrWindow: func() { closeCalls++ },
	}

	macMenu := buildDesktopAppMenu("darwin", cb)
	if macMenu == nil {
		t.Fatal("buildDesktopAppMenu(darwin) returned nil")
	}
	items := macMenu.Items()
	if len(items) != 5 || items[0].Role != mygo.RoleAppMenu {
		t.Fatalf("macOS top-level menu items = %d (first role=%q), want 5 starting with RoleAppMenu", len(items), items[0].Role)
	}
	fileItems := items[1].Submenu
	viewItems := items[3].Submenu
	if fileItems[0].Accelerator != "Cmd+T" || fileItems[1].Accelerator != "Cmd+N" || fileItems[6].Accelerator != "Cmd+W" {
		t.Fatalf("unexpected macOS File accelerators: %q, %q, %q", fileItems[0].Accelerator, fileItems[1].Accelerator, fileItems[6].Accelerator)
	}
	if viewItems[0].Accelerator != "Ctrl+Cmd+S" || viewItems[2].Accelerator != "Cmd+1" {
		t.Fatalf("unexpected macOS View accelerators: %q, %q", viewItems[0].Accelerator, viewItems[2].Accelerator)
	}

	fileItems[0].Click(fileItems[0], nil)
	fileItems[1].Click(fileItems[1], nil)
	fileItems[3].Click(fileItems[3], nil)
	fileItems[4].Click(fileItems[4], nil)
	fileItems[6].Click(fileItems[6], nil)
	viewItems[0].Click(viewItems[0], nil)
	viewItems[2].Click(viewItems[2], nil) // Home
	viewItems[8].Click(viewItems[8], nil) // Files
	if localCalls != 1 || newServerCalls != 1 || settingsCalls != 1 || updateCalls != 1 || closeCalls != 1 || sidebarCalls != 1 {
		t.Fatalf("menu callbacks: local=%d srv=%d settings=%d updates=%d close=%d sidebar=%d", localCalls, newServerCalls, settingsCalls, updateCalls, closeCalls, sidebarCalls)
	}
	if len(navigated) != 2 || navigated[0] != state.RouteHome || navigated[1] != state.RouteFiles {
		t.Fatalf("navigated = %+v, want [home files]", navigated)
	}

	linuxMenu := buildDesktopAppMenu("linux", cb)
	linuxItems := linuxMenu.Items()
	if len(linuxItems) != 4 || linuxItems[0].Label != "File" {
		t.Fatalf("linux top-level menu items = %d (first=%q), want 4 starting with File", len(linuxItems), linuxItems[0].Label)
	}
	linuxFile := linuxItems[0].Submenu
	if linuxFile[0].Accelerator != "Ctrl+Shift+T" || linuxFile[1].Accelerator != "Ctrl+Shift+N" || linuxFile[6].Accelerator != "Ctrl+Shift+W" {
		t.Fatalf("linux/windows must use Ctrl+Shift to avoid stealing terminal Ctrl+W/T/N, got %q, %q, %q", linuxFile[0].Accelerator, linuxFile[1].Accelerator, linuxFile[6].Accelerator)
	}
	if linuxItems[2].Submenu[0].Accelerator != "Ctrl+Shift+S" || linuxItems[2].Submenu[2].Accelerator != "Ctrl+Shift+1" {
		t.Fatalf("unexpected linux View accelerators: %q, %q", linuxItems[2].Submenu[0].Accelerator, linuxItems[2].Submenu[2].Accelerator)
	}
}

func TestBackgroundApprovalWakeAndTrayRefreshHooks(t *testing.T) {
	st, err := bootstrapAppState(t.TempDir(), store.NewMemoryKeyStore(), false)
	if err != nil {
		t.Fatalf("bootstrapAppState: %v", err)
	}
	defer func() {
		terminal.CloseShared(st)
		files.CloseShared(st)
		_ = st.Close()
	}()

	var wakeCalls int
	var trayUpdates []traySnapshot
	hooks := rootViewHooks{
		onApprovalWake: func() { wakeCalls++ },
		onTraySync: func(snap traySnapshot) {
			trayUpdates = append(trayUpdates, snap)
		},
	}

	tt := ui.NewTester(buildRootViewWithHooks(st, false, nil, hooks), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if wakeCalls != 0 {
		t.Fatalf("initial wakeCalls = %d, want 0", wakeCalls)
	}
	if len(trayUpdates) == 0 {
		t.Fatal("expected initial tray sync on mount")
	}

	// Simulate an MCP guarded tool requesting user approval while hidden.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sess := mcp.NewSession()
	_, _ = st.MCPServer().HandleLine(ctx, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code"}}}`, sess)
	doneCh := make(chan string, 1)
	go func() {
		out, _ := st.MCPServer().HandleLine(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_host","arguments":{"name":"wake-box","address":"10.20.0.2","port":22,"username":"ubuntu"}}}`, sess)
		doneCh <- out
	}()

	// Wait until PendingApproval is enqueued, then pump UI frames.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if st.PendingApproval.Peek() != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st.PendingApproval.Peek() == nil {
		t.Fatal("PendingApproval was not populated")
	}
	tt.Frame()
	if wakeCalls != 1 {
		t.Fatalf("wakeCalls after approval request = %d, want 1", wakeCalls)
	}

	// Resolve approval (decline) and ensure clearing PendingApproval does not trigger wake again.
	reqID := st.PendingApproval.Peek().ID
	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: reqID,
		Approved:  false,
	}); err != nil {
		t.Fatalf("ResolveMCPApproval: %v", err)
	}
	tt.Frame()
	if out := <-doneCh; out == "" {
		t.Fatal("expected JSON-RPC response after declining approval")
	}
	if wakeCalls != 1 {
		t.Fatalf("wakeCalls after approval cleared = %d, want 1", wakeCalls)
	}

	// Changing locale or MCPState should notify onTraySync.
	prevCount := len(trayUpdates)
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale: %v", err)
	}
	tt.Frame()
	if len(trayUpdates) <= prevCount || trayUpdates[len(trayUpdates)-1].Locale != i18n.LocaleZHCN {
		t.Fatalf("expected tray sync after locale switch, got %+v", trayUpdates)
	}
}

func TestScheduleStartupConfirmRetriesAutomaticallyAfterSingleShow(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	attempts := 0
	confirmedCh := make(chan int, 1)
	var warns []string
	warnCh := make(chan string, 4)

	scheduleStartupConfirm(ctx, func() (string, bool) {
		attempts++
		if attempts < 3 {
			return "transient error", false
		}
		confirmedCh <- attempts
		return "", true
	}, func(w string) {
		warnCh <- w
	}, 20*time.Millisecond, 3)

	select {
	case got := <-confirmedCh:
		if got != 3 {
			t.Fatalf("expected confirmation on attempt 3, got %d", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("automatic retry after single window show did not confirm")
	}
	close(warnCh)
	for w := range warnCh {
		warns = append(warns, w)
	}
	if len(warns) != 2 {
		t.Fatalf("expected 2 transient warnings before retry confirmation, got %v", warns)
	}
}
