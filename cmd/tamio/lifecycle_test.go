package main

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"slices"
	"strings"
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
	calls := map[string]int{}
	bump := func(name string) func() { return func() { calls[name]++ } }
	var navigated []state.Route
	cb := appMenuCallbacks{
		locale:             i18n.LocaleEN,
		onNewLocalTerminal: bump("local"),
		onNewServer:        bump("newServer"),
		onOpenTerminals:    bump("openTerminals"),
		onOpenSettings:     bump("settings"),
		onOpenBackup:       bump("backup"),
		onOpenMCP:          bump("mcp"),
		onCheckUpdates:     bump("updates"),
		onToggleSidebar:    bump("sidebar"),
		onFind:             bump("find"),
		onToggleSnippets:   bump("snippetsPanel"),
		onMainWindow:       bump("mainWindow"),
		onNavigate:         func(route state.Route) { navigated = append(navigated, route) },
		onCloseWindow:      bump("closeWindow"),
	}

	assertSep := func(t *testing.T, it *mygo.MenuItem) {
		t.Helper()
		if it.Type != mygo.MenuItemSeparator {
			t.Fatalf("expected separator, got %+v", it)
		}
	}
	assertItem := func(t *testing.T, it *mygo.MenuItem, label, accel string, role mygo.MenuRole) {
		t.Helper()
		if it.Type == mygo.MenuItemSeparator {
			t.Fatalf("expected item %q, got separator", label)
		}
		if it.Label != label || it.Accelerator != accel || it.Role != role {
			t.Fatalf("item = {Label:%q Accel:%q Role:%q}, want {%q %q %q}", it.Label, it.Accelerator, it.Role, label, accel, role)
		}
		if strings.Contains(it.Label, "Tamio") {
			t.Fatalf("menu label must use Tamigo branding, not Tamio: %q", it.Label)
		}
	}

	t.Run("darwin EN structure and native roles", func(t *testing.T) {
		menu := buildDesktopAppMenu("darwin", cb)
		if menu == nil {
			t.Fatal("buildDesktopAppMenu(darwin) returned nil")
		}
		top := menu.Items()
		if len(top) != 5 {
			t.Fatalf("darwin top-level count = %d, want 5", len(top))
		}
		assertItem(t, top[0], "Tamigo", "", mygo.RoleAppMenu)
		assertItem(t, top[1], "File", "", mygo.RoleFileMenu)
		assertItem(t, top[2], "Edit", "", mygo.RoleEditMenu)
		assertItem(t, top[3], "View", "", mygo.RoleViewMenu)
		assertItem(t, top[4], "Window", "", mygo.RoleWindowMenu)

		app := top[0].Submenu
		if len(app) != 14 {
			t.Fatalf("App submenu len = %d, want 14: %+v", len(app), app)
		}
		assertItem(t, app[0], "About Tamigo", "", mygo.RoleAbout)
		assertItem(t, app[1], "Check for Updates…", "", "")
		assertSep(t, app[2])
		assertItem(t, app[3], "Settings…", "Cmd+,", "")
		assertItem(t, app[4], "Backup & Sync…", "", "")
		assertItem(t, app[5], "MCP Server…", "", "")
		assertSep(t, app[6])
		assertItem(t, app[7], "Services", "", mygo.RoleServices)
		if app[7].Submenu == nil || app[7].Type != mygo.MenuItemSubmenu {
			t.Fatal("Services item must keep an explicit non-nil submenu so setServicesMenu: fires")
		}
		assertSep(t, app[8])
		assertItem(t, app[9], "Hide Tamigo", "Cmd+H", mygo.RoleHide)
		assertItem(t, app[10], "Hide Others", "Alt+Cmd+H", mygo.RoleHideOthers)
		assertItem(t, app[11], "Show All", "", mygo.RoleUnhide)
		assertSep(t, app[12])
		assertItem(t, app[13], "Quit Tamigo", "Cmd+Q", mygo.RoleQuit)

		file := top[1].Submenu
		if len(file) != 5 {
			t.Fatalf("File submenu len = %d, want 5", len(file))
		}
		assertItem(t, file[0], "New Server…", "Cmd+Shift+N", "")
		assertItem(t, file[1], "Open Terminals…", "Cmd+Shift+T", "")
		assertItem(t, file[2], "New Local Terminal", "Cmd+T", "")
		assertSep(t, file[3])
		assertItem(t, file[4], "Close Window", "Cmd+W", mygo.RoleClose)
		if file[4].Click != nil {
			t.Fatal("darwin Close Window must use native RoleClose (performClose:), not Click, so OnClose keep-alive runs")
		}

		edit := top[2].Submenu
		if len(edit) != 9 {
			t.Fatalf("Edit submenu len = %d, want 9", len(edit))
		}
		assertItem(t, edit[0], "Undo", "CmdOrCtrl+Z", mygo.RoleUndo)
		assertItem(t, edit[3], "Cut", "CmdOrCtrl+X", mygo.RoleCut)
		assertItem(t, edit[4], "Copy", "CmdOrCtrl+C", mygo.RoleCopy)
		assertItem(t, edit[5], "Paste", "CmdOrCtrl+V", mygo.RolePaste)
		assertItem(t, edit[6], "Select All", "CmdOrCtrl+A", mygo.RoleSelectAll)
		assertItem(t, edit[8], "Find…", "Cmd+F", "")

		view := top[3].Submenu
		if len(view) != 11 {
			t.Fatalf("View submenu len = %d, want 11", len(view))
		}
		assertItem(t, view[0], "Toggle Sidebar", "Ctrl+Cmd+S", "")
		assertItem(t, view[2], "Home", "Cmd+1", "")
		assertItem(t, view[3], "Servers", "Cmd+2", "")
		assertItem(t, view[4], "Identities", "Cmd+3", "")
		assertItem(t, view[5], "Snippets", "Cmd+4", "")
		assertItem(t, view[6], "Port Forward", "Cmd+5", "")
		assertSep(t, view[7])
		assertItem(t, view[8], "Toggle Full Screen", "Ctrl+Cmd+F", mygo.RoleToggleFullScreen)
		assertSep(t, view[9])
		assertItem(t, view[10], "Toggle Snippet Panel", "Alt+Cmd+S", "")
		for _, gone := range []string{"Terminal", "Files"} {
			for _, it := range view {
				if it.Label == gone {
					t.Fatalf("View menu must not keep old %q nav shortcut", gone)
				}
			}
		}

		win := top[4].Submenu
		if len(win) != 6 {
			t.Fatalf("Window submenu len = %d, want 6", len(win))
		}
		assertItem(t, win[0], "Minimize", "CmdOrCtrl+M", mygo.RoleMinimize)
		assertItem(t, win[1], "Zoom", "", mygo.RoleZoom)
		assertSep(t, win[2])
		assertItem(t, win[3], "Main Window", "Cmd+0", "")
		assertSep(t, win[4])
		assertItem(t, win[5], "Bring All to Front", "", mygo.RoleFront)

		// Native role items rely on AppKit selectors; custom items carry Click.
		for _, native := range []*mygo.MenuItem{app[0], app[7], app[9], app[10], app[11], app[13], file[4], edit[0], edit[3], view[8], win[0], win[1], win[5]} {
			if native.Click != nil {
				t.Fatalf("native role item %q must not set Click (AppKit selector handles it)", native.Label)
			}
		}
		for _, custom := range []*mygo.MenuItem{app[1], app[3], app[4], app[5], file[0], file[1], file[2], edit[8], view[0], view[10], win[3]} {
			if custom.Click == nil {
				t.Fatalf("custom item %q missing Click handler", custom.Label)
			}
		}
	})

	t.Run("darwin Click dispatch counts", func(t *testing.T) {
		clear(calls)
		navigated = nil
		top := buildDesktopAppMenu("darwin", cb).Items()
		clickAll := func(items []*mygo.MenuItem) {
			for _, it := range items {
				if it.Click != nil {
					it.Click(it, nil)
				}
			}
		}
		clickAll(top[0].Submenu)
		clickAll(top[1].Submenu)
		clickAll(top[2].Submenu)
		clickAll(top[3].Submenu)
		clickAll(top[4].Submenu)

		wantCounts := map[string]int{
			"local": 1, "newServer": 1, "openTerminals": 1, "settings": 1,
			"backup": 1, "mcp": 1, "updates": 1, "sidebar": 1, "find": 1,
			"snippetsPanel": 1, "mainWindow": 1, "closeWindow": 0,
		}
		for k, want := range wantCounts {
			if calls[k] != want {
				t.Fatalf("callback %s called %d times, want %d (all=%v)", k, calls[k], want, calls)
			}
		}
		wantNav := []state.Route{state.RouteHome, state.RouteServers, state.RouteIdentities, state.RouteSnippets, state.RoutePortForward}
		if !slices.Equal(navigated, wantNav) {
			t.Fatalf("navigated routes = %v, want %v", navigated, wantNav)
		}
	})

	t.Run("darwin zh-CN labels", func(t *testing.T) {
		zh := cb
		zh.locale = i18n.LocaleZHCN
		top := buildDesktopAppMenu("darwin", zh).Items()
		assertItem(t, top[0].Submenu[0], "关于 Tamigo", "", mygo.RoleAbout)
		assertItem(t, top[0].Submenu[3], "设置…", "Cmd+,", "")
		assertItem(t, top[0].Submenu[4], "备份与同步…", "", "")
		assertItem(t, top[0].Submenu[5], "MCP 服务…", "", "")
		assertItem(t, top[0].Submenu[13], "退出 Tamigo", "Cmd+Q", mygo.RoleQuit)
		assertItem(t, top[1].Submenu[0], "新建服务器…", "Cmd+Shift+N", "")
		assertItem(t, top[1].Submenu[1], "批量打开终端…", "Cmd+Shift+T", "")
		assertItem(t, top[1].Submenu[2], "新建本地终端", "Cmd+T", "")
		assertItem(t, top[1].Submenu[4], "关闭窗口", "Cmd+W", mygo.RoleClose)
		assertItem(t, top[2].Submenu[0], "撤销", "CmdOrCtrl+Z", mygo.RoleUndo)
		assertItem(t, top[2].Submenu[8], "查找…", "Cmd+F", "")
		assertItem(t, top[3].Submenu[2], "概览", "Cmd+1", "")
		assertItem(t, top[3].Submenu[6], "端口转发", "Cmd+5", "")
		assertItem(t, top[3].Submenu[8], "切换全屏", "Ctrl+Cmd+F", mygo.RoleToggleFullScreen)
		assertItem(t, top[3].Submenu[10], "切换片段面板", "Alt+Cmd+S", "")
		assertItem(t, top[4].Submenu[3], "主窗口", "Cmd+0", "")
		assertItem(t, top[4].Submenu[5], "前置全部窗口", "", mygo.RoleFront)
	})

	t.Run("non-darwin linux structure accelerators and dispatch", func(t *testing.T) {
		clear(calls)
		navigated = nil
		top := buildDesktopAppMenu("linux", cb).Items()
		if len(top) != 4 {
			t.Fatalf("linux top-level count = %d, want 4 (File, Edit, View, Window)", len(top))
		}
		assertItem(t, top[0], "File", "", mygo.RoleFileMenu)
		assertItem(t, top[1], "Edit", "", mygo.RoleEditMenu)
		assertItem(t, top[2], "View", "", mygo.RoleViewMenu)
		assertItem(t, top[3], "Window", "", mygo.RoleWindowMenu)

		file := top[0].Submenu
		if len(file) != 10 {
			t.Fatalf("linux File submenu len = %d, want 10", len(file))
		}
		assertItem(t, file[0], "New Server…", "Ctrl+Shift+N", "")
		assertItem(t, file[1], "Open Terminals…", "Ctrl+Shift+O", "")
		assertItem(t, file[2], "New Local Terminal", "Ctrl+Shift+T", "")
		assertSep(t, file[3])
		assertItem(t, file[4], "Settings…", "Ctrl+,", "")
		assertItem(t, file[5], "Backup & Sync…", "", "")
		assertItem(t, file[6], "MCP Server…", "", "")
		assertItem(t, file[7], "Check for Updates…", "", "")
		assertSep(t, file[8])
		assertItem(t, file[9], "Close Window", "Ctrl+Shift+W", "")

		edit := top[1].Submenu
		assertItem(t, edit[8], "Find…", "Ctrl+Shift+F", "")

		view := top[2].Submenu
		assertItem(t, view[0], "Toggle Sidebar", "Ctrl+Shift+S", "")
		for i, name := range []string{"Home", "Servers", "Identities", "Snippets", "Port Forward"} {
			assertItem(t, view[2+i], name, fmt.Sprintf("Ctrl+Shift+%d", i+1), "")
		}
		assertItem(t, view[10], "Toggle Snippet Panel", "Ctrl+Alt+S", "")

		win := top[3].Submenu
		assertItem(t, win[3], "Main Window", "Ctrl+Shift+0", "")

		// Non-darwin Close Window and Bring All to Front run via Click (no double close from performRole).
		file[9].Click(file[9], nil)
		win[5].Click(win[5], nil)
		if calls["closeWindow"] != 1 || calls["mainWindow"] != 1 {
			t.Fatalf("linux closeWindow=%d mainWindow=%d, want 1 each", calls["closeWindow"], calls["mainWindow"])
		}

		// Every callback wrapped so nil callbacks are safe to click.
		emptyTop := buildDesktopAppMenu("linux", appMenuCallbacks{}).Items()
		for _, m := range emptyTop {
			for _, it := range m.Submenu {
				if it.Click != nil {
					it.Click(it, nil)
				}
			}
		}
	})

	t.Run("locale default and fail-fast lookup", func(t *testing.T) {
		if got := menuLabel(i18n.KeyMenuSettings, ""); got != "Settings…" {
			t.Fatalf("menuLabel empty locale = %q, want Settings…", got)
		}
		m := buildDesktopAppMenu("darwin", appMenuCallbacks{}).Items()
		assertItem(t, m[0].Submenu[3], "Settings…", "Cmd+,", "")
		for _, tc := range []struct {
			key i18n.Key
			loc i18n.Locale
		}{
			{i18n.Key("menu.__missing__"), i18n.LocaleEN},
			{i18n.KeyMenuSettings, i18n.Locale("bogus")},
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Fatalf("menuLabel(%q, %q) must panic on lookup error", tc.key, tc.loc)
					}
				}()
				_ = menuLabel(tc.key, tc.loc)
			}()
		}
	})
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
