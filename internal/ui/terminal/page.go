package terminal

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var (
	pageRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Gap(0),
	)
	stageRowStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Align(s.Stretch),
	)
	viewportColStyle = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Gap(0),
	)
	disconnectedBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Height(36),
		s.Shrink(0),
		s.PaddingX(theme.S3),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.S2),
		s.Background(theme.CFill10),
		s.When(theme.Compact, s.Height(52)),
	)
	statusBarStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.S6),
		s.Shrink(0),
		s.PaddingX(theme.S1),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.S3),
	)
	cwdPillStyle = s.Of(
		s.Height(20),
		s.PaddingX(6),
		s.Radius(theme.RadiusSM),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(5),
		s.Background(s.Transparent),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill6)),
		s.Pressed(s.Background(theme.CFill10)),
	)
	sessionSelectorStyle = s.Of(
		s.Height(theme.ControlHeight),
		s.PaddingX(theme.S2),
		s.Radius(theme.RadiusPill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(6),
		s.Background(s.Transparent),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill7)),
		s.Pressed(s.Background(theme.CFill12)),
	)
	snippetPanelWrapStyle = s.Of(
		s.Width(theme.SnippetPanelWidth),
		s.Shrink(0),
		s.Height(s.Fill),
		s.MinHeight(0),
		s.PaddingBottom(theme.S6),
	)
	snippetRowStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.TableRowHeight),
		s.PaddingX(theme.S2),
		s.Gap(theme.S2),
		s.Radius(theme.RadiusLG),
		s.Align(s.Center),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CRowHover)),
		s.Pressed(s.Background(theme.CFill10)),
		s.When(theme.Compact, s.Height(56)),
	)
	tofuCardBaseStyle = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(520),
		s.Padding(theme.S6),
		s.Gap(theme.S4),
		s.Background(theme.CSurfaceSolid),
		s.Radius(theme.RadiusCard),
		s.BorderWidth(0.5),
		s.BorderColor(theme.CHairlineSolid),
		s.Shadow(s.BoxShadow{Y: 12, Blur: 40, Color: s.RGBA(0, 0, 0, 0.24)}),
		s.Shrink(0),
		s.When(theme.Compact, s.Padding(theme.S4), s.Gap(theme.S3)),
	)
	serverToolOptions = []theme.Option[state.ServerTool]{
		{Value: state.ToolTerminal, Label: "Terminal", Icon: theme.IconSquareTerminal},
		{Value: state.ToolFiles, Label: "Files", Icon: theme.IconFolder},
		{Value: state.ToolMonitor, Label: "Monitor", Icon: theme.IconActivity},
	}
)

func tr(app *state.AppState, key i18n.Key) string {
	if app != nil {
		return app.T(key)
	}
	return i18n.Default().T(key)
}

func trPeek(app *state.AppState, key i18n.Key) string {
	if app != nil {
		return app.TPeek(key)
	}
	return i18n.Default().T(key)
}

func trLoc(app *state.AppState, loc i18n.Locale, key i18n.Key) string {
	if app != nil {
		return app.TLoc(loc, key)
	}
	v, err := i18n.Default().Lookup(loc, key)
	if err != nil {
		return i18n.Default().T(key)
	}
	return v
}

var sharedControllers sync.Map // *state.AppState -> *Controller

// Shared returns the memoized terminal Controller associated with app so the
// sidebar Sessions section and Terminal page share live session state across routes.
func Shared(app *state.AppState) *Controller {
	if app == nil {
		return NewController(nil)
	}
	if existing, ok := sharedControllers.Load(app); ok {
		return existing.(*Controller)
	}
	created := NewController(app)
	actual, _ := sharedControllers.LoadOrStore(app, created)
	return actual.(*Controller)
}

// CloseShared closes and removes the memoized Controller for app (call on app quit).
func CloseShared(app *state.AppState) {
	if app == nil {
		return
	}
	if existing, ok := sharedControllers.LoadAndDelete(app); ok {
		existing.(*Controller).CloseAll()
	}
}

// Page renders Tamigo's per-server Terminal workspace.
func Page(app *state.AppState) ui.Element {
	ctrl := Shared(app)
	return pageWithController(app, ctrl, false)
}

// PageWithController renders the Terminal page bound to an existing Controller
// (enabling deterministic headless UI tests with mock PTYs/renderers).
func PageWithController(app *state.AppState, ctrl *Controller) ui.Element {
	return pageWithController(app, ctrl, true)
}

