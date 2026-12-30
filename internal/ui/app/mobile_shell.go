package app

import (
	"fmt"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	mobileTabMargin         float32 = 6
	mobileTabBarHeight      float32 = 60
	mobileTabBarShortHeight float32 = 46
)

var (
	mobileTabBarStyle = s.Of(
		s.Width(s.Fill),
		s.Shrink(0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.PaddingX(theme.S1),
		s.Align(s.Center),
	)
	mobileTabStyle = s.Of(
		s.Grow(1),
		s.Width(0),
		s.MinWidth(0),
		s.Height(s.Fill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		theme.PressMotion, s.Pressed(s.Opacity(0.6)),
	)
)

// mobileOrigin is where a pushed phone page goes back to: one of the hubs,
// or the page that opened it.
type mobileOrigin struct {
	mode  mobileMode
	route state.Route
}

// resolve fills in the parent of a page opened without one, as after a
// desktop window was narrowed.
func (o mobileOrigin) resolve(current state.Route) mobileOrigin {
	if o.mode == mobileModeRoute && o.route == "" {
		if current.IsSession() {
			return mobileOrigin{mode: mobileModeSessions}
		}
		return mobileOrigin{mode: mobileModeMore}
	}
	return o
}

// mobilePushed reports whether route is a page below a tab rather than a tab.
func mobilePushed(route state.Route) bool {
	switch route {
	case state.RouteIdentities, state.RoutePortForward, state.RouteSettings, state.RouteVault:
		return true
	}
	return route.IsSession()
}

// mobileTabBarShown hides the tab bar while the keyboard is up, and on
// session pages of a phone held sideways, where every line counts.
func mobileTabBarShown(app *state.AppState, mode *ui.Signal[mobileMode]) bool {
	if theme.KeyboardShown() {
		return false
	}
	return !(theme.ShortWindow() && mode.Get() == mobileModeRoute && app.ActiveRoute.Get().IsSession())
}

// Follow the visual order of the five tabs, independently of the route
// underneath the Sessions and More hubs.
func (o mobileOrigin) tabIndex() int {
	switch {
	case o.route == state.RouteHome:
		return 0
	case o.route == state.RouteServers:
		return 1
	case o.mode == mobileModeSessions || o.route.IsSession():
		return 2
	case o.route == state.RouteSnippets:
		return 3
	default:
		return 4
	}
}

type mobilePage struct {
	mobileOrigin
	depth int
}

func (n *mnavParityNav) mobilePageShift(from, to mobilePage) theme.PageShift {
	tab := n.tabTarget == to.mobileOrigin
	n.tabTarget = mobileOrigin{}
	if to.route == state.RouteTerminal || (from.route.IsSession() && to.route.IsSession()) {
		return theme.PageShift{}
	}
	// Tapping a tab is different from popping to the same destination.
	if !tab && (mobilePushed(to.route) || mobilePushed(from.route)) {
		return theme.DetailShift(mobilePushed(to.route) && to.depth >= from.depth)
	}
	if to.tabIndex() == from.tabIndex() {
		return theme.DetailShift(false)
	}
	return theme.TabShift(to.tabIndex() > from.tabIndex())
}

func renderMobileShell(app *state.AppState, pages Pages, mMode *ui.Signal[mobileMode], origin *ui.Signal[mobileOrigin]) {
	termCtrl := terminal.Shared(app)
	sessions := newSidebarSessions(app, termCtrl, files.Shared(app))
	n := mnavParityNewNav(app, mMode, origin)
	uiCtx := ui.Current()
	ui.Watch(app.ActiveRoute.Get, func(route, prev state.Route) {
		// Session teardown may reset the underlying route to Home, and a
		// reopened monitor may immediately change it back. Keep the visible
		// hub and its captured confirmation unless a tab was explicitly tapped.
		if n.tabTarget.route != route && mMode.Peek() == mobileModeSessions && ((prev.IsSession() && route == state.RouteHome) ||
			(sessions.pending.Peek() != nil && route.IsSession())) {
			return
		}
		n.onRoute(route, prev)
	})

	// Only pop on a nonempty -> empty transition. The Terminal shortcut
	// intentionally opens the empty quick-connect screen. AppState post
	// methods are deferred via uiCtx.Post so sigMu is never held reentrantly.
	ui.Watch(func() int { return len(termCtrl.Tabs.Get()) }, func(count, prev int) {
		if count == 0 && prev > 0 && app.ActiveRoute.Peek() == state.RouteTerminal &&
			mMode.Peek() == mobileModeRoute && len(app.TerminalRequests.Peek()) == 0 {
			n.clearHistoryOnly()
			mMode.Set(mobileModeSessions)
			uiCtx.Post(func() {
				if app.ActiveRoute.Peek() != state.RouteTerminal || len(termCtrl.Tabs.Peek()) != 0 || mMode.Peek() != mobileModeSessions {
					return
				}
				app.SetActiveSessionMachine(nil)
				app.Navigate(state.RouteHome)
			})
		}
	})

	// Every page draws one header of its own; the shell only tells it where
	// back leads. MyGo already keeps the root inside the safe area, keyboard
	// included, so nothing here pads for it again.
	glassOn := ui.NewMemo(func() bool {
		return theme.GlassAllowed() && !app.Preferences.Get().MobileGlassDisabled
	})
	// Only extend full-height lists below the bar. Fixed-height forms,
	// console panes and landscape views always reserve the bar in flow.
	overlay := func() bool {
		if !glassOn.Get() || theme.ShortWindow() || mMode.Get() != mobileModeRoute || theme.KeyboardShown() {
			return false
		}
		r := app.ActiveRoute.Get()
		return r == state.RouteSnippets || r == state.RouteServers
	}
	theme.ProvideMobileChrome(theme.BackNav{
		Label: func() string {
			cur := app.ActiveRoute.Get()
			to := origin.Get().resolve(cur)
			if mnavParityPlainBack(cur, to) {
				return app.T(i18n.Key("mnav.parity.done"))
			}
			return mobileOriginTitle(app, to)
		},
		Plain: func() bool {
			return mnavParityPlainBack(app.ActiveRoute.Get(), origin.Get().resolve(app.ActiveRoute.Get()))
		},
		Go: n.mnavParityBackHandler,
	}, n.canShellBack, glassOn.Get, func() float32 {
		if overlay() {
			return mobileTabBarHeight + 2*mobileTabMargin
		}
		return 0
	})
	theme.MNavParityProvideHeaderPolicy(mnavParityHeaderPolicyProvider(app, mMode))

	open := func(from mobileMode) func(state.Route) {
		return func(route state.Route) { n.open(from, route) }
	}

	drag := ui.NewAnimated(0, theme.DetailAnimation(180*time.Millisecond))
	tryBack := func(dx float32, vx float64, hasSpeed bool) {
		w := ui.Current().Size().Get().Width
		minDist := max(float32(64), w*0.25)
		if dx >= minDist || (hasSpeed && dx >= 24 && vx >= 500) {
			n.mnavParityBackHandler()
		}
	}

	ui.Column().Style(shellRootStyle, theme.SurfaceMotion, s.Background(theme.CWindow)).Children(func() {
		ui.Show(glassOn.Get, func() {
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
				ui.GradientFill(ui.LinearGradient{From: s.LightDark(s.Hex("#E6EEFA"), s.Hex("#191E29")), To: s.LightDark(s.Hex("#ECE9FA"), s.Hex("#242034")), Angle: 135})).IgnoreInput(true)
		})
		ui.Show(n.canShellBack, func() {
			ui.Box().Style(s.Width(0), s.Height(0)).Children(func() {
				ui.Shortcut(0, ui.KeyBack, n.mnavParityBackHandler)
				ui.Shortcut(0, ui.KeyEscape, n.mnavParityBackHandler)
			})
		})
		page := func() mobilePage {
			var o mobilePage
			o.mode = mMode.Get()
			if o.mode == mobileModeRoute {
				o.route = app.ActiveRoute.Get()
				// Snapshot the stack after onRoute has handled the change.
				o.depth = len(n.history)
			}
			return o
		}
		ui.Box().Style(
			s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.When(overlay, s.Overflow(s.Clip)),
			ui.LivePose(ui.AnimatedPose{X: drag}),
		).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), theme.PageMotion(page, n.mobilePageShift)).Children(func() {
				ui.DynamicOn(mMode.Get, func(mode mobileMode) {
					switch mode {
					case mobileModeSessions:
						sessions.renderMobileHub(open(mobileModeSessions))
					case mobileModeMore:
						renderMobileMoreHub(app, open(mobileModeMore))
					default:
						renderActivePage(app, pages)
					}
				})
			})
		})
		ui.Show(func() bool { return mobileTabBarShown(app, mMode) }, func() {
			renderMobileTabBar(app, sessions, mMode, overlay, n)
		})
		ui.Show(mnavParityEdgeEnabled(func() bool { return app.Locked.Get() }, n.canShellBack), func() {
			mnavParityEdgeStrip(app, mMode, drag, tryBack)
		})
		ctx := ui.Current()
		ui.Show(ctx.PopoverMenuOpen, func() {
			ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Background(theme.CScrim.Alpha(.16)), theme.PressMotion, s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))
		})
	})
}

