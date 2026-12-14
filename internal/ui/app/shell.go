package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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

type routeEntry struct {
	route state.Route
	label func(*state.AppState) string
}

var navRoutes = []routeEntry{
	{route: state.RouteHome, label: func(a *state.AppState) string { return a.T(i18n.KeyNavHome) }},
	{route: state.RouteServers, label: func(a *state.AppState) string { return a.T(i18n.KeyNavServers) }},
	{route: state.RouteTerminal, label: func(a *state.AppState) string { return a.T(i18n.KeyNavTerminal) }},
	{route: state.RouteFiles, label: func(a *state.AppState) string { return a.T(i18n.KeyNavFiles) }},
	{route: state.RouteVault, label: func(a *state.AppState) string {
		if a.Locale.Get() == i18n.LocaleZHCN {
			return "保险库"
		}
		return "Vault"
	}},
	{route: state.RouteSettings, label: func(a *state.AppState) string { return a.T(i18n.KeyNavSettings) }},
}

var (
	shellRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
	)
	sidebarBaseStyle = s.Of(
		s.Width(220),
		s.Height(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.BorderWidth(0, 1, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	sidebarNavBtnStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceSM),
		s.Radius(theme.RadiusMD),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
		s.FontSize(theme.FontBase),
		s.FontWeight(s.Medium),
	)
	mobileTopBarStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceSM),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	mobileBottomBarStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceXS),
		s.PaddingY(theme.SpaceXS),
		s.Gap(theme.SpaceXS),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
	)
	mobileTabBtnStyle = s.Of(
		s.Grow(1),
		s.MinHeight(48),
		s.PaddingX(theme.SpaceXS),
		s.PaddingY(theme.SpaceSM),
		s.Radius(theme.RadiusMD),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.FontSize(theme.FontXS),
		s.FontWeight(s.Semibold),
	)
	modalBackdropStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.RGBA(15, 23, 42, 0.72)),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Padding(theme.SpaceXL),
	)
	modalCardStyle = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(520),
		s.Padding(theme.SpaceXL),
		s.Gap(theme.SpaceMD),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.BorderStrong),
		s.Radius(theme.RadiusLG),
	)
	lockCoverStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Justify(s.Center),
		s.Align(s.Center),
		s.Padding(theme.SpaceXL),
	)
	toastOverlayStyle = s.Of(
		s.Position(s.Absolute),
		s.Top(theme.SpaceMD),
		s.Right(theme.SpaceMD),
		s.MaxWidth(420),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.Radius(theme.RadiusMD),
	)
)

// Shell renders Tamio's top-level responsive navigation shell (Desktop left sidebar
// vs Mobile top bar + bottom tab bar), global MCP approval modal, dismissible toast
// banner, and platform-gated Biometric App Lock overlay.
func Shell(app *state.AppState, pages Pages) ui.Element {
	return ShellWithAuth(app, pages, AuthenticateLock)
}

// ShellWithAuth behaves like Shell with an injectable LockAuthFunc for deterministic testing.
func ShellWithAuth(app *state.AppState, pages Pages, authFn LockAuthFunc) ui.Element {
	if authFn == nil {
		authFn = AuthenticateLock
	}
	lockErr := ui.NewSignal("")
	unlocking := ui.NewSignal(false)

	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(ui.Current().Size().Get().Width)
	})

	return ui.Themed(func() *ui.Theme {
		switch app.Preferences.Get().Appearance {
		case domain.AppearanceLight:
			return theme.Light()
		case domain.AppearanceDark:
			return theme.Dark()
		default:
			return nil
		}
	}).Style(shellRootStyle).Children(func() {
		ui.ZStack().Style(shellRootStyle).Children(func() {
			// Primary workspace shell (hidden completely while Locked == true so no data shows).
			ui.Show(func() bool { return !app.Locked.Get() }, func() {
				ui.DynamicOn(isCompact.Get, func(compact bool) {
					if compact {
						renderMobileShell(app, pages)
					} else {
						renderDesktopShell(app, pages)
					}
				})
			})

			// Global dismissible Toast banner.
			ui.Show(func() bool { return !app.Locked.Get() && app.Toast.Get() != nil }, func() {
				renderToastBanner(app)
			})

			// Global MCP Approval modal when an agent requests permission.
			ui.Show(func() bool { return !app.Locked.Get() && app.PendingApproval.Get() != nil }, func() {
				renderMCPApprovalModal(app)
			})

			// Opaque Biometric / App Lock overlay when app.Locked is true.
			ui.Show(app.Locked.Get, func() {
				renderLockOverlay(app, authFn, lockErr, unlocking)
			})
		})
	})
}