func pageWithController(app *state.AppState, ctrl *Controller, closeOnCleanup bool) ui.Element {
	uiCtx := ui.Current()
	ctrl.BindUIContext(uiCtx)
	if closeOnCleanup {
		ui.OnCleanup(func() {
			ctrl.CloseAll()
		})
	}

	// Watch pending TerminalRequests from Home/Servers/Snippets and open tabs automatically.
	// Dispatch consumption via uiCtx.Post so synchronous signal drains never re-enter AppState.post().
	if app != nil {
		ui.WatchFunc(func() []state.TerminalRequest {
			return app.TerminalRequests.Get()
		}, func(reqs, _ []state.TerminalRequest) {
			if len(reqs) == 0 {
				return
			}
			uiCtx.Post(func() {
				for _, req := range app.ConsumeTerminalRequests() {
					ctrl.OpenRequest(req)
				}
			})
		}, nil)

		// Keep open terminal renderers in sync when terminal preferences change in Settings.
		ui.WatchFunc(func() domain.Preferences {
			return app.Preferences.Get()
		}, func(next, _ domain.Preferences) {
			ctrl.ApplyPreferences(next)
		}, nil)
	}

	toolSig := ui.NewSignal(state.ToolTerminal)
	if app != nil {
		ui.Watch(toolSig.Get, func(next, _ state.ServerTool) {
			if next == state.ToolTerminal {
				return
			}
			mid := resolveSessionMachineIDPeek(app, ctrl)
			tab := ctrl.ActiveTab()
			uiCtx.Post(func() {
				toolSig.Set(state.ToolTerminal)
				if mid == uuid.Nil {
					return
				}
				if tab != nil {
					if ctrl.ActiveTab() != tab || tab.IsLocal {
						return
					}
					if !ctrl.matchesTarget(tab) {
						ctrl.forgetTabDirectory(tab)
						app.ShowToast(errTargetChanged.Error(), theme.ToneWarn)
						return
					}
					if next == state.ToolFiles {
						dir := tab.CurrentDir.Peek()
						app.OpenSFTPSnapshot(tab.machine, dir, dir == "")
						return
					}
				}
				app.SwitchServerTool(mid, next)
			})
		})
	}

	isCompact := func() bool {
		return theme.IsCompactSize(uiCtx.Size().Get())
	}

	picker := ui.NewSignal(false) // the phone's page for choosing a session or server
	hasTab := ui.NewMemo(func() bool { return activeTabReactive(ctrl) != nil })

	return ui.ZStack().Style(pageRootStyle).Children(func() {
		ui.Column().Style(pageRootStyle).Children(func() {
			ui.DynamicOn(hasTab.Get, func(has bool) {
				renderTerminalToolbar(app, ctrl, toolSig, isCompact, compactBar(app, ctrl, toolSig, has, picker))
			})
			ui.Show(func() bool { return !isCompact() }, func() {
				renderQuickConnectPanel(app, ctrl)
			})
			renderTerminalStage(app, ctrl, uiCtx, isCompact)
		})
		renderCloseConfirmModal(app, ctrl)
		renderPhonePicker(app, ctrl, picker)
	})
}

