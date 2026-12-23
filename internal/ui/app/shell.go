package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Pages supplies the route builders mounted by Shell.
type Pages struct {
	Home        func(*state.AppState) ui.Element
	Servers     func(*state.AppState) ui.Element
	Identities  func(*state.AppState) ui.Element
	Snippets    func(*state.AppState) ui.Element
	PortForward func(*state.AppState) ui.Element
	Terminal    func(*state.AppState) ui.Element
	Files       func(*state.AppState) ui.Element
	Monitor     func(*state.AppState, uuid.UUID) ui.Element
	Vault       func(*state.AppState) ui.Element // legacy fallback
	Settings    func(*state.AppState) ui.Element
	EditorHost  func(*state.AppState) ui.Element
}

// LockAuthFunc authenticates an unlock attempt (defaults to AuthenticateLock).
type LockAuthFunc func(ctx context.Context, reason string) error

// LockAvailableFunc reports whether native biometric authentication probes as available
// at runtime (used by Settings before enabling BiometricLock).
// Upstream MyGo's iOS plugin discards LAContext policy errors and returns (false, nil)
// on any policy-check failure (e.g. Face ID temporarily locked out), so (false, nil)
// must NEVER be used to auto-disable or bypass an already-enabled lock.
type LockAvailableFunc func(ctx context.Context) (bool, error)

// ApplyBiometricLockIfAvailable engages the lock overlay on startup/resign whenever
// BiometricLock is enabled on a build that supports native lock.
// It fails closed on all runtime probe results — including (false, nil) and errors —
// and NEVER auto-disables BiometricLock or auto-unlocks the app based on
// BiometricsAvailable(). Unlocking goes through AuthenticateLock (which invokes OS
// passcode fallback on iOS/Android); only if AuthenticateLock itself explicitly
// returns errors.ErrUnsupported does the lock overlay offer explicit recovery.
func ApplyBiometricLockIfAvailable(ctx context.Context, st *state.AppState) bool {
	return ApplyBiometricLockWithCheck(ctx, st, BuildLockSupport(), BiometricsAvailable)
}

// ApplyBiometricLockWithCheck is the testable core of ApplyBiometricLockIfAvailable.
func ApplyBiometricLockWithCheck(_ context.Context, st *state.AppState, buildSupported bool, _ LockAvailableFunc) bool {
	if st == nil || !st.BiometricLockEnabled() {
		return false
	}
	if !buildSupported {
		return false
	}
	// Fail closed: never auto-disable BiometricLock or auto-unlock based on
	// BiometricsAvailable() (on iOS, LAContext errors such as temporary Face ID
	// lockout collapse to (false, nil)). The user unlocks via AuthenticateLock
	// (OS passcode fallback), and only an explicit errors.ErrUnsupported from
	// AuthenticateLock reveals the unsupported-device recovery UI.
	st.SetLocked(true)
	return true
}

type sidebarItemSpec struct {
	route state.Route
	icon  theme.IconName
	label func(*state.AppState) string
	badge func(*state.AppState) int
}

var manageNavItems = []sidebarItemSpec{
	{
		route: state.RouteServers,
		icon:  theme.IconServer,
		label: func(a *state.AppState) string { return a.T(i18n.KeyNavServers) },
		badge: func(a *state.AppState) int { return len(a.Machines.Get()) },
	},
	{
		route: state.RouteIdentities,
		icon:  theme.IconKeyRound,
		label: func(a *state.AppState) string { return a.T(i18n.KeyNavIdentities) },
		badge: func(a *state.AppState) int { return len(a.Identities.Get()) },
	},
	{
		route: state.RouteSnippets,
		icon:  theme.IconCodeXML,
		label: func(a *state.AppState) string { return a.T(i18n.KeyNavSnippets) },
		badge: func(a *state.AppState) int { return len(a.Snippets.Get()) },
	},
	{
		route: state.RoutePortForward,
		icon:  theme.IconArrowLeftRight,
		label: func(a *state.AppState) string { return a.T(i18n.KeyNavPortForwards) },
		badge: func(a *state.AppState) int { return len(a.PortForwards.Get()) },
	},
}

type sessionOwner struct {
	machineID uuid.UUID
	title     string
	flag      string
	terminals []*terminal.Tab
	hasFiles  bool
	hasMon    bool
}

type mobileMode string

const (
	mobileModeRoute    mobileMode = "route"
	mobileModeSessions mobileMode = "sessions"
	mobileModeMore     mobileMode = "more"
)

var (
	shellRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
	)
	sidebarRowBaseStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.DenseRowHeight),
		s.Radius(8),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.BorderWidth(0),
		s.Padding(0),
	)
	sidebarHeaderStyle = s.Of(
		s.Width(s.Fill),
		s.Height(32),
		s.PaddingLeft(4),
		s.PaddingBottom(3),
		s.Align(s.Start),
		s.Justify(s.End),
	)
	toastOverlayStyle = s.Of(
		s.Position(s.Absolute),
		s.Bottom(theme.S5),
		s.Left(theme.S6),
		s.Right(theme.S6),
		s.ZIndex(60),
		s.Justify(s.Center),
		s.Align(s.Center),
	)
	toastPillStyle = s.Of(
		s.MaxWidth(460),
		s.PaddingLeft(theme.S4),
		s.PaddingRight(theme.S2),
		s.PaddingY(theme.S2),
		s.Gap(theme.S2),
		s.Align(s.Center),
		s.Radius(theme.RadiusPill),
		s.Background(theme.CSurfaceSolid),
		s.BorderWidth(0.5),
		s.BorderColor(theme.CHairlineSolid),
		s.Shadow(s.BoxShadow{Y: 8, Blur: 28, Color: s.RGBA(0, 0, 0, 0.18)}),
	)
	modalBackdropStyle = s.Of(
		s.Position(s.Absolute),
		s.Top(0),
		s.Right(0),
		s.Bottom(0),
		s.Left(0),
		s.ZIndex(85),
		s.Background(theme.CScrim),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(theme.S5),
	)
	lockCoverStyle = s.Of(
		s.Position(s.Absolute),
		s.Top(0),
		s.Right(0),
		s.Bottom(0),
		s.Left(0),
		s.ZIndex(100),
		s.Background(theme.CWindow),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Padding(theme.S5),
	)
	mobileBottomBarStyle = s.Of(
		s.Width(s.Fill),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.PaddingTop(6),
		s.PaddingX(theme.S1),
		s.Align(s.Center),
		s.Justify(s.SpaceAround),
	)
	mobileTabBtnStyle = s.Of(
		s.Grow(1),
		s.MinHeight(48),
		s.Direction(s.Vertical),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(3),
		s.Radius(theme.RadiusMD),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
	)
)

