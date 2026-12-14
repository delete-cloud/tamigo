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

const maxHistorySamples = 48

type metricHistory struct {
	cpu []float64
	rx  []float64
	tx  []float64
	at  time.Time
}

// historyStore keeps bounded per-machine CPU and network throughput series for
// HistoryPills and Sparkline visualizations. Safe for concurrent access.
type historyStore struct {
	mu      sync.Mutex
	samples map[uuid.UUID]*metricHistory
}

func newHistoryStore() *historyStore {
	return &historyStore{samples: make(map[uuid.UUID]*metricHistory)}
}

func (h *historyStore) recordAll(metrics map[uuid.UUID]*domain.ServerStatusInfo) {
	if len(metrics) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, info := range metrics {
		if info == nil {
			continue
		}
		mh := h.samples[id]
		if mh == nil {
			mh = &metricHistory{}
			h.samples[id] = mh
		}
		if !info.CollectedAt.IsZero() && info.CollectedAt.Equal(mh.at) && len(mh.cpu) > 0 {
			continue
		}
		rxRate, txRate, _, _ := AggregateNetwork(info.Network)
		mh.cpu = appendBounded(mh.cpu, float64(info.Processor.Summary.SumUsed), maxHistorySamples)
		mh.rx = appendBounded(mh.rx, float64(rxRate), maxHistorySamples)
		mh.tx = appendBounded(mh.tx, float64(txRate), maxHistorySamples)
		mh.at = info.CollectedAt
	}
}

func appendBounded(dst []float64, v float64, limit int) []float64 {
	dst = append(dst, v)
	if len(dst) > limit {
		dst = dst[len(dst)-limit:]
	}
	return dst
}

func (h *historyStore) cpuSeries(id uuid.UUID, current *domain.ServerStatusInfo) []float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if mh := h.samples[id]; mh != nil && len(mh.cpu) > 0 {
		return append([]float64(nil), mh.cpu...)
	}
	if current != nil {
		return []float64{float64(current.Processor.Summary.SumUsed)}
	}
	return nil
}

func (h *historyStore) rxSeries(id uuid.UUID, current *domain.ServerStatusInfo) []float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if mh := h.samples[id]; mh != nil && len(mh.rx) >= 2 {
		return append([]float64(nil), mh.rx...)
	}
	if current != nil {
		rx, _, _, _ := AggregateNetwork(current.Network)
		v := float64(rx)
		return []float64{v, v}
	}
	return nil
}

func (h *historyStore) txSeries(id uuid.UUID, current *domain.ServerStatusInfo) []float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if mh := h.samples[id]; mh != nil && len(mh.tx) >= 2 {
		return append([]float64(nil), mh.tx...)
	}
	if current != nil {
		_, tx, _, _ := AggregateNetwork(current.Network)
		v := float64(tx)
		return []float64{v, v}
	}
	return nil
}

var (
	homeRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Background(s.Palette.Background),
	)
	cardGridStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(theme.StatusCardMinWidth))),
		s.Gap(theme.GridGap),
		s.Align(s.Start),
	)
	cardListMobileStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.GridGap),
	)
	statusCardHoverRing = s.Hover(
		s.BorderWidth(1),
		s.BorderColor(theme.CAccent.Alpha(0.30)),
	)
)