func activeTabReactive(ctrl *Controller) *Tab {
	id := ctrl.ActiveTabID.Get()
	if id == "" {
		return nil
	}
	for _, t := range ctrl.Tabs.Get() {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func resolveSessionMachineIDReactive(app *state.AppState, ctrl *Controller) uuid.UUID {
	if tab := activeTabReactive(ctrl); tab != nil && tab.MachineID != uuid.Nil {
		return tab.MachineID
	}
	if app != nil {
		if id := app.ActiveSessionMachineID.Get(); id != nil && *id != uuid.Nil {
			return *id
		}
	}
	return uuid.Nil
}

func resolveSessionMachineIDPeek(app *state.AppState, ctrl *Controller) uuid.UUID {
	if tab := ctrl.ActiveTab(); tab != nil && tab.MachineID != uuid.Nil {
		return tab.MachineID
	}
	if app != nil {
		if id := app.ActiveSessionMachineID.Peek(); id != nil && *id != uuid.Nil {
			return *id
		}
	}
	return uuid.Nil
}

func renderTerminalToolbar(app *state.AppState, ctrl *Controller, toolSig *ui.Signal[state.ServerTool], isCompact func() bool, compact *theme.CompactBar) {
	theme.Toolbar(theme.ToolbarSpec{
		Compact: compact,
		Leading: func() {
			ui.Show(func() bool { return activeTabReactive(ctrl) != nil }, func() {
				theme.StatusDotHalo(func() theme.Tone {
					if tab := activeTabReactive(ctrl); tab != nil {
						return StatusTone(tab.Status.Get())
					}
					return theme.ToneNeutral
				})

				// Clean Tamio session selector menu button (no generic browser tab strip).
				ui.ButtonBase().Label("Switch Session").Tooltip("Switch, duplicate, or close terminal session").Style(sessionSelectorStyle).Menu(func(m *ui.Menu) {
					tabs := ctrl.Tabs.Peek()
					activeID := ctrl.ActiveTabID.Peek()
					for i, t := range tabs {
						tab := t
						label := tab.HostLabel
						if flag := theme.Flag(tab.HostLabel); flag != "" {
							label = flag + " " + label
						}
						if len(tabs) > 1 {
							label = fmt.Sprintf("%s (%d)", label, i+1)
						}
						m.Item(label).
							Icon(theme.MenuIcon(theme.IconSquareTerminal)).
							Checked(tab.ID == activeID).
							OnClick(func() {
								ctrl.SelectTab(tab.ID)
							})
					}
					if active := ctrl.ActiveTab(); active != nil {
						m.Separator()
						m.Item(trPeek(app, i18n.KeyTerminalDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
							ctrl.DuplicateActiveTab()
						})
						m.Item(trPeek(app, i18n.KeyCommonReconnect)).Icon(theme.MenuIcon(theme.IconRotateCW)).OnClick(func() {
							ctrl.ReconnectTab(active.ID)
						})
						m.Item(trPeek(app, i18n.KeyTerminalCloseSession)).Icon(theme.MenuIcon(theme.IconX)).Danger().OnClick(func() {
							ctrl.RequestCloseTab(active.ID)
						})
					}
					if app != nil {
						if machines := app.Machines.Peek(); len(machines) > 0 {
							m.Separator()
							m.Submenu(trPeek(app, i18n.KeyTerminalNewSessionOn), func(sub *ui.Menu) {
								for _, mach := range machines {
									mc := mach
									lbl := mc.Name
									if lbl == "" {
										lbl = mc.RemoteAddress
									}
									if flag := theme.Flag(lbl); flag != "" {
										lbl = flag + " " + lbl
									}
									sub.Item(lbl).Icon(theme.MenuIcon(theme.IconServer)).OnClick(func() {
										ctrl.OpenTab(mc.ID, "")
									})
								}
							})
						}
					}
				}).Children(func() {
					ui.Text(func() string {
						tab := activeTabReactive(ctrl)
						if tab == nil {
							return tr(app, i18n.KeyNavTerminal)
						}
						name := tab.Title.Get()
						if name == "" {
							name = tab.HostLabel
						}
						if flag := theme.Flag(tab.HostLabel); flag != "" {
							return flag + " " + name
						}
						return name
					}).Style(theme.FBodyStrong, s.SingleLine(true))
					ui.Show(func() bool { return len(ctrl.Tabs.Get()) > 1 }, func() {
						theme.Tag(func() string {
							return fmt.Sprintf("%d", len(ctrl.Tabs.Get()))
						}, "", theme.TagNeutral)
					})
					theme.Icon(theme.IconChevronDown, 11, s.Palette.TextMuted)
				})
			}, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					theme.Icon(theme.IconSquareTerminal, 15, theme.CAccent)
					ui.Text(func() string { return tr(app, i18n.KeyNavTerminal) }).Style(theme.FBodyStrong, s.SingleLine(true))
				})
			})
		},
		Center: func() {
			if app == nil {
				return
			}
			ui.Show(func() bool {
				return !isCompact() && resolveSessionMachineIDReactive(app, ctrl) != uuid.Nil
			}, func() {
				ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
					theme.Segmented(toolSig, []theme.Option[state.ServerTool]{
						{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
						{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
						{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
					}, false)
				})
			})
		},
		Trailing: func() {
			// Font size controls (desktop only).
			ui.Show(func() bool {
				return !isCompact() && activeTabReactive(ctrl) != nil
			}, func() {
				theme.IconButton(theme.IconTextSmaller, "Smaller Text", theme.ButtonGhost, theme.ButtonRegular, func() {
					ctrl.AdjustFontSize(-1)
				})
				theme.IconButton(theme.IconTextLarger, "Larger Text", theme.ButtonGhost, theme.ButtonRegular, func() {
					ctrl.AdjustFontSize(1)
				})
			})

			// New Terminal session toggle.
			theme.IconButton(theme.IconPlus, "New Terminal", theme.ButtonGhost, theme.ButtonRegular, func() {
				ctrl.QuickConnect.Set(!ctrl.QuickConnect.Peek())
			})

			// Reconnect (primary capsule when disconnected/error, icon button when live).
			ui.Show(func() bool { return activeTabReactive(ctrl) != nil }, func() {
				ui.Show(func() bool {
					tab := activeTabReactive(ctrl)
					if tab == nil {
						return false
					}
					st := tab.Status.Get()
					return st == StatusDisconnected || st == StatusError
				}, func() {
					theme.ToolbarPrimary("Reconnect", theme.IconRotateCW, func() {
						if id := ctrl.ActiveTabID.Peek(); id != "" {
							ctrl.ReconnectTab(id)
						}
					})
				}, func() {
					theme.IconButton(theme.IconRotateCW, "Reconnect", theme.ButtonGhost, theme.ButtonRegular, func() {
						if id := ctrl.ActiveTabID.Peek(); id != "" {
							ctrl.ReconnectTab(id)
						}
					})
				})
			})

			// Snippet drawer toggle button (mirrors Tamio's trailing sidebar toggle).
			ui.ButtonBase().Label("Snippets").Tooltip("Show or hide snippets").Style(
				s.Width(theme.ControlHeight),
				s.Height(theme.ControlHeight),
				s.Radius(theme.RadiusPill),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Shrink(0),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if ctrl.SnippetDrawer.Get() {
						return theme.CAccentFill
					}
					return s.Transparent
				}),
				s.TextColor(func() s.Color {
					if ctrl.SnippetDrawer.Get() {
						return theme.CAccent
					}
					return s.Palette.TextMuted
				}),
				s.Hover(s.Background(theme.CFill7)),
				s.Pressed(s.Background(theme.CFill12)),
			).OnClick(func() {
				ctrl.SnippetDrawer.Set(!ctrl.SnippetDrawer.Peek())
			}).Children(func() {
				theme.Icon(theme.IconPanelRight, 14, s.Color{})
			})
		},
	})
}