// Shell renders Tamigo's responsive root application shell (Desktop floating glass
// sidebar + Mobile iOS-style 5-tab navigation) with Theme reactivity, Server Editor
// host, Toast capsule, MCP Approval sheet, and Biometric Lock overlay.
func Shell(app *state.AppState, pages Pages) ui.Element {
	return ShellWithAuth(app, pages, AuthenticateLock)
}

// ShellWithAuth renders Shell using a custom LockAuthFunc (enabling deterministic tests).
func ShellWithAuth(app *state.AppState, pages Pages, authFn LockAuthFunc) ui.Element {
	if authFn == nil {
		authFn = AuthenticateLock
	}

	lockErr := ui.NewSignal("")
	unlocking := ui.NewSignal(false)
	lockDialogOpen := ui.NewSignal(app.Locked.Peek())
	mMode := ui.NewSignal(mobileModeRoute)
	mBackOrigin := ui.NewSignal(mobileModeRoute)

	ui.Watch(app.Locked.Get, func(locked, _ bool) {
		lockDialogOpen.Set(locked)
	})
	ui.Watch(lockDialogOpen.Get, func(open, _ bool) {
		// Refuse Escape / backdrop dismissal while the app remains locked.
		if !open && app.Locked.Peek() {
			lockDialogOpen.Set(true)
		}
	})
	ui.Watch(app.ActiveRoute.Get, func(_, _ state.Route) {
		if mMode.Peek() != mobileModeRoute {
			mMode.Set(mobileModeRoute)
		}
	})

	uiCtx := ui.Current()
	// When OpenInterfaceAutomatically is disabled, terminal/SFTP launches stay on
	// the current page while opening the session in the background so it appears
	// immediately in the sidebar Sessions list.
	ui.WatchFunc(func() []state.TerminalRequest {
		return app.TerminalRequests.Get()
	}, func(reqs, _ []state.TerminalRequest) {
		if len(reqs) == 0 || app.ActiveRoute.Peek() == state.RouteTerminal {
			return
		}
		uiCtx.Post(func() {
			if app.ActiveRoute.Peek() == state.RouteTerminal {
				return
			}
			termCtrl := terminal.Shared(app)
			termCtrl.BindUIContext(uiCtx)
			for _, req := range app.ConsumeTerminalRequests() {
				if req.Local {
					termCtrl.OpenLocalTab()
					continue
				}
				termCtrl.OpenOrFocusTab(req.MachineID, req.SnippetCode, req.ReuseExisting)
			}
		})
	}, nil)
	ui.WatchFunc(func() []state.SFTPRequest {
		return app.SFTPRequests.Get()
	}, func(reqs, _ []state.SFTPRequest) {
		if len(reqs) == 0 || app.ActiveRoute.Peek() == state.RouteFiles {
			return
		}
		uiCtx.Post(func() {
			if app.ActiveRoute.Peek() == state.RouteFiles {
				return
			}
			filesCtrl := files.Shared(app)
			filesCtrl.BindUIContext(uiCtx)
			for _, req := range app.ConsumeSFTPRequests() {
				filesCtrl.SetPaneRemote(filesCtrl.Right, req.MachineID, req.InitialPath)
			}
		})
	}, nil)
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(uiCtx.Size().Get().Width)
	})
	glassActive := ui.NewMemo(func() bool {
		prefs := app.Preferences.Get()
		return prefs.FrostedGlass && !uiCtx.Preferences().ReduceTransparency && uiCtx.Vibrancy().Get()
	})
	ui.Effect(func() {
		if glassActive.Get() {
			uiCtx.SetThemes(theme.LightGlass(), theme.DarkGlass())
		} else {
			uiCtx.SetThemes(theme.Light(), theme.Dark())
		}
	})

	return ui.Themed(func() *ui.Theme {
		glass := glassActive.Get()
		switch app.Preferences.Get().Appearance {
		case domain.AppearanceLight:
			if glass {
				return theme.LightGlass()
			}
			return theme.Light()
		case domain.AppearanceDark:
			if glass {
				return theme.DarkGlass()
			}
			return theme.Dark()
		default:
			return nil
		}
	}).Style(
		shellRootStyle,
		s.Background(func() s.Color {
			if glassActive.Get() && !isCompact.Get() {
				return s.Transparent
			}
			return theme.CWindow
		}),
	).Children(func() {
		ui.ZStack().Style(shellRootStyle).Children(func() {
			// Keep main shell + open editors/terminals mounted behind the modal lock cover
			// so locking/unlocking never destroys unsaved form input or active SSH sessions.
			ui.Show(isCompact.Get, func() {
				renderMobileShell(app, pages, mMode, mBackOrigin)
			}, func() {
				renderDesktopShell(app, pages, glassActive)
			})

			// Global Server Editor modal overlay (mounted over the full window).
			if pages.EditorHost != nil {
				pages.EditorHost(app)
			}

			// Global dismissible Toast capsule (suppressed while locked).
			ui.Show(func() bool { return !app.Locked.Get() && app.Toast.Get() != nil }, func() {
				renderToastBanner(app)
			})

			// Global MCP Approval sheet (suppressed while locked).
			ui.Show(func() bool { return !app.Locked.Get() && app.PendingApproval.Get() != nil }, func() {
				renderMCPApprovalModal(app)
			})

			// Opaque modal Biometric / App Lock cover (inertRoots blocks all background input/a11y).
			renderLockOverlay(app, lockDialogOpen, authFn, lockErr, unlocking)
		})
	})
}

