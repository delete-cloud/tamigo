package home

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var (
	filterBarStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Gap(theme.SpaceSM),
		s.Wrap(true),
	)
	groupPillBaseStyle = s.Of(
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceXS),
		s.Radius(theme.RadiusPill),
		s.FontSize(theme.FontSM),
		s.FontWeight(s.Medium),
		s.BorderWidth(1),
	)
	cardsWrapStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.SpaceMD),
		s.Wrap(true),
		s.Align(s.Start),
	)
)

// MonitorPage renders the full-page live server monitor dashboard for machineID
// (Phase A contract stub; Phase B ui-home builds the 2-column adaptive MonitorCards grid).
func MonitorPage(app *state.AppState, machineID uuid.UUID) ui.Element {
	return theme.PageScaffold("", theme.ToolbarSpec{}, true, nil, func() {
		title := "Server Monitor"
		if app != nil {
			for _, m := range app.Machines.Peek() {
				if m.ID == machineID {
					title = MachineDisplayTitle(m)
					break
				}
			}
		}
		theme.Card(func() {
			theme.CardHead(title, nil)
			theme.HelpText("Live telemetry monitor dashboard.", false)
		})
	})
}

// Page renders Tamio's Fleet Home view: search, group filter pills, live server
// status cards (CPU/MEM/DISK gauges + quick Terminal/SFTP/Inspect actions),
// and the responsive 4-tab Server Inspector (Overview/Processes/Containers/Activity).
func Page(app *state.AppState) ui.Element {
	searchQuery := ui.NewSignal("")
	groupFilter := ui.NewSignal("")
	refreshingAll := ui.NewSignal(false)
	inspector := newInspectorState()

	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(ui.Current().Size().Get().Width)
	})

	selectedKey := func() uuid.UUID {
		if id := app.SelectedMachineID.Get(); id != nil {
			return *id
		}
		return uuid.Nil
	}

	return ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		// Left / main fleet pane (hidden on compact mobile while Inspector is open).
		showFleetPane := ui.NewMemo(func() bool {
			return !isCompact.Get() || selectedKey() == uuid.Nil
		})

		ui.Show(showFleetPane, func() {
			ui.Column().Style(
				s.Grow(1),
				s.Height(s.Fill),
				s.Padding(func() s.Edges {
					if isCompact.Get() {
						return s.Pad(theme.SpaceMD)
					}
					return s.Pad(theme.SpaceXL)
				}),
				s.Gap(theme.SpaceMD),
			).Children(func() {
				// Top header: title, live fleet summary, live monitor pill, Refresh All button.
				theme.SectionHeader(
					func() string { return app.T(i18n.KeyHomeTitle) },
					func() string {
						total := len(app.Machines.Get())
						live := len(app.MetricsByMachine.Get())
						return fmt.Sprintf("%d servers · %d live", total, live)
					},
					func() {
						ui.Row().Style(s.Gap(theme.SpaceSM), s.Align(s.Center)).Children(func() {
							theme.Badge(func() string {
								if app.Preferences.Get().LiveMonitorEnabled {
									return "Live Monitor: On"
								}
								return "Live Monitor: Off"
							}, theme.ToneAccent)

							theme.Button(func() string {
								if refreshingAll.Get() {
									return "Refreshing…"
								}
								return "Refresh All"
							}, theme.ButtonPrimary, func() {
								if refreshingAll.Peek() {
									return
								}
								machines := app.Machines.Peek()
								if len(machines) == 0 {
									app.ShowToast("No servers to refresh", theme.ToneNeutral)
									return
								}
								uiCtx := ui.Current()
								refreshingAll.Set(true)
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
									defer cancel()
									var (
										wg     sync.WaitGroup
										mu     sync.Mutex
										okCnt  int
										errCnt int
									)
									for _, m := range machines {
										wg.Add(1)
										go func(id uuid.UUID) {
											defer wg.Done()
											if _, err := app.RefreshMetrics(ctx, id, domain.MonitorScopeSummary); err != nil {
												mu.Lock()
												errCnt++
												mu.Unlock()
												return
											}
											mu.Lock()
											okCnt++
											mu.Unlock()
										}(m.ID)
									}
									wg.Wait()
									uiCtx.Post(func() {
										refreshingAll.Set(false)
										tone := theme.ToneOK
										if errCnt > 0 && okCnt == 0 {
											tone = theme.ToneDanger
										} else if errCnt > 0 {
											tone = theme.ToneWarn
										}
										app.ShowToast(fmt.Sprintf("Refreshed %d/%d servers", okCnt, len(machines)), tone)
									})
								}()
							})
						})
					},
				)

				// Search field + dynamic group filter pills.
				ui.Row().Style(filterBarStyle).Children(func() {
					ui.SearchField(searchQuery).
						Placeholder("Search servers, groups, tags…").
						Label("Search servers").
						Style(s.MinWidth(220), s.Grow(1))

					renderGroupPill("All", "", groupFilter)
					ui.For(func() []string {
						return MachineGroups(app.Machines.Get())
					}, func(g string) string { return g }, func(g string) {
						renderGroupPill(g, g, groupFilter)
					})
				})

				// Scrollable fleet grid / empty state.
				ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
					filtered := func() []domain.Machine {
						return FilterMachines(app.Machines.Get(), groupFilter.Get(), searchQuery.Get())
					}
					hasAny := ui.NewMemo(func() bool { return len(filtered()) > 0 })

					ui.Show(hasAny, func() {
						ui.Row().Style(cardsWrapStyle).Children(func() {
							ui.For(filtered, func(m domain.Machine) uuid.UUID {
								return m.ID
							}, func(m domain.Machine) {
								renderServerCard(app, inspector, m, isCompact)
							})
						})
					}, func() {
						ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
							theme.EmptyState(
								func() string { return app.T(i18n.KeyHomeTitle) },
								func() string { return app.T(i18n.KeyHomeEmpty) },
								func() {
									theme.Button(func() string { return app.T(i18n.KeyServersAdd) }, theme.ButtonPrimary, func() {
										app.Navigate(state.RouteServers)
									})
								},
							)
						}, func() {
							theme.EmptyState(
								"No matching servers",
								"Try clearing the search query or choosing a different group.",
								func() {
									theme.Button("Reset Filters", theme.ButtonSecondary, func() {
										searchQuery.Set("")
										groupFilter.Set("")
									})
								},
							)
						})
					})
				})
			})
		})

		// Right-hand / stacked 4-Tab Server Inspector when a machine is selected.
		ui.DynamicOn(func() struct {
			id      uuid.UUID
			compact bool
		} {
			return struct {
				id      uuid.UUID
				compact bool
			}{id: selectedKey(), compact: isCompact.Get()}
		}, func(sel struct {
			id      uuid.UUID
			compact bool
		}) {
			if sel.id == uuid.Nil {
				return
			}
			renderInspector(app, inspector, sel.id, sel.compact)
		})
	})
}