func renderQuickConnectPanel(app *state.AppState, ctrl *Controller) {
	ui.Show(func() bool { return ctrl.QuickConnect.Get() }, func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S6),
			s.PaddingBottom(theme.S2),
		).Children(func() {
			theme.Box(func() {
				// Active open sessions selector (when >0 open tabs).
				ui.Show(func() bool { return len(ctrl.Tabs.Get()) > 0 }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
						theme.CapsLabel("Sessions", s.Color{})
						ui.For(func() []*Tab { return ctrl.Tabs.Get() }, func(t *Tab) string { return t.ID }, func(t *Tab) {
							tab := t
							ui.Row().Style(
								s.Height(theme.ControlHeight),
								s.PaddingLeft(theme.S2),
								s.PaddingRight(4),
								s.Radius(theme.RadiusPill),
								s.Align(s.Center),
								s.Gap(6),
								s.Background(func() s.Color {
									if ctrl.ActiveTabID.Get() == tab.ID {
										return theme.CRowSelected
									}
									return s.Palette.Surface
								}),
								s.BorderWidth(0.5),
								s.BorderColor(func() s.Color {
									if ctrl.ActiveTabID.Get() == tab.ID {
										return theme.CAccent.Alpha(0.55)
									}
									return s.Palette.Border
								}),
							).Children(func() {
								theme.DynamicStatusDot(func() theme.Tone {
									return StatusTone(tab.Status.Get())
								}, 7)
								ui.ButtonBase().Label(tab.HostLabel).Style(
									s.Background(s.Transparent),
									s.Cursor(s.CursorPointer),
									s.PaddingX(2),
								).OnClick(func() {
									ctrl.SelectTab(tab.ID)
									ctrl.QuickConnect.Set(false)
								}).Children(func() {
									ui.Text(func() string {
										return tab.Title.Get()
									}).Style(theme.FBody, s.FontWeight(s.Medium), s.SingleLine(true))
								})
								theme.IconButton(theme.IconX, "Close "+tab.HostLabel, theme.ButtonGhost, theme.ButtonSmall, func() {
									ctrl.RequestCloseTab(tab.ID)
								})
							})
						})
					})
				})

				// Saved servers list + Local Terminal for opening new sessions.
				if app != nil {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
						theme.CapsLabel("New Terminal", s.Color{})
						if runtime.GOOS != "ios" && runtime.GOOS != "android" {
							localLabel := "Local Terminal"
							if app.Locale.Peek() == i18n.LocaleZHCN {
								localLabel = "本地终端"
							}
							btn := theme.ButtonWith(localLabel, theme.IconLaptop, theme.ButtonPrimary, theme.ButtonSmall, func() {
								ctrl.OpenLocalTab()
							})
							btn.Label(localLabel)
						}
						ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
							ui.Text("No saved servers.").Style(theme.FHelp)
							theme.SmallButton("Open Servers", theme.ButtonSecondary, func() {
								app.Navigate(state.RouteServers)
							})
						}, func() {
							ui.For(func() []domain.Machine { return app.Machines.Get() }, func(m domain.Machine) string {
								return m.ID.String()
							}, func(m domain.Machine) {
								mach := m
								label := mach.Name
								if label == "" {
									label = mach.RemoteAddress
								}
								display := label
								if flag := theme.Flag(label); flag != "" {
									display = flag + " " + label
								}
								btn := theme.ButtonWith(display, theme.IconServer, theme.ButtonSecondary, theme.ButtonSmall, func() {
									ctrl.OpenTab(mach.ID, "")
								})
								btn.Label(label)
							})
						})
					})
				}
			})
		})
	})
}

func renderTerminalStage(app *state.AppState, ctrl *Controller, uiCtx *ui.Context, isCompact func() bool) {
	ui.Row().Style(
		stageRowStyle,
		s.Position(s.Relative),
		s.PaddingX(func() float32 {
			if isCompact() {
				return 0
			}
			return theme.S6
		}),
		s.PaddingTop(func() float32 {
			if isCompact() {
				return 0
			}
			return theme.S3
		}),
		s.Gap(func() float32 {
			if isCompact() {
				return 0
			}
			return theme.S3
		}),
	).Children(func() {
		renderTerminalViewport(app, ctrl, isCompact)
		renderSnippetDrawer(app, ctrl, uiCtx, isCompact)
	})
}