func renderDesktopShell(app *state.AppState, pages Pages, glassActive *ui.Memo[bool]) {
	termCtrl := terminal.Shared(app)
	filesCtrl := files.Shared(app)

	ui.ZStack().Style(shellRootStyle).Children(func() {
		// Detail content column sits to the right of the floating sidebar card (SidebarSpan = 232pt),
		// expanding to full width when the user collapses the sidebar (Toggle Sidebar / Ctrl+Cmd+S).
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(func() s.Length {
				if app.SidebarCollapsed.Get() {
					return s.Px(0)
				}
				return s.Px(theme.SidebarSpan)
			}),
			s.Background(theme.CWindow),
			s.Overflow(s.Clip),
		).Children(func() {
			renderActivePage(app, pages)
		})

		// When sidebar is collapsed, keep a compact floating toggle button in the top-left titlebar inset.
		ui.Show(app.SidebarCollapsed.Get, func() {
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(10),
				s.Left(func() s.Length {
					left := ui.Current().TitleBar().Get().Left
					if left > 0 {
						return s.Px(left + 6)
					}
					return s.Px(12)
				}),
				s.ZIndex(40),
			).Children(func() {
				theme.IconButton(theme.IconPanelLeft, "Show Sidebar", theme.ButtonGhost, theme.ButtonSmall, func() {
					app.ToggleSidebar()
				})
			})
		})

		// Floating 216pt rounded-18 glass sidebar card (inset 8pt on top, left, bottom).
		ui.Show(func() bool { return !app.SidebarCollapsed.Get() }, func() {
			sidebarAttrs := []s.Attr{
				s.Position(s.Absolute),
				s.Top(theme.SidebarInset),
				s.Left(theme.SidebarInset),
				s.Bottom(theme.SidebarInset),
				s.Width(theme.SidebarWidth),
				s.Radius(theme.RadiusCard),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0.5),
				s.BorderColor(s.Palette.Border),
				s.Overflow(s.Clip),
				s.When(func() bool { return !glassActive.Get() }, s.Shadow(s.BoxShadow{Y: 3, Blur: 16, Color: theme.CCardShadow})),
			}
			ui.Column().Style(sidebarAttrs...).Children(func() {
				// Traffic-light safe drag header inside the top of the floating sidebar card.
				ui.Row().DragWindow().Style(
					s.Width(s.Fill),
					s.Shrink(0),
					s.Height(func() float32 {
						b := ui.Current().TitleBar().Get().Bottom
						if b > 36 {
							return b + 4
						}
						return 44
					}),
					s.PaddingX(14),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
				).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Show(func() bool { return ui.Current().TitleBar().Get().Left == 0 }, func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
								theme.SymbolTile(theme.IconSquareTerminal, 22, true)
								ui.Text(func() string { return app.T(i18n.KeyAppName) }).Style(
									s.FontSize(theme.FontBody),
									s.FontWeight(s.Bold),
									s.TextColor(s.Palette.Text),
								)
							})
						})
					})
					theme.IconButton(theme.IconPanelLeft, "Hide Sidebar", theme.ButtonGhost, theme.ButtonSmall, func() {
						app.ToggleSidebar()
					})
				})

			// Scrollable main navigation list: Home · Manage · Sessions.
			ui.ScrollView().Scrollbars(false).Style(
				s.Width(s.Fill),
				s.Grow(1),
				s.MinHeight(0),
			).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.PaddingX(10),
					s.PaddingBottom(theme.S3),
				).Children(func() {
					// Home.
					renderSidebarPlaceRow(app, sidebarItemSpec{
						route: state.RouteHome,
						icon:  theme.IconHouse,
						label: func(a *state.AppState) string { return a.T(i18n.KeyNavHome) },
					})

					// Manage section.
					renderSidebarHeader(func() string { return app.T(i18n.KeyNavManage) })
					for _, entry := range manageNavItems {
						renderSidebarPlaceRow(app, entry)
					}

					// Sessions section (shown dynamically whenever any server has open Terminal/Files/Monitor).
					owners := ui.NewMemoFunc(func() []sessionOwner {
						return collectSessionOwners(app, termCtrl, filesCtrl)
					}, nil)
					ownersKey := ui.NewMemo(func() string {
						return sessionOwnersKey(owners.Get())
					})

					ui.Show(func() bool { return ownersKey.Get() != "" }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
							renderSidebarHeader(func() string { return app.T(i18n.KeyNavSessions) })
							ui.Show(func() bool { return len(owners.Get()) > 1 || len(termCtrl.Tabs.Get()) > 1 }, func() {
								var closeAllRemaining func()
								closeAllRemaining = func() {
									for _, tab := range termCtrl.Tabs.Peek() {
										termCtrl.RequestCloseTabThen(tab.ID, closeAllRemaining)
										if termCtrl.PendingCloseTabID.Peek() == tab.ID {
											termCtrl.SelectTab(tab.ID)
											app.Navigate(state.RouteTerminal)
											return
										}
										// Tab closed synchronously and called closeAllRemaining recursively.
										return
									}
									for _, mid := range app.OpenMonitorIDs.Peek() {
										app.CloseMonitorForMachine(mid)
									}
									if filesCtrl != nil {
										for _, pane := range []*files.PaneState{filesCtrl.Left, filesCtrl.Right} {
											if pane != nil && pane.Kind.Peek() == files.PaneRemote && pane.MachineID.Peek() != uuid.Nil {
												filesCtrl.DisconnectPane(pane)
											}
										}
									}
									app.SetActiveSessionMachine(nil)
									if app.ActiveRoute.Peek().IsSession() {
										app.Navigate(state.RouteHome)
									}
								}
								theme.IconButton(theme.IconX, app.TPeek(i18n.KeyShellCloseAllSessions), theme.ButtonGhost, theme.ButtonSmall, closeAllRemaining)
							})
						})
						ui.DynamicOn(ownersKey.Get, func(_ string) {
							list := owners.Peek()
							ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
								for _, owner := range list {
									renderSidebarOwnerRows(app, termCtrl, filesCtrl, owner)
								}
							})
						})
					})
				})
			})

			// Bottom-pinned footer: compact sync/MCP status pill + Settings row.
			ui.Column().Style(
				s.Width(s.Fill),
				s.Shrink(0),
				s.PaddingX(10),
				s.PaddingTop(theme.S2),
				s.PaddingBottom(10),
				s.Gap(6),
			).Children(func() {
				renderSidebarStatusFooter(app)
				ui.Show(func() bool {
					u := app.AvailableUpdate.Get()
					return u != nil && u.UpdateAvailable && u.LatestVersion != ""
				}, func() {
					ui.ButtonBase().Label("Update Available").Style(
						s.Width(s.Fill),
						s.Height(26),
						s.PaddingX(theme.S2),
						s.Radius(8),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Justify(s.SpaceBetween),
						s.Gap(theme.S2),
						s.Background(theme.CAccentFill),
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(theme.CFill11)),
					).OnClick(func() {
						app.OpenSettingsTab("about")
					}).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
							theme.Icon(theme.IconDownload, 12, theme.CAccent)
							ui.Text(func() string {
								if app.Locale.Get() == i18n.LocaleZHCN {
									return "发现新版本"
								}
								return "Update Available"
							}).Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(theme.CAccent), s.SingleLine(true))
						})
						ui.Text(func() string {
							if u := app.AvailableUpdate.Get(); u != nil && u.LatestVersion != "" {
								return "v" + u.LatestVersion
							}
							return ""
						}).Style(s.FontSize(theme.FontCaption), s.Font("monospace"), s.TextColor(theme.CAccent), s.SingleLine(true))
					})
				})
				renderSidebarPlaceRow(app, sidebarItemSpec{
					route: state.RouteSettings,
					icon:  theme.IconSettings,
					label: func(a *state.AppState) string { return a.T(i18n.KeyNavSettings) },
				})
			})
		})
		})
	})
}

func renderSidebarHeader(titleFn func() string) {
	ui.Column().Style(sidebarHeaderStyle).Children(func() {
		ui.Text(titleFn).Style(
			s.FontSize(theme.FontCaption),
			s.FontWeight(s.Semibold),
			s.TextColor(theme.CSidebarHeader),
			s.SingleLine(true),
		)
	})
}