// renderMobileTabBar renders Home · Servers · Sessions · Snippets · More.
func renderMobileTabBar(app *state.AppState, sessions *sidebarSessions, mMode *ui.Signal[mobileMode], overlay func() bool, nav *mnavParityNav) {
	onRoute := func(routes ...state.Route) func() bool {
		return func() bool {
			if mMode.Get() != mobileModeRoute {
				return false
			}
			cur := app.ActiveRoute.Get()
			for _, r := range routes {
				if cur == r {
					return true
				}
			}
			return false
		}
	}
	toRoute := func(route state.Route) func() {
		return func() { nav.resetToTabRoot(route) }
	}
	// Five inline labels need enough usable width for the Sessions badge.
	// A short split-screen window can be narrower than a landscape phone.
	available := ui.NewMemo(func() float32 {
		ctx := ui.Current()
		insets := ctx.SafeArea().Get()
		return ctx.Size().Get().Width - insets.Left - insets.Right
	})
	inline := func() bool { return theme.ShortWindow() && available.Get() >= 560 }
	stacked := func() bool { return !inline() }
	tight := func() bool { return inline() && available.Get() < 640 }
	tab := func(icon theme.IconName, label i18n.Key, badge func() int, active func() bool, onTap func()) {
		tint := func() s.Color {
			if active() {
				if theme.MobileGlass() {
					return s.LightDark(s.Hex("#3735AB"), s.Hex("#CCCCFF"))
				}
				return theme.CAccent
			}
			if theme.MobileGlass() {
				return s.LightDark(s.Hex("#44474E"), s.Hex("#C6C8CE"))
			}
			return s.Palette.TextMuted
		}
		// The button fills its slot. Sideways, center the highlight around
		// the glyph and label together, leaving clearance above and below.
		ui.ButtonBase().Label(func() string { return app.T(label) }).Checked(active).Style(mobileTabStyle).OnClick(func() {
			if !ui.Untrack(active) {
				theme.SelectionHaptic()
			}
			onTap()
		}).Children(func() {
			ui.Column().Style(
				s.Align(s.Center), s.Justify(s.Center), s.Gap(2), s.MaxWidth(s.Fill),
				s.When(inline, s.Direction(s.Horizontal), s.Height(36), s.PaddingX(12), s.Gap(8), s.Radius(theme.RadiusPill)),
				s.When(tight, s.PaddingX(5), s.Gap(5)),
			).Children(func() {
				theme.Indicator(nav, func() bool { return inline() && active() }, theme.CAccentFill, theme.RadiusPill)
				ui.Row().Style(
					s.When(stacked, s.Width(52)),
					s.Height(28),
					s.Shrink(0),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Radius(theme.RadiusPill),
				).Children(func() {
					theme.Indicator(nav, func() bool { return stacked() && active() }, theme.CAccentFill, theme.RadiusPill)
					ui.Icon(theme.IconSVG(icon)).Style(s.Size(22, 22), s.Shrink(0), s.TextColor(tint))
					if badge != nil {
						// Include the badge in the horizontal layout so it cannot
						// overlap the label, even when the count grows.
						ui.Show(func() bool { return badge() > 0 }, func() {
							ui.Box().Style(
								s.When(stacked, s.Position(s.Absolute), s.Top(-3), s.Left(31)),
								s.When(inline, s.MarginLeft(-6), s.MarginTop(-12)), s.MinWidth(16), s.Height(16), s.PaddingX(4),
								s.Radius(theme.RadiusPill), s.Align(s.Center), s.Justify(s.Center), s.Background(theme.CAccentSolid)).Children(func() {
								ui.Text(func() string { return fmt.Sprintf("%d", badge()) }).Style(
									s.FontSize(10.5), s.FontWeight(s.Bold), theme.FTabular, s.TextColor(theme.COnAccent), s.SingleLine(true))
							})
						})
					}
				})
				ui.Text(func() string { return app.T(label) }).Style(
					s.FontSize(12), s.When(theme.MobileGlass, s.FontSize(11)),
					s.FontWeight(s.Medium), s.When(active, s.FontWeight(s.Semibold)),
					s.SingleLine(true), s.MaxWidth(s.Fill), s.TextColor(tint))
			})
		})
	}

	ui.Box().Style(s.Width(s.Fill), s.Shrink(0),
		s.When(theme.MobileGlass, s.PaddingX(10)),
		s.When(func() bool { return theme.MobileGlass() && !theme.ShortWindow() }, s.PaddingY(mobileTabMargin)),
		s.When(overlay, s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.ZIndex(20)),
	).Children(func() {
		ui.Show(overlay, func() {
			// Fade text under the controls and absorb taps between tabs so
			// they can't reach a partially obscured command.
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(-8), s.Bottom(0),
				ui.GradientFill(ui.LinearGradient{From: s.LightDark(s.RGBA(236, 233, 250, 0), s.RGBA(36, 32, 52, 0)), To: s.LightDark(s.Hex("#ECE9FA"), s.Hex("#242034")), Angle: 180, End: .92})).OnPress(func(bool) {})
		})
		ui.Row().Style(mobileTabBarStyle, s.When(theme.MobileGlass,
			s.Radius(30), s.BorderWidth(0), s.PaddingX(4),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(19, 22, 55, .13)})),
			s.When(func() bool { return theme.MobileGlass() && !theme.ShortWindow() }, s.PaddingY(4)), s.Height(func() float32 {
				if theme.ShortWindow() {
					return mobileTabBarShortHeight
				}
				return mobileTabBarHeight
			})).MaterialFunc(func() ui.Material {
			if theme.MobileGlass() {
				return glass.Glass{Tint: s.LightDark(s.RGBA(255, 255, 255, .38), s.RGBA(22, 24, 34, .55))}
			}
			return nil
		}).Children(func() {
			tab(theme.IconHouse, i18n.KeyNavHome, nil, onRoute(state.RouteHome), toRoute(state.RouteHome))
			tab(theme.IconServer, i18n.KeyNavServers, nil, onRoute(state.RouteServers), toRoute(state.RouteServers))
			tab(theme.IconSquareTerminal, i18n.KeyNavSessions, func() int {
				n := 0
				for _, o := range sessions.owners.Get() {
					n += len(o.terminals) + len(o.panes)
					if o.monitorID != ([16]byte{}) {
						n++
					}
				}
				return n
			}, func() bool {
				return mMode.Get() == mobileModeSessions || mMode.Get() == mobileModeRoute && app.ActiveRoute.Get().IsSession()
			}, func() { nav.resetToHub(mobileModeSessions) })
			tab(theme.IconCodeXML, i18n.KeyNavSnippets, nil, onRoute(state.RouteSnippets), toRoute(state.RouteSnippets))
			moreRoute := onRoute(state.RouteIdentities, state.RoutePortForward, state.RouteSettings, state.RouteVault)
			tab(theme.IconEllipsis, i18n.KeyNavMore, nil, func() bool {
				return mMode.Get() == mobileModeMore || moreRoute()
			}, func() { nav.resetToHub(mobileModeMore) })
		})
	})
}

