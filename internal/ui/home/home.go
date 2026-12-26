package home

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
	// gpu holds per-GPU utilization (keyed like gpuTiles), sampled only
	// from fresh graphics with a known value.
	gpu   map[string][]float64
	gpuAt time.Time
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
		mh.recordGPU(info.Graphics)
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
		s.Background(s.Palette.Background), s.When(theme.MobileGlass, s.Background(s.Transparent)),
	)
	// One column on an upright phone, two when it is held sideways.
	cardListMobileStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(280))),
		s.Gap(theme.GridGap),
		s.Align(s.Start),
	)
	statusCardHoverRing = s.Hover(
		s.BorderWidth(1),
		s.BorderColor(theme.CAccent.Alpha(0.30)),
	)
)

const osLogoSize = 12

// Page renders Tamigo's Tamio-faithful Home screen:
//   - 52pt draggable unified toolbar: group strip (All + groups, Picker under 820pt),
//   - New capsule, and 200pt search field on desktop; phone header on compact.
//   - 114pt fixed-height cards in 12pt-gap explicit rows (min item width 240pt),
//     clean card face (status dot, flag, uppercase name, OS · uptime, Terminal & More).
//   - 440pt slide-in ServerInspector on desktop (stacked full-screen sheet on compact).
func Page(app *state.AppState) ui.Element {
	searchQuery := ui.NewSignal("")
	rawGroupFilter := ui.NewSignal("all")
	refreshingAll := ui.NewSignal(false)
	inspector := newInspectorState()
	hist := newHistoryStore()
	clock := newTelemetryClock(app)

	ui.Effect(func() {
		hist.recordAll(app.MetricsByMachine.Get())
	})

	isCompact := ui.NewMemo(theme.Compact)
	winSize := ui.Current().Size()

	groupKeyMemo := ui.NewMemo(func() string {
		return strings.Join(MachineGroups(app.Machines.Get()), "\x00")
	})
	resolvedGroup := ui.NewMemo(func() string {
		return resolveGroupFilter(rawGroupFilter.Get(), app.Machines.Get())
	})
	ui.Watch(groupKeyMemo.Get, func(_, _ string) {
		raw := rawGroupFilter.Peek()
		if resolveGroupFilter(raw, app.Machines.Peek()) != raw {
			rawGroupFilter.Set("all")
		}
	})

	filtered := ui.NewMemoFunc(func() []domain.Machine {
		return filterMachinesByGroup(app.Machines.Get(), resolvedGroup.Get(), searchQuery.Get())
	}, nil)
	cards := newCardSelection(app, inspector, filtered, isCompact)

	refreshAll := func() {
		if refreshingAll.Peek() {
			return
		}
		machines := app.Machines.Peek()
		if len(machines) == 0 {
			app.ShowToast(localText(app, "No servers to refresh", "没有可刷新的服务器"), theme.ToneNeutral)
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
				app.ShowToast(fmt.Sprintf(localText(app, "Refreshed %d/%d servers", "已刷新 %d/%d 台服务器"), okCnt, len(machines)), tone)
			})
		}()
	}

	selectedKey := func() uuid.UUID {
		if id := app.SelectedMachineID.Get(); id != nil {
			return *id
		}
		return uuid.Nil
	}
	showFleetChrome := ui.NewMemo(func() bool {
		return !isCompact.Get() || selectedKey() == uuid.Nil
	})

	rootEl := ui.Column().Style(homeRootStyle)
	rootSize := rootEl.Size()
	rootW := func() float32 {
		if w := rootSize.Get().Width; w > 0 {
			return w
		}
		return winSize.Get().Width
	}

	rootEl.Children(func() {
		homeConfirmDialog(cards.confirm)

		ui.Show(showFleetChrome, func() {
			type toolbarKey struct {
				loc     i18n.Locale
				narrow  bool
				compact bool
				groups  string
			}
			tbKey := ui.NewMemo(func() toolbarKey {
				return toolbarKey{
					loc:     app.Locale.Get(),
					narrow:  rootW() < 820,
					compact: isCompact.Get(),
					groups:  groupKeyMemo.Get(),
				}
			})
			ui.DynamicOn(tbKey.Get, func(tk toolbarKey) {
				loc := tk.loc
				var groups []string
				if tk.groups != "" {
					groups = strings.Split(tk.groups, "\x00")
				}
				var leading func()
				if len(groups) >= 1 {
					if tk.narrow {
						opts := make([]theme.Option[string], 0, len(groups)+1)
						opts = append(opts, theme.Option[string]{Value: "all", Label: app.TLoc(loc, i18n.KeyCommonAll)})
						for _, g := range groups {
							opts = append(opts, theme.Option[string]{Value: "group:" + g, Label: g})
						}
						leading = func() {
							theme.Picker[string](rawGroupFilter, opts).Style(s.Width(150), s.Shrink(0))
						}
					} else {
						leading = func() {
							renderDesktopGroupTabs(app, rawGroupFilter, resolvedGroup, groups, loc)
						}
					}
				}
				var primary *theme.ToolbarAction
				if tk.compact {
					primary = &theme.ToolbarAction{
						Title:   app.TLoc(loc, i18n.KeyHomeNewServer),
						Icon:    theme.IconPlus,
						Primary: true,
						OnClick: func() { app.OpenServerEditor(nil) },
					}
				}
				theme.Toolbar(theme.ToolbarSpec{
					Leading: leading,
					Trailing: func() {
						theme.ToolbarPrimary(app.TLoc(loc, "common.new"), theme.IconPlus, func() {
							app.OpenServerEditor(nil)
						}).Label(app.TLoc(loc, i18n.KeyHomeNewServer)).Tooltip(app.TLoc(loc, i18n.KeyHomeNewServer))
					},
					Primary:      primary,
					Search:       searchQuery,
					SearchPrompt: app.TLoc(loc, i18n.KeyHomeSearchServers),
					Compact: &theme.CompactBar{
						Title: func() string { return app.T(i18n.KeyNavHome) },
						Trailing: func() {
							theme.IconButton(theme.IconRefreshCW, app.TLoc(loc, i18n.KeyHomeRefreshAll), theme.ButtonGhost, theme.ButtonRegular, refreshAll)
						},
					},
				})
			})
		})

		ui.Show(showFleetChrome, cards.actionBar)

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
					ui.Show(isCompact.Get, func() {
						ui.Column().Style(
							s.Width(s.Fill),
							s.PaddingX(theme.S4),
							s.PaddingTop(theme.S1),
							s.PaddingBottom(theme.S6),
							s.Gap(theme.S2),
						).Children(func() {
							ui.Show(func() bool { return groupKeyMemo.Get() != "" }, func() {
								ui.DynamicOn(groupKeyMemo.Get, func(rawGroups string) {
									var groups []string
									if rawGroups != "" {
										groups = strings.Split(rawGroups, "\x00")
									}
									if len(groups) == 0 {
										return
									}
									theme.ChipRow(func() {
										theme.Chip(func() string { return app.T(i18n.KeyCommonAll) }, "", func() bool {
											return resolvedGroup.Get() == "all"
										}, func() { rawGroupFilter.Set("all") })
										for _, g := range groups {
											group := g
											theme.Chip(group, "", func() bool {
												return resolvedGroup.Get() == "group:"+group
											}, func() { rawGroupFilter.Set("group:" + group) })
										}
									})
								})
							})
							ui.Show(func() bool { return len(filtered.Get()) > 0 }, func() {
								ui.Column().Style(cardListMobileStyle).Children(func() {
									ui.For(filtered.Get, func(m domain.Machine) uuid.UUID {
										return m.ID
									}, func(m domain.Machine) {
										renderCompactStatusCard(cards, clock, m, refreshingAll)
									})
								})
							}, func() {
								ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
									ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
										theme.EmptyStateIcon(
											theme.IconServer,
											app.TLoc(loc, i18n.KeyHomeEmptyTitle),
											app.TLoc(loc, i18n.KeyHomeEmpty),
											app.TLoc(loc, i18n.KeyHomeNewServer),
											func() { app.OpenServerEditor(nil) },
										)
									}, func() {
										theme.EmptyStateIcon(
											theme.IconSearch,
											app.TLoc(loc, i18n.KeyHomeNoMatching),
											app.TLoc(loc, i18n.KeyHomeNoMatchingDesc),
											app.TLoc(loc, i18n.KeyCommonResetFilters),
											func() {
												searchQuery.Set("")
												rawGroupFilter.Set("all")
											},
										)
									})
								})
							})
						})
					})

					ui.Show(func() bool { return !isCompact.Get() }, func() {
						contentMode := ui.NewMemo(func() int {
							if len(app.Machines.Get()) == 0 {
								return 0
							}
							if len(filtered.Get()) == 0 {
								return 1
							}
							return 2
						})
						ui.DynamicOn(contentMode.Get, func(mode int) {
							switch mode {
							case 0:
								renderDesktopEmptyCard(app)
							case 1:
								renderDesktopNoMatchCard(app, resolvedGroup, searchQuery)
							default:
								renderDesktopGrid(app, cards, filtered, refreshingAll, refreshAll, gridFallbackW(rootW))
							}
						})
					})
				})
			})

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
				renderInspector(app, inspector, hist, clock, sel.id, sel.compact, rootW)
			})
		})
	})

	return rootEl
}