func renderSidebarPlaceRow(app *state.AppState, item sidebarItemSpec) {
	isSelected := func() bool {
		return app.ActiveRoute.Get() == item.route
	}
	ui.ButtonBase().Style(
		sidebarRowBaseStyle,
		s.Background(func() s.Color {
			if isSelected() {
				return theme.CSidebarSelect
			}
			return s.Transparent
		}),
		s.When(func() bool { return !isSelected() }, s.Hover(s.Background(theme.CFill6))),
	).OnClick(func() {
		app.Navigate(item.route)
	}).Children(func() {
		// 36.5pt icon column matching Tamio SidebarMetrics.medium (icon 15.5pt).
		ui.Box().Style(
			s.Width(36.5),
			s.Height(theme.DenseRowHeight),
			s.Shrink(0),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Icon(theme.IconSVG(item.icon)).Style(
				s.Width(15.5),
				s.Height(15.5),
				s.Shrink(0),
				s.TextColor(func() s.Color {
					if isSelected() {
						return s.Palette.Text
					}
					return theme.CSidebarIcon
				}),
			)
		})

		ui.Text(func() string { return item.label(app) }).Style(
			s.FontSize(theme.FontBody),
			s.FontWeight(func() s.Weight {
				if isSelected() {
					return s.Semibold
				}
				return s.Regular
			}),
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
			s.Grow(1),
			s.MinWidth(0),
		)

		if item.badge != nil {
			ui.Show(func() bool { return item.badge(app) > 0 }, func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d", item.badge(app))
				}).Style(
					s.FontSize(theme.FontCaption),
					theme.FTabular,
					s.FontWeight(func() s.Weight {
						if isSelected() {
							return s.Semibold
						}
						return s.Regular
					}),
					s.TextColor(func() s.Color {
						if isSelected() {
							return theme.CSidebarCountOn
						}
						return theme.CSidebarCount
					}),
					s.PaddingRight(10),
					s.Shrink(0),
				)
			})
		}
	})
}

func renderSidebarOwnerRows(app *state.AppState, termCtrl *terminal.Controller, filesCtrl *files.Controller, owner sessionOwner) {
	multiTerm := len(owner.terminals) > 1
	isOwnerSelected := func() bool {
		r := app.ActiveRoute.Get()
		if !r.IsSession() {
			return false
		}
		if multiTerm && r == state.RouteTerminal {
			return false
		}
		cur := app.ActiveSessionMachineID.Get()
		return cur != nil && *cur == owner.machineID
	}

	displayName := owner.title
	if owner.flag != "" {
		displayName = owner.flag + " " + owner.title
	}

	activateOwner := func() {
		id := owner.machineID
		app.SetActiveSessionMachine(&id)
		switch {
		case len(owner.terminals) > 0:
			termCtrl.SelectTab(owner.terminals[0].ID)
			app.Navigate(state.RouteTerminal)
		case owner.hasFiles:
			app.Navigate(state.RouteFiles)
		case owner.hasMon:
			app.Navigate(state.RouteMonitor)
		}
	}

	requestCloseTab := func(tab *terminal.Tab, onClosed func()) bool {
		termCtrl.RequestCloseTabThen(tab.ID, onClosed)
		if termCtrl.PendingCloseTabID.Peek() == tab.ID {
			termCtrl.SelectTab(tab.ID)
			app.Navigate(state.RouteTerminal)
			return false
		}
		return true
	}

	var closeOwner func()
	closeOwner = func() {
		for _, tab := range termCtrl.Tabs.Peek() {
			matchesOwner := (owner.machineID == uuid.Nil && tab.IsLocal) || (!tab.IsLocal && tab.MachineID == owner.machineID)
			if !matchesOwner {
				continue
			}
			requestCloseTab(tab, closeOwner)
			return
		}
		if owner.hasMon {
			app.CloseMonitorForMachine(owner.machineID)
		}
		if filesCtrl != nil && owner.machineID != uuid.Nil {
			for _, pane := range []*files.PaneState{filesCtrl.Left, filesCtrl.Right} {
				if pane != nil && pane.Kind.Peek() == files.PaneRemote && pane.MachineID.Peek() == owner.machineID {
					filesCtrl.DisconnectPane(pane)
				}
			}
		}
		if cur := app.ActiveSessionMachineID.Peek(); (cur != nil && *cur == owner.machineID) || (cur == nil && owner.machineID == uuid.Nil) {
			app.SetActiveSessionMachine(nil)
			app.Navigate(state.RouteHome)
		}
	}

	row := ui.ButtonBase().Style(
		sidebarRowBaseStyle,
		s.PaddingLeft(11),
		s.PaddingRight(6),
		s.Gap(theme.S2),
		s.Background(func() s.Color {
			if isOwnerSelected() {
				return theme.CSidebarSelect
			}
			return s.Transparent
		}),
		s.When(func() bool { return !isOwnerSelected() }, s.Hover(s.Background(theme.CFill6))),
	).OnClick(activateOwner).ContextMenu(func(m *ui.Menu) {
		if owner.machineID != uuid.Nil {
			m.Item(app.TPeek(i18n.KeyNavTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
				app.SwitchServerTool(owner.machineID, state.ToolTerminal)
			})
			m.Item(app.TPeek(i18n.KeyNavFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
				app.SwitchServerTool(owner.machineID, state.ToolFiles)
			})
			m.Item(app.TPeek(i18n.KeyNavMonitor)).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
				app.SwitchServerTool(owner.machineID, state.ToolMonitor)
			})
			m.Separator()
		}
		m.Item(app.TPeek(i18n.KeyShellCloseAllSessions)).Danger().OnClick(closeOwner)
	})

	row.Children(func() {
		ui.Text(displayName).TruncateMiddle().Style(
			s.FontSize(theme.FontBody),
			s.FontWeight(func() s.Weight {
				if isOwnerSelected() {
					return s.Semibold
				}
				return s.Regular
			}),
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
			s.Grow(1),
			s.MinWidth(0),
		)
		ui.Row().Style(s.Align(s.Center), s.Gap(3), s.Shrink(0)).Children(func() {
			if len(owner.terminals) > 0 {
				theme.Icon(theme.IconSquareTerminal, 11, s.Palette.TextMuted)
			}
			if owner.hasFiles {
				theme.Icon(theme.IconFolder, 11, s.Palette.TextMuted)
			}
			if owner.hasMon {
				theme.Icon(theme.IconActivity, 11, s.Palette.TextMuted)
			}
			ui.ButtonBase().Label("Close "+owner.title).Tooltip(app.TPeek(i18n.KeyShellCloseAllSessions)).Style(
				s.Width(18),
				s.Height(18),
				s.Radius(5),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.Background(s.Transparent),
				s.Hover(s.Background(theme.CFill11)),
			).OnClick(closeOwner).Children(func() {
				theme.Icon(theme.IconX, 10, s.Palette.TextMuted)
			})
		})
	})

	// Sub-rows when a server has multiple open terminals.
	if multiTerm {
		for _, t := range owner.terminals {
			tab := t
			isTabSelected := func() bool {
				return app.ActiveRoute.Get() == state.RouteTerminal && termCtrl.ActiveTabID.Get() == tab.ID
			}
			ui.ButtonBase().Style(
				sidebarRowBaseStyle,
				s.PaddingLeft(23),
				s.PaddingRight(6),
				s.Gap(6),
				s.Background(func() s.Color {
					if isTabSelected() {
						return theme.CSidebarSelect
					}
					return s.Transparent
				}),
				s.When(func() bool { return !isTabSelected() }, s.Hover(s.Background(theme.CFill6))),
			).OnClick(func() {
				if owner.machineID != uuid.Nil {
					id := owner.machineID
					app.SetActiveSessionMachine(&id)
				} else {
					app.SetActiveSessionMachine(nil)
				}
				termCtrl.SelectTab(tab.ID)
				app.Navigate(state.RouteTerminal)
			}).ContextMenu(func(m *ui.Menu) {
				m.Item(app.TPeek(i18n.KeyCommonReconnect)).Icon(theme.MenuIcon(theme.IconRotateCW)).OnClick(func() {
					termCtrl.ReconnectTab(tab.ID)
				})
				m.Separator()
				m.Item(app.TPeek(i18n.KeyShellCloseTerminal)).Danger().OnClick(func() {
					requestCloseTab(tab, nil)
				})
			}).Children(func() {
				theme.DynamicStatusDot(func() theme.Tone {
					if tab.Status.Get() == terminal.StatusConnected {
						return theme.ToneOK
					}
					return theme.ToneNeutral
				}, 6)
				ui.Text(func() string {
					if title := strings.TrimSpace(tab.Title.Get()); title != "" {
						return title
					}
					return tab.HostLabel
				}).Style(
					s.FontSize(theme.FontCode),
					s.FontWeight(func() s.Weight {
						if isTabSelected() {
							return s.Semibold
						}
						return s.Regular
					}),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
				ui.ButtonBase().Label("Close tab "+tab.ID).Tooltip(app.TPeek(i18n.KeyShellCloseTerminal)).Style(
					s.Width(18),
					s.Height(18),
					s.Radius(5),
					s.Shrink(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Hover(s.Background(theme.CFill11)),
				).OnClick(func() {
					requestCloseTab(tab, nil)
				}).Children(func() {
					theme.Icon(theme.IconX, 10, s.Palette.TextMuted)
				})
			})
		}
	}
}

func renderSidebarStatusFooter(app *state.AppState) {
	ui.ButtonBase().Style(
		s.Width(s.Fill),
		s.Height(28),
		s.PaddingX(theme.S2),
		s.Radius(8),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.S2),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill6)),
	).OnClick(func() {
		app.Navigate(state.RouteSettings)
	}).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0), s.Grow(1)).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone {
				return syncStatusTone(app.SyncStatus.Get().Status)
			}, 7)
			ui.Text(func() string {
				return syncStatusLabel(app, app.SyncStatus.Get().Status)
			}).Style(theme.FHelp, s.SingleLine(true))
		})
		theme.Tag(func() string {
			if app.PendingApproval.Get() != nil {
				return app.T(i18n.KeyShellMCPTagApproval)
			}
			if app.MCPRunning.Get() {
				return app.T(i18n.KeyShellMCPTagOn)
			}
			return app.T(i18n.KeyShellMCPTagOff)
		}, theme.IconSparkles, theme.TagAccent)
	})
}