func renderDesktopShell(app *state.AppState, pages Pages) {
	ui.Row().Style(shellRootStyle).Children(func() {
		// Left sidebar.
		ui.Column().Style(
			sidebarBaseStyle,
			s.Background(func() s.Color {
				prefs := app.Preferences.Get()
				if prefs.FrostedGlass && !ui.Current().Preferences().ReduceTransparency {
					if prefs.Appearance == domain.AppearanceDark {
						return s.RGBA(17, 25, 39, 0.88)
					}
					return s.RGBA(255, 255, 255, 0.88)
				}
				return s.Palette.Surface
			}),
		).Children(func() {
			// Brand header.
			ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.SpaceXS), s.PaddingY(theme.SpaceSM), s.Gap(2)).Children(func() {
				ui.Text(func() string { return app.T(i18n.KeyAppName) }).Style(theme.TitleStyle)
				ui.Text(func() string { return app.T(i18n.KeyAppTagline) }).Style(theme.SubtitleStyle)
			})

			// 6 route navigation items.
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(theme.SpaceXS)).Children(func() {
				for _, entry := range navRoutes {
					item := entry
					ui.Button(func() string {
						label := item.label(app)
						switch item.route {
						case state.RouteServers:
							if n := len(app.Machines.Get()); n > 0 {
								return fmt.Sprintf("%s (%d)", label, n)
							}
						case state.RouteVault:
							if n := len(app.Identities.Get()); n > 0 {
								return fmt.Sprintf("%s (%d)", label, n)
							}
						}
						return label
					}).Style(
						sidebarNavBtnStyle,
						s.Background(func() s.Color {
							if app.ActiveRoute.Get() == item.route {
								return s.Palette.Selection
							}
							return s.Transparent
						}),
						s.TextColor(func() s.Color {
							if app.ActiveRoute.Get() == item.route {
								return s.Palette.Accent
							}
							return s.Palette.Text
						}),
					).OnClick(func() {
						app.Navigate(item.route)
					})
				}
			})

			ui.Divider().Style(theme.DividerStyle)

			// Footer status cluster: Sync status indicator + MCP badge.
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.PaddingTop(theme.SpaceSM)).Children(func() {
				ui.Button(func() string {
					return "Sync: " + syncStatusLabel(app, app.SyncStatus.Get().Status)
				}).Style(
					sidebarNavBtnStyle,
					s.Background(s.Palette.SurfaceHover),
					s.TextColor(s.Palette.Text),
					s.FontSize(theme.FontSM),
				).OnClick(func() {
					app.Navigate(state.RouteSettings)
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.PaddingX(theme.SpaceXS)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
						theme.DynamicStatusDot(func() theme.Tone {
							return syncStatusTone(app.SyncStatus.Get().Status)
						}, 8)
						ui.Text(func() string {
							return syncStatusLabel(app, app.SyncStatus.Get().Status)
						}).Style(theme.MutedStyle)
					})
					theme.Badge(func() string {
						if app.PendingApproval.Get() != nil {
							return "MCP Approval"
						}
						st := app.MCPStatus()
						if st.Running {
							return "MCP Live"
						}
						if st.Supported {
							return "MCP Idle"
						}
						return "MCP Off"
					}, theme.ToneAccent)
				})
			})
		})

		// Main content area.
		ui.Box().Style(s.Grow(1), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
			renderActivePage(app, pages)
		})
	})
}

