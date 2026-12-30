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
	"github.com/delete-cloud/tamigo/internal/ui/vault"
	"github.com/egoist/mygo/plugins/biometrics"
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
	route   state.Route
	icon    theme.IconName
	label   func(*state.AppState) string
	badge   func(*state.AppState) int
	tooltip func() string
}

// The Identities page excludes credentials owned by individual servers.
func sharedIdentityCount(app *state.AppState) int {
	n := 0
	for _, id := range app.Identities.Get() {
		if !id.IsPrivate {
			n++
		}
	}
	return n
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
		badge: sharedIdentityCount,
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
	panes     []paneSession
	monitorID uuid.UUID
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
		theme.SelectionMotion,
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
	mBackOrigin := ui.NewSignal(mobileOrigin{mode: mobileModeRoute})

	ui.Watch(app.Locked.Get, func(locked, _ bool) {
		lockDialogOpen.Set(locked)
	})
	ui.Watch(lockDialogOpen.Get, func(open, _ bool) {
		// Refuse Escape / backdrop dismissal while the app remains locked.
		if !open && app.Locked.Peek() {
			lockDialogOpen.Set(true)
		}
	})
	uiCtx := ui.Current()
	vault.BindSnippetWindow(app)
	watchTerminalDirectories(app, mMode, terminal.Shared(app), files.Shared(app))
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(uiCtx.Size().Get())
	})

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
				termCtrl.OpenRequest(req)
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
				filesCtrl.SetPaneRemoteSnapshot(filesCtrl.Right, req.Target(), req.InitialPath)
			}
		})
	}, nil)
	glassActive := ui.NewMemo(func() bool {
		prefs := app.Preferences.Get()
		return prefs.FrostedGlass && !uiCtx.Preferences().ReduceTransparency && uiCtx.Vibrancy().Get()
	})
	// Theme the window itself so MyGo can interpolate palette colors on
	// the shell and its overlays without snapshotting any terminal content.
	type appearance struct {
		mode  domain.AppearanceMode
		glass bool
	}
	ui.Watch(func() appearance { return appearance{app.Preferences.Get().Appearance, glassActive.Get()} }, func(next, _ appearance) {
		switch next.mode {
		case domain.AppearanceDark, domain.AppearanceLight:
			uiCtx.SetTheme(theme.ResolveThemeWith(next.mode, false, next.glass))
		default:
			if next.glass {
				uiCtx.SetThemes(theme.LightGlass(), theme.DarkGlass())
			} else {
				uiCtx.SetThemes(theme.Light(), theme.Dark())
			}
		}
	})
	return ui.Box().Style(
		shellRootStyle, theme.SurfaceMotion,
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

			// Global Open Terminals multi-select picker (⇧⌘T / Open Terminals… menu).
			renderOpenTerminalsHost(app)
			ui.Show(func() bool { return !isCompact.Get() }, func() { renderPalette(app) })

			// Global dismissible Toast capsule (suppressed while locked).
			ui.Show(func() bool { return !app.Locked.Get() && app.Toast.Get() != nil }, func() {
				ui.Show(isCompact.Get, func() { renderMobileToast(app, mMode) }, func() { renderToastBanner(app) })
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

	sessions := newSidebarSessions(app, termCtrl, filesCtrl)
	sessions.renderConfirmation()

	// SidebarSlide curve (0.25, 0.1, 0.25, 1) over 0.24s: offsets only Left constraints,
	// so the active page (and its terminal surface) stays mounted throughout the slide.
	slideOffset := ui.AnimateTo(func() float32 {
		if app.SidebarCollapsed.Get() {
			return -theme.SidebarSpan
		}
		return 0
	}, ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.CubicBezier(0.25, 0.1, 0.25, 1)})
	theme.BindDesktopSidebarSlide(slideOffset)
	ui.OnCleanup(func() { theme.BindDesktopSidebarSlide(nil) })

	ui.ZStack().Style(shellRootStyle).Children(func() {
		// Detail content column sits to the right of the floating sidebar card (SidebarSpan = 232pt),
		// expanding to full width when the user collapses the sidebar (Toggle Sidebar / Ctrl+Cmd+S).
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Right(0),
			s.Bottom(0),
			s.Left(func() s.Length { return s.Px(theme.SidebarSpan + slideOffset.Get()) }),
			theme.SurfaceMotion, s.Background(theme.CWindow),
			s.Overflow(s.Clip),
		).Children(func() {
			// Keep the window background and clipping stationary on glass.
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill),
				theme.PageMotion(app.ActiveRoute.Get, func(from, to state.Route) theme.PageShift {
					if to == state.RouteTerminal || (from.IsSession() && to.IsSession()) {
						return theme.PageShift{}
					}
					return theme.Rise()
				}),
			).Children(func() { renderActivePage(app, pages) })
		})

		// Persistent toolbar toggle (Tamio ToolbarID.sidebarToggle): always mounted right
		// after the window controls so it never overlaps page leading toolbar items.
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length { return s.Px(theme.DesktopSidebarToggleLeft()) }),
			s.Top((theme.ToolbarBand-theme.ControlHeight)/2),
			s.ZIndex(40),
		).Children(func() {
			ui.DynamicOn(func() string {
				if app.SidebarCollapsed.Get() {
					return app.T(i18n.KeyShellShowSidebar)
				}
				return app.T(i18n.KeyShellHideSidebar)
			}, func(label string) {
				theme.IconButton(theme.IconPanelLeft, label, theme.ButtonGhost, theme.ButtonRegular, func() {
					app.ToggleSidebar()
				})
			})
		})

		// Floating 216pt rounded-18 glass sidebar card (inset 8pt on top, left, bottom).
		ui.Show(func() bool { return !app.SidebarCollapsed.Get() || !slideOffset.Settled() }, func() {
			sidebarAttrs := []s.Attr{theme.SurfaceMotion,
				s.Position(s.Absolute),
				s.Top(theme.SidebarInset),
				s.Left(func() s.Length { return s.Px(theme.SidebarInset + slideOffset.Get()) }),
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
				).Children(func() {
					ui.Row().Style(
						s.Grow(1),
						s.MinWidth(0),
						s.Align(s.Center),
						s.Gap(theme.S2),
						s.PaddingLeft(func() float32 {
							if ui.Current().TitleBar().Get().Left > 0 {
								return 0
							}
							pad := theme.DesktopSidebarToggleLeft() + theme.ControlHeight + theme.S2 - (theme.SidebarInset + 14)
							if pad < 0 {
								return 0
							}
							return pad
						}),
					).Children(func() {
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
						owners, ownersKey := sessions.owners, sessions.ownersKey
						ui.Show(func() bool { return ownersKey.Get() != "" }, func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								renderSidebarHeader(func() string { return app.T(i18n.KeyNavSessions) })
								ui.Show(func() bool { return len(owners.Get()) > 1 || len(termCtrl.Tabs.Get()) > 1 }, func() {
									theme.IconButton(theme.IconX, app.TPeek(i18n.KeyShellCloseAllSessions), theme.ButtonGhost, theme.ButtonSmall, sessions.closeAll)
								})
							})
							ui.DynamicOn(ownersKey.Get, func(_ string) {
								list := owners.Peek()
								ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
									for _, owner := range list {
										renderSidebarOwnerRows(sessions, owner)
									}
								})
							})
						})
					})
				})

				// Bottom-pinned footer: abnormal-state badges (only when present), update pill, Settings row.
				ui.Column().Style(
					s.Width(s.Fill),
					s.Shrink(0),
					s.Align(s.Start),
					s.PaddingX(10),
					s.PaddingTop(theme.S2),
					s.PaddingBottom(theme.S2),
					s.Gap(theme.S2),
				).Children(func() {
					renderSidebarStatusFooter(app)
					ui.Show(func() bool {
						u := app.AvailableUpdate.Get()
						return u != nil && u.UpdateAvailable && u.LatestVersion != ""
					}, func() {
						updateLabel := func() string { return app.T(i18n.KeyShellUpdateAvailable) }
						ui.ButtonBase().Label(updateLabel).Style(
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
							theme.PressMotion, s.Pressed(s.Background(theme.CFill16)),
						).OnClick(func() {
							app.OpenSettingsTab("about")
						}).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
								theme.Icon(theme.IconDownload, 12, theme.CAccent)
								ui.Text(updateLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(theme.CAccent), s.SingleLine(true))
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
						route:   state.RouteSettings,
						icon:    theme.IconSettings,
						label:   func(a *state.AppState) string { return a.T(i18n.KeyNavSettings) },
						tooltip: func() string { return app.T(i18n.KeyShellSettingsTooltip) },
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
	row := ui.ButtonBase().Style(
		sidebarRowBaseStyle,
		s.PaddingRight(10),
		s.Background(s.Transparent),
		s.When(func() bool { return !isSelected() }, s.Hover(s.Background(theme.CFill6))),
	).OnClick(func() {
		app.Navigate(item.route)
	})
	if item.tooltip != nil {
		row = row.Tooltip(item.tooltip)
	}
	row.Children(func() {
		theme.Indicator(app.ActiveRoute, isSelected, theme.CSidebarSelect, 8)
		// 36.5pt icon column matching Tamio SidebarMetrics.medium (icon center 19.25, icon 17*0.92pt).
		ui.Box().Style(
			s.Width(36.5),
			s.Height(theme.DenseRowHeight),
			s.PaddingLeft(2),
			s.Shrink(0),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Icon(theme.IconSVG(item.icon)).Style(
				s.Width(15.64),
				s.Height(15.64),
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
					s.PaddingLeft(6),
					s.Shrink(0),
				)
			})
		}
	})
}

func renderSidebarOwnerRows(sessions *sidebarSessions, owner sessionOwner) {
	app, termCtrl := sessions.app, sessions.term
	multiTerm := len(owner.terminals) > 1
	key := owner.rowKey()
	isOwnerSelected := func() bool { return sessions.selected(key) }

	displayName := owner.title
	if owner.flag != "" {
		displayName = owner.flag + " " + owner.title
	}

	activateOwner := func() {
		if sessions.click(key) {
			return
		}
		id := owner.machineID
		app.SetActiveSessionMachine(&id)
		switch {
		case len(owner.terminals) > 0:
			termCtrl.SelectTab(owner.terminals[0].ID)
			app.Navigate(state.RouteTerminal)
		case len(owner.panes) > 0:
			sessions.files.ShowPane(owner.panes[0].pane)
			app.Navigate(state.RouteFiles)
		case owner.monitorID != uuid.Nil:
			app.Navigate(state.RouteMonitor)
		}
	}

	closeOwner := func() { sessions.closeRow(key) }
	hasTools := len(owner.terminals) > 0 || len(owner.panes) > 0 || owner.monitorID != uuid.Nil
	hovered := ui.NewSignal(false)
	rowFocused := ui.NewSignal(false)
	showClose := func() bool { return hovered.Get() || rowFocused.Get() }

	duplicateFirstTerminal := func() {
		t0 := owner.terminals[0]
		mid := t0.MachineID
		if mid == uuid.Nil {
			mid = owner.machineID
		}
		duplicateSidebarTerminal(app, mid, t0.IsLocal)
	}

	// Keep the owner stationary when a child opens or closes. Selection
	// keys intentionally include membership, motion keys only the host.
	type ownerMotion struct{ id uuid.UUID }
	row := ui.ButtonBase().Style(
		sidebarRowBaseStyle, theme.ItemMotion(ownerMotion{owner.machineID}),
		s.PaddingLeft(10.75),
		s.PaddingRight(0),
		s.Gap(theme.S2),
		s.Background(func() s.Color {
			if isOwnerSelected() {
				return theme.CSidebarSelect
			}
			return s.Transparent
		}),
		s.When(func() bool { return !isOwnerSelected() }, s.Hover(s.Background(theme.CFill6))),
	).OnHover(func(in bool) { hovered.Set(in) }).OnFocus(func(in bool) { rowFocused.Set(in) }).OnClick(activateOwner).ContextMenu(theme.MotionMenu(func(m *ui.Menu) {
		if sessions.multiMenu(m, key) {
			return
		}
		if len(owner.terminals) > 0 {
			m.Item(app.TPeek(i18n.KeyShellDuplicateTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(duplicateFirstTerminal)
			m.Separator()
		}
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
	}))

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
		ui.Show(showClose, func() {
			ui.Row().Style(s.Shrink(0), s.PaddingRight(8), s.Align(s.Center)).Children(func() {
				ui.ButtonBase().Label("Close "+owner.title).Tooltip(func() string {
					return app.T(i18n.KeyShellCloseSession)
				}).Style(
					s.Width(18),
					s.Height(18),
					s.Radius(9),
					s.Shrink(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Hover(s.Background(s.Palette.Text.Alpha(0.14))),
					theme.PressMotion, s.Pressed(s.Background(s.Palette.Text.Alpha(0.22))),
				).OnClick(closeOwner).Children(func() {
					theme.Icon(theme.IconX, 9.5, s.Palette.TextMuted)
				})
			})
		}, func() {
			if hasTools {
				ui.Row().Style(s.Align(s.Center), s.Gap(3), s.Shrink(0), s.PaddingRight(10)).Children(func() {
					if len(owner.terminals) == 1 {
						status := owner.terminals[0].Status
						theme.Pulse(func() bool { return !app.Locked.Get() && status.Get() == terminal.StatusConnecting }, func() {
							theme.DynamicStatusDot(func() theme.Tone { return terminal.StatusTone(status.Get()) }, 6)
						})
					}
					if len(owner.terminals) > 0 {
						sidebarToolIcon(theme.IconSquareTerminal)
					}
					if len(owner.panes) > 0 {
						sidebarToolIcon(theme.IconFolder)
					}
					if owner.monitorID != uuid.Nil {
						sidebarToolIcon(theme.IconActivity)
					}
				})
			}
		})
	})

	// Sub-rows when a server has multiple open terminals.
	if multiTerm {
		for _, t := range owner.terminals {
			tab := t
			tabKey := sessionRow{tab: tab}
			isTabSelected := func() bool { return sessions.selected(tabKey) }
			closeTab := func() { sessions.closeRow(tabKey) }
			subHovered := ui.NewSignal(false)
			subFocused := ui.NewSignal(false)
			subMid := tab.MachineID
			if subMid == uuid.Nil {
				subMid = owner.machineID
			}
			duplicateTab := func() {
				duplicateSidebarTerminal(app, subMid, tab.IsLocal)
			}
			ui.ButtonBase().Style(
				sidebarRowBaseStyle, theme.ItemMotion(tabKey),
				s.PaddingLeft(22.75),
				s.PaddingRight(8),
				s.Gap(6),
				s.Background(func() s.Color {
					if isTabSelected() {
						return theme.CSidebarSelect
					}
					return s.Transparent
				}),
				s.When(func() bool { return !isTabSelected() }, s.Hover(s.Background(theme.CFill6))),
			).OnHover(func(in bool) { subHovered.Set(in) }).OnFocus(func(in bool) { subFocused.Set(in) }).OnClick(func() {
				if sessions.click(tabKey) {
					return
				}
				termCtrl.SelectTab(tab.ID)
				app.Navigate(state.RouteTerminal)
			}).ContextMenu(theme.MotionMenu(func(m *ui.Menu) {
				if sessions.multiMenu(m, tabKey) {
					return
				}
				m.Item(app.TPeek(i18n.KeyShellDuplicateTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(duplicateTab)
				m.Item(app.TPeek(i18n.KeyCommonReconnect)).Icon(theme.MenuIcon(theme.IconRotateCW)).OnClick(func() {
					termCtrl.ReconnectTab(tab.ID)
				})
				m.Separator()
				m.Item(app.TPeek(i18n.KeyShellCloseTerminal)).Danger().OnClick(closeTab)
			})).Children(func() {
				theme.Pulse(func() bool { return !app.Locked.Get() && tab.Status.Get() == terminal.StatusConnecting }, func() { theme.DynamicStatusDot(func() theme.Tone { return terminal.StatusTone(tab.Status.Get()) }, 6) })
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
				ui.Show(func() bool { return subHovered.Get() || subFocused.Get() }, func() {
					ui.ButtonBase().Label("Close tab "+tab.ID).Tooltip(func() string {
						return app.T(i18n.KeyShellCloseTerminal)
					}).Style(
						s.Width(18),
						s.Height(18),
						s.Radius(9),
						s.Shrink(0),
						s.Align(s.Center),
						s.Justify(s.Center),
						s.Cursor(s.CursorPointer),
						s.Background(s.Transparent),
						s.Hover(s.Background(s.Palette.Text.Alpha(0.14))),
						theme.PressMotion, s.Pressed(s.Background(s.Palette.Text.Alpha(0.22))),
					).OnClick(closeTab).Children(func() {
						theme.Icon(theme.IconX, 9.5, s.Palette.TextMuted)
					})
				})
			})
		}
	}
}

func sidebarToolIcon(icon theme.IconName) {
	ui.Box().Style(s.Width(12), s.Height(12), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		theme.Icon(icon, 11, s.Palette.TextMuted)
	})
}

// duplicateSidebarTerminal opens a brand-new independent terminal session on the same
// target (reuseExisting=false, never DuplicateMachine), always routing to Terminal
// like Tamio's TerminalContext.duplicate() (TerminalViewController.swift:745-753).
func duplicateSidebarTerminal(app *state.AppState, machineID uuid.UUID, isLocal bool) {
	if isLocal || machineID == uuid.Nil {
		app.OpenLocalTerminal()
		return
	}
	m, ok := app.MachineByID(machineID)
	if !ok {
		return
	}
	app.OpenTerminalSnapshot(m, "", false)
	app.Navigate(state.RouteTerminal)
}

func sidebarSyncFooterAbnormal(status domain.BackupSyncStatus) bool {
	switch status {
	case domain.BackupStatusFailed, domain.BackupStatusUnreadable, domain.BackupStatusLocked:
		return true
	default:
		return false
	}
}

func renderSidebarFooterBadge(labelFn func() string, icon theme.IconName, bg, fg s.Color, tooltipFn func() string, onClick func()) {
	ui.ButtonBase().Label(labelFn).Tooltip(tooltipFn).Style(
		s.Height(20),
		s.HitSlopY(4),
		s.Radius(theme.RadiusSM),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(4),
		s.PaddingX(6),
		s.Shrink(0),
		s.MaxWidth(s.Fill),
		s.Background(bg),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.85)),
		theme.PressMotion, s.Pressed(s.Opacity(0.65)),
	).OnClick(onClick).Children(func() {
		theme.Icon(icon, 12, fg)
		ui.Text(labelFn).Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true), s.MinWidth(0))
	})
}