func collectSessionOwners(app *state.AppState, termCtrl *terminal.Controller, filesCtrl *files.Controller) []sessionOwner {
	machines := app.Machines.Get()
	machineByID := make(map[uuid.UUID]domain.Machine, len(machines))
	for _, m := range machines {
		machineByID[m.ID] = m
	}

	var order []uuid.UUID
	byID := map[uuid.UUID]*sessionOwner{}
	ensure := func(id uuid.UUID, fallback string) *sessionOwner {
		if existing, ok := byID[id]; ok {
			return existing
		}
		title := fallback
		flag := ""
		if m, ok := machineByID[id]; ok {
			title = m.Name
			if strings.TrimSpace(title) == "" {
				title = m.RemoteAddress
			}
			flag = theme.Flag(title)
		}
		if title == "" {
			title = "Session"
		}
		so := &sessionOwner{
			machineID: id,
			title:     title,
			flag:      flag,
		}
		byID[id] = so
		order = append(order, id)
		return so
	}

	if termCtrl != nil {
		for _, tab := range termCtrl.Tabs.Get() {
			so := ensure(tab.MachineID, tab.HostLabel)
			so.terminals = append(so.terminals, tab)
		}
	}
	if filesCtrl != nil {
		for _, pane := range []*files.PaneState{filesCtrl.Left, filesCtrl.Right} {
			if pane == nil {
				continue
			}
			if pane.Kind.Get() == files.PaneRemote {
				if id := pane.MachineID.Get(); id != uuid.Nil {
					ensure(id, "Files").hasFiles = true
				}
			}
		}
	}
	for _, id := range app.OpenMonitorIDs.Get() {
		if id != uuid.Nil {
			ensure(id, "Monitor").hasMon = true
		}
	}

	out := make([]sessionOwner, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

func sessionOwnersKey(owners []sessionOwner) string {
	if len(owners) == 0 {
		return ""
	}
	var b strings.Builder
	for _, o := range owners {
		b.WriteString(o.machineID.String())
		b.WriteByte(':')
		b.WriteString(o.title)
		b.WriteByte(':')
		for _, t := range o.terminals {
			b.WriteString(t.ID)
			b.WriteByte(',')
		}
		if o.hasFiles {
			b.WriteByte('F')
		}
		if o.hasMon {
			b.WriteByte('M')
		}
		b.WriteByte(';')
	}
	return b.String()
}

func renderMobileShell(app *state.AppState, pages Pages, mMode *ui.Signal[mobileMode], mBackOrigin *ui.Signal[mobileMode]) {
	termCtrl := terminal.Shared(app)
	filesCtrl := files.Shared(app)

	ui.Column().Style(shellRootStyle, s.Background(theme.CWindow)).Children(func() {
		// Compact back bar when viewing a pushed sub-page from More or Sessions.
		// Note: MyGo's engine already applies SafeArea() (including mobile keyboard
		// inset) to the root view, so we must not duplicate SafeArea top/bottom here.
		showBackBar := ui.NewMemo(func() bool {
			if mMode.Get() != mobileModeRoute {
				return false
			}
			r := app.ActiveRoute.Get()
			return r == state.RouteIdentities || r == state.RoutePortForward || r == state.RouteSettings ||
				r == state.RouteTerminal || r == state.RouteFiles || r == state.RouteMonitor
		})
		ui.Show(showBackBar.Get, func() {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(40),
				s.Shrink(0),
				s.PaddingX(theme.S3),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Background(s.Palette.Surface),
				s.BorderWidth(0, 0, 0.5, 0),
				s.BorderColor(s.Palette.Border),
			).Children(func() {
				theme.ButtonWith(func() string {
					if mBackOrigin.Get() == mobileModeSessions {
						return app.T(i18n.KeyNavSessions)
					}
					return app.T(i18n.KeyNavMore)
				}, theme.IconChevronLeft, theme.ButtonGhost, theme.ButtonSmall, func() {
					origin := mBackOrigin.Peek()
					if origin == mobileModeSessions {
						mMode.Set(mobileModeSessions)
					} else {
						mMode.Set(mobileModeMore)
					}
				})
				ui.Text(func() string { return mobileRouteTitle(app, app.ActiveRoute.Get()) }).Style(theme.FBodyStrong)
				ui.Box().Style(s.Width(48), s.Height(1))
			})
		})

		// Main mobile viewport.
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(mMode.Get, func(mode mobileMode) {
				switch mode {
				case mobileModeSessions:
					renderMobileSessionsHub(app, termCtrl, filesCtrl, mMode, mBackOrigin)
				case mobileModeMore:
					renderMobileMoreHub(app, mMode, mBackOrigin)
				default:
					renderActivePage(app, pages)
				}
			})
		})

		// Tamio iOS 5-tab bottom bar: Home · Servers · Sessions · Snippets · More.
		ui.Row().Style(
			mobileBottomBarStyle,
			s.PaddingBottom(6),
		).Children(func() {
			renderMobileTab := func(icon theme.IconName, labelFn func() string, activeFn func() bool, onTap func()) {
				ui.ButtonBase().Style(mobileTabBtnStyle).OnClick(onTap).Children(func() {
					ui.Icon(theme.IconSVG(icon)).Style(
						s.Width(20),
						s.Height(20),
						s.Shrink(0),
						s.TextColor(func() s.Color {
							if activeFn() {
								return theme.CAccent
							}
							return s.Palette.TextMuted
						}),
					)
					ui.Text(labelFn).Style(
						s.FontSize(theme.FontAxis),
						s.FontWeight(s.Medium),
						s.SingleLine(true),
						s.TextColor(func() s.Color {
							if activeFn() {
								return theme.CAccent
							}
							return s.Palette.TextMuted
						}),
					)
				})
			}

			renderMobileTab(
				theme.IconHouse,
				func() string { return app.T(i18n.KeyNavHome) },
				func() bool { return mMode.Get() == mobileModeRoute && app.ActiveRoute.Get() == state.RouteHome },
				func() {
					mMode.Set(mobileModeRoute)
					app.Navigate(state.RouteHome)
				},
			)
			renderMobileTab(
				theme.IconServer,
				func() string { return app.T(i18n.KeyNavServers) },
				func() bool { return mMode.Get() == mobileModeRoute && app.ActiveRoute.Get() == state.RouteServers },
				func() {
					mMode.Set(mobileModeRoute)
					app.Navigate(state.RouteServers)
				},
			)
			renderMobileTab(
				theme.IconSquareTerminal,
				func() string { return app.T(i18n.KeyNavSessions) },
				func() bool {
					if mMode.Get() == mobileModeSessions {
						return true
					}
					return mMode.Get() == mobileModeRoute && app.ActiveRoute.Get().IsSession()
				},
				func() {
					mMode.Set(mobileModeSessions)
				},
			)
			renderMobileTab(
				theme.IconCodeXML,
				func() string { return app.T(i18n.KeyNavSnippets) },
				func() bool { return mMode.Get() == mobileModeRoute && app.ActiveRoute.Get() == state.RouteSnippets },
				func() {
					mMode.Set(mobileModeRoute)
					app.Navigate(state.RouteSnippets)
				},
			)
			renderMobileTab(
				theme.IconEllipsis,
				func() string { return app.T(i18n.KeyNavMore) },
				func() bool {
					if mMode.Get() == mobileModeMore {
						return true
					}
					if mMode.Get() == mobileModeRoute {
						r := app.ActiveRoute.Get()
						return r == state.RouteIdentities || r == state.RoutePortForward || r == state.RouteSettings
					}
					return false
				},
				func() {
					mMode.Set(mobileModeMore)
				},
			)
		})
	})
}