// Page renders Tamigo's Tamio-faithful Home screen:
//   - No giant page title; 52pt draggable unified toolbar with group filter tabs,
//     live monitor status pill, refresh button, primary "+ New Server" capsule,
//     and search field.
//   - Responsive card grid (min 240pt, 12pt gap) of StatusCards with 40×40 ring
//     gauges (CPU/MEM/DISK), net Rx/Tx footer, and Lucide quick-action icon buttons.
//   - 440pt slide-in ServerInspector on desktop (stacked full-screen sheet on compact).
func Page(app *state.AppState) ui.Element {
	searchQuery := ui.NewSignal("")
	groupFilter := ui.NewSignal("")
	refreshingAll := ui.NewSignal(false)
	inspector := newInspectorState()
	hist := newHistoryStore()

	// Track live telemetry snapshots into history buffers for HistoryPills & Sparkline.
	ui.Effect(func() {
		hist.recordAll(app.MetricsByMachine.Get())
	})

	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(ui.Current().Size().Get().Width)
	})

	selectedKey := func() uuid.UUID {
		if id := app.SelectedMachineID.Get(); id != nil {
			return *id
		}
		return uuid.Nil
	}

	// Reconcile groupFilter if the chosen group disappears.
	groupKeyMemo := ui.NewMemo(func() string {
		return strings.Join(MachineGroups(app.Machines.Get()), "\x00")
	})

	refreshAll := func() {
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
	}

	groupSwitcher := func() {
		ui.DynamicOn(groupKeyMemo.Get, func(raw string) {
			var groups []string
			if raw != "" {
				groups = strings.Split(raw, "\x00")
			}
			opts := make([]theme.Option[string], 0, len(groups)+1)
			opts = append(opts, theme.Option[string]{Value: "", Label: "All"})
			for _, g := range groups {
				opts = append(opts, theme.Option[string]{Value: g, Label: g})
			}
			theme.Tabs(groupFilter, opts)
		})
	}

	livePill := func() {
		ui.Row().Style(
			s.Height(24),
			s.PaddingX(8),
			s.Radius(theme.RadiusPill),
			s.Background(theme.CPill),
			s.Align(s.Center),
			s.Gap(5),
			s.Shrink(0),
		).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone {
				if !app.Preferences.Get().LiveMonitorEnabled {
					return theme.ToneNeutral
				}
				if refreshingAll.Get() {
					return theme.ToneWarn
				}
				if len(app.MetricsByMachine.Get()) > 0 {
					return theme.ToneOK
				}
				return theme.ToneAccent
			}, 6)
			ui.Text(func() string {
				if !app.Preferences.Get().LiveMonitorEnabled {
					return "Monitor Off"
				}
				total := len(app.Machines.Get())
				live := len(app.MetricsByMachine.Get())
				if refreshingAll.Get() {
					return "Refreshing…"
				}
				return fmt.Sprintf("Live %d/%d", live, total)
			}).Style(
				s.FontSize(theme.FontCaption),
				s.FontWeight(s.Medium),
				theme.FTabular,
				s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true),
			)
		})
	}

	showFleetChrome := ui.NewMemo(func() bool {
		return !isCompact.Get() || selectedKey() == uuid.Nil
	})

	return ui.Column().Style(homeRootStyle).Children(func() {
		// 52pt draggable unified toolbar (hidden on compact mobile when stacked inspector is active).
		ui.Show(showFleetChrome, func() {
			ui.DynamicOn(isCompact.Get, func(compact bool) {
				if !compact {
					theme.Toolbar(theme.ToolbarSpec{
						Leading: groupSwitcher,
						Trailing: func() {
							livePill()
							theme.IconButton(theme.IconRefreshCW, "Refresh All", theme.ButtonGhost, theme.ButtonRegular, refreshAll)
						},
						Primary: &theme.ToolbarAction{
							Title:   "New Server",
							Icon:    theme.IconPlus,
							Primary: true,
							OnClick: func() { app.OpenServerEditor(nil) },
						},
						Search:       searchQuery,
						SearchPrompt: "Search servers",
					})
					return
				}
				// Compact mobile top controls: search + refresh + new server + scrollable groups.
				ui.Column().Style(
					s.Width(s.Fill),
					s.PaddingX(theme.S4),
					s.PaddingTop(theme.S3),
					s.PaddingBottom(theme.S2),
					s.Gap(theme.S2),
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							theme.SearchField(searchQuery, "Search servers", 0)
						})
						theme.IconButton(theme.IconRefreshCW, "Refresh All", theme.ButtonGhost, theme.ButtonRegular, refreshAll)
						theme.IconButton(theme.IconPlus, "New Server", theme.ButtonPrimary, theme.ButtonRegular, func() {
							app.OpenServerEditor(nil)
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
						groupSwitcher()
						livePill()
					})
				})
			})
		})

		// Body: Cards Grid + optional 440pt slide-in Inspector (or stacked on compact).
		ui.Row().Style(
			s.Width(s.Fill),
			s.Grow(1),
			s.MinHeight(0),
			s.MinWidth(0),
			s.Align(s.Stretch),
			s.Gap(0),
		).Children(func() {
			ui.Show(showFleetChrome, func() {
				ui.ScrollView().Style(
					s.Grow(1),
					s.MinWidth(0),
					s.Height(s.Fill),
				).Children(func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.PaddingX(theme.S4),
						s.PaddingTop(theme.S1),
						s.PaddingBottom(theme.S6),
					).Children(func() {
						filtered := func() []domain.Machine {
							return FilterMachines(app.Machines.Get(), groupFilter.Get(), searchQuery.Get())
						}
						hasAny := ui.NewMemo(func() bool { return len(filtered()) > 0 })

						ui.Show(hasAny, func() {
							ui.DynamicOn(isCompact.Get, func(compact bool) {
								if compact {
									ui.Column().Style(cardListMobileStyle).Children(func() {
										ui.For(filtered, func(m domain.Machine) uuid.UUID {
											return m.ID
										}, func(m domain.Machine) {
											renderStatusCard(app, inspector, m, refreshingAll)
										})
									})
									return
								}
								ui.Box().Style(cardGridStyle).Children(func() {
									ui.For(filtered, func(m domain.Machine) uuid.UUID {
										return m.ID
									}, func(m domain.Machine) {
										renderStatusCard(app, inspector, m, refreshingAll)
									})
								})
							})
						}, func() {
							ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
								theme.EmptyStateIcon(
									theme.IconServer,
									"Save a server to reach it in one click",
									func() string { return app.T(i18n.KeyHomeEmpty) },
									"New Server",
									func() { app.OpenServerEditor(nil) },
								)
							}, func() {
								theme.EmptyStateIcon(
									theme.IconSearch,
									"No matching servers",
									"Try clearing the search query or choosing a different group.",
									"Reset Filters",
									func() {
										searchQuery.Set("")
										groupFilter.Set("")
									},
								)
							})
						})
					})
				})
			})

			// Right-hand 440pt slide-in ServerInspector (or full-width stacked sheet on mobile).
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
				renderInspector(app, inspector, hist, sel.id, sel.compact)
			})
		})
	})
}