func renderMobileShell(app *state.AppState, pages Pages) {
	ui.Column().Style(shellRootStyle).Children(func() {
		// Mobile top bar with safe-area top inset.
		ui.Row().Style(
			mobileTopBarStyle,
			s.PaddingTop(func() float32 {
				top := ui.Current().SafeArea().Get().Top
				if top > theme.SpaceSM {
					return top
				}
				return theme.SpaceSM
			}),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				ui.Text(func() string { return app.T(i18n.KeyAppName) }).Style(theme.SectionTitleStyle)
				ui.Text(func() string {
					cur := app.ActiveRoute.Get()
					for _, r := range navRoutes {
						if r.route == cur {
							return "· " + r.label(app)
						}
					}
					return ""
				}).Style(theme.SubtitleStyle)
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				theme.DynamicStatusDot(func() theme.Tone {
					return syncStatusTone(app.SyncStatus.Get().Status)
				}, 8)
				ui.Show(func() bool { return app.PendingApproval.Get() != nil }, func() {
					theme.Badge("MCP!", theme.ToneWarn)
				})
			})
		})

		// Main route viewport.
		ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.Background(s.Palette.Background)).Children(func() {
			renderActivePage(app, pages)
		})

		// Mobile bottom tab bar with safe-area bottom inset and touch-safe targets.
		ui.Row().Style(
			mobileBottomBarStyle,
			s.PaddingBottom(func() float32 {
				bottom := ui.Current().SafeArea().Get().Bottom
				if bottom > theme.SpaceXS {
					return bottom
				}
				return theme.SpaceXS
			}),
		).Children(func() {
			for _, entry := range navRoutes {
				item := entry
				ui.Button(func() string { return item.label(app) }).Style(
					mobileTabBtnStyle,
					s.Background(func() s.Color {
						if app.ActiveRoute.Get() == item.route {
							return s.Palette.Selection
						}
						return s.Transparent
					}),
					s.TextColor(func() s.Color {
						if app.ActiveRoute.Get() == item.route {
							return s.Palette.Accent
						}
						return s.Palette.TextMuted
					}),
				).OnClick(func() {
					app.Navigate(item.route)
				})
			}
		})
	})
}

func renderActivePage(app *state.AppState, pages Pages) {
	ui.DynamicOn(app.ActiveRoute.Get, func(route state.Route) {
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
				id := uuid.Nil
				if cur := app.ActiveSessionMachineID.Peek(); cur != nil {
					id = *cur
				}
				pages.Monitor(app, id)
				return
			}
		case state.RouteVault:
			builder = pages.Vault
		case state.RouteSettings:
			builder = pages.Settings
		}
		if builder == nil {
			theme.EmptyState("Page unavailable", fmt.Sprintf("No view registered for route %q.", route), nil)
			return
		}
		builder(app)
	})
}

func renderToastBanner(app *state.AppState) {
	ui.Row().Style(
		toastOverlayStyle,
		s.BorderColor(func() s.Color {
			if t := app.Toast.Get(); t != nil {
				return theme.ToneColor(t.Tone)
			}
			return s.Palette.Border
		}),
	).Children(func() {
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
		}).Style(theme.BodyStyle, s.Grow(1))
		theme.Button("Dismiss", theme.ButtonGhost, func() {
			app.DismissToast()
		})
	})
}