func renderMobileSessionsHub(app *state.AppState, termCtrl *terminal.Controller, filesCtrl *files.Controller, mMode, mBackOrigin *ui.Signal[mobileMode]) {
	owners := ui.NewMemoFunc(func() []sessionOwner {
		return collectSessionOwners(app, termCtrl, filesCtrl)
	}, nil)
	ownersKey := ui.NewMemo(func() string {
		return sessionOwnersKey(owners.Get())
	})

	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S4), s.Gap(theme.S4)).Children(func() {
			theme.PageTitle(func() string { return app.T(i18n.KeyNavSessions) }, "")

			ui.Show(func() bool { return ownersKey.Get() == "" }, func() {
				theme.EmptyStateIcon(
					theme.IconSquareTerminal,
					func() string { return app.T(i18n.KeyShellNoActiveSessions) },
					func() string { return app.T(i18n.KeyShellNoActiveDesc) },
					"",
					nil,
				)
			}, func() {
				ui.DynamicOn(ownersKey.Get, func(_ string) {
					list := owners.Peek()
					theme.Card(func() {
						rows := make([]func(), 0, len(list))
						for _, o := range list {
							owner := o
							rows = append(rows, func() {
								renderMobileGroupedRow(theme.IconSquareTerminal, func() string { return owner.title }, nil, func() {
									id := owner.machineID
									app.SetActiveSessionMachine(&id)
									mBackOrigin.Set(mobileModeSessions)
									mMode.Set(mobileModeRoute)
									switch {
									case len(owner.terminals) > 0:
										termCtrl.SelectTab(owner.terminals[0].ID)
										app.Navigate(state.RouteTerminal)
									case owner.hasFiles:
										app.Navigate(state.RouteFiles)
									default:
										app.Navigate(state.RouteMonitor)
									}
								})
							})
						}
						theme.DividedStack(rows...)
					}, s.PaddingY(theme.S1), s.PaddingX(theme.S3))
				})
			})

			// Quick open tools.
			theme.Card(func() {
				theme.DividedStack(
					func() {
						renderMobileGroupedRow(theme.IconSquareTerminal, func() string { return app.T(i18n.KeyNavTerminal) }, nil, func() {
							mBackOrigin.Set(mobileModeSessions)
							mMode.Set(mobileModeRoute)
							app.Navigate(state.RouteTerminal)
						})
					},
					func() {
						renderMobileGroupedRow(theme.IconFolder, func() string { return app.T(i18n.KeyNavFiles) }, nil, func() {
							mBackOrigin.Set(mobileModeSessions)
							mMode.Set(mobileModeRoute)
							app.Navigate(state.RouteFiles)
						})
					},
				)
			}, s.PaddingY(theme.S1), s.PaddingX(theme.S3))
		})
	})
}

