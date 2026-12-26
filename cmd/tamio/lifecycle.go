package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type traySessionEntry struct {
	TabID string
	Title string
}

type traySnapshot struct {
	Locked        bool
	Locale        i18n.Locale
	MCP           state.MCPStatusInfo
	UpdateVersion string
	Machines      []domain.Machine
	Sessions      []traySessionEntry
}

type trayCallbacks struct {
	onShow             func()
	onNewLocalTerminal func()
	onSelectSession    func(tabID string)
	onOpenServer       func(machineID uuid.UUID)
	onOpenSettings     func()
	onCheckUpdates     func()
}

type appMenuCallbacks struct {
	locale             i18n.Locale
	onNewLocalTerminal func()
	onNewServer        func()
	onOpenTerminals    func()
	onOpenSettings     func()
	onOpenBackup       func()
	onOpenMCP          func()
	onCheckUpdates     func()
	onToggleSidebar    func()
	onFind             func()
	onToggleSnippets   func()
	onMainWindow       func()
	onNavigate         func(route state.Route)
	onCloseWindow      func()
}

type rootViewHooks struct {
	onApprovalWake func()
	onTraySync     func(snap traySnapshot)
	onMounted      func()
	onMenuBarMount func()
	onLocaleChange func(i18n.Locale)
}

func isDesktopOS(goos string) bool {
	return goos != "ios" && goos != "android"
}

// shouldKeepAliveOnClose reports whether closing the main window should hide it
// into the background instead of quitting the process.
// On macOS, the Dock icon always provides a way back even if a tray icon fails;
// on Windows and Linux, keep-alive requires an active tray icon so the user is
// never stranded without a way to reopen the window.
func shouldKeepAliveOnClose(goos string, hasTray bool) bool {
	if !isDesktopOS(goos) {
		return false
	}
	if goos == "darwin" {
		return true
	}
	return hasTray
}

// handleMainWindowClose intercepts a user window close when keepAlive is enabled
// and the application is not quitting (e.g. red close button / Cmd+W).
// Returns true when the close was intercepted and the window was hidden.
func handleMainWindowClose(quitting, keepAlive bool, preventDefault, hide func()) bool {
	if quitting || !keepAlive {
		return false
	}
	if preventDefault != nil {
		preventDefault()
	}
	if hide != nil {
		hide()
	}
	return true
}

// scheduleStartupConfirm runs confirmFn immediately once the window is shown
// and, if persistence transiently fails (confirmed == false), automatically
// retries on a bounded timer independent of subsequent window visibility events.
func scheduleStartupConfirm(
	ctx context.Context,
	confirmFn func() (string, bool),
	onWarn func(string),
	retryDelay time.Duration,
	maxAttempts int,
) {
	if confirmFn == nil || maxAttempts <= 0 {
		return
	}
	if retryDelay <= 0 {
		retryDelay = 2 * time.Second
	}
	warn, confirmed := confirmFn()
	if warn != "" && onWarn != nil {
		onWarn(warn)
	}
	if confirmed || maxAttempts <= 1 {
		return
	}
	go func() {
		timer := time.NewTimer(retryDelay)
		defer timer.Stop()
		for attempt := 2; attempt <= maxAttempts; attempt++ {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			w, ok := confirmFn()
			if w != "" && onWarn != nil {
				onWarn(w)
			}
			if ok {
				return
			}
			if attempt < maxAttempts {
				timer.Reset(retryDelay)
			}
		}
	}()
}

// Only the primary tray is guaranteed to keep a Show action after all
// monitors are unpinned. Leave the Dock available whenever it is missing.
func canHideDock(goos string, primaryVisible, windowVisible bool) bool {
	return goos == "darwin" && primaryVisible && !windowVisible
}

func restoreDock() {
	if runtime.GOOS == "darwin" && mygo.App.ActivationPolicy() == mygo.ActivationPolicyAccessory {
		mygo.App.Dock.Show()
	}
}