func renderTerminalViewport(app *state.AppState, ctrl *Controller, isCompact func() bool) {
	ui.Column().Style(viewportColStyle).Children(func() {
		// Empty state when no terminal tabs are open.
		ui.Show(func() bool { return len(ctrl.Tabs.Get()) == 0 && isCompact() }, func() {
			renderPhoneEmptyState(app, ctrl)
		})
		ui.Show(func() bool { return len(ctrl.Tabs.Get()) == 0 && !isCompact() }, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Grow(1),
				s.Padding(theme.S6),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(480), s.Gap(theme.S4), s.Align(s.Center)).Children(func() {
					theme.EmptyStateIcon(
						theme.IconSquareTerminal,
						func() string { return tr(app, i18n.KeyTerminalNoActive) },
						func() string { return tr(app, i18n.KeyTerminalNoActiveDesc) },
						"",
						nil,
					)
					if runtime.GOOS != "ios" && runtime.GOOS != "android" {
						localLabel := "New Local Terminal"
						if app != nil && app.Locale.Peek() == i18n.LocaleZHCN {
							localLabel = "新建本地终端"
						}
						btn := theme.ButtonWith(localLabel, theme.IconLaptop, theme.ButtonSecondary, theme.ButtonRegular, func() {
							ctrl.OpenLocalTab()
						})
						btn.Label(localLabel)
					}
					if app != nil {
						ui.Show(func() bool { return len(app.Machines.Get()) > 0 }, func() {
							ui.Row().Style(s.Gap(theme.S2), s.Wrap(true), s.Justify(s.Center)).Children(func() {
								ui.For(func() []domain.Machine { return app.Machines.Get() }, func(m domain.Machine) string {
									return m.ID.String()
								}, func(m domain.Machine) {
									mach := m
									name := mach.Name
									if name == "" {
										name = mach.RemoteAddress
									}
									display := "Connect " + name
									if flag := theme.Flag(name); flag != "" {
										display = flag + " " + name
									}
									btn := theme.ButtonWith(display, theme.IconSquareTerminal, theme.ButtonPrimary, theme.ButtonRegular, func() {
										ctrl.OpenTab(mach.ID, "")
									})
									btn.Label("Connect " + name)
								})
							})
						}, func() {
							theme.ButtonWith(func() string { return tr(app, i18n.KeyTerminalGoToServers) }, theme.IconServer, theme.ButtonPrimary, theme.ButtonRegular, func() {
								app.Navigate(state.RouteServers)
							})
						})
					}
				})
			})
		})

		// Active terminal surface + 24pt status bar.
		ui.For(func() []*Tab { return ctrl.Tabs.Get() }, func(t *Tab) string { return t.ID }, func(t *Tab) {
			tab := t
			ui.Show(func() bool { return ctrl.ActiveTabID.Get() == tab.ID }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(0)).Children(func() {
					// Clipped terminal surface (10pt continuous radius on desktop, 0 on mobile).
					ui.Column().Style(
						s.Width(s.Fill),
						s.Grow(1),
						s.MinHeight(0),
						s.Background(theme.CTerminalBg),
						s.Overflow(s.Clip),
						s.Radius(func() float32 {
							if isCompact() {
								return 0
							}
							return theme.RadiusLG
						}),
					).Children(func() {
						// Disconnected banner (Tamio 36pt bar over terminalBg).
						ui.Show(func() bool {
							return tab.Status.Get() == StatusDisconnected && tab.HostKeyPrompt.Get() == nil
						}, func() {
							ui.Row().Style(disconnectedBannerStyle).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.MinWidth(0)).Children(func() {
									theme.Icon(theme.IconPlug, 13, theme.CTerminalMuted)
									ui.Text(func() string {
										closedLabel := tr(app, i18n.KeyTerminalConnClosed)
										if msg := tab.StatusMessage.Get(); msg != "" {
											return closedLabel + " · " + msg
										}
										return closedLabel
									}).Style(s.FontSize(theme.FontBody), s.TextColor(theme.CTerminalFg), s.SingleLine(true))
								})
								theme.SmallButton(func() string { return tr(app, i18n.KeyCommonReconnect) }, theme.ButtonPrimary, func() {
									ctrl.ReconnectTab(tab.ID)
								})
							})
						})

						// Strict TOFU host-key verification / MITM refusal card.
						ui.Show(func() bool { return tab.HostKeyPrompt.Get() != nil }, func() {
							renderHostKeyPrompt(app, ctrl, tab)
						})

						// Live terminal renderer surface (Ghostty on desktop, offline WebView on mobile).
						ui.Show(func() bool {
							return tab.HostKeyPrompt.Get() == nil && tab.Renderer.Get() != nil
						}, func() {
							if r := tab.Renderer.Peek(); r != nil {
								r.Render()
							}
						})

						// Connecting / Error card when renderer is not yet mounted.
						ui.Show(func() bool {
							return tab.HostKeyPrompt.Get() == nil && tab.Renderer.Get() == nil
						}, func() {
							ui.Column().Style(
								s.Width(s.Fill),
								s.Grow(1),
								s.Padding(theme.S6),
								s.Align(s.Center),
								s.Justify(s.Center),
							).Children(func() {
								ui.Column().Style(
									tofuCardBaseStyle,
									s.MaxWidth(440),
								).Children(func() {
									ui.Row().Style(s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
										theme.StatusDotHalo(func() theme.Tone {
											return StatusTone(tab.Status.Get())
										})
										ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
											ui.Text(tab.HostLabel).Style(theme.FBodyStrong, s.SingleLine(true))
											ui.Text(func() string { return tab.StatusMessage.Get() }).Style(theme.FHelp)
										})
										ui.Show(func() bool { return tab.Status.Get() == StatusConnecting }, func() {
											ui.Spinner()
										})
									})
									ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
										theme.Button(func() string { return tr(app, i18n.KeyTerminalCloseSession) }, theme.ButtonSecondary, func() {
											ctrl.CloseTab(tab.ID)
										})
										theme.ButtonWith(func() string { return tr(app, i18n.KeyCommonReconnect) }, theme.IconRotateCW, theme.ButtonPrimary, theme.ButtonRegular, func() {
											ctrl.ReconnectTab(tab.ID)
										})
									})
								})
							})
						})
					})

					// Tamio 24pt bottom status bar: OSC 7 CWD sync pill left + live CPU/Mem/Net telemetry right.
					// On phones the header says it and the line goes to the terminal.
					ui.Show(func() bool { return !isCompact() }, func() {
						renderTerminalStatusBar(app, ctrl, tab)
					})
				})
			})
		})
	})
}

func renderTerminalStatusBar(app *state.AppState, ctrl *Controller, tab *Tab) {
	ui.Row().Style(statusBarStyle).Children(func() {
		// Left: OSC 7 CWD sync pill -> jumps straight to Files pane at current remote directory.
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.MinWidth(0)).Children(func() {
			ui.Show(func() bool {
				return tab.CurrentDir.Get() != "" && tab.Status.Get() == StatusConnected
			}, func() {
				ui.ButtonBase().
					Label("Open in SFTP").
					Tooltip("Open current directory in Files (OSC 7)").
					Style(cwdPillStyle).
					OnClick(func() {
						ctrl.OpenSFTPForActiveTab()
					}).
					Children(func() {
						theme.Icon(theme.IconFolder, 11, theme.CFolder)
						ui.Text(func() string {
							return tab.CurrentDir.Get()
						}).Style(
							s.FontSize(theme.FontCaption),
							s.Font("monospace"),
							s.TextColor(s.Palette.TextMuted),
							s.SingleLine(true),
						)
						theme.Icon(theme.IconExternalLink, 10, theme.CInkTertiary)
					})
			})
		})

		// Right: live CPU / Mem / Net telemetry while monitored (Tamio TerminalStatusBar).
		if app != nil {
			ui.Show(func() bool {
				m := app.MetricsByMachine.Get()
				info := m[tab.MachineID]
				return info != nil && !info.CollectedAt.IsZero()
			}, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S4), s.Shrink(0)).Children(func() {
					ui.Text(func() string {
						info := app.MetricsByMachine.Get()[tab.MachineID]
						if info == nil {
							return ""
						}
						return fmt.Sprintf("CPU %d%%", int(math.Round(float64(info.Processor.Summary.SumUsed))))
					}).Style(s.FontSize(theme.FontCaption), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					ui.Text(func() string {
						info := app.MetricsByMachine.Get()[tab.MachineID]
						if info == nil {
							return ""
						}
						return fmt.Sprintf("Mem %d%%", int(math.Round(info.Memory.UsedPercent())))
					}).Style(s.FontSize(theme.FontCaption), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					ui.Text(func() string {
						info := app.MetricsByMachine.Get()[tab.MachineID]
						if info == nil {
							return ""
						}
						var rx, tx int64
						for _, iface := range info.Network.Interfaces {
							rx += iface.RxBytesPerSec
							tx += iface.TxBytesPerSec
						}
						return fmt.Sprintf("↓ %s ↑ %s", formatRate(rx), formatRate(tx))
					}).Style(s.FontSize(theme.FontCaption), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				})
			})
		}
	})
}