func renderMobileMoreHub(app *state.AppState, mMode, mBackOrigin *ui.Signal[mobileMode]) {
	openFromMore := func(route state.Route) {
		mBackOrigin.Set(mobileModeMore)
		mMode.Set(mobileModeRoute)
		app.Navigate(route)
	}

	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S4), s.Gap(theme.S4)).Children(func() {
			theme.PageTitle(func() string { return app.T(i18n.KeyNavMore) }, "")

			theme.Card(func() {
				theme.DividedStack(
					func() {
						renderMobileGroupedRow(
							theme.IconKeyRound,
							func() string { return app.T(i18n.KeyNavIdentities) },
							func() string {
								if n := len(app.Identities.Get()); n > 0 {
									return fmt.Sprintf("%d", n)
								}
								return ""
							},
							func() { openFromMore(state.RouteIdentities) },
						)
					},
					func() {
						renderMobileGroupedRow(
							theme.IconArrowLeftRight,
							func() string { return app.T(i18n.KeyNavPortForwards) },
							func() string {
								if n := len(app.PortForwards.Get()); n > 0 {
									return fmt.Sprintf("%d", n)
								}
								return ""
							},
							func() { openFromMore(state.RoutePortForward) },
						)
					},
					func() {
						renderMobileGroupedRow(
							theme.IconFolder,
							func() string { return app.T(i18n.KeyNavFiles) },
							nil,
							func() { openFromMore(state.RouteFiles) },
						)
					},
				)
			}, s.PaddingY(theme.S1), s.PaddingX(theme.S3))

			theme.Card(func() {
				renderMobileGroupedRow(
					theme.IconSettings,
					func() string { return app.T(i18n.KeyNavSettings) },
					func() string { return syncStatusLabel(app, app.SyncStatus.Get().Status) },
					func() { openFromMore(state.RouteSettings) },
				)
			}, s.PaddingY(theme.S1), s.PaddingX(theme.S3))
		})
	})
}

func renderMobileGroupedRow(icon theme.IconName, titleFn, detailFn func() string, onClick func()) {
	ui.ButtonBase().Style(
		s.Width(s.Fill),
		s.MinHeight(44),
		s.PaddingY(6),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(theme.S3),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
	).OnClick(onClick).Children(func() {
		theme.SymbolTile(icon, 28, true)
		ui.Text(titleFn).Style(theme.FBody, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		if detailFn != nil {
			ui.Show(func() bool { return detailFn() != "" }, func() {
				ui.Text(detailFn).Style(theme.FHelp, theme.FTabular, s.Shrink(0))
			})
		}
		theme.Icon(theme.IconChevronRight, 14, theme.CInkTertiary)
	})
}

func mobileRouteTitle(app *state.AppState, route state.Route) string {
	switch route {
	case state.RouteIdentities:
		return app.T(i18n.KeyNavIdentities)
	case state.RoutePortForward:
		return app.T(i18n.KeyNavPortForwards)
	case state.RouteSettings:
		return app.T(i18n.KeyNavSettings)
	case state.RouteTerminal:
		return app.T(i18n.KeyNavTerminal)
	case state.RouteFiles:
		return app.T(i18n.KeyNavFiles)
	case state.RouteMonitor:
		return app.T(i18n.KeyNavMonitor)
	default:
		return app.T(i18n.KeyAppName)
	}
}

type activePageKey struct {
	route     state.Route
	monitorID uuid.UUID
}

func renderActivePage(app *state.AppState, pages Pages) {
	pageKey := ui.NewMemo(func() activePageKey {
		r := app.ActiveRoute.Get()
		var monID uuid.UUID
		if r == state.RouteMonitor {
			if cur := app.ActiveSessionMachineID.Get(); cur != nil {
				monID = *cur
			}
		}
		return activePageKey{route: r, monitorID: monID}
	})
	ui.DynamicOn(pageKey.Get, func(key activePageKey) {
		route := key.route
		var builder func(*state.AppState) ui.Element
		switch route {
		case state.RouteHome:
			builder = pages.Home
		case state.RouteServers:
			builder = pages.Servers
		case state.RouteIdentities:
			builder = pages.Identities
			if builder == nil {
				builder = pages.Vault
			}
		case state.RouteSnippets:
			builder = pages.Snippets
			if builder == nil {
				builder = pages.Vault
			}
		case state.RoutePortForward:
			builder = pages.PortForward
			if builder == nil {
				builder = pages.Vault
			}
		case state.RouteTerminal:
			builder = pages.Terminal
		case state.RouteFiles:
			builder = pages.Files
		case state.RouteMonitor:
			if pages.Monitor != nil {
				pages.Monitor(app, key.monitorID)
				return
			}
		case state.RouteVault:
			builder = pages.Vault
			if builder == nil {
				builder = pages.Identities
			}
		case state.RouteSettings:
			builder = pages.Settings
		}
		if builder == nil {
			theme.EmptyStateIcon(
				theme.IconCircleHelp,
				func() string { return app.T(i18n.KeyCommonPageUnavailable) },
				func() string { return app.Tf(i18n.KeyCommonPageUnavailableDesc, route) },
				"",
				nil,
			)
			return
		}
		builder(app)
	})
}

func renderToastBanner(app *state.AppState) {
	ui.Row().Style(toastOverlayStyle).Children(func() {
		ui.Row().Style(toastPillStyle).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone {
				if t := app.Toast.Get(); t != nil {
					return t.Tone
				}
				return theme.ToneNeutral
			}, 8)
			ui.Text(func() string {
				if t := app.Toast.Get(); t != nil {
					return t.Text
				}
				return ""
			}).Style(theme.FBody, s.Grow(1), s.MinWidth(0))
			theme.SmallButton(func() string { return app.T(i18n.KeyCommonDismiss) }, theme.ButtonGhost, func() {
				app.DismissToast()
			})
		})
	})
}