func gridFallbackW(rootW func() float32) func() float32 {
	return func() float32 { return rootW() - theme.S4*2 }
}

func renderDesktopGroupTabs(app *state.AppState, raw *ui.Signal[string], resolved *ui.Memo[string], groups []string, loc i18n.Locale) {
	ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(theme.CTabTrack),
		s.Shrink(0),
	).Children(func() {
		renderTab := func(value, label string, countFn func() int) {
			val := value
			ui.Button(label).Style(
				s.MinWidth(52),
				s.Height(24),
				s.PaddingX(12),
				s.Radius(6),
				s.BorderWidth(0),
				s.FontSize(12.5),
				s.FontWeight(func() s.Weight {
					if resolved.Get() == val {
						return s.Medium
					}
					return s.Regular
				}),
				s.Background(func() s.Color {
					if resolved.Get() == val {
						return theme.CTabSelected
					}
					return s.Transparent
				}),
				s.TextColor(s.Palette.Text),
				s.Shrink(0),
			).Tooltip(func() string {
				n := countFn()
				if n == 1 {
					return app.TLoc(loc, "home.parity.server_count_one")
				}
				return app.TfLoc(loc, "home.parity.server_count_many", n)
			}).OnClick(func() {
				raw.Set(val)
			})
		}
		renderTab("all", app.TLoc(loc, i18n.KeyCommonAll), func() int {
			return len(app.Machines.Get())
		})
		for _, g := range groups {
			group := g
			renderTab("group:"+group, group, func() int {
				n := 0
				for _, m := range app.Machines.Get() {
					if m.Group == group {
						n++
					}
				}
				return n
			})
		}
	})
}

