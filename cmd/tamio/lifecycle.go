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
	onNewLocalTerminal func()
	onNewServer        func()
	onOpenSettings     func()
	onCheckUpdates     func()
	onToggleSidebar    func()
	onNavigate         func(route state.Route)
	onCloseTabOrWindow func()
}

type rootViewHooks struct {
	onApprovalWake func()
	onTraySync     func(snap traySnapshot)
	onMounted      func()
	onMenuBarMount func()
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

func buildDesktopAppMenu(goos string, cb appMenuCallbacks) *mygo.Menu {
	// On macOS, Cmd+<key> never collides with terminal Ctrl+<key> (Ctrl+W/T/N).
	// On Linux/Windows, app menu shortcuts fire in capture phase before the focused
	// Ghostty terminal, so use Ctrl+Shift+<key> (including Ctrl+Shift+1..7) to
	// preserve both Ctrl and Alt/Meta terminal shortcuts.
	mod := "Ctrl+Shift"
	navMod := "Ctrl+Shift"
	sidebarAccel := "Ctrl+Shift+S"
	if goos == "darwin" {
		mod = "Cmd"
		navMod = "Cmd"
		sidebarAccel = "Ctrl+Cmd+S"
	}

	navItem := func(label, digit string, route state.Route) *mygo.MenuItem {
		return &mygo.MenuItem{
			Label:       label,
			Accelerator: navMod + "+" + digit,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if cb.onNavigate != nil {
					cb.onNavigate(route)
				}
			},
		}
	}

	fileMenu := &mygo.MenuItem{
		Label: "File",
		Submenu: []*mygo.MenuItem{
			{
				Label:       "New Local Terminal",
				Accelerator: mod + "+T",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onNewLocalTerminal != nil {
						cb.onNewLocalTerminal()
					}
				},
			},
			{
				Label:       "New Server…",
				Accelerator: mod + "+N",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onNewServer != nil {
						cb.onNewServer()
					}
				},
			},
			mygo.Separator(),
			{
				Label:       "Settings…",
				Accelerator: mod + "+,",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onOpenSettings != nil {
						cb.onOpenSettings()
					}
				},
			},
			{
				Label: "Check for Updates…",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onCheckUpdates != nil {
						cb.onCheckUpdates()
					}
				},
			},
			mygo.Separator(),
			{
				Label:       "Close",
				Accelerator: mod + "+W",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onCloseTabOrWindow != nil {
						cb.onCloseTabOrWindow()
					}
				},
			},
		},
	}

	viewMenu := &mygo.MenuItem{
		Label: "View",
		Submenu: []*mygo.MenuItem{
			{
				Label:       "Toggle Sidebar",
				Accelerator: sidebarAccel,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if cb.onToggleSidebar != nil {
						cb.onToggleSidebar()
					}
				},
			},
			mygo.Separator(),
			navItem("Home", "1", state.RouteHome),
			navItem("Servers", "2", state.RouteServers),
			navItem("Identities", "3", state.RouteIdentities),
			navItem("Snippets", "4", state.RouteSnippets),
			navItem("Port Forwards", "5", state.RoutePortForward),
			navItem("Terminal", "6", state.RouteTerminal),
			navItem("Files", "7", state.RouteFiles),
		},
	}

	items := []*mygo.MenuItem{}
	if goos == "darwin" {
		items = append(items, &mygo.MenuItem{Role: mygo.RoleAppMenu})
	}
	items = append(items,
		fileMenu,
		&mygo.MenuItem{Role: mygo.RoleEditMenu},
		viewMenu,
		&mygo.MenuItem{Role: mygo.RoleWindowMenu},
	)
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