func (c *sidebarSessions) renderMobileHub(open func(state.Route)) {
	app := c.app
	// The tab confirmation lives on the terminal page. Leaving that page
	// cancels the hidden request so it cannot block hub close actions.
	if c.term.PendingCloseTabID.Peek() != "" {
		c.term.CancelCloseTab()
	}
	ui.OnCleanup(func() { c.pending.Set(nil) })
	c.renderConfirmation()

	theme.PageScaffold("", theme.ToolbarSpec{Compact: &theme.CompactBar{
		Title: func() string { return app.T(i18n.KeyNavSessions) },
		Trailing: func() {
			ui.Show(func() bool { return c.ownersKey.Get() != "" }, func() {
				theme.Button(func() string { return app.T(i18n.Key("mnav.parity.close_all")) },
					theme.ButtonGhost, c.closeAllMobile).Style(s.TextColor(theme.CDanger))
			})
		},
	}}, true, nil, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S5)).Children(func() {
			c.renderMobileList(open)

			ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
				theme.MobileGroup(app.TLoc(loc, i18n.Key("mnav.parity.open_new_session")), "",
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:  theme.IconSquareTerminal,
							Title: func() string { return app.T(i18n.KeyNavTerminal) },
							Subtitle: func() string {
								return mobileText(app.Locale.Get(), "Pick a server to connect", "选择服务器并连接")
							},
							OnClick: func() { open(state.RouteTerminal) },
						})
					},
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:  theme.IconFolder,
							Title: func() string { return app.T(i18n.KeyNavFiles) },
							Subtitle: func() string {
								return mobileText(app.Locale.Get(), "Browse and transfer over SFTP", "通过 SFTP 浏览与传输文件")
							},
							OnClick: func() { open(state.RouteFiles) },
						})
					},
				)
			})
		})
	})
}