func renderDesktopEmptyCard(app *state.AppState) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.PaddingTop(theme.S2),
		s.PaddingLeft(theme.S4),
		s.PaddingRight(theme.S4),
	).Children(func() {
		theme.Card(func() {
			theme.Icon(theme.IconServer, 28, theme.CInkTertiary)
			ui.Text(func() string { return app.T(i18n.KeyHomeEmptyTitle) }).Style(
				s.FontSize(15), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.TextAlign(s.Center), s.MaxLines(2),
			)
			ui.Text(func() string { return app.T("home.parity.empty_message") }).Style(
				s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center), s.MaxLines(3),
			)
			theme.Button(func() string { return app.T(i18n.KeyHomeNewServer) }, theme.ButtonPrimary, func() {
				app.OpenServerEditor(nil)
			})
		},
			s.Width(s.Fill),
			s.Height(240),
			s.Shrink(0),
			s.Padding(16),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Center),
		)
	})
}

func renderDesktopNoMatchCard(app *state.AppState, resolvedGroup *ui.Memo[string], searchQuery *ui.Signal[string]) {
	ui.Column().Style(
		s.Width(s.Fill),
		s.PaddingTop(theme.S2),
		s.PaddingLeft(theme.S4),
		s.PaddingRight(theme.S4),
	).Children(func() {
		theme.Card(func() {
			theme.Icon(theme.IconSearch, 28, theme.CInkTertiary)
			ui.Text(func() string {
				resolved := resolvedGroup.Get()
				q := searchQuery.Get()
				switch {
				case strings.HasPrefix(resolved, "group:"):
					return app.Tf("home.parity.no_match_group", strings.TrimPrefix(resolved, "group:"), q)
				case resolved == "ungrouped":
					return app.Tf("home.parity.no_match_ungrouped", q)
				default:
					return app.Tf("home.parity.no_match_all", q)
				}
			}).Style(
				s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center), s.MaxLines(3),
			)
		},
			s.Width(s.Fill),
			s.Height(180),
			s.Shrink(0),
			s.Padding(16),
			s.Gap(8),
			s.Align(s.Center),
			s.Justify(s.Center),
		)
	})
}