func formatRate(bytesPerSec int64) string {
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	const unit = 1024
	if bytesPerSec < unit {
		return fmt.Sprintf("%d B/s", bytesPerSec)
	}
	div, exp := int64(unit), 0
	for v := bytesPerSec / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB/s", float64(bytesPerSec)/float64(div), "KMGT"[exp])
}

func renderHostKeyPrompt(app *state.AppState, ctrl *Controller, tab *Tab) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Grow(1),
		s.MinHeight(0),
		s.Padding(theme.S6),
		s.Align(s.Center),
		s.Justify(s.Center),
		// Fingerprints wrap on phones and the card outgrows a sideways one:
		// it starts at the top there and scrolls to its buttons.
		s.Overflow(s.Scroll),
		s.When(theme.Compact, s.Padding(theme.S3), s.Justify(s.Start)),
	).Children(func() {
		ui.Column().Style(
			tofuCardBaseStyle,
			s.BorderWidth(func() float32 {
				p := tab.HostKeyPrompt.Get()
				if p != nil && p.Mismatch {
					return 1.5
				}
				return 0.5
			}),
			s.BorderColor(func() s.Color {
				p := tab.HostKeyPrompt.Get()
				if p != nil && p.Mismatch {
					return theme.CDanger
				}
				return theme.CHairlineSolid
			}),
		).Children(func() {
			ui.Show(func() bool {
				p := tab.HostKeyPrompt.Get()
				return p != nil && p.Mismatch
			}, func() {
				// Loud MITM refusal card — NEVER offers silent override or Trust & Connect.
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
					ui.Box().Style(
						s.Size(36, 36),
						s.Shrink(0),
						s.Radius(theme.RadiusLG),
						s.Background(theme.CDangerFill),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() {
						theme.Icon(theme.IconTriangleAlert, 18, theme.CDanger)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						theme.Tag(func() string { return tr(app, i18n.KeyTerminalHostKeyChangedTag) }, theme.IconTriangleAlert, theme.TagDanger)
						ui.Text(func() string { return tr(app, i18n.KeyTerminalMITMTitle) }).Style(theme.FSheetTitle, s.TextColor(theme.CDanger))
					})
				})

				ui.Text(func() string {
					p := tab.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return fmt.Sprintf("The SSH host key for %s:%d does not match the previously saved key. Tamigo refused the connection to protect your credentials.", p.Host, p.Port)
				}).Style(theme.FBody)

				theme.Box(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						theme.CapsLabel("Saved Fingerprint", s.Color{})
						ui.Text(func() string {
							p := tab.HostKeyPrompt.Get()
							if p == nil || p.Saved == nil {
								return "unknown"
							}
							return p.Saved.Type + " " + p.Saved.Fingerprint()
						}).Style(theme.FCode)
					})
					theme.Hairline(false)
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						theme.CapsLabel("Offered Fingerprint", theme.CDanger)
						ui.Text(func() string {
							p := tab.HostKeyPrompt.Get()
							if p == nil {
								return ""
							}
							return p.Offered.Type + " " + p.Offered.Fingerprint()
						}).Style(theme.FCode, s.TextColor(theme.CDanger))
					})
				})

				theme.HelpText(func() string { return tr(app, i18n.KeyTerminalMITMHelp) }, false)

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.Button(func() string { return tr(app, i18n.KeyTerminalCloseSession) }, theme.ButtonSecondary, func() {
						ctrl.CloseTab(tab.ID)
					})
					if app != nil {
						theme.ButtonWith(func() string { return tr(app, i18n.KeyTerminalOpenSettings) }, theme.IconSettings, theme.ButtonDanger, theme.ButtonRegular, func() {
							app.Navigate(state.RouteSettings)
						})
					}
				})
			}, func() {
				// Clean unseen host key TOFU shield card.
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
					theme.SymbolTile(theme.IconShieldCheck, 36, true)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
						theme.Tag(func() string { return tr(app, i18n.KeyTerminalUnknownHostKeyTag) }, theme.IconFingerprint, theme.TagWarning)
						ui.Text(func() string { return tr(app, i18n.KeyTerminalVerifyFP) }).Style(theme.FSheetTitle)
					})
				})

				ui.Text(func() string {
					p := tab.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return fmt.Sprintf("First connection to %s:%d. Confirm the host key fingerprint before trusting this server.", p.Host, p.Port)
				}).Style(theme.FBody)

				theme.Box(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
						theme.CapsLabel("Key Type", s.Color{})
						ui.Text(func() string {
							p := tab.HostKeyPrompt.Get()
							if p == nil {
								return ""
							}
							return p.Offered.Type
						}).Style(theme.FCode)
					})
					theme.Hairline(false)
					ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						theme.CapsLabel("SHA-256 Fingerprint", s.Color{})
						ui.Text(func() string {
							p := tab.HostKeyPrompt.Get()
							if p == nil {
								return ""
							}
							return p.Offered.Fingerprint()
						}).Style(theme.FCode)
					})
				})

				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.Button(func() string { return tr(app, i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
						ctrl.CloseTab(tab.ID)
					})
					theme.ButtonWith(func() string { return tr(app, i18n.KeyTerminalTrustConnect) }, theme.IconShieldCheck, theme.ButtonPrimary, theme.ButtonRegular, func() {
						if err := ctrl.TrustUnknownAndReconnect(tab.ID); err != nil && app != nil {
							app.ShowToast(err.Error(), theme.ToneDanger)
						}
					})
				})
			})
		})
	})
}