func renderMCPApprovalModal(app *state.AppState) {
	reqKey := ui.NewMemo(func() uuid.UUID {
		if req := app.PendingApproval.Get(); req != nil {
			return req.ID
		}
		return uuid.Nil
	})
	ui.Box().Style(modalBackdropStyle).Children(func() {
		ui.DynamicOn(reqKey.Get, func(boundReqID uuid.UUID) {
			req := app.PendingApproval.Peek()
			if req == nil || req.ID != boundReqID {
				return
			}
			reqSnapshot := *req
			ui.Box().Style(s.Width(s.Fill), s.MaxWidth(580), s.MaxHeight(s.Fill)).Children(func() {
				theme.Sheet(
					app.TPeek(i18n.KeyMCPApprovalRequired),
					"",
					func() {
						ui.Column().Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0), s.Gap(theme.S3)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
								theme.SymbolTile(theme.IconShield, 28, true)
								ui.Text(func() string {
									return app.Tf(i18n.KeyMCPApprovalPrompt, reqSnapshot.Client, reqSnapshot.Tool)
								}).Style(theme.FBodyStrong, s.Grow(1), s.MinWidth(0))
								theme.Tag(reqSnapshot.Tool, theme.IconSparkles, theme.TagWarning)
							})

							ui.Text(reqSnapshot.Summary).Style(theme.SubtitleStyle, s.Shrink(0))

							if len(reqSnapshot.HostNames) > 0 {
								ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Align(s.Start), s.Justify(s.SpaceBetween), s.Gap(theme.S3)).Children(func() {
									ui.Text(func() string { return app.T(i18n.KeyMCPTargets) }).Style(theme.FHelp, s.Shrink(0))
									ui.Text(strings.Join(reqSnapshot.HostNames, ", ")).Style(theme.FBodyStrong, s.Grow(1), s.MinWidth(0), s.TextAlign(s.End))
								})
							}

							if strings.TrimSpace(reqSnapshot.Detail) != "" {
								theme.Box(func() {
									ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(280), s.MinHeight(0)).Children(func() {
										ui.Text(reqSnapshot.Detail).Style(theme.FCode, s.Width(s.Fill))
									})
								}, s.Shrink(1), s.MinHeight(0), s.Overflow(s.Clip))
							}
						})
					},
					func() {
						resolve := func(approved bool, scope domain.ApprovalScope) {
							if err := app.ResolveMCPApproval(domain.MCPApprovalDecision{
								RequestID: boundReqID,
								Approved:  approved,
								Scope:     scope,
							}); err != nil {
								app.ShowToast("Approval failed: "+err.Error(), theme.ToneDanger)
							}
						}
						theme.Button(func() string { return app.T(i18n.KeyMCPDeny) }, theme.ButtonDanger, func() {
							resolve(false, "")
						})
						theme.Button(func() string { return app.T(i18n.KeyMCPAlwaysAllow) }, theme.ButtonGhost, func() {
							resolve(true, domain.ApprovalAlways)
						})
						theme.Button(func() string { return app.T(i18n.KeyMCPApproveHour) }, theme.ButtonSecondary, func() {
							resolve(true, domain.ApprovalHour)
						})
						theme.Button(func() string { return app.T(i18n.KeyMCPApproveOnce) }, theme.ButtonPrimary, func() {
							resolve(true, domain.ApprovalOnce)
						})
					},
				)
			})
		})
	})
}

func renderLockOverlay(app *state.AppState, open *ui.Signal[bool], authFn LockAuthFunc, lockErr *ui.Signal[string], unlocking *ui.Signal[bool]) {
	unsupportedErr := ui.NewSignal(false)
	ui.Watch(app.Locked.Get, func(locked, _ bool) {
		if !locked {
			unsupportedErr.Set(false)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CWindow),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(theme.S5),
		)
		panel.Style(s.Width(s.Fill), s.MaxWidth(400), s.Background(s.Transparent), s.BorderWidth(0), s.Padding(0))
		theme.Card(func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3), s.PaddingY(theme.S3)).Children(func() {
				theme.SymbolTile(theme.IconLock, 44, true)
				ui.Text(func() string { return app.T(i18n.KeyShellLockTitle) }).Style(theme.FSheetTitle)
				ui.Text(func() string {
					if BuildLockSupport() {
						return app.T(i18n.KeyShellLockSubMobile)
					}
					return app.T(i18n.KeyShellLockSubDesktop)
				}).Style(theme.SubtitleStyle, s.TextAlign(s.Center))

				ui.Show(func() bool { return lockErr.Get() != "" }, func() {
					theme.Tag(lockErr.Get, theme.IconTriangleAlert, theme.TagDanger)
				})

				ui.Show(unsupportedErr.Get, func() {
					ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Text(func() string { return app.T(i18n.KeyShellLockRecoveryNotice) }).
							Style(theme.FHelp, s.TextAlign(s.Center))
						theme.Button(func() string { return app.T(i18n.KeyShellLockDisableContinue) }, theme.ButtonSecondary, func() {
							_ = app.SetBiometricLockEnabled(false)
							lockErr.Set("")
							unsupportedErr.Set(false)
							app.SetLocked(false)
						})
					})
				})

				theme.ButtonWith(func() string {
					if unlocking.Get() {
						return app.T(i18n.KeyShellLockUnlocking)
					}
					return app.T(i18n.KeyShellLockUnlock)
				}, theme.IconFingerprint, theme.ButtonPrimary, theme.ButtonRegular, func() {
					if unlocking.Peek() {
						return
					}
					uiCtx := ui.Current()
					unlocking.Set(true)
					lockErr.Set("")
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
						defer cancel()
						err := authFn(ctx, "Unlock Tamigo encrypted SSH vault")
						uiCtx.Post(func() {
							unlocking.Set(false)
							if err != nil {
								if errors.Is(err, errors.ErrUnsupported) {
									unsupportedErr.Set(true)
									lockErr.Set(app.TPeek(i18n.KeyShellLockUnsupported))
								} else {
									unsupportedErr.Set(false)
									lockErr.Set(app.TfPeek(i18n.KeyShellLockFailed, err.Error()))
								}
								return
							}
							lockErr.Set("")
							unsupportedErr.Set(false)
							app.SetLocked(false)
						})
					}()
				})
			})
		})
	})
}

func syncStatusTone(status domain.BackupSyncStatus) theme.Tone {
	switch status {
	case domain.BackupStatusSynced:
		return theme.ToneOK
	case domain.BackupStatusSyncing:
		return theme.ToneAccent
	case domain.BackupStatusLocked:
		return theme.ToneWarn
	case domain.BackupStatusFailed, domain.BackupStatusUnreadable:
		return theme.ToneDanger
	default:
		return theme.ToneNeutral
	}
}

func syncStatusLabel(app *state.AppState, status domain.BackupSyncStatus) string {
	switch status {
	case domain.BackupStatusIdle:
		return app.T(i18n.KeyBackupStatusIdle)
	case domain.BackupStatusSyncing:
		return app.T(i18n.KeyBackupStatusSyncing)
	case domain.BackupStatusSynced:
		return app.T(i18n.KeyBackupStatusSynced)
	case domain.BackupStatusLocked:
		return app.T(i18n.KeyBackupStatusLocked)
	case domain.BackupStatusFailed:
		return app.T(i18n.KeyBackupStatusFailed)
	case domain.BackupStatusUnreadable:
		return app.T(i18n.KeyBackupStatusUnreadable)
	default:
		return app.T(i18n.KeyBackupStatusOff)
	}
}