func renderDesktopGrid(app *state.AppState, cards *cardSelection, filtered *ui.Memo[[]domain.Machine], refreshingAll *ui.Signal[bool], refreshAll func(), fallbackW func() float32) {
	gridOuter := ui.Column().Style(
		s.Width(s.Fill),
		s.PaddingLeft(theme.S4),
		s.PaddingRight(theme.S4),
		s.PaddingTop(theme.S2),
		s.PaddingBottom(theme.S6),
	)
	gridOuter.Children(func() {
		gridCol := ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start), s.MinWidth(0))
		cards.shortcuts(gridCol)
		gridCol.OnClick(cards.clear)
		gridSize := gridCol.Size()
		gridW := func() float32 {
			if w := gridSize.Get().Width; w > 0 {
				return w
			}
			if w := fallbackW(); w > 0 {
				return w
			}
			return 960
		}
		rowsMemo := ui.NewMemoFunc(func() [][]domain.Machine {
			cols, _ := homeGridColumns(gridW())
			items := filtered.Get()
			rows := make([][]domain.Machine, 0, (len(items)+cols-1)/cols)
			for i := 0; i < len(items); i += cols {
				rows = append(rows, items[i:min(i+cols, len(items))])
			}
			return rows
		}, nil)
		gridCol.Children(func() {
			ui.For(rowsMemo.Get, func(row []domain.Machine) string {
				var b strings.Builder
				for i, m := range row {
					if i > 0 {
						b.WriteByte(',')
					}
					b.WriteString(m.ID.String())
				}
				return b.String()
			}, func(row []domain.Machine) {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Height(114),
					s.Shrink(0),
					s.Align(s.Start),
					s.Gap(12),
				).Children(func() {
					for _, m := range row {
						renderDesktopStatusCard(cards, m, refreshingAll, refreshAll, gridW)
					}
				})
			})
		})
	})
	_ = app
}

func refreshOneMachine(app *state.AppState, m domain.Machine) {
	mid := m.ID
	baseName := MachineBaseName(m)
	uiCtx := ui.Current()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := app.RefreshMetrics(ctx, mid, domain.MonitorScopeFull); err != nil {
			uiCtx.Post(func() {
				app.ShowToast(localText(app, "Refresh failed: ", "刷新失败：")+err.Error(), theme.ToneDanger)
			})
			return
		}
		uiCtx.Post(func() {
			app.ShowToast(localText(app, "Updated ", "已更新 ")+baseName, theme.ToneOK)
		})
	}()
}