func renderMCPApprovalModal(app *state.AppState) {
	ui.Box().Style(modalBackdropStyle).Children(func() {
		ui.Column().Style(modalCardStyle).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				ui.Text("MCP Approval Required").Style(theme.SectionTitleStyle)
				theme.Badge(func() string {
					if req := app.PendingApproval.Get(); req != nil {
						return req.Tool
					}
					return ""
				}, theme.ToneWarn)
			})

			ui.Text(func() string {
				if req := app.PendingApproval.Get(); req != nil {
					return app.Tf(i18n.KeyMCPApprovalPrompt, req.Client, req.Tool)
				}
				return ""
			}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))

			ui.Text(func() string {
				if req := app.PendingApproval.Get(); req != nil {
					return req.Summary
				}
				return ""
			}).Style(theme.SubtitleStyle)

			ui.Show(func() bool {
				req := app.PendingApproval.Get()
				return req != nil && len(req.HostNames) > 0
			}, func() {
				theme.KeyValueRow("Targets", func() string {
					if req := app.PendingApproval.Get(); req != nil {
						return strings.Join(req.HostNames, ", ")
					}
					return ""
				})
			})

			ui.Show(func() bool {
				req := app.PendingApproval.Get()
				return req != nil && strings.TrimSpace(req.Detail) != ""
			}, func() {
				ui.Box().Style(
					s.Width(s.Fill),
					s.Padding(theme.SpaceMD),
					s.Background(s.Palette.Background),
					s.BorderWidth(1),
					s.BorderColor(s.Palette.Border),
					s.Radius(theme.RadiusMD),
				).Children(func() {
					ui.Text(func() string {
						if req := app.PendingApproval.Get(); req != nil {
							return req.Detail
						}
						return ""
					}).Style(theme.MonoStyle)
				})
			})

			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true), s.Justify(s.End)).Children(func() {
				resolve := func(approved bool, scope domain.ApprovalScope) {
					req := app.PendingApproval.Peek()
					if req == nil {
						return
					}
					if err := app.ResolveMCPApproval(domain.MCPApprovalDecision{
						RequestID: req.ID,
						Approved:  approved,
						Scope:     scope,
					}); err != nil {
						app.ShowToast("Approval failed: "+err.Error(), theme.ToneDanger)
					}
				}
				theme.Button("Deny", theme.ButtonDanger, func() {
					resolve(false, "")
				})
				theme.Button("Approve Once", theme.ButtonPrimary, func() {
					resolve(true, domain.ApprovalOnce)
				})
				theme.Button("Approve 1 Hour", theme.ButtonSecondary, func() {
					resolve(true, domain.ApprovalHour)
				})
				theme.Button("Always Allow", theme.ButtonGhost, func() {
					resolve(true, domain.ApprovalAlways)
				})
			})
		})
	})
}

func renderLockOverlay(app *state.AppState, authFn LockAuthFunc, lockErr *ui.Signal[string], unlocking *ui.Signal[bool]) {
	ui.Box().Style(lockCoverStyle).Children(func() {
		ui.Column().Style(modalCardStyle, s.Align(s.Center)).Children(func() {
			ui.Text("Tamio Locked").Style(theme.TitleStyle)
			subtitle := "Unlock to access your SSH servers and encrypted vault."
			if BuildLockSupport() {
				subtitle = "Authenticate with Face ID, Touch ID, or device biometrics to unlock Tamio."
			}
			ui.Text(subtitle).Style(theme.SubtitleStyle, s.TextAlign(s.Center))

			ui.Show(func() bool { return lockErr.Get() != "" }, func() {
				theme.Badge(lockErr.Get, theme.ToneDanger)
			})

			theme.Button(func() string {
				if unlocking.Get() {
					return "Unlocking…"
				}
				return "Unlock"
			}, theme.ButtonPrimary, func() {
				if unlocking.Peek() {
					return
				}
				uiCtx := ui.Current()
				unlocking.Set(true)
				lockErr.Set("")
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					err := authFn(ctx, "Unlock Tamio encrypted SSH vault")
					uiCtx.Post(func() {
						unlocking.Set(false)
						if err != nil && !errors.Is(err, errors.ErrUnsupported) {
							lockErr.Set("Authentication failed: " + err.Error())
							return
						}
						lockErr.Set("")
						app.SetLocked(false)
					})
				}()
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
	case domain.BackupStatusFailed, domain.BackupStatusUnreadable:
		return app.T(i18n.KeyBackupStatusFailed)
	default:
		return app.T(i18n.KeyBackupStatusOff)
	}
}
