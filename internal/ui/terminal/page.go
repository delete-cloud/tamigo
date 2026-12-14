package terminal

import (
	"fmt"
	"strings"
	"sync"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	pageRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Gap(0),
	)
	tabBarStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceSM),
		s.Gap(theme.SpaceSM),
		s.Align(s.Center),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	tabListRowStyle = s.Of(
		s.Grow(1),
		s.Gap(theme.SpaceXS),
		s.Align(s.Center),
		s.Wrap(true),
	)
	tabPillStyle = s.Of(
		s.PaddingX(theme.SpaceSM),
		s.PaddingY(theme.SpaceXS),
		s.Radius(theme.RadiusMD),
		s.BorderWidth(1),
		s.Align(s.Center),
		s.Gap(theme.SpaceXS),
	)
	closeTabBtnStyle = s.Of(
		s.PaddingX(4),
		s.PaddingY(2),
		s.Radius(theme.RadiusSM),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
	)
	quickConnectStripStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceSM),
		s.Gap(theme.SpaceSM),
		s.Align(s.Center),
		s.Wrap(true),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(s.Palette.Border),
	)
	stageRowStyle = s.Of(
		s.Width(s.Fill),
		s.Grow(1),
		s.Gap(0),
	)
	viewportColStyle = s.Of(
		s.Grow(1),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)
	snippetDrawerStyle = s.Of(
		s.Width(280),
		s.Height(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(s.Palette.Border),
	)
	snippetCardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceSM),
		s.Gap(4),
		s.Radius(theme.RadiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
	)
	tofuCardStyle = s.Of(
		s.Width(s.Fill),
		s.MaxWidth(560),
		s.Padding(theme.SpaceXL),
		s.Gap(theme.SpaceMD),
		s.Radius(theme.RadiusLG),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
	)
)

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

// Page renders Tamio's multi-tab SSH Terminal workspace (exact Wave 2B contract).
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

	// Watch pending TerminalRequests from Home/Servers/Vault and open tabs automatically.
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
					ctrl.OpenTab(req.MachineID, req.SnippetCode)
				}
			})
		}, nil)
	}

	return ui.Column().Style(pageRootStyle).Children(func() {
		renderTabBar(app, ctrl)
		renderQuickConnectStrip(app, ctrl)
		ui.Row().Style(stageRowStyle).Children(func() {
			renderTerminalViewport(app, ctrl)
			renderSnippetDrawer(app, ctrl)
		})
	})
}

func renderTabBar(app *state.AppState, ctrl *Controller) {
	ui.Row().Style(tabBarStyle).Children(func() {
		ui.Row().Style(tabListRowStyle).Children(func() {
			ui.For(func() []*Tab { return ctrl.Tabs.Get() }, func(t *Tab) string { return t.ID }, func(t *Tab) {
				tab := t
				ui.Row().Style(
					tabPillStyle,
					s.Background(func() s.Color {
						if ctrl.ActiveTabID.Get() == tab.ID {
							return s.Palette.Background
						}
						return s.Transparent
					}),
					s.BorderColor(func() s.Color {
						if ctrl.ActiveTabID.Get() == tab.ID {
							return s.Palette.Accent
						}
						return s.Palette.Border
					}),
				).Children(func() {
					theme.DynamicStatusDot(func() theme.Tone {
						return StatusTone(tab.Status.Get())
					}, 8)
					ui.Button(func() string {
						return tab.Title.Get()
					}).Style(
						s.PaddingX(4),
						s.PaddingY(2),
						s.Background(s.Transparent),
						s.BorderWidth(0),
						s.FontSize(theme.FontSM),
						s.FontWeight(s.Medium),
						s.TextColor(s.Palette.Text),
					).OnClick(func() {
						ctrl.SelectTab(tab.ID)
					})
					ui.Button("×").Label("Close "+tab.HostLabel).Style(closeTabBtnStyle).OnClick(func() {
						ctrl.CloseTab(tab.ID)
					})
				})
			})
		})

		ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceXS)).Children(func() {
			theme.Button("+ Connect", theme.ButtonPrimary, func() {
				ctrl.QuickConnect.Set(!ctrl.QuickConnect.Peek())
			})
			ui.Show(func() bool { return ctrl.ActiveTabID.Get() != "" }, func() {
				theme.Button("Reconnect", theme.ButtonSecondary, func() {
					if id := ctrl.ActiveTabID.Peek(); id != "" {
						ctrl.ReconnectTab(id)
					}
				})
				theme.Button("SFTP Here", theme.ButtonSecondary, func() {
					ctrl.OpenSFTPForActiveTab()
				})
			})
			theme.Button(func() string {
				if ctrl.SnippetDrawer.Get() {
					return "Hide Snippets"
				}
				return "Snippets"
			}, theme.ButtonGhost, func() {
				ctrl.SnippetDrawer.Set(!ctrl.SnippetDrawer.Peek())
			})
		})
	})
}

