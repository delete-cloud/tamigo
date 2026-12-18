package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"log"
	"runtime"

	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/egoist/mygo"
)

type rootViewHooks struct {
	onApprovalWake func()
	onTraySync     func(loc i18n.Locale, mcpRunning bool)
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

func showMainWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	if runtime.GOOS == "darwin" {
		mygo.App.Show()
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

func buildTrayMenuItems(
	loc i18n.Locale,
	mcpRunning bool,
	onShow func(),
	onOpenSettings func(),
) []*mygo.MenuItem {
	showLabel := "Show Tamigo"
	settingsLabel := "Settings…"
	mcpStatus := "MCP Server: Stopped"
	if mcpRunning {
		mcpStatus = "MCP Server: Running"
	}
	if loc == i18n.LocaleZHCN {
		showLabel = "显示 Tamigo"
		settingsLabel = "设置…"
		mcpStatus = "MCP 服务：已停止"
		if mcpRunning {
			mcpStatus = "MCP 服务：运行中"
		}
	}
	return []*mygo.MenuItem{
		{
			Label: showLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if onShow != nil {
					onShow()
				}
			},
		},
		mygo.Separator(),
		{
			Label:    mcpStatus,
			Disabled: true,
		},
		{
			Label: settingsLabel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if onOpenSettings != nil {
					onOpenSettings()
				}
			},
		},
		mygo.Separator(),
		{Role: mygo.RoleQuit},
	}
}

func setupDesktopTray(
	st *state.AppState,
	onShow func(),
	onOpenSettings func(),
) *mygo.Tray {
	if !isDesktopOS(runtime.GOOS) {
		return nil
	}
	menu := mygo.NewMenu(buildTrayMenuItems(
		st.Locale.Peek(),
		st.MCPRunning.Peek(),
		onShow,
		onOpenSettings,
	))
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
	if runtime.GOOS != "darwin" {
		tray.OnClick(onShow)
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
	// Top and bottom horizontal edges (trimmed corners).
	fillRect(6, 5, 26, 8)
	fillRect(6, 24, 26, 27)
	// Left and right vertical edges.
	fillRect(3, 8, 6, 24)
	fillRect(26, 8, 29, 24)
	// Rounded corner pixels.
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