func renderSidebarStatusFooter(app *state.AppState) {
	// Tamio SidebarViewController.swift:165-181 pins Settings alone in the clean footer;
	// Sync/MCP capsules surface here only when abnormal or attention is needed.
	anyAttention := func() bool {
		if sidebarSyncFooterAbnormal(app.SyncStatus.Get().Status) {
			return true
		}
		return app.PendingApproval.Get() != nil || app.MCPState.Get().Error != ""
	}
	ui.Show(anyAttention, func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6)).Children(func() {
			ui.DynamicOn(func() domain.BackupSyncStatus { return app.SyncStatus.Get().Status }, func(status domain.BackupSyncStatus) {
				switch status {
				case domain.BackupStatusFailed, domain.BackupStatusUnreadable:
					renderSidebarFooterBadge(
						func() string { return sidebarSyncLabel(app, status) },
						theme.IconTriangleAlert,
						theme.CDangerFill,
						theme.CDanger,
						func() string { return app.T(i18n.KeyBackupTitle) },
						func() { app.OpenSettingsTab("backup") },
					)
				case domain.BackupStatusLocked:
					renderSidebarFooterBadge(
						func() string { return sidebarSyncLabel(app, status) },
						theme.IconCloud,
						theme.CWarning.Alpha(0.14),
						theme.CWarning,
						func() string { return app.T(i18n.KeyBackupTitle) },
						func() { app.OpenSettingsTab("backup") },
					)
				}
			})
			ui.DynamicOn(func() i18n.Key {
				if app.PendingApproval.Get() != nil {
					return i18n.KeyShellMCPTagApproval
				}
				if app.MCPState.Get().Error != "" {
					return i18n.KeyShellMCPTagFailed
				}
				return ""
			}, func(key i18n.Key) {
				switch key {
				case i18n.KeyShellMCPTagApproval:
					renderSidebarFooterBadge(
						func() string { return app.T(i18n.KeyShellMCPTagApproval) },
						theme.IconClock,
						theme.CWarning.Alpha(0.14),
						theme.CWarning,
						func() string { return app.T(i18n.KeyMCPTitle) },
						func() { app.OpenSettingsTab("mcp") },
					)
				case i18n.KeyShellMCPTagFailed:
					renderSidebarFooterBadge(
						func() string { return app.T(i18n.KeyShellMCPTagFailed) },
						theme.IconTriangleAlert,
						theme.CDangerFill,
						theme.CDanger,
						func() string { return app.T(i18n.KeyMCPTitle) },
						func() { app.OpenSettingsTab("mcp") },
					)
				}
			})
		})
	})
}