type snippetRowItem struct {
	Key     string
	IsGroup bool
	Group   string
	Snippet domain.Snippet
}

func flattenSnippets(all []domain.Snippet, query string) []snippetRowItem {
	q := strings.ToLower(strings.TrimSpace(query))
	var matched []domain.Snippet
	for _, sn := range all {
		if q == "" ||
			strings.Contains(strings.ToLower(sn.Name), q) ||
			strings.Contains(strings.ToLower(sn.Group), q) ||
			strings.Contains(strings.ToLower(sn.Code), q) {
			matched = append(matched, sn)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	sort.Slice(matched, func(i, j int) bool {
		return strings.ToLower(matched[i].Name) < strings.ToLower(matched[j].Name)
	})

	byGroup := make(map[string][]domain.Snippet)
	var groupNames []string
	for _, sn := range matched {
		g := strings.TrimSpace(sn.Group)
		if _, exists := byGroup[g]; !exists {
			groupNames = append(groupNames, g)
		}
		byGroup[g] = append(byGroup[g], sn)
	}
	sort.Slice(groupNames, func(i, j int) bool {
		if (groupNames[i] == "") != (groupNames[j] == "") {
			return groupNames[i] == ""
		}
		return strings.ToLower(groupNames[i]) < strings.ToLower(groupNames[j])
	})

	rows := make([]snippetRowItem, 0, len(matched)+len(groupNames))
	for _, g := range groupNames {
		if g != "" {
			rows = append(rows, snippetRowItem{
				Key:     "grp:" + g,
				IsGroup: true,
				Group:   g,
			})
		}
		for _, sn := range byGroup[g] {
			rows = append(rows, snippetRowItem{
				Key:     "sn:" + sn.ID.String() + ":" + sn.Name + ":" + sn.Code,
				Snippet: sn,
			})
		}
	}
	return rows
}

func snippetFirstLine(code string) string {
	trimmed := strings.TrimSpace(code)
	if idx := strings.IndexAny(trimmed, "\r\n"); idx >= 0 {
		return trimmed[:idx]
	}
	return trimmed
}

func renderSnippetDrawer(app *state.AppState, ctrl *Controller, uiCtx *ui.Context, isCompact func() bool) {
	if app == nil {
		return
	}
	ui.Show(func() bool { return ctrl.SnippetDrawer.Get() }, func() {
		ui.Show(isCompact, func() {
			// Android's Back closes the drawer before it leaves the page.
			ui.Shortcut(0, ui.KeyBack, func() { ctrl.SnippetDrawer.Set(false) })
			ui.Column().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Right(0),
				s.Bottom(0),
				s.Left(0),
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.ZIndex(30),
				s.Padding(theme.S3),
				s.Background(s.RGBA(0, 0, 0, 0.36)),
			).Children(func() {
				renderSnippetCard(app, ctrl, uiCtx)
			})
		}, func() {
			ui.Column().Style(snippetPanelWrapStyle).Children(func() {
				renderSnippetCard(app, ctrl, uiCtx)
			})
		})
	})
}

func renderSnippetCard(app *state.AppState, ctrl *Controller, uiCtx *ui.Context) {
	theme.CardChrome(func() {
		// Header: SNIPPETS title + close icon + search field.
		ui.Column().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S4),
			s.PaddingTop(theme.S3),
			s.PaddingBottom(theme.S2),
			s.Gap(theme.S2),
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string { return tr(app, i18n.KeyTerminalSnippetsHeader) }).Style(
					s.FontSize(theme.FontBody),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.3),
					s.TextColor(s.Palette.Text),
				)
				theme.IconButton(theme.IconX, "Close Snippets", theme.ButtonGhost, theme.ButtonSmall, func() {
					ctrl.SnippetDrawer.Set(false)
				})
			})
			ui.Show(func() bool { return len(app.Snippets.Get()) > 0 }, func() {
				theme.SearchField(ctrl.SnippetQuery, trPeek(app, i18n.KeySnippetsSearch), 0)
			})
		})

		// Body: empty state or grouped snippet rows.
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Show(func() bool { return len(app.Snippets.Get()) == 0 }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.S4), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					theme.Icon(theme.IconCodeXML, 26, theme.CInkTertiary)
					ui.Text(func() string { return tr(app, i18n.KeySnippetsEmptyTitle) }).Style(theme.FBodyStrong, s.MarginTop(theme.S2))
					ui.Text(func() string { return tr(app, i18n.KeyTerminalSnippetsEmptyDesc) }).Style(theme.FHelp, s.TextAlign(s.Center), s.MarginTop(theme.S1))
				})
			}, func() {
				rowsFn := func() []snippetRowItem {
					return flattenSnippets(app.Snippets.Get(), ctrl.SnippetQuery.Get())
				}
				ui.Show(func() bool { return len(rowsFn()) == 0 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.S4), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Icon(theme.IconSearch, 24, theme.CInkTertiary)
						ui.Text(func() string { return tr(app, i18n.KeyCommonNoMatches) }).Style(theme.FBodyStrong)
					})
				}, func() {
					ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S2), s.PaddingBottom(theme.S2), s.Gap(2)).Children(func() {
							ui.For(rowsFn, func(it snippetRowItem) string { return it.Key }, func(it snippetRowItem) {
								if it.IsGroup {
									ui.Box().Style(s.PaddingX(theme.S2), s.PaddingTop(theme.S2), s.PaddingBottom(2)).Children(func() {
										theme.CapsLabel(it.Group, s.Color{})
									})
									return
								}
								snippet := it.Snippet
								name := snippet.Name
								if name == "" {
									name = "Untitled"
								}
								preview := snippetFirstLine(snippet.Code)
								// On phones the drawer covers the terminal, so it closes to show
								// the result, and only the play button runs a command: a finger
								// resting on the list must not start one on a server.
								compact := theme.IsCompactSize(ui.Current().Size().Peek())
								run := func() {
									if err := ctrl.SendSnippet(snippet.Code); err == nil && compact {
										ctrl.SnippetDrawer.Set(false)
									}
								}
								insert := func() {
									if err := ctrl.InsertSnippet(snippet.Code); err == nil && compact {
										ctrl.SnippetDrawer.Set(false)
									}
								}
								row := ui.Row().Style(snippetRowStyle).ContextMenu(func(m *ui.Menu) {
									m.Item(trPeek(app, i18n.KeyTerminalRun)).Icon(theme.MenuIcon(theme.IconPlay)).OnClick(run)
									m.Item(trPeek(app, i18n.KeyTerminalInsertOnly)).Icon(theme.MenuIcon(theme.IconTerminal)).OnClick(insert)
									m.Item("Copy Command").Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
										if uiCtx != nil {
											uiCtx.Clipboard().SetText(snippet.Code)
										}
										app.ShowToast("Copied snippet command", theme.ToneOK)
									})
								}).Children(func() {
									theme.SymbolTile(theme.IconCodeXML, 24, false)
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
										ui.Text(name).Style(theme.FBody, s.SingleLine(true))
										ui.Text(preview).Style(
											s.FontSize(theme.FontCaption),
											s.Font("monospace"),
											s.TextColor(s.Palette.TextMuted),
											s.SingleLine(true),
										)
									})
									playBtn := theme.IconButton(theme.IconPlay, "Run "+name, theme.ButtonGhost, theme.ButtonSmall, run)
									playBtn.Style(s.TextColor(theme.CAccent))
								})
								if compact {
									row.OnClick(insert)
								} else {
									row.OnClick(run)
								}
							})
						})
					})
				})
			})
		})

		// Footer: saved count + New Snippet button.
		theme.Hairline(false)
		ui.Row().Style(
			s.Width(s.Fill),
			s.PaddingX(theme.S4),
			s.PaddingY(theme.S2),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(theme.S2),
		).Children(func() {
			ui.Text(func() string {
				if tab := activeTabReactive(ctrl); tab != nil && tab.Status.Get() != StatusConnected {
					return tr(app, i18n.KeyTerminalReconnectToRun)
				}
				return app.Tf(i18n.KeyCommonSavedCount, len(app.Snippets.Get()))
			}).Style(theme.FHelp)
			theme.SmallButton(func() string { return tr(app, i18n.KeyTerminalNewSnippetEllipsis) }, theme.ButtonSecondary, func() {
				app.Navigate(state.RouteSnippets)
			})
		})
	}, s.Height(s.Fill))
}