func bindDockVisibility(win *mygo.Window, tray *mygo.Tray) {
	if runtime.GOOS != "darwin" || tray == nil {
		return
	}
	win.OnHide(func() {
		visible := slices.ContainsFunc(mygo.Windows(), func(w *mygo.Window) bool {
			return !w.IsPanel() && w.IsVisible()
		})
		bounds := tray.Bounds()
		if canHideDock(runtime.GOOS, tray.Visible() && bounds.Width > 0 && bounds.Height > 0, visible) {
			mygo.App.Dock.Hide()
		}
	})
	win.OnShow(restoreDock)
	win.OnRestore(restoreDock)
	tray.OnVisibleChange(func(visible bool) {
		if !visible {
			restoreDock()
		}
	})
}

func showMainWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	if runtime.GOOS == "darwin" {
		restoreDock()
		mygo.App.Show()
		if win.IsMinimized() {
			win.Restore()
		}
	}
	win.Show()
	win.Focus()
}

func wakeMainWindowForApproval(win *mygo.Window) {
	showMainWindow(win)
	if runtime.GOOS == "darwin" {
		mygo.App.Dock.Bounce(false)
	}
}

func buildTrayMenuItems(snap traySnapshot, cb trayCallbacks) []*mygo.MenuItem {
	showLabel := "Show Tamigo"
	localTermLabel := "New Local Terminal"
	sessionsLabel := "Active Sessions"
	serversLabel := "Servers"
	settingsLabel := "Settings…"
	checkUpdateLabel := "Check for Updates…"
	if v := strings.TrimSpace(snap.UpdateVersion); v != "" {
		checkUpdateLabel = fmt.Sprintf("Update Available (v%s)…", strings.TrimPrefix(v, "v"))
	}
	mcpStatus := "MCP Server: Stopped"
	if snap.MCP.Error != "" {
		mcpStatus = "MCP Server: Failed to start"
	} else if snap.MCP.Running {
		mcpStatus = "MCP Server: Running"
	}
	if snap.Locale == i18n.LocaleZHCN {
		showLabel = "显示 Tamigo"
		localTermLabel = "新建本地终端"
		sessionsLabel = "活动会话"
		serversLabel = "服务器"
		settingsLabel = "设置…"
		checkUpdateLabel = "检查更新…"
		if v := strings.TrimSpace(snap.UpdateVersion); v != "" {
			checkUpdateLabel = fmt.Sprintf("发现新版本 (v%s)…", strings.TrimPrefix(v, "v"))
		}
		mcpStatus = "MCP 服务：已停止"
		if snap.MCP.Error != "" {
			mcpStatus = "MCP 服务：启动失败"
		} else if snap.MCP.Running {
			mcpStatus = "MCP 服务：运行中"
		}
	}

	items := []*mygo.MenuItem{
		{
			Label: showLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onShow != nil {
					cb.onShow()
				}
			},
		},
		{
			Label: localTermLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onNewLocalTerminal != nil {
					cb.onNewLocalTerminal()
				}
			},
		},
		mygo.Separator(),
	}

	if snap.Locked {
		return []*mygo.MenuItem{items[0], mygo.Separator(), {Role: mygo.RoleQuit}}
	}
	if len(snap.Sessions) > 0 {
		sub := make([]*mygo.MenuItem, 0, len(snap.Sessions))
		for _, sess := range snap.Sessions {
			tabID := sess.TabID
			title := strings.TrimSpace(sess.Title)
			if title == "" {
				title = "Session"
			}
			sub = append(sub, &mygo.MenuItem{
				Label: title,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onSelectSession != nil {
						cb.onSelectSession(tabID)
					}
				},
			})
		}
		items = append(items, &mygo.MenuItem{
			Label:   fmt.Sprintf("%s (%d)", sessionsLabel, len(snap.Sessions)),
			Submenu: sub,
		})
	}

	if len(snap.Machines) > 0 {
		// Sort a private list so the vault and the Home order are unaffected.
		machines := slices.Clone(snap.Machines)
		order := collate.New(language.Make(string(snap.Locale)), collate.Numeric, collate.IgnoreCase)
		slices.SortStableFunc(machines, func(a, b domain.Machine) int {
			return order.CompareString(home.MachineBaseName(a), home.MachineBaseName(b))
		})
		sub := make([]*mygo.MenuItem, 0, len(machines))
		for _, m := range machines {
			mid := m.ID
			name := home.MachineDisplayTitle(m)
			sub = append(sub, &mygo.MenuItem{
				Label: name,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onOpenServer != nil {
						cb.onOpenServer(mid)
					}
				},
			})
		}
		items = append(items, &mygo.MenuItem{
			Label:   fmt.Sprintf("%s (%d)", serversLabel, len(snap.Machines)),
			Submenu: sub,
		})
	}

	if len(snap.Sessions) > 0 || len(snap.Machines) > 0 {
		items = append(items, mygo.Separator())
	}

	items = append(items,
		&mygo.MenuItem{
			Label:    mcpStatus,
			Disabled: true,
		},
		&mygo.MenuItem{
			Label: settingsLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onOpenSettings != nil {
					cb.onOpenSettings()
				}
			},
		},
		&mygo.MenuItem{
			Label: checkUpdateLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onCheckUpdates != nil {
					cb.onCheckUpdates()
				}
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleQuit},
	)
	return items
}