func renderQuickConnectStrip(app *state.AppState, ctrl *Controller) {
	if app == nil {
		return
	}
	ui.Show(func() bool { return ctrl.QuickConnect.Get() }, func() {
		ui.Row().Style(quickConnectStripStyle).Children(func() {
			ui.Text("Quick Connect:").Style(theme.MutedStyle, s.FontWeight(s.Semibold))
			ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
				ui.Text("No saved servers.").Style(theme.MutedStyle)
				theme.Button("Open Servers", theme.ButtonSecondary, func() {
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
					theme.Button(label, theme.ButtonSecondary, func() {
						ctrl.OpenTab(mach.ID, "")
					})
				})
			})
		})
	})
}

func renderTerminalViewport(app *state.AppState, ctrl *Controller) {
	ui.Column().Style(viewportColStyle).Children(func() {
		ui.Show(func() bool { return len(ctrl.Tabs.Get()) == 0 }, func() {
			ui.Column().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Padding(theme.SpaceXL),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() {
				titleFn := func() string {
					if app != nil {
						return app.T(i18n.KeyNavTerminal)
					}
					return "No Terminal Sessions"
				}
				theme.EmptyState(
					titleFn,
					"Select a server to open an interactive SSH terminal tab.",
					func() {
						if app != nil {
							ui.Show(func() bool { return len(app.Machines.Get()) > 0 }, func() {
								ui.Row().Style(s.Gap(theme.SpaceSM), s.Wrap(true), s.Justify(s.Center)).Children(func() {
									ui.For(func() []domain.Machine { return app.Machines.Get() }, func(m domain.Machine) string {
										return m.ID.String()
									}, func(m domain.Machine) {
										mach := m
										name := mach.Name
										if name == "" {
											name = mach.RemoteAddress
										}
										theme.Button("Connect "+name, theme.ButtonPrimary, func() {
											ctrl.OpenTab(mach.ID, "")
										})
									})
								})
							}, func() {
								theme.Button("Go to Servers", theme.ButtonPrimary, func() {
									app.Navigate(state.RouteServers)
								})
							})
						}
					},
				)
			})
		})

		ui.For(func() []*Tab { return ctrl.Tabs.Get() }, func(t *Tab) string { return t.ID }, func(t *Tab) {
			tab := t
			ui.Show(func() bool { return ctrl.ActiveTabID.Get() == tab.ID }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
					// Strict TOFU host-key verification / MITM refusal surface.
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

					// Connecting / Disconnected / Error state panel when renderer is not active.
					ui.Show(func() bool {
						return tab.HostKeyPrompt.Get() == nil && tab.Renderer.Get() == nil
					}, func() {
						ui.Column().Style(
							s.Width(s.Fill),
							s.Height(s.Fill),
							s.Padding(theme.SpaceXL),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
							theme.Card(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
									theme.DynamicStatusDot(func() theme.Tone {
										return StatusTone(tab.Status.Get())
									}, 10)
									ui.Text(tab.HostLabel).Style(theme.SectionTitleStyle)
								})
								ui.Text(func() string { return tab.StatusMessage.Get() }).Style(theme.BodyStyle)
								ui.Row().Style(s.Gap(theme.SpaceSM)).Children(func() {
									theme.Button("Reconnect", theme.ButtonPrimary, func() {
										ctrl.ReconnectTab(tab.ID)
									})
									theme.Button("Close Tab", theme.ButtonSecondary, func() {
										ctrl.CloseTab(tab.ID)
									})
								})
							}, s.MaxWidth(480))
						})
					})

					// OSC 7 CWD status footer strip when connected.
					ui.Show(func() bool {
						return tab.CurrentDir.Get() != "" && tab.Status.Get() == StatusConnected
					}, func() {
						ui.Row().Style(
							s.Width(s.Fill),
							s.PaddingX(theme.SpaceMD),
							s.PaddingY(theme.SpaceXS),
							s.Background(s.Palette.Surface),
							s.BorderWidth(1, 0, 0, 0),
							s.BorderColor(s.Palette.Border),
							s.Justify(s.SpaceBetween),
							s.Align(s.Center),
						).Children(func() {
							ui.Text(func() string {
								return "CWD: " + tab.CurrentDir.Get()
							}).Style(theme.MonoStyle, s.TextColor(s.Palette.TextMuted))
							theme.Button("Open in SFTP", theme.ButtonGhost, func() {
								ctrl.OpenSFTPForActiveTab()
							})
						})
					})
				})
			})
		})
	})
}