func renderCloseConfirmModal(app *state.AppState, ctrl *Controller) {
	ui.Show(func() bool { return ctrl.PendingCloseTabID.Get() != "" }, func() {
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.ZIndex(90),
			s.Background(s.RGBA(0, 0, 0, 0.42)),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(theme.S6),
		).Children(func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.MaxWidth(400),
				s.Padding(theme.S6),
				s.Gap(theme.S4),
				s.Background(theme.CSurfaceSolid),
				s.Radius(theme.RadiusCard),
				s.BorderWidth(0.5),
				s.BorderColor(theme.CHairlineSolid),
			).Children(func() {
				titleText := "Close Active Session?"
				bodyText := "This terminal session is still connected. Closing it will terminate running foreground commands."
				cancelText := "Cancel"
				confirmText := "Close Session"
				if app != nil && app.Locale.Peek() == i18n.LocaleZHCN {
					titleText = "关闭活动会话？"
					bodyText = "该终端会话仍处于连接状态，关闭将中断当前正在运行的命令。"
					cancelText = "取消"
					confirmText = "关闭会话"
				}
				ui.Text(titleText).Style(theme.FSheetTitle)
				ui.Text(func() string {
					if tab := ctrl.FindTab(ctrl.PendingCloseTabID.Get()); tab != nil {
						name := tab.Title.Get()
						if name == "" {
							name = tab.HostLabel
						}
						if name != "" {
							return name + " — " + bodyText
						}
					}
					return bodyText
				}).Style(theme.FHelp)
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
					theme.Button(cancelText, theme.ButtonSecondary, func() {
						ctrl.CancelCloseTab()
					})
					theme.Button(confirmText, theme.ButtonDanger, func() {
						ctrl.ConfirmCloseTab()
					})
				})
			})
		})
	})
}