func menuLabel(key i18n.Key, loc i18n.Locale) string {
	if loc == "" {
		loc = i18n.LocaleEN
	}
	s, err := i18n.Default().Lookup(loc, key)
	if err != nil {
		panic(err)
	}
	return s
}

func buildDesktopAppMenu(goos string, cb appMenuCallbacks) *mygo.Menu {
	loc := cb.locale
	// On macOS, Cmd+<key> never collides with terminal Ctrl+<key> (Ctrl+W/T/N).
	// On Linux/Windows, app menu shortcuts fire in capture phase before the focused
	// Ghostty terminal, so use Ctrl+Shift+<key> to preserve Ctrl and Alt/Meta keys.
	navMod := "Ctrl+Shift"
	settingsAccel := "Ctrl+,"
	newServerAccel := "Ctrl+Shift+N"
	openTerminalsAccel := "Ctrl+Shift+O"
	newLocalTermAccel := "Ctrl+Shift+T"
	closeWindowAccel := "Ctrl+Shift+W"
	findAccel := "Ctrl+Shift+F"
	sidebarAccel := "Ctrl+Shift+S"
	snippetPanelAccel := "Ctrl+Alt+S"
	if goos == "darwin" {
		navMod = "Cmd"
		settingsAccel = "Cmd+,"
		newServerAccel = "Cmd+Shift+N"
		openTerminalsAccel = "Cmd+Shift+T"
		newLocalTermAccel = "Cmd+T"
		closeWindowAccel = "Cmd+W"
		findAccel = "Cmd+F"
		sidebarAccel = "Ctrl+Cmd+S"
		snippetPanelAccel = "Alt+Cmd+S"
	}

	call := func(fn func()) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			if fn != nil {
				fn()
			}
		}
	}
	item := func(key i18n.Key, accel string, fn func()) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:       menuLabel(key, loc),
			Accelerator: accel,
			Click:       call(fn),
		}
	}
	roleItem := func(role mygo.MenuRole, key i18n.Key) *mygo.MenuItem {
		return &mygo.MenuItem{
			Role:  role,
			Label: menuLabel(key, loc),
		}
	}
	navItem := func(key i18n.Key, digit string, route state.Route) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:       menuLabel(key, loc),
			Accelerator: navMod + "+" + digit,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onNavigate != nil {
					cb.onNavigate(route)
				}
			},
		}
	}

	// File menu mirrors TamioApp.swift: New Server…, Open Terminals…,
	// New Local Terminal, separator, Close Window (Cmd+W performClose:, never
	// closes a terminal tab). On non-darwin platforms without an app menu,
	// Settings / Backup / MCP / Updates live in File above Close Window.
	closeItem := &mygo.MenuItem{
		Label:       menuLabel(i18n.KeyMenuCloseWindow, loc),
		Accelerator: closeWindowAccel,
		Click:       call(cb.onCloseWindow),
	}
	if goos == "darwin" {
		closeItem = &mygo.MenuItem{
			Role:        mygo.RoleClose,
			Label:       menuLabel(i18n.KeyMenuCloseWindow, loc),
			Accelerator: closeWindowAccel,
		}
	}
	fileSub := []*mygo.MenuItem{
		item(i18n.KeyMenuNewServer, newServerAccel, cb.onNewServer),
		item(i18n.KeyMenuOpenTerminals, openTerminalsAccel, cb.onOpenTerminals),
		item(i18n.KeyMenuNewLocalTerminal, newLocalTermAccel, cb.onNewLocalTerminal),
		mygo.Separator(),
	}
	if goos != "darwin" {
		fileSub = append(fileSub,
			item(i18n.KeyMenuSettings, settingsAccel, cb.onOpenSettings),
			item(i18n.KeyMenuBackup, "", cb.onOpenBackup),
			item(i18n.KeyMenuMCP, "", cb.onOpenMCP),
			item(i18n.KeyMenuCheckUpdates, "", cb.onCheckUpdates),
			mygo.Separator(),
		)
	}
	fileSub = append(fileSub, closeItem)
	fileMenu := &mygo.MenuItem{
		Role:    mygo.RoleFileMenu,
		Label:   menuLabel(i18n.KeyMenuFile, loc),
		Submenu: fileSub,
	}

	// Edit menu: native role selectors on macOS target the first responder
	// (including Ghostty / search inputs), with Find… appended after a separator.
	editMenu := &mygo.MenuItem{
		Role:  mygo.RoleEditMenu,
		Label: menuLabel(i18n.KeyMenuEdit, loc),
		Submenu: []*mygo.MenuItem{
			roleItem(mygo.RoleUndo, i18n.KeyMenuUndo),
			roleItem(mygo.RoleRedo, i18n.KeyMenuRedo),
			mygo.Separator(),
			roleItem(mygo.RoleCut, i18n.KeyMenuCut),
			roleItem(mygo.RoleCopy, i18n.KeyMenuCopy),
			roleItem(mygo.RolePaste, i18n.KeyMenuPaste),
			roleItem(mygo.RoleSelectAll, i18n.KeyMenuSelectAll),
			mygo.Separator(),
			item(i18n.KeyMenuFind, findAccel, cb.onFind),
		},
	}

	// View menu stops at Port Forward (⌘5) like Tamio, then Full Screen and
	// Tamigo's Toggle Snippet Panel enhancement.
	fullScreenItem := &mygo.MenuItem{
		Role:        mygo.RoleToggleFullScreen,
		Label:       menuLabel(i18n.KeyMenuToggleFullScreen, loc),
		Accelerator: "",
	}
	if goos == "darwin" {
		// Role default on darwin is Ctrl+Cmd+F; set explicitly so the menu tree
		// matches Tamio regardless of the host building it.
		fullScreenItem.Accelerator = "Ctrl+Cmd+F"
	}
	viewMenu := &mygo.MenuItem{
		Role:  mygo.RoleViewMenu,
		Label: menuLabel(i18n.KeyMenuView, loc),
		Submenu: []*mygo.MenuItem{
			item(i18n.KeyMenuToggleSidebar, sidebarAccel, cb.onToggleSidebar),
			mygo.Separator(),
			navItem(i18n.KeyMenuHome, "1", state.RouteHome),
			navItem(i18n.KeyMenuServers, "2", state.RouteServers),
			navItem(i18n.KeyMenuIdentities, "3", state.RouteIdentities),
			navItem(i18n.KeyMenuSnippets, "4", state.RouteSnippets),
			navItem(i18n.KeyMenuPortForward, "5", state.RoutePortForward),
			mygo.Separator(),
			fullScreenItem,
			mygo.Separator(),
			item(i18n.KeyMenuSnippetPanel, snippetPanelAccel, cb.onToggleSnippets),
		},
	}

	// Window menu: Minimize, Zoom, Main Window (⌘0), Bring All to Front.
	bringFrontItem := &mygo.MenuItem{
		Label: menuLabel(i18n.KeyMenuBringAllToFront, loc),
		Click: call(cb.onMainWindow),
	}
	if goos == "darwin" {
		bringFrontItem = roleItem(mygo.RoleFront, i18n.KeyMenuBringAllToFront)
	}
	windowMenu := &mygo.MenuItem{
		Role:  mygo.RoleWindowMenu,
		Label: menuLabel(i18n.KeyMenuWindow, loc),
		Submenu: []*mygo.MenuItem{
			roleItem(mygo.RoleMinimize, i18n.KeyMenuMinimize),
			roleItem(mygo.RoleZoom, i18n.KeyMenuZoom),
			mygo.Separator(),
			item(i18n.KeyMenuMainWindow, navMod+"+0", cb.onMainWindow),
			mygo.Separator(),
			bringFrontItem,
		},
	}

	items := []*mygo.MenuItem{}
	if goos == "darwin" {
		items = append(items, &mygo.MenuItem{
			Role:  mygo.RoleAppMenu,
			Label: "Tamigo",
			Submenu: []*mygo.MenuItem{
				roleItem(mygo.RoleAbout, i18n.KeyMenuAbout),
				item(i18n.KeyMenuCheckUpdates, "", cb.onCheckUpdates),
				mygo.Separator(),
				item(i18n.KeyMenuSettings, settingsAccel, cb.onOpenSettings),
				item(i18n.KeyMenuBackup, "", cb.onOpenBackup),
				item(i18n.KeyMenuMCP, "", cb.onOpenMCP),
				mygo.Separator(),
				{
					Role:    mygo.RoleServices,
					Label:   menuLabel(i18n.KeyMenuServices, loc),
					Submenu: []*mygo.MenuItem{},
				},
				mygo.Separator(),
				roleItem(mygo.RoleHide, i18n.KeyMenuHide),
				roleItem(mygo.RoleHideOthers, i18n.KeyMenuHideOthers),
				roleItem(mygo.RoleUnhide, i18n.KeyMenuShowAll),
				mygo.Separator(),
				// The role default follows the build host, not the requested menu.
				{Role: mygo.RoleQuit, Label: menuLabel(i18n.KeyMenuQuit, loc), Accelerator: "Cmd+Q"},
			},
		})
	}
	items = append(items, fileMenu, editMenu, viewMenu, windowMenu)
	return mygo.NewMenu(items)
}