func sidebarSyncLabel(app *state.AppState, status domain.BackupSyncStatus) string {
	switch status {
	case domain.BackupStatusIdle:
		return app.T(i18n.KeyShellSyncIdle)
	case domain.BackupStatusSyncing:
		return app.T(i18n.KeyBackupStatusSyncing)
	case domain.BackupStatusSynced:
		return app.T(i18n.KeyShellSyncSynced)
	case domain.BackupStatusLocked:
		return app.T(i18n.KeyShellSyncLocked)
	case domain.BackupStatusFailed:
		return app.T(i18n.KeyBackupStatusFailed)
	case domain.BackupStatusUnreadable:
		return app.T(i18n.KeyShellSyncUnreadable)
	default:
		return app.T(i18n.KeyShellSyncOff)
	}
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
					owner := ensure(id, "Files")
					owner.panes = append(owner.panes, paneSession{pane, id, pane.SessionID.Get()})
				}
			}
		}
	}
	for _, id := range app.OpenMonitorIDs.Get() {
		if id != uuid.Nil {
			ensure(id, "Monitor").monitorID = app.MonitorSessionID(id)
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
		b.WriteString(o.rowKey().members)
		b.WriteByte(';')
	}
	return b.String()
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
		ui.Row().Style(toastPillStyle, theme.NoticeMotion()).Children(func() {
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
	unlockButton := func() ui.Element {
		label := func() string {
			if unlocking.Get() {
				return app.T(i18n.KeyShellLockUnlocking)
			}
			return app.T(i18n.KeyShellLockUnlock)
		}
		return theme.ButtonWith(label, theme.IconFingerprint, theme.ButtonPrimary, theme.ButtonRegular, func() {
			if unlocking.Peek() {
				return
			}
			uiCtx := ui.Current()
			unlocking.Set(true)
			unsupportedErr.Set(false)
			lockErr.Set("")
			reason := app.TPeek(i18n.KeyShellLockReason)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				err := authFn(ctx, reason)
				uiCtx.Post(func() {
					unlocking.Set(false)
					if err != nil {
						unsupportedErr.Set(false)
						switch {
						case errors.Is(err, biometrics.ErrCanceled):
							return
						case errors.Is(err, biometrics.ErrFailed):
							lockErr.Set(app.TPeek(i18n.KeyShellLockRetry))
						case errors.Is(err, errors.ErrUnsupported):
							unsupportedErr.Set(true)
							lockErr.Set(app.TPeek(i18n.KeyShellLockUnsupported))
						default:
							lockErr.Set(app.TfPeek(i18n.KeyShellLockFailed, err.Error()))
						}
						return
					}
					lockErr.Set("")
					unsupportedErr.Set(false)
					app.SetLocked(false)
				})
			}()
		}).Label(label).Disabled(unlocking.Get)
	}
	recovery := func() {
		ui.Show(unsupportedErr.Get, func() {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
				ui.Text(func() string { return app.T(i18n.KeyShellLockRecoveryNotice) }).
					Style(theme.FHelp, s.TextAlign(s.Center))
				theme.Button(func() string { return app.T(i18n.KeyShellLockDisableContinue) }, theme.ButtonSecondary, func() {
					if err := app.SetBiometricLockEnabled(false); err != nil {
						lockErr.Set(err.Error())
						return
					}
					lockErr.Set("")
					unsupportedErr.Set(false)
					app.SetLocked(false)
				})
			})
		})
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.CWindow), s.Align(s.Center), s.Justify(s.Center), theme.SafeAreaPadding(theme.S5))
		panel.Style(s.Width(s.Fill), s.MaxWidth(400), s.Background(s.Transparent), s.BorderWidth(0), s.Padding(0),
			s.When(theme.Compact, s.Height(s.Fill)))
		ui.Show(theme.Compact, func() {
			renderPhoneLock(app, lockErr, unlockButton, recovery)
		}, func() {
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
					recovery()
					unlockButton()
				})
			})
		})
	})
}