func renderHostKeyPrompt(app *state.AppState, ctrl *Controller, tab *Tab) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(theme.SpaceXL),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		ui.Column().Style(
			tofuCardStyle,
			s.BorderColor(func() s.Color {
				p := tab.HostKeyPrompt.Get()
				if p != nil && p.Mismatch {
					return s.Palette.Danger
				}
				return s.Palette.Warning
			}),
		).Children(func() {
			ui.Show(func() bool {
				p := tab.HostKeyPrompt.Get()
				return p != nil && p.Mismatch
			}, func() {
				// Loud MITM warning — NEVER offers silent override.
				theme.Badge("HOST KEY CHANGED — CONNECTION REFUSED", theme.ToneDanger)
				ui.Text("Possible Man-in-the-Middle Attack").Style(theme.SectionTitleStyle, s.TextColor(s.Palette.Danger))
				ui.Text(func() string {
					p := tab.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return fmt.Sprintf("The SSH host key for %s:%d does not match the previously saved key. Tamio refused the connection to protect your credentials.", p.Host, p.Port)
				}).Style(theme.BodyStyle)
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
					theme.KeyValueRow("Saved Fingerprint", func() string {
						p := tab.HostKeyPrompt.Get()
						if p == nil || p.Saved == nil {
							return "unknown"
						}
						return p.Saved.Type + " " + p.Saved.Fingerprint()
					})
					theme.KeyValueRow("Offered Fingerprint", func() string {
						p := tab.HostKeyPrompt.Get()
						if p == nil {
							return ""
						}
						return p.Offered.Type + " " + p.Offered.Fingerprint()
					})
				})
				ui.Text("If the server was intentionally rebuilt, forget its saved key in Settings → Known Hosts before reconnecting.").Style(theme.MutedStyle)
				ui.Row().Style(s.Gap(theme.SpaceSM)).Children(func() {
					if app != nil {
						theme.Button("Open Settings", theme.ButtonDanger, func() {
							app.Navigate(state.RouteSettings)
						})
					}
					theme.Button("Close Tab", theme.ButtonSecondary, func() {
						ctrl.CloseTab(tab.ID)
					})
				})
			}, func() {
				// Unseen host key TOFU confirmation prompt.
				theme.Badge("UNKNOWN HOST KEY", theme.ToneWarn)
				ui.Text("Verify Server Fingerprint").Style(theme.SectionTitleStyle)
				ui.Text(func() string {
					p := tab.HostKeyPrompt.Get()
					if p == nil {
						return ""
					}
					return fmt.Sprintf("First connection to %s:%d. Confirm the host key fingerprint before trusting this server.", p.Host, p.Port)
				}).Style(theme.BodyStyle)
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceXS)).Children(func() {
					theme.KeyValueRow("Key Type", func() string {
						p := tab.HostKeyPrompt.Get()
						if p == nil {
							return ""
						}
						return p.Offered.Type
					})
					theme.KeyValueRow("SHA-256 Fingerprint", func() string {
						p := tab.HostKeyPrompt.Get()
						if p == nil {
							return ""
						}
						return p.Offered.Fingerprint()
					})
				})
				ui.Row().Style(s.Gap(theme.SpaceSM)).Children(func() {
					theme.Button("Trust & Connect", theme.ButtonPrimary, func() {
						if err := ctrl.TrustUnknownAndReconnect(tab.ID); err != nil && app != nil {
							app.ShowToast(err.Error(), theme.ToneDanger)
						}
					})
					theme.Button("Cancel", theme.ButtonSecondary, func() {
						ctrl.CloseTab(tab.ID)
					})
				})
			})
		})
	})
}

func renderSnippetDrawer(app *state.AppState, ctrl *Controller) {
	if app == nil {
		return
	}
	ui.Show(func() bool { return ctrl.SnippetDrawer.Get() }, func() {
		ui.Column().Style(snippetDrawerStyle).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				ui.Text("Snippets").Style(theme.SectionTitleStyle)
				theme.Button("Close", theme.ButtonGhost, func() {
					ctrl.SnippetDrawer.Set(false)
				})
			})
			ui.TextInput(ctrl.SnippetQuery).Placeholder("Filter snippets…").Style(s.Width(s.Fill))
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
					filtered := func() []domain.Snippet {
						q := strings.ToLower(strings.TrimSpace(ctrl.SnippetQuery.Get()))
						all := app.Snippets.Get()
						if q == "" {
							return all
						}
						var out []domain.Snippet
						for _, sn := range all {
							if strings.Contains(strings.ToLower(sn.Name), q) ||
								strings.Contains(strings.ToLower(sn.Group), q) ||
								strings.Contains(strings.ToLower(sn.Code), q) {
								out = append(out, sn)
							}
						}
						return out
					}
					ui.Show(func() bool { return len(filtered()) == 0 }, func() {
						ui.Text("No matching snippets.").Style(theme.MutedStyle)
					}, func() {
						ui.For(filtered, func(sn domain.Snippet) string { return sn.ID.String() }, func(sn domain.Snippet) {
							snippet := sn
							ui.Column().Style(snippetCardStyle).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
									ui.Text(snippet.Name).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
									theme.Button("Run", theme.ButtonPrimary, func() {
										_ = ctrl.SendSnippet(snippet.Code)
									})
								})
								ui.Text(snippet.Code).Style(theme.MonoStyle, s.TextColor(s.Palette.TextMuted), s.MaxLines(2))
							})
						})
					})
				})
			})
		})
	})
}