func renderGroupPill(label, value string, active *ui.Signal[string]) {
	val := value
	ui.Button(label).Style(
		groupPillBaseStyle,
		s.Background(func() s.Color {
			if active.Get() == val {
				return s.Palette.Accent
			}
			return s.Palette.Surface
		}),
		s.TextColor(func() s.Color {
			if active.Get() == val {
				return s.Palette.AccentText
			}
			return s.Palette.Text
		}),
		s.BorderColor(func() s.Color {
			if active.Get() == val {
				return s.Palette.Accent
			}
			return s.Palette.Border
		}),
	).OnClick(func() {
		active.Set(val)
	})
}

func renderServerCard(app *state.AppState, inspector *inspectorState, m domain.Machine, isCompact *ui.Memo[bool]) {
	mid := m.ID
	isSelected := func() bool {
		sel := app.SelectedMachineID.Get()
		return sel != nil && *sel == mid
	}

	theme.Card(func() {
		// Card header: status dot + country flag & label + group badge.
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
				theme.DynamicStatusDot(func() theme.Tone {
					if app.MetricsByMachine.Get()[mid] != nil {
						return theme.ToneOK
					}
					return theme.ToneNeutral
				}, 8)
				ui.Text(MachineDisplayTitle(m)).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
			})
			if strings.TrimSpace(m.Group) != "" {
				theme.Badge(m.Group, theme.ToneNeutral)
			}
		})

		// Sub-header: OS badge + uptime when live, else user@host:port.
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
			ui.Text(func() string {
				if info := app.MetricsByMachine.Get()[mid]; info != nil {
					osBadge := FormatOSBadge(info.System.ReleaseName)
					up := FormatUptime(info.System.UptimeSec)
					if osBadge != "" {
						return osBadge + " · " + up
					}
					return up
				}
				return fmt.Sprintf("%s@%s:%s", m.LoginUsername(nil), m.RemoteAddress, m.RemotePort)
			}).Style(theme.SubtitleStyle)
		})

		// 3 live gauges: CPU, MEM, DISK.
		theme.GaugeBar("CPU", func() float64 {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				return float64(info.Processor.Summary.SumUsed)
			}
			return 0
		}, func() string {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				return fmt.Sprintf("%.0f%%", info.Processor.Summary.SumUsed)
			}
			return "—"
		})

		theme.GaugeBar("MEM", func() float64 {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				return info.Memory.UsedPercent()
			}
			return 0
		}, func() string {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				return fmt.Sprintf("%.0f%%", info.Memory.UsedPercent())
			}
			return "—"
		})

		theme.GaugeBar("DISK", func() float64 {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				if mount, ok := PrimaryMount(info.FileSystem); ok {
					return float64(mount.Percent)
				}
			}
			return 0
		}, func() string {
			if info := app.MetricsByMachine.Get()[mid]; info != nil {
				if mount, ok := PrimaryMount(info.FileSystem); ok {
					return fmt.Sprintf("%.0f%%", mount.Percent)
				}
			}
			return "—"
		})

		// Quick actions row: Terminal, SFTP, Inspect.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Align(s.Center)).Children(func() {
			theme.Button("Terminal", theme.ButtonSecondary, func() {
				app.OpenTerminalForMachine(mid)
			})
			theme.Button("SFTP", theme.ButtonSecondary, func() {
				app.OpenSFTPForMachine(mid)
			})
			theme.Button("Inspect", theme.ButtonGhost, func() {
				inspector.resetTransient()
				idCopy := mid
				app.SelectMachine(&idCopy)
			})
		})
	},
		s.Width(func() s.Length {
			if isCompact.Get() {
				return s.Fill
			}
			return s.Auto
		}),
		s.MinWidth(func() s.Length {
			if isCompact.Get() {
				return s.Length(0)
			}
			return s.Length(280)
		}),
		s.MaxWidth(func() s.Length {
			if isCompact.Get() {
				return s.Fill
			}
			return s.Length(380)
		}),
		s.Grow(1),
		s.BorderColor(func() s.Color {
			if isSelected() {
				return s.Palette.Accent
			}
			return s.Palette.Border
		}),
	)
}