func renderMobileMoreHub(app *state.AppState, open func(state.Route)) {
	count := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprintf("%d", n)
	}
	theme.PageScaffold("", theme.ToolbarSpec{Compact: &theme.CompactBar{
		Title: func() string { return app.T(i18n.KeyNavMore) },
	}}, true, nil, func() {
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S5)).Children(func() {
				theme.MobileGroup(app.TLoc(loc, i18n.KeyNavManage), "",
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:    theme.IconKeyRound,
							Title:   func() string { return app.T(i18n.KeyNavIdentities) },
							Detail:  func() string { return count(sharedIdentityCount(app)) },
							OnClick: func() { open(state.RouteIdentities) },
						})
					},
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:    theme.IconArrowLeftRight,
							Title:   func() string { return app.T(i18n.KeyNavPortForwards) },
							Detail:  func() string { return count(len(app.PortForwards.Get())) },
							OnClick: func() { open(state.RoutePortForward) },
						})
					},
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:    theme.IconFolder,
							Title:   func() string { return app.T(i18n.KeyNavFiles) },
							OnClick: func() { open(state.RouteFiles) },
						})
					},
				)
				theme.MobileGroup(app.TLoc(loc, i18n.Key("mnav.parity.app")), "",
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:   theme.IconCloud,
							Title:  func() string { return mobileText(app.Locale.Get(), "Backup & Restore", "备份与恢复") },
							Detail: func() string { return syncStatusLabel(app, app.SyncStatus.Get().Status) },
							Tone:   func() theme.Tone { return theme.SyncStatusTone(app.SyncStatus.Get().Status) },
							OnClick: func() {
								app.SettingsTabRequest.Set("backup")
								open(state.RouteSettings)
							},
						})
					},
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:  theme.IconSettings,
							Title: func() string { return app.T(i18n.KeyNavSettings) },
							Detail: func() string {
								if u := app.AvailableUpdate.Get(); u != nil && u.UpdateAvailable && u.LatestVersion != "" {
									return "v" + u.LatestVersion
								}
								return ""
							},
							OnClick: func() { open(state.RouteSettings) },
						})
					},
					func() {
						theme.MobileNavRow(theme.MobileRow{
							Icon:  theme.IconCodeXML,
							Title: func() string { return app.T(i18n.Key("mnav.parity.source_code")) },
							OnClick: func() {
								ui.Current().OpenURL("https://github.com/delete-cloud/tamigo")
							},
						})
					},
				)
			})
		})
	})
}