func renderStatusCard(
	app *state.AppState,
	inspector *inspectorState,
	m domain.Machine,
	refreshingAll *ui.Signal[bool],
) {
	mid := m.ID
	baseName := MachineBaseName(m)
	flag := CountryFlag(baseName)
	upperName := strings.ToUpper(baseName)
	hasCreds := MachineHasCredentials(m)

	isSelected := func() bool {
		sel := app.SelectedMachineID.Get()
		return sel != nil && *sel == mid
	}

	selectCard := func() {
		cur := app.SelectedMachineID.Peek()
		if cur == nil || *cur != mid {
			inspector.resetTransient()
			idCopy := mid
			app.SelectMachine(&idCopy)
		}
	}

	refreshOne := func() {
		uiCtx := ui.Current()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := app.RefreshMetrics(ctx, mid, domain.MonitorScopeFull); err != nil {
				uiCtx.Post(func() {
					app.ShowToast("Refresh failed: "+err.Error(), theme.ToneDanger)
				})
				return
			}
			uiCtx.Post(func() {
				app.ShowToast("Updated "+baseName, theme.ToneOK)
			})
		}()
	}

	buildCardMenu := func(menu *ui.Menu) {
		menu.Item("Open Terminal").Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			app.OpenTerminalForMachine(mid)
		})
		menu.Item("Open Files").Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
			app.OpenSFTPForMachine(mid)
		})
		menu.Item("Open Live Monitor").Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
			app.OpenMonitorForMachine(mid)
		})
		menu.Separator()
		menu.Item("Inspect").Icon(theme.MenuIcon(theme.IconGauge)).OnClick(selectCard)
		menu.Item("Refresh Status").Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshOne)
		menu.Item("Edit Server").Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
			idCopy := mid
			app.OpenServerEditor(&idCopy)
		})
	}

	var lastClick time.Time

	card := theme.Card(func() {
		hasLive := ui.NewMemo(func() bool {
			return app.MetricsByMachine.Get()[mid] != nil
		})

		// Header row: 7pt phase dot, flag emoji (15pt), uppercased name (13pt bold +0.3),
		// OS logo + release · uptime (11pt secondary), spacer, round Lucide action icon buttons.
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Gap(theme.S2),
			s.MinWidth(0),
		).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone {
				if app.MetricsByMachine.Get()[mid] != nil {
					return theme.ToneOK
				}
				if refreshingAll.Get() {
					return theme.ToneWarn
				}
				return theme.ToneNeutral
			}, 7)

			if flag != "" {
				ui.Text(flag).Style(s.FontSize(15), s.Shrink(0), s.SingleLine(true))
			}

			ui.Text(upperName).Style(
				s.FontSize(theme.FontBody),
				s.FontWeight(s.Bold),
				s.LetterSpacing(0.3),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)

			// OS logo + compact release & uptime when live telemetry is present.
			ui.Row().Style(
				s.Grow(1),
				s.MinWidth(0),
				s.Align(s.Center),
				s.Gap(4),
			).Children(func() {
				ui.Show(hasLive, func() {
					ui.DynamicOn(func() string {
						if info := app.MetricsByMachine.Get()[mid]; info != nil {
							return info.System.ReleaseName
						}
						return ""
					}, func(rel string) {
						if rel != "" {
							theme.OSLogo(rel, 12)
						}
					})
					ui.Text(func() string {
						info := app.MetricsByMachine.Get()[mid]
						if info == nil {
							return ""
						}
						badge := FormatOSBadge(info.System.ReleaseName)
						up := FormatUptime(info.System.UptimeSec)
						switch {
						case badge != "" && up != "—":
							return badge + " · " + up
						case badge != "":
							return badge
						case up != "—":
							return up
						default:
							return ""
						}
					}).Style(theme.FHelp, s.SingleLine(true))
				})
			})

			// Round Lucide icon action buttons (22×22 small controls).
			ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
				termBtn := theme.IconButton(theme.IconSquareTerminal, "Terminal", theme.ButtonGhost, theme.ButtonSmall, func() {
					app.OpenTerminalForMachine(mid)
				})
				termBtn.Style(s.TextColor(theme.CAccent))

				theme.IconButton(theme.IconFolder, "SFTP", theme.ButtonGhost, theme.ButtonSmall, func() {
					app.OpenSFTPForMachine(mid)
				})

				theme.IconButton(theme.IconGauge, "Inspect", theme.ButtonGhost, theme.ButtonSmall, selectCard)

				moreBtn := theme.IconButton(theme.IconEllipsis, "More actions", theme.ButtonGhost, theme.ButtonSmall, nil)
				moreBtn.Menu(buildCardMenu)
			})
		})

		// Slots row (60pt tall): three 40×40 RingGauges (CPU, MEM, DISK) when live,
		// or Tamio's clean unfollowed / connecting state.
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(60),
			s.Align(s.Center),
			s.Justify(s.Center),
		).Children(func() {
			ui.Show(hasLive, func() {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Align(s.Center),
					s.Justify(s.SpaceAround),
				).Children(func() {
					// CPU ring
					renderGaugeSlot("CPU", func() {
						theme.RingGauge(
							func() float64 {
								if info := app.MetricsByMachine.Get()[mid]; info != nil {
									return float64(info.Processor.Summary.SumUsed) / 100
								}
								return 0
							},
							nil,
							func() bool { return app.MetricsByMachine.Get()[mid] == nil },
						)
					})
					// MEM ring (with cache arc)
					renderGaugeSlot("MEM", func() {
						theme.RingGauge(
							func() float64 {
								if info := app.MetricsByMachine.Get()[mid]; info != nil {
									return info.Memory.UsedPercent() / 100
								}
								return 0
							},
							func() float64 {
								if info := app.MetricsByMachine.Get()[mid]; info != nil {
									return MemoryCacheFraction(info.Memory)
								}
								return 0
							},
							func() bool { return app.MetricsByMachine.Get()[mid] == nil },
						)
					})
					// DISK ring (primary mount)
					renderGaugeSlot("DISK", func() {
						theme.RingGauge(
							func() float64 {
								if info := app.MetricsByMachine.Get()[mid]; info != nil {
									if mount, ok := PrimaryMount(info.FileSystem); ok {
										return float64(mount.Percent) / 100
									}
								}
								return 0
							},
							nil,
							func() bool {
								info := app.MetricsByMachine.Get()[mid]
								if info == nil {
									return true
								}
								_, ok := PrimaryMount(info.FileSystem)
								return !ok
							},
						)
					})
				})
			}, func() {
				// Offline / Unfollowed / Connecting state.
				ui.Show(func() bool { return !app.Preferences.Get().LiveMonitorEnabled }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Icon(theme.IconActivity, 14, s.Palette.TextMuted)
						ui.Text("Live status is off in Settings.").Style(theme.FHelp, s.Grow(1))
					})
				}, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						if !hasCreds {
							theme.Icon(theme.IconKeyRound, 14, s.Palette.TextMuted)
							ui.Text("Add a password or key to see live status.").Style(theme.FHelp, s.Grow(1))
							theme.SmallButton("Edit Server", theme.ButtonSecondary, func() {
								idCopy := mid
								app.OpenServerEditor(&idCopy)
							})
							return
						}
						ui.Spinner()
						ui.Text("Connecting…").Style(theme.FHelp, s.Grow(1))
					})
				})
			})
		})

		// Compact bottom strip: Net Rx/Tx (tnum) when live, or endpoint address when offline + optional group Tag.
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Justify(s.SpaceBetween),
			s.Gap(theme.S2),
		).Children(func() {
			ui.Show(hasLive, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.S3), s.MinWidth(0)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
						ui.Text("↓").Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(theme.CSuccess))
						ui.Text(func() string {
							if info := app.MetricsByMachine.Get()[mid]; info != nil {
								rx, _, _, _ := AggregateNetwork(info.Network)
								return FormatRate(rx)
							}
							return "0 B/s"
						}).Style(theme.FHelp, theme.FTabular, s.SingleLine(true))
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
						ui.Text("↑").Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(theme.COrange))
						ui.Text(func() string {
							if info := app.MetricsByMachine.Get()[mid]; info != nil {
								_, tx, _, _ := AggregateNetwork(info.Network)
								return FormatRate(tx)
							}
							return "0 B/s"
						}).Style(theme.FHelp, theme.FTabular, s.SingleLine(true))
					})
				})
			}, func() {
				ui.Text(FormatEndpointAddress(m)).Style(
					s.FontSize(theme.FontCaption),
					s.Font("monospace"),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
					s.Grow(1),
					s.MinWidth(0),
				)
			})
			if grp := strings.TrimSpace(m.Group); grp != "" {
				theme.Tag(grp, "", theme.TagNeutral)
			}
		})
	},
		s.PaddingX(theme.S3),
		s.PaddingTop(theme.S3),
		s.PaddingBottom(theme.S2),
		s.Gap(theme.S3),
		s.Cursor(s.CursorPointer),
		s.BorderWidth(func() float32 {
			if isSelected() {
				return 1.5
			}
			return 0.5
		}),
		s.BorderColor(func() s.Color {
			if isSelected() {
				return theme.CAccent.Alpha(0.70)
			}
			return s.Palette.Border
		}),
		s.When(func() bool { return !isSelected() }, statusCardHoverRing),
	)

	card.ContextMenu(buildCardMenu)
	card.OnClick(func() {
		now := time.Now()
		if !lastClick.IsZero() && now.Sub(lastClick) < 350*time.Millisecond {
			lastClick = time.Time{}
			app.OpenTerminalForMachine(mid)
			return
		}
		lastClick = now
		selectCard()
	})
}

func renderGaugeSlot(caption string, gauge func()) {
	ui.Column().Style(
		s.Grow(1),
		s.MinWidth(0),
		s.Align(s.Center),
		s.Gap(4),
	).Children(func() {
		gauge()
		ui.Text(caption).Style(
			s.FontSize(theme.FontCaption),
			s.FontWeight(s.Medium),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		)
	})
}
