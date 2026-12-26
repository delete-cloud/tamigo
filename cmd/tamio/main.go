package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/mcp"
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
	"github.com/delete-cloud/tamigo/internal/updater"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const defaultAppVersion = "0.1.18"

func resolveAppVersion() string {
	v := strings.TrimSpace(mygo.App.Version())
	if v == "" || v == "(devel)" {
		return defaultAppVersion
	}
	return v
}

func buildPages() app.Pages {
	return app.Pages{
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
}

func bootstrapAppState(dataDir string, ks store.KeyStore, startMCP bool) (*state.AppState, error) {
	v, err := store.OpenVault(dataDir, ks)
	if err != nil {
		return nil, fmt.Errorf("tamigo: open encrypted vault: %w", err)
	}
	st, err := state.NewAppState(state.Options{
		Vault:         v,
		Catalog:       i18n.Default(),
		ServerVersion: resolveAppVersion(),
	})
	if err != nil {
		_ = v.Close()
		return nil, fmt.Errorf("tamigo: initialize app state: %w", err)
	}
	bioCtx, bioCancel := context.WithTimeout(context.Background(), 3*time.Second)
	app.ApplyBiometricLockIfAvailable(bioCtx, st)
	bioCancel()
	if startMCP && st.MCPEnabled() {
		if err := st.StartMCPServer(); err != nil && !errors.Is(err, mcp.ErrUnsupportedPlatform) {
			log.Printf("tamigo: MCP server did not auto-start: %v", err)
		}
	}
	return st, nil
}

func applyAppearanceToMyGo(mode domain.AppearanceMode) {
	switch mode {
	case domain.AppearanceLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case domain.AppearanceDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func vibrancyForGlass(frosted bool) mygo.Vibrancy {
	if frosted {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

func buildRootView(st *state.AppState, syncSystemTheme bool, winRef **mygo.Window) func() {
	return buildRootViewWithHooks(st, syncSystemTheme, winRef, rootViewHooks{})
}

func buildRootViewWithHooks(st *state.AppState, syncSystemTheme bool, winRef **mygo.Window, hooks rootViewHooks) func() {
	pages := buildPages()
	return func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			st.SetPostFn(uiCtx.Post)
			uiCtx.SetThemes(theme.Light(), theme.Dark())
		}
		if hooks.onMounted != nil {
			hooks.onMounted()
		}
		if syncSystemTheme {
			ui.Effect(func() {
				prefs := st.Preferences.Get()
				applyAppearanceToMyGo(prefs.Appearance)
				if winRef != nil && *winRef != nil {
					(*winRef).SetVibrancy(vibrancyForGlass(prefs.FrostedGlass))
				}
			})
		}
		if hooks.onApprovalWake != nil {
			ui.Watch(st.PendingApproval.Get, func(req, prev *domain.MCPApprovalRequest) {
				if req != nil && (prev == nil || prev.ID != req.ID) {
					hooks.onApprovalWake()
				}
			})
		}
		if hooks.onMenuBarMount != nil {
			hooks.onMenuBarMount()
		}
		if hooks.onTraySync != nil {
			termCtrl := terminal.Shared(st)
			ui.Effect(func() {
				tabs := termCtrl.Tabs.Get()
				sessions := make([]traySessionEntry, 0, len(tabs))
				for _, tab := range tabs {
					title := strings.TrimSpace(tab.Title.Get())
					if title == "" {
						title = tab.HostLabel
					}
					sessions = append(sessions, traySessionEntry{
						TabID: tab.ID,
						Title: title,
					})
				}
				updateVer := ""
				if u := st.AvailableUpdate.Get(); u != nil && u.UpdateAvailable {
					updateVer = u.LatestVersion
				}
				hooks.onTraySync(traySnapshot{
					Locked:        st.Locked.Get(),
					Locale:        st.Locale.Get(),
					MCP:           st.MCPState.Get(),
					UpdateVersion: updateVer,
					Machines:      st.Machines.Get(),
					Sessions:      sessions,
				})
			})
		}
		if hooks.onLocaleChange != nil {
			ui.Watch(st.Locale.Get, func(loc, prev i18n.Locale) {
				if prev != "" {
					hooks.onLocaleChange(loc)
				}
			})
		}
		app.Shell(st, pages)
	}
}

func buildAppMenuCallbacks(st *state.AppState, winFn func() *mygo.Window, loc i18n.Locale) appMenuCallbacks {
	win := func() *mygo.Window {
		if winFn == nil {
			return nil
		}
		return winFn()
	}
	showWin := func() {
		showMainWindow(win())
	}
	return appMenuCallbacks{
		locale: loc,
		onNewLocalTerminal: func() {
			st.OpenLocalTerminal()
			showWin()
		},
		onNewServer: func() {
			// Global overlay editor from any route (EditorHost), never DuplicateMachine
			// or a forced navigation to Servers.
			st.OpenServerEditor(nil)
			showWin()
		},
		onOpenTerminals: func() {
			app.RequestOpenTerminals()
			showWin()
		},
		onOpenSettings: func() {
			st.Navigate(state.RouteSettings)
			showWin()
		},
		onOpenBackup: func() {
			st.OpenSettingsTab("backup")
			showWin()
		},
		onOpenMCP: func() {
			st.OpenSettingsTab("mcp")
			showWin()
		},
		onCheckUpdates: func() {
			st.OpenSettingsTab("about")
			st.CheckForUpdates(false)
			showWin()
		},
		onToggleSidebar: func() {
			st.ToggleSidebar()
			showWin()
		},
		onFind: func() {
			theme.FocusSearchRequests.Update(func(n int) int { return n + 1 })
		},
		onToggleSnippets: func() {
			theme.ToggleSnippetPanelRequests.Update(func(n int) int { return n + 1 })
		},
		onMainWindow: func() {
			showWin()
		},
		onNavigate: func(route state.Route) {
			st.Navigate(route)
			showWin()
		},
		// Cmd+W / Close Window closes the main window via Window.Close(), which
		// fires OnClose -> handleMainWindowClose (background keep-alive hides it
		// instead of quitting) and never touches open terminal tabs.
		onCloseWindow: func() {
			if w := win(); w != nil {
				w.Close()
			}
		},
	}
}

func main() {
	if handled, code := updater.MaybeRunRelaunchHelper(os.Args); handled {
		os.Exit(code)
	}
	if updater.PrepareStartupUpdate(resolveAppVersion()) {
		return
	}
	var appState *state.AppState

	mygo.App.WhenReady(func() {
		dataDir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Fatalf("tamigo: resolve user data directory: %v", err)
		}

		st, err := bootstrapAppState(dataDir, store.NewMyGoKeyStore(), true)
		if err != nil {
			log.Fatalf("tamigo: bootstrap failed: %v", err)
		}
		appState = st
		st.SetQuitFunc(mygo.App.Quit)
		if !isDesktopOS(runtime.GOOS) {
			// Mobile maps background/foreground to suspend/resume. Losing
			// focus alone (e.g. a biometric prompt) isn't backgrounding.
			// A background launch gets no resume on first activation.
			st.SetLiveMonitorPaused(true)
			mygo.Power.OnSuspend(func() { st.SetLiveMonitorPaused(true) })
			mygo.Power.OnResume(func() { st.SetLiveMonitorPaused(false) })
		}
		st.StartLiveMonitor()
		st.TriggerAutoSyncNow()

		mygo.App.OnDidResignActive(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			app.ApplyBiometricLockIfAvailable(ctx, st)
			cancel()
			if err := st.Vault().Flush(); err != nil && !errors.Is(err, store.ErrReadOnly) {
				log.Printf("tamigo: flush on resign active: %v", err)
			}
		})

		mygo.App.OnDidBecomeActive(func() {
			if !isDesktopOS(runtime.GOOS) {
				st.SetLiveMonitorPaused(false)
			}
			// Never auto-disable BiometricLock or auto-unlock on resume based on
			// BiometricsAvailable() (on iOS, temporary Face ID lockout probes as
			// (false, nil)). Any active lock remains engaged until AuthenticateLock
			// succeeds (including OS passcode fallback) or explicitly returns
			// errors.ErrUnsupported inside the lock overlay.
			st.TriggerAutoSyncNow()
		})

		confirmCtx, confirmCancel := context.WithCancel(context.Background())

		mygo.App.OnQuit(func() {
			confirmCancel()
			if appState != nil {
				terminal.CloseShared(appState)
				files.CloseShared(appState)
				if err := appState.Close(); err != nil {
					log.Printf("tamigo: close app state: %v", err)
				}
			}
		})

		initialGlass := st.Preferences.Peek().FrostedGlass
		var mainWin *mygo.Window
		var tray *mygo.Tray

		onShow := func() {
			showMainWindow(mainWin)
		}
		onOpenSettings := func() {
			st.Navigate(state.RouteSettings)
			showMainWindow(mainWin)
		}
		onCheckUpdates := func() {
			st.OpenSettingsTab("about")
			st.CheckForUpdates(false)
			showMainWindow(mainWin)
		}
		onNewLocalTerminal := func() {
			st.OpenLocalTerminal()
			showMainWindow(mainWin)
		}
		onSelectSession := func(tabID string) {
			termCtrl := terminal.Shared(st)
			termCtrl.SelectTab(tabID)
			st.Navigate(state.RouteTerminal)
			showMainWindow(mainWin)
		}
		onOpenServer := func(machineID uuid.UUID) {
			if _, ok := st.MachineByID(machineID); ok && !st.Locked.Peek() {
				st.OpenTerminalForMachine(machineID)
			}
			showMainWindow(mainWin)
		}

		trayCB := trayCallbacks{
			onShow:             onShow,
			onNewLocalTerminal: onNewLocalTerminal,
			onSelectSession:    onSelectSession,
			onOpenServer:       onOpenServer,
			onOpenSettings:     onOpenSettings,
			onCheckUpdates:     onCheckUpdates,
		}
		tray = setupDesktopTray(st, trayCB)
		keepAlive := shouldKeepAliveOnClose(runtime.GOOS, tray != nil)

		if isDesktopOS(runtime.GOOS) {
			mygo.App.SetMenu(buildDesktopAppMenu(runtime.GOOS, buildAppMenuCallbacks(st, func() *mygo.Window { return mainWin }, st.Locale.Peek())))
		}

		if keepAlive {
			// Keep the process alive in the Dock / tray when the window is closed so
			// MCP, port forwards, SSH sessions, and live monitoring continue running.
			mygo.App.OnWindowAllClosed(func() {})
			mygo.App.OnActivate(func(hasVisibleWindows bool) {
				if !hasVisibleWindows || (runtime.GOOS == "darwin" && mainWin != nil && (!mainWin.IsVisible() || mainWin.IsMinimized())) {
					onShow()
				}
			})
		}
		if tray != nil {
			mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
				tray.Destroy()
			})
		}

		hooks := rootViewHooks{}
		if runtime.GOOS == "darwin" {
			if pins, err := st.InstallMenuBarPins(dataDir); err != nil {
				log.Printf("tamigo: load menu bar settings: %v", err)
				st.ShowToast(barText(st.Locale.Peek(), "Could not load menu bar settings", "无法加载菜单栏设置"), theme.ToneWarn)
			} else {
				bar := &barManager{app: st, pins: pins, show: onShow, create: openBarTray}
				hooks.onMenuBarMount = bar.mount
			}
		}
		if isDesktopOS(runtime.GOOS) {
			hooks.onApprovalWake = func() {
				wakeMainWindowForApproval(mainWin)
			}
			var mountedOnce sync.Once
			hooks.onMounted = func() {
				mountedOnce.Do(func() {
					st.CheckForUpdates(true)
				})
			}
			if tray != nil {
				hooks.onTraySync = func(snap traySnapshot) {
					tray.SetMenu(mygo.NewMenu(buildTrayMenuItems(snap, trayCB)))
				}
			}
			hooks.onLocaleChange = func(loc i18n.Locale) {
				mygo.App.SetMenu(buildDesktopAppMenu(runtime.GOOS, buildAppMenuCallbacks(st, func() *mygo.Window { return mainWin }, loc)))
			}
		}

		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:                "Tamigo",
			Width:                1280,
			Height:               820,
			MinWidth:             960,
			MinHeight:            620,
			TitleBarStyle:        mygo.TitleBarHiddenInset,
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			Vibrancy:             vibrancyForGlass(initialGlass),
			BackgroundColor:      "light-dark(#EEF0F5, #1B1C1F)",
			StateKey:             "main",
			Content:              ui.View(buildRootViewWithHooks(st, true, &mainWin, hooks)),
		})
		if isDesktopOS(runtime.GOOS) {
			var confirmOnce sync.Once
			mainWin.OnShow(func() {
				confirmOnce.Do(func() {
					scheduleStartupConfirm(
						confirmCtx,
						func() (string, bool) { return updater.ConfirmStartupUpdate(resolveAppVersion()) },
						func(warn string) { st.ShowToast(warn, theme.ToneWarn) },
						2*time.Second,
						3,
					)
				})
			})
		}
		bindDockVisibility(mainWin, tray)
		if keepAlive {
			mainWin.OnClose(func(e *mygo.CloseEvent) {
				handleMainWindowClose(e.Quitting, keepAlive, e.PreventDefault, mainWin.Hide)
			})
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