func mobileOriginTitle(app *state.AppState, to mobileOrigin) string {
	switch to.mode {
	case mobileModeSessions:
		return app.T(i18n.KeyNavSessions)
	case mobileModeMore:
		return app.T(i18n.KeyNavMore)
	}
	switch to.route {
	case state.RouteHome:
		return app.T(i18n.KeyNavHome)
	case state.RouteServers:
		return app.T(i18n.KeyNavServers)
	case state.RouteSnippets:
		return app.T(i18n.KeyNavSnippets)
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
		return app.T(i18n.KeyCommonBack)
	}
}

// Keep the search field clear when the keyboard replaces the tab bar.
// In a session the prompt and extra keys need the bottom edge instead.
func renderMobileToast(app *state.AppState, mMode *ui.Signal[mobileMode]) {
	// A lingering confirmation can cover the only visible row in landscape.
	// Warnings and errors stay until dismissed. A replacement gets its own timer.
	ui.DynamicOn(app.Toast.Get, func(msg *state.ToastMessage) {
		if msg == nil || msg.Tone != theme.ToneOK {
			return
		}
		ui.OnCleanup(ui.Current().After(4*time.Second, func() {
			if app.Toast.Peek() == msg {
				app.Toast.Set(nil)
			}
		}))
	})
	atTop := func() bool {
		return mMode.Get() == mobileModeRoute && app.ActiveRoute.Get().IsSession()
	}
	ui.Row().Style(
		s.Position(s.Absolute),
		s.Left(theme.S3),
		s.Right(theme.S3),
		s.ZIndex(60),
		s.Justify(s.Center),
		s.Top(func() s.Length {
			if atTop() {
				return s.Px(theme.MobileBarHeight + theme.S1)
			}
			return s.Auto
		}),
		s.Bottom(func() s.Length {
			switch {
			case atTop():
				return s.Auto
			case theme.KeyboardShown():
				return s.Px(theme.S2)
			case theme.ShortWindow():
				return s.Px(mobileTabBarShortHeight + theme.S2)
			}
			if theme.MobileGlass() {
				return s.Px(mobileTabBarHeight + 2*mobileTabMargin + theme.S2)
			}
			return s.Px(mobileTabBarHeight + theme.S2)
		}),
	).Children(func() {
		ui.Row().Label("Toast").Style(theme.NoticeMotion(),
			s.Width(s.Fill),
			s.MaxWidth(520),
			s.MinHeight(48),
			s.PaddingLeft(theme.S4),
			s.PaddingRight(theme.S1),
			s.PaddingY(theme.S1),
			s.Gap(theme.S3),
			s.Align(s.Center),
			s.Radius(14),
			s.Background(theme.CSurfaceSolid),
			s.BorderWidth(0.5),
			s.BorderColor(theme.CHairlineSolid),
			s.Shadow(s.BoxShadow{Y: 6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.20)}),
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
			}).Style(s.FontSize(15), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0), s.MaxLines(4), s.PaddingY(theme.S1))
			ui.ButtonBase().Label(func() string { return app.T(i18n.KeyCommonDismiss) }).Style(
				s.Width(theme.TouchTarget),
				s.Height(theme.TouchTarget),
				s.Shrink(0),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Radius(theme.RadiusPill),
				s.Background(s.Transparent),
				theme.PressMotion, s.Pressed(s.Background(theme.CFill7)),
			).OnClick(app.DismissToast).Children(func() {
				theme.Icon(theme.IconX, 18, s.Palette.TextMuted)
			})
		})
	})
}