// renderDesktopStatusCard renders Tamio's 114pt StatusCard face.
func renderDesktopStatusCard(cards *cardSelection, m domain.Machine, refreshingAll *ui.Signal[bool], refreshAll func(), gridW func() float32) {
	app := cards.app
	mid := m.ID
	baseName := MachineBaseName(m)
	flag := CountryFlag(baseName)
	upperName := strings.ToUpper(baseName)

	isSelected := func() bool { return cards.isSelectedTracked(mid) }
	refreshOne := func() { refreshOneMachine(app, m) }

	card := theme.Card(func() {
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			ui.Row().Style(
				s.Width(s.Fill),
				s.Height(22),
				s.Shrink(0),
				s.Align(s.Center),
				s.Gap(8),
				s.MinWidth(0),
			).Children(func() {
				ui.Box().Style(
					s.Width(7),
					s.Height(7),
					s.Shrink(0),
					s.Radius(theme.RadiusPill),
					s.Background(func() s.Color {
						if app.MetricsByMachine.Get()[mid] != nil {
							return theme.CSuccess
						}
						if app.MonitorPolling.Get()[mid] || refreshingAll.Get() {
							return theme.CWarning
						}
						return theme.CInkTertiary
					}),
				)

				if flag != "" {
					ui.Text(flag).Style(s.FontSize(15), s.Shrink(0), s.SingleLine(true))
				}

				ui.Text(upperName).Style(
					s.FontSize(13),
					s.FontWeight(s.Bold),
					s.LetterSpacing(0.3),
					s.TextColor(s.Palette.Text),
					s.SingleLine(true),
					s.Shrink(0),
				)

				ui.Row().Style(
					s.Grow(1),
					s.Shrink(1),
					s.MinWidth(0),
					s.Height(22),
					s.Overflow(s.Clip),
					s.Align(s.Center),
					s.Gap(4),
				).Children(func() {
					ui.Show(func() bool { return app.MetricsByMachine.Get()[mid] != nil }, func() {
						ui.Row().Style(s.Shrink(0), s.Align(s.Center), s.Gap(4), s.Overflow(s.Clip)).Children(func() {
							ui.DynamicOn(func() string {
								if info := app.MetricsByMachine.Get()[mid]; info != nil {
									return info.System.ReleaseName
								}
								return ""
							}, func(rel string) {
								if rel != "" && theme.OSLogoAsset(rel) != "" {
									theme.OSLogo(rel, osLogoSize)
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
							}).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						})
					})
				})

				ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
					termBtn := theme.IconButton(theme.IconSquareTerminal, app.TLoc(loc, i18n.KeyHomeOpenTerminal), theme.ButtonGhost, theme.ButtonSmall, func() {
						app.OpenTerminalSnapshot(m, "", true)
					})
					termBtn.Style(s.Width(22), s.Height(22), s.TextColor(theme.CAccent))

					moreBtn := theme.IconButton(theme.IconEllipsis, app.TLoc(loc, "home.more_actions"), theme.ButtonGhost, theme.ButtonSmall, nil)
					moreBtn.Style(s.Width(22), s.Height(22))
					moreBtn.Menu(func(menu *ui.Menu) {
						buildDesktopMoreMenu(app, menu, m, cards, refreshOne, refreshAll)
					})
				})
			})

			bodyState := ui.NewMemo(func() int {
				if app.MetricsByMachine.Get()[mid] != nil {
					return 3
				}
				if app.MonitorPolling.Get()[mid] || refreshingAll.Get() {
					return 2
				}
				return 1
			})
			ui.DynamicOn(bodyState.Get, func(st int) {
				switch st {
				case 3:
					ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Shrink(0), s.Align(s.Start)).Children(func() {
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
				case 2:
					ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
						ui.Spinner().Style(s.Width(16), s.Height(16), s.Shrink(0))
						ui.Text(func() string { return app.T(i18n.KeyHomeConnecting) }).Style(
							s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
					})
				default:
					ui.Row().Style(s.Width(s.Fill), s.Height(60), s.Shrink(0), s.Align(s.Center), s.Gap(8)).Children(func() {
						theme.Icon(theme.IconKeyRound, 13, s.Palette.TextMuted).Style(s.Shrink(0))
						ui.Text(func() string {
							if !app.Preferences.Get().LiveMonitorEnabled {
								return app.T(i18n.KeyHomeLiveOffHint)
							}
							return app.T(i18n.KeyHomeNoCredsHint)
						}).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted), s.MaxLines(3), s.Grow(1), s.MinWidth(0))
						ui.Show(func() bool { return app.Preferences.Get().LiveMonitorEnabled }, func() {
							theme.SmallButton(func() string { return app.T(i18n.KeyHomeEditServer) }, theme.ButtonSecondary, func() {
								idCopy := mid
								app.OpenServerEditor(&idCopy)
							}).Style(s.Shrink(0))
						})
					})
				}
			})
		})
	},
		s.Width(func() s.Length {
			_, iw := homeGridColumns(gridW())
			return s.Length(iw)
		}),
		s.Height(114),
		s.Grow(0),
		s.Shrink(0),
		s.Overflow(s.Clip),
		s.Shadow(s.BoxShadow{}),
		s.PaddingLeft(12),
		s.PaddingRight(12),
		s.PaddingTop(12),
		s.PaddingBottom(8),
		s.Gap(12),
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

	card.Label(upperName)
	card.ContextMenu(func(menu *ui.Menu) {
		buildDesktopContextMenu(app, menu, m, cards, refreshOne)
	})
	card.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress || ev.Button != 0 {
			return
		}
		if ev.Clicks >= 2 {
			if ev.Mods&(ui.Cmd|ui.Shift) == 0 {
				app.OpenTerminalSnapshot(m, "", true)
			}
			return
		}
		cards.click(mid, ev.Mods&ui.Cmd != 0, ev.Mods&ui.Shift != 0)
	})
}