// Keep the existing modal and authentication state alive across rotation.
// Flexible spacers give way to scrolling for landscape and long errors.
func renderPhoneLock(app *state.AppState, lockErr *ui.Signal[string], unlockButton func() ui.Element, recovery func()) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.MinHeight(func() float32 {
			win := ui.Current()
			safe := win.SafeArea().Get()
			return max(0, win.Size().Get().Height-safe.Top-safe.Bottom-2*theme.S5)
		})).Children(func() {
			ui.Box().Style(s.Grow(2))
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Shrink(0), s.Gap(theme.S3), s.When(theme.ShortWindow, s.Gap(theme.S2))).Children(func() {
				ui.Box().Style(s.Size(76, 76), s.Radius(22), s.Background(theme.CAccentSolid), s.Align(s.Center), s.Justify(s.Center),
					s.When(theme.ShortWindow, s.Size(52, 52), s.Radius(16))).Children(func() {
					theme.Icon(theme.IconSquareTerminal, 40, theme.COnAccent).Style(s.When(theme.ShortWindow, s.Size(30, 30)))
				})
				ui.Text(func() string { return app.T(i18n.KeyShellLockTitle) }).Style(s.FontSize(23), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.TextAlign(s.Center))
				ui.Text(func() string { return app.T(i18n.KeyShellLockSubMobile) }).Style(s.Width(s.Fill), s.MaxWidth(280), s.FontSize(15), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
			})
			ui.Box().Style(s.Grow(3), s.MinHeight(theme.S5))
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(320), s.Shrink(0), s.Align(s.Center), s.Gap(theme.S3), s.PaddingBottom(theme.S1)).Children(func() {
				ui.Show(func() bool { return lockErr.Get() != "" }, func() {
					ui.Text(lockErr.Get).Style(theme.FHelp, s.Width(s.Fill), s.TextColor(theme.CDanger), s.TextAlign(s.Center))
				})
				unlockButton().Style(s.Width(s.Fill), s.Height(50), s.Radius(14))
				recovery()
			})
		})
	})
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