func setupDesktopTray(st *state.AppState, cb trayCallbacks) *mygo.Tray {
	if !isDesktopOS(runtime.GOOS) {
		return nil
	}
	snap := traySnapshot{
		Locked:   st.Locked.Peek(),
		Locale:   st.Locale.Peek(),
		MCP:      st.MCPState.Peek(),
		Machines: st.Machines.Peek(),
	}
	menu := mygo.NewMenu(buildTrayMenuItems(snap, cb))
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "tamigo.tray",
		Icon:           trayIconPNG(),
		IconIsTemplate: true,
		ToolTip:        "Tamigo",
		Menu:           menu,
	})
	if err != nil {
		log.Printf("tamigo: create tray icon: %v", err)
		return nil
	}
	tray.SetAccessibilityLabel("Tamigo")
	if runtime.GOOS != "darwin" && cb.onShow != nil {
		tray.OnClick(cb.onShow)
	}
	return tray
}

// trayIconPNG renders a crisp 32x32 monochrome template terminal mark (black on
// transparent) suitable for macOS menu bar tinting as well as Windows/Linux trays.
func trayIconPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	set := func(x, y int) {
		if x >= 0 && x < 32 && y >= 0 && y < 32 {
			img.SetNRGBA(x, y, ink)
		}
	}
	fillRect := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				set(x, y)
			}
		}
	}

	// Rounded outer terminal frame (3px stroke, inset from edges for 16pt menu bar balance).
	fillRect(6, 5, 26, 8)
	fillRect(6, 24, 26, 27)
	fillRect(3, 8, 6, 24)
	fillRect(26, 8, 29, 24)
	for _, pt := range [][2]int{
		{4, 7}, {5, 6}, {5, 7},
		{27, 7}, {26, 6}, {26, 7},
		{4, 24}, {5, 25}, {5, 24},
		{27, 24}, {26, 25}, {26, 24},
	} {
		set(pt[0], pt[1])
	}

	// Prompt chevron ">" on left side inside the frame.
	for i := 0; i < 5; i++ {
		fillRect(9+i, 11+i, 12+i, 13+i)
		fillRect(9+i, 19-i, 12+i, 21-i)
	}

	// Prompt underscore "_" on right side inside the frame.
	fillRect(17, 19, 23, 21)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