// renderCompactStatusCard renders Tamio's clean compact card face; GPU and
// workload details live in the compact inspector opened by selecting the card.
func renderCompactStatusCard(cards *cardSelection, _ *telemetryClock, m domain.Machine, refreshingAll *ui.Signal[bool]) {
	app := cards.app
	mid := m.ID
	baseName := MachineBaseName(m)
	flag := CountryFlag(baseName)
	upperName := strings.ToUpper(baseName)
	hasCreds := MachineHasCredentials(m)

	isSelected := func() bool { return cards.isSelectedTracked(mid) }
	selectCard := func() { cards.click(mid, false, false) }
	refreshOne := func() { refreshOneMachine(app, m) }

	buildCardMenu := func(menu *ui.Menu) {
		menu.Item(app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			app.OpenTerminalForMachine(mid)
		})
		menu.Item(app.TPeek(i18n.KeyHomeOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
			app.OpenSFTPForMachine(mid)
		})
		menu.Item(app.TPeek(i18n.KeyHomeOpenMonitor)).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
			app.OpenMonitorForMachine(mid)
		})
		menu.Separator()
		menu.Item(app.TPeek(i18n.KeyHomeInspect)).Icon(theme.MenuIcon(theme.IconGauge)).OnClick(selectCard)
		menu.Item(app.TPeek(i18n.KeyHomeRefreshStatus)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshOne)
		menu.Item(app.TPeek(i18n.KeyHomeEditServer)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
			idCopy := mid
			app.OpenServerEditor(&idCopy)
		})
	}

	mswipeActions := newMSwipeParityHomeActions(app, mid, selectCard)
	mswipeActions.refreshOne = refreshOne
	mswipeActions.mount()

	var lastClick time.Time

	card := theme.Card(func() {
		hasLive := ui.NewMemo(func() bool {
			return app.MetricsByMachine.Get()[mid] != nil
		})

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
				if app.MonitorPolling.Get()[mid] || refreshingAll.Get() {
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

			ui.Row().Style(
				s.Grow(1),
				s.MinWidth(func() float32 {
					if info := app.MetricsByMachine.Get()[mid]; info != nil && theme.OSLogoAsset(info.System.ReleaseName) != "" {
						return osLogoSize
					}
					return 0
				}),
				s.Overflow(s.Clip),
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
							theme.OSLogo(rel, osLogoSize)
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

			ui.Row().Style(s.Align(s.Center), s.Shrink(0), s.Gap(theme.S1), s.MarginRight(-theme.S2), s.MarginY(-theme.S1)).Children(func() {
				ui.ButtonBase().Label(func() string { return localTextReactive(app, "Connect to ", "连接 ") + baseName }).Style(
					s.Width(theme.TouchTarget),
					s.Height(theme.TouchTarget),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Background(s.Transparent),
					s.BorderWidth(0),
					s.Pressed(s.Opacity(0.6)),
				).OnClick(func() { app.OpenTerminalForMachine(mid) }).Children(func() {
					ui.Box().Style(
						s.Width(theme.TouchSmallHeight),
						s.Height(theme.TouchSmallHeight),
						s.Radius(theme.RadiusPill),
						s.Background(theme.CAccentFill),
						s.Align(s.Center),
						s.Justify(s.Center),
					).Children(func() { theme.Icon(theme.IconSquareTerminal, 18, theme.CAccent) })
				})
				theme.MoreButton(func() string { return localTextReactive(app, "More actions for ", "更多操作：") + baseName }, func(mn *ui.Menu) { mswipeActions.moreMenu(cards, mn) })
			})
		})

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
				ui.Show(func() bool { return !app.Preferences.Get().LiveMonitorEnabled }, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.Icon(theme.IconActivity, 14, s.Palette.TextMuted)
						ui.Text(func() string { return app.T(i18n.KeyHomeLiveOffHint) }).Style(theme.FHelp, s.Grow(1))
					})
				}, func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						if !hasCreds {
							theme.Icon(theme.IconKeyRound, 14, s.Palette.TextMuted)
							ui.Text(func() string { return app.T(i18n.KeyHomeNoCredsHint) }).Style(theme.FHelp, s.Grow(1))
							theme.SmallButton(func() string { return app.T(i18n.KeyHomeEditServer) }, theme.ButtonSecondary, func() {
								idCopy := mid
								app.OpenServerEditor(&idCopy)
							})
							return
						}
						isPolling := func() bool {
							return app.MonitorPolling.Get()[mid] || refreshingAll.Get()
						}
						ui.Show(isPolling, func() {
							ui.Spinner()
							ui.Text(func() string { return app.T(i18n.KeyHomeConnecting) }).Style(theme.FHelp, s.Grow(1))
						}, func() {
							theme.Icon(theme.IconActivity, 14, s.Palette.TextMuted)
							ui.Text(func() string { return app.T(i18n.KeyHomeNoLiveData) }).Style(theme.FHelp, s.Grow(1))
							theme.SmallButton(func() string { return app.T(i18n.KeyCommonRefresh) }, theme.ButtonSecondary, refreshOne)
						})
					})
				})
			})
		})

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

	if compact := true; compact {
		card.ContextMenu(func(mn *ui.Menu) { mswipeActions.contextMenu(cards, mn) })
	} else {
		card.ContextMenu(buildCardMenu)
	}
	card.OnClick(func() {
		if len(cards.batch.Peek()) > 0 {
			cards.click(mid, true, false)
			return
		}
		now := time.Now()
		if !lastClick.IsZero() && now.Sub(lastClick) < 350*time.Millisecond && cards.single() == mid {
			lastClick = time.Time{}
			app.OpenTerminalForMachine(mid)
			return
		}
		lastClick = now
		selectCard()
	})
}

// localText picks copy that only the home pages use, for event handlers.
func localText(app *state.AppState, en, zh string) string {
	if app.Locale.Peek() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

// localTextReactive is localText for text that follows the language setting.
func localTextReactive(app *state.AppState, en, zh string) string {
	if app.Locale.Get() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func renderGaugeSlot(caption string, gauge func()) {
	ui.Column().Style(
		s.Grow(1),
		s.Shrink(0),
		s.Height(60),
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
