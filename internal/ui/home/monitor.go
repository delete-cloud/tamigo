package home

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

var (
	monitorGridStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(func() s.TrackList {
			if theme.Compact() {
				return monitorTracksPhone
			}
			return monitorTracks
		}),
		s.Gap(theme.S4),
		s.Align(s.Start),
	)
	monitorTracks        = s.RepeatAutoFill(s.Fr(1).Min(360))
	monitorTracksPhone   = s.RepeatAutoFill(s.Fr(1).Min(300)) // fits a 360pt screen less its padding
	monitorFactsPhone    = s.Repeat(2, s.Fr(1))
	monitorCoreGridStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(44))),
		s.Gap(6),
	)
)

type monitorFactsKey struct {
	loc     i18n.Locale
	compact bool
}

func needsMonitorRefresh(app *state.AppState, machineID uuid.UUID) bool {
	prefs := app.Preferences.Peek()
	if machineID == uuid.Nil || !prefs.LiveMonitorEnabled {
		return false
	}
	m, ok := app.MachineByID(machineID)
	if !ok || !MachineHasCredentials(m) {
		return false
	}
	cached := app.MetricsByMachine.Peek()[machineID]
	interval := time.Duration(max(1, prefs.MonitorIntervalSeconds)) * time.Second
	return cached == nil || (!cached.CollectedAt.IsZero() && time.Since(cached.CollectedAt) > interval)
}

// MonitorPage renders the full-page per-server Live Monitor dashboard
// (Tamio's MonitorDashboard + MonitorCards) with the 52pt toolbar switching
// between Terminal | Files | Monitor via app.SwitchServerTool.
func MonitorPage(app *state.AppState, machineID uuid.UUID) ui.Element {
	if app == nil {
		return theme.PageScaffold("Monitor", theme.ToolbarSpec{}, true, nil, func() {
			theme.EmptyStateIcon(theme.IconActivity, "No server selected", "Select a server from Home to view live telemetry.", "", nil)
		})
	}

	toolSel := ui.NewSignal(state.ToolMonitor)
	showCores := ui.NewSignal(false)
	showSwap := ui.NewSignal(false)
	refreshOnMount := needsMonitorRefresh(app, machineID)
	refreshing := ui.NewSignal(refreshOnMount)
	hist := newHistoryStore()

	ui.Effect(func() {
		hist.recordAll(app.MetricsByMachine.Get())
	})

	// Switch session tool whenever user selects Terminal or Files in the centered toolbar switcher.
	ui.Watch(toolSel.Get, func(next, _ state.ServerTool) {
		if next != state.ToolMonitor && machineID != uuid.Nil {
			app.SwitchServerTool(machineID, next)
		}
	})

	// Trigger an initial background full-scope refresh on mount when live monitoring is
	// enabled, credentials exist, and no recent snapshot is cached yet.
	if refreshOnMount {
		uiCtx := ui.Current()
		mountCtx, cancelMount := context.WithTimeout(context.Background(), 20*time.Second)
		ui.OnCleanup(cancelMount)
		go func() {
			defer cancelMount()
			_, _ = app.RefreshMetricsBackground(mountCtx, machineID, domain.MonitorScopeFull)
			if uiCtx != nil {
				uiCtx.Post(func() { refreshing.Set(false) })
			}
		}()
	}

	findMachine := func() (domain.Machine, bool) {
		for _, m := range app.Machines.Get() {
			if m.ID == machineID {
				return m, true
			}
		}
		return domain.Machine{}, false
	}

	refreshNow := func() {
		if refreshing.Peek() || machineID == uuid.Nil {
			return
		}
		uiCtx := ui.Current()
		refreshing.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := app.RefreshMetrics(ctx, machineID, domain.MonitorScopeFull)
			uiCtx.Post(func() {
				refreshing.Set(false)
				if err != nil {
					app.ShowToast("Monitor refresh failed: "+err.Error(), theme.ToneDanger)
					return
				}
				app.ShowToast("Monitor telemetry updated", theme.ToneOK)
			})
		}()
	}

	tb := theme.ToolbarSpec{
		Leading: func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.MinWidth(0)).Children(func() {
				theme.DynamicStatusDot(func() theme.Tone {
					if app.MetricsByMachine.Get()[machineID] != nil {
						return theme.ToneOK
					}
					if refreshing.Get() {
						return theme.ToneWarn
					}
					return theme.ToneNeutral
				}, 7)
				ui.Text(func() string {
					if m, ok := findMachine(); ok {
						return MachineDisplayTitle(m)
					}
					return app.T(i18n.KeyMonitorTitle)
				}).Style(theme.FBodyStrong, s.SingleLine(true))
			})
		},
		Center: func() {
			ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
				theme.Tabs(toolSel, []theme.Option[state.ServerTool]{
					{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
					{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
					{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
				})
			})
		},
		Trailing: func() {
			theme.IconButton(theme.IconRefreshCW, app.TPeek(i18n.KeyMonitorRefresh), theme.ButtonGhost, theme.ButtonRegular, refreshNow)
			theme.IconButton(theme.IconX, app.TPeek(i18n.KeyMonitorClose), theme.ButtonGhost, theme.ButtonRegular, func() {
				app.CloseMonitorForMachine(machineID)
			})
		},
		Compact: &theme.CompactBar{
			Title: func() string {
				if m, ok := findMachine(); ok {
					return MachineDisplayTitle(m)
				}
				return app.T(i18n.KeyMonitorTitle)
			},
			Subtitle: func() string {
				if refreshing.Get() {
					return app.T(i18n.KeyHomeRefreshing)
				}
				return app.T(i18n.KeyNavMonitor)
			},
			Trailing: func() {
				ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
					theme.ToolSwitch(toolSel, []theme.Option[state.ServerTool]{
						{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
						{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
						{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
					})
				})
				theme.MoreButton(func() string { return app.T(i18n.KeyHomeMoreActions) }, func(m *ui.Menu) {
					m.Item(app.TPeek(i18n.KeyMonitorRefresh)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshNow)
					m.Separator()
					m.Item(app.TPeek(i18n.KeyMonitorClose)).Icon(theme.MenuIcon(theme.IconX)).OnClick(func() {
						app.CloseMonitorForMachine(machineID)
					})
				})
			},
		},
	}

	desktopTitle := func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S3), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Gap(4)).Children(func() {
				ui.Text(func() string {
					if m, ok := findMachine(); ok {
						return MachineDisplayTitle(m)
					}
					return app.T(i18n.KeyMonitorTitle)
				}).Style(theme.FPageTitle)
				ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					ui.DynamicOn(func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return info.System.ReleaseName
						}
						return ""
					}, func(rel string) {
						if rel != "" {
							theme.OSLogo(rel, 13)
						}
					})
					ui.Text(func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.System.ReleaseName != "" {
							return info.System.ReleaseName
						}
						if m, ok := findMachine(); ok {
							return FormatEndpointAddress(m)
						}
						return ""
					}).Style(theme.SubtitleStyle)
				})
			})
		})
	}

	header := func() {
		// The phone header already names the server.
		ui.Show(func() bool { return !theme.Compact() }, desktopTitle)

		// MonitorFacts strip: Hostname | OS | Uptime | Address.
		theme.Card(func() {
			ui.DynamicOn(func() monitorFactsKey {
				return monitorFactsKey{loc: app.Locale.Get(), compact: theme.Compact()}
			}, func(k monitorFactsKey) {
				loc := k.loc
				layout := s.Wrap(true)
				if k.compact {
					layout = s.Columns(monitorFactsPhone) // two by two, so an address fits
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S4), layout).Children(func() {
					theme.Fact(app.TLoc(loc, i18n.KeyMonitorHostname), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.System.Hostname != "" {
							return info.System.Hostname
						}
						return "—"
					}, nil, s.Color{})
					theme.Fact(app.TLoc(loc, i18n.KeyMonitorOS), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.System.ReleaseName != "" {
							return FormatOSBadge(info.System.ReleaseName)
						}
						return "—"
					}, nil, s.Color{})
					theme.Fact(app.TLoc(loc, i18n.KeyMonitorUptime), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return FormatDuration(info.System.UptimeSec)
						}
						return "—"
					}, nil, s.Color{})
					theme.Fact(app.TLoc(loc, i18n.KeyMonitorAddress), func() string {
						if m, ok := findMachine(); ok {
							return m.RemoteAddress
						}
						return "—"
					}, nil, s.Color{})
				})
			})
		}, s.Padding(theme.S3))
	}

	return theme.PageScaffold("", tb, true, header, func() {
		hasMetrics := ui.NewMemo(func() bool {
			return app.MetricsByMachine.Get()[machineID] != nil
		})

		ui.Show(hasMetrics, func() {
			ui.Box().Style(monitorGridStyle).Children(func() {
				// 1. Load Card (SystemCard).
				renderMonitorLoadCard(app, machineID)

				// 2. Receive & Transmit Throughput Cards (side-by-side Sparkline cards).
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3), s.Align(s.Stretch), s.When(theme.Compact, s.Direction(s.Vertical))).Children(func() {
					renderThroughputCard(app, hist, machineID, true)
					renderThroughputCard(app, hist, machineID, false)
				})

				// 3. Processor Card (Summary / Cores segmented, SplitBar, HistoryPills, CoreTile grid).
				renderMonitorProcessorCard(app, hist, machineID, showCores)

				// 4. Memory Card (RAM / Swap segmented, SplitBar, Legend items).
				renderMonitorMemoryCard(app, machineID, showSwap)

				// 5. Disks Card (mounts UsageBars + Disk I/O grid).
				renderMonitorDisksCard(app, machineID)

				// 6. Network Card (TCP + per-interface throughput bars).
				renderMonitorNetworkCard(app, machineID)

				// 7. Graphics Card (shown only when NVIDIA GPU units are present).
				ui.Show(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.Graphics != nil && len(info.Graphics.Units) > 0
				}, func() {
					renderMonitorGraphicsCard(app, machineID)
				})
			})
		}, func() {
			ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
				theme.EmptyStateIcon(
					theme.IconActivity,
					app.TLoc(loc, i18n.KeyMonitorWaiting),
					app.TLoc(loc, i18n.KeyMonitorWaitingDesc),
					app.TLoc(loc, i18n.KeyMonitorRefreshNow),
					refreshNow,
				)
			})
		})
	})
}

func renderMonitorLoadCard(app *state.AppState, machineID uuid.UUID) {
	theme.Card(func() {
		theme.CardHead("Load", func() {
			theme.LoadRings(
				func() [3]float64 {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return [3]float64{
							float64(info.System.Load1),
							float64(info.System.Load5),
							float64(info.System.Load15),
						}
					}
					return [3]float64{}
				},
				func() int {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.CPUCount > 0 {
						return info.CPUCount
					}
					return 1
				},
			)
		})
		theme.MetricView(func() string {
			if info := app.MetricsByMachine.Get()[machineID]; info != nil {
				return fmt.Sprintf("%.2f", info.System.Load1)
			}
			return "0.00"
		}, staticUnit("1 min"), true)
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3), s.PaddingTop(theme.S2)).Children(func() {
			theme.Fact("5 min", func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%.2f", info.System.Load5)
				}
				return "0.00"
			}, nil, s.Color{})
			theme.Fact("15 min", func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%.2f", info.System.Load15)
				}
				return "0.00"
			}, nil, s.Color{})
			theme.Fact("Processes", func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%d", info.System.RunningProcs)
				}
				return "0"
			}, func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("/ %d running", info.System.TotalProcs)
				}
				return ""
			}, s.Color{})
		})
	})
}

func renderThroughputCard(app *state.AppState, hist *historyStore, machineID uuid.UUID, isReceive bool) {
	title := "Transmit"
	lineCol := theme.CAccent
	fillCol := theme.CAccentFill
	if isReceive {
		title = "Receive"
		lineCol = theme.CSeries2
		fillCol = theme.CSeries2Fill
	}
	theme.CardChrome(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S4), s.PaddingBottom(theme.S2), s.Gap(theme.S1)).Children(func() {
			theme.CardHead(title, func() {
				ui.Text(func() string {
					info := app.MetricsByMachine.Get()[machineID]
					var series []float64
					if isReceive {
						series = hist.rxSeries(machineID, info)
					} else {
						series = hist.txSeries(machineID, info)
					}
					var peak float64
					for _, v := range series {
						if v > peak {
							peak = v
						}
					}
					if peak <= 0 {
						return ""
					}
					return "peak " + FormatRate(int64(peak))
				}).Style(theme.FHelp, theme.FTabular)
			})
			theme.MetricView(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					rx, tx, _, _ := AggregateNetwork(info.Network)
					if isReceive {
						v, _ := FormatRateParts(rx)
						return v
					}
					v, _ := FormatRateParts(tx)
					return v
				}
				return "0"
			}, func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					rx, tx, _, _ := AggregateNetwork(info.Network)
					if isReceive {
						_, u := FormatRateParts(rx)
						return u
					}
					_, u := FormatRateParts(tx)
					return u
				}
				return "B/s"
			}, false)
		})
		ui.Spacer()
		theme.Sparkline(func() []float64 {
			info := app.MetricsByMachine.Get()[machineID]
			if isReceive {
				return hist.rxSeries(machineID, info)
			}
			return hist.txSeries(machineID, info)
		}, lineCol, fillCol)
	}, s.Grow(1), s.MinWidth(0), s.MinHeight(156))
}

func renderMonitorProcessorCard(app *state.AppState, hist *historyStore, machineID uuid.UUID, showCores *ui.Signal[bool]) {
	theme.Card(func() {
		theme.CardHead("Processor", func() {
			theme.Segmented(showCores, []theme.Option[bool]{
				{Value: false, Label: "Summary"},
				{Value: true, Label: "Cores"},
			}, false)
		})
		theme.MetricView(func() string {
			if info := app.MetricsByMachine.Get()[machineID]; info != nil {
				return fmt.Sprintf("%.1f", info.Processor.Summary.SumUsed)
			}
			return "0.0"
		}, staticUnit("%"), true)

		ui.Show(func() bool { return !showCores.Get() }, func() {
			theme.SplitBar(func() []theme.Part {
				info := app.MetricsByMachine.Get()[machineID]
				if info == nil {
					return nil
				}
				c := info.Processor.Summary
				idle := max(0, 100-float64(c.SumUsed))
				return []theme.Part{
					{Value: float64(c.SumUser), Color: theme.CAccent},
					{Value: float64(c.SumSystem), Color: theme.CSeries2},
					{Value: float64(c.SumIOWait), Color: theme.CWarning},
					{Value: float64(c.SumNice), Color: theme.CControlBorder},
					{Value: idle, Color: theme.CSurfaceSunken},
				}
			})
			theme.HistoryPills(func() []float64 {
				info := app.MetricsByMachine.Get()[machineID]
				return hist.cpuSeries(machineID, info)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3), s.Wrap(true)).Children(func() {
				theme.Fact("User", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%.1f", info.Processor.Summary.SumUser)
					}
					return "0.0"
				}, staticUnit("%"), theme.CAccent)
				theme.Fact("System", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%.1f", info.Processor.Summary.SumSystem)
					}
					return "0.0"
				}, staticUnit("%"), theme.CSeries2)
				theme.Fact("IO wait", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%.1f", info.Processor.Summary.SumIOWait)
					}
					return "0.0"
				}, staticUnit("%"), theme.CWarning)
				theme.Fact("Nice", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%.1f", info.Processor.Summary.SumNice)
					}
					return "0.0"
				}, staticUnit("%"), theme.CControlBorder)
			})
		}, func() {
			ui.Show(func() bool {
				info := app.MetricsByMachine.Get()[machineID]
				return info != nil && len(info.Processor.Cores) > 0
			}, func() {
				ui.Box().Style(monitorCoreGridStyle).Children(func() {
					ui.For(func() []domain.CorePercentInfo {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return info.Processor.Cores
						}
						return nil
					}, func(c domain.CorePercentInfo) string {
						return c.Name
					}, func(c domain.CorePercentInfo) {
						core := c
						idx := 0
						if info := app.MetricsByMachine.Peek()[machineID]; info != nil {
							for i, item := range info.Processor.Cores {
								if item.Name == core.Name {
									idx = i
									break
								}
							}
						}
						theme.CoreTile(idx, func() float64 { return float64(core.SumUsed) })
					})
				})
			}, func() {
				theme.HelpText("Per-core breakdown unavailable on this probe.", false)
			})
		})
	})
}

func renderMonitorMemoryCard(app *state.AppState, machineID uuid.UUID, showSwap *ui.Signal[bool]) {
	theme.Card(func() {
		theme.CardHead("Memory", func() {
			theme.Segmented(showSwap, []theme.Option[bool]{
				{Value: false, Label: "RAM"},
				{Value: true, Label: "Swap"},
			}, false)
		})

		ui.Show(func() bool { return !showSwap.Get() }, func() {
			theme.MetricView(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%.1f", info.Memory.UsedPercent())
				}
				return "0.0"
			}, staticUnit("%"), true)
			theme.SplitBar(func() []theme.Part {
				info := app.MetricsByMachine.Get()[machineID]
				if info == nil {
					return nil
				}
				return []theme.Part{
					{Value: info.Memory.PhyUsed, Color: theme.CAccent},
					{Value: MemoryCacheKiB(info.Memory), Color: theme.CSeries2},
					{Value: info.Memory.MemFree, Color: theme.CSurfaceSunken},
				}
			})
			ui.DynamicOn(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%.0f:%.0f:%.0f", info.Memory.PhyUsed, MemoryCacheKiB(info.Memory), info.Memory.MemFree)
				}
				return ""
			}, func(_ string) {
				info := app.MetricsByMachine.Peek()[machineID]
				if info == nil {
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S4), s.Wrap(true)).Children(func() {
					theme.Legend("Used", FormatKiB(info.Memory.PhyUsed), theme.CAccent)
					theme.Legend("Cache", FormatKiB(MemoryCacheKiB(info.Memory)), theme.CSeries2)
					theme.Legend("Free", FormatKiB(info.Memory.MemFree), theme.CControlBorder)
				})
			})
		}, func() {
			theme.MetricView(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Memory.SwapTotal > 0 {
					return fmt.Sprintf("%.0f", (info.Memory.SwapUsed/info.Memory.SwapTotal)*100)
				}
				return "0"
			}, staticUnit("%"), true)
			theme.SplitBar(func() []theme.Part {
				info := app.MetricsByMachine.Get()[machineID]
				if info == nil || info.Memory.SwapTotal <= 0 {
					return nil
				}
				free := max(0, info.Memory.SwapTotal-info.Memory.SwapUsed)
				return []theme.Part{
					{Value: info.Memory.SwapUsed, Color: theme.CAccent},
					{Value: free, Color: theme.CSurfaceSunken},
				}
			})
			ui.DynamicOn(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return fmt.Sprintf("%.0f:%.0f", info.Memory.SwapUsed, info.Memory.SwapTotal)
				}
				return ""
			}, func(_ string) {
				info := app.MetricsByMachine.Peek()[machineID]
				if info == nil || info.Memory.SwapTotal <= 0 {
					theme.HelpText("No swap configured.", false)
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S4), s.Wrap(true)).Children(func() {
					theme.Legend("Used", FormatKiB(info.Memory.SwapUsed), theme.CAccent)
					theme.Legend("Free", FormatKiB(max(0, info.Memory.SwapTotal-info.Memory.SwapUsed)), theme.CControlBorder)
				})
			})
		})
	})
}

func renderMonitorDisksCard(app *state.AppState, machineID uuid.UUID) {
	theme.Card(func() {
		theme.CardHead("Disks", nil)
		ui.Show(func() bool {
			info := app.MetricsByMachine.Get()[machineID]
			return info != nil && len(info.FileSystem.Mounts) > 0
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
				ui.For(func() []domain.FileSystemMount {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return info.FileSystem.Mounts
					}
					return nil
				}, func(m domain.FileSystemMount) string {
					return m.MountPoint
				}, func(m domain.FileSystemMount) {
					mount := m
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							ui.Text(mount.MountPoint).Style(theme.FCode, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
							ui.Text(fmt.Sprintf("%.0f%%", mount.Percent)).Style(s.FontSize(theme.FontCode), s.FontWeight(s.Semibold), theme.FTabular, s.TextColor(s.Palette.Text))
							ui.Text(fmt.Sprintf("· %s of %s", mount.Used, mount.Size)).Style(theme.FHelp, theme.FTabular)
						})
						theme.UsageBar(func() float64 { return float64(mount.Percent) / 100 }, theme.CAccent, true, 6)
					})
				})
			})
		}, func() {
			theme.HelpText("No mount data.", false)
		})

		ui.For(func() []domain.DiskIODevice {
			if info := app.MetricsByMachine.Get()[machineID]; info != nil {
				return info.DiskIO.Devices
			}
			return nil
		}, func(d domain.DiskIODevice) string {
			return d.Name
		}, func(d domain.DiskIODevice) {
			renderDiskIOGrid(app, d)
		})
	})
}

func renderMonitorNetworkCard(app *state.AppState, machineID uuid.UUID) {
	theme.Card(func() {
		theme.CardHead("Network", nil)
		ui.Show(func() bool {
			info := app.MetricsByMachine.Get()[machineID]
			return info != nil && len(info.Network.Interfaces) > 0
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
				ui.For(func() []domain.NetworkInterface {
					info := app.MetricsByMachine.Get()[machineID]
					if info == nil {
						return nil
					}
					sorted := append([]domain.NetworkInterface(nil), info.Network.Interfaces...)
					slices.SortFunc(sorted, func(a, b domain.NetworkInterface) int {
						ta := a.RxBytesPerSec + a.TxBytesPerSec
						tb := b.RxBytesPerSec + b.TxBytesPerSec
						if ta > tb {
							return -1
						}
						if ta < tb {
							return 1
						}
						return 0
					})
					return sorted
				}, func(iface domain.NetworkInterface) string {
					return iface.Device
				}, func(iface domain.NetworkInterface) {
					dev := iface
					ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							ui.Text(dev.Device).Style(theme.FCode)
							ui.Text(func() string {
								if info := app.MetricsByMachine.Get()[machineID]; info != nil {
									return info.Addresses[dev.Device]
								}
								return ""
							}).Style(theme.FHelp, s.Font("monospace"))
							ui.Spacer()
							ui.Text(fmt.Sprintf("↓ %s", FormatRate(dev.RxBytesPerSec))).Style(s.FontSize(theme.FontCode), s.FontWeight(s.Semibold), theme.FTabular, s.TextColor(s.Palette.Text))
							ui.Text(fmt.Sprintf("↑ %s", FormatRate(dev.TxBytesPerSec))).Style(theme.FHelp, theme.FTabular)
						})
						theme.SplitBar(func() []theme.Part {
							rx := float64(dev.RxBytesPerSec)
							tx := float64(dev.TxBytesPerSec)
							if rx+tx <= 0 {
								return nil
							}
							return []theme.Part{
								{Value: rx, Color: theme.CSeries2},
								{Value: tx, Color: theme.CAccent},
							}
						})
					})
				})
			})
		}, func() {
			theme.HelpText("No network interface data.", false)
		})
	})
}

func renderMonitorGraphicsCard(app *state.AppState, machineID uuid.UUID) {
	theme.Card(func() {
		theme.CardHead("Graphics", func() {
			ui.Text(func() string {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Graphics != nil && info.Graphics.CUDAVersion != "" {
					return "CUDA " + info.Graphics.CUDAVersion
				}
				return ""
			}).Style(theme.FHelp)
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S4)).Children(func() {
			ui.For(func() []domain.GPUUnit {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Graphics != nil {
					return info.Graphics.Units
				}
				return nil
			}, func(g domain.GPUUnit) string {
				if g.UUID != "" {
					return g.UUID
				}
				return g.Name
			}, func(g domain.GPUUnit) {
				unit := g
				gpuPct := float64(unit.Utilization.GPUUtil)
				vramPct := 0.0
				if unit.Memory.Total > 0 {
					vramPct = float64(unit.Memory.Used/unit.Memory.Total) * 100
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(unit.Name).Style(theme.FBodyStrong)
						if unit.FanSpeed != "" {
							ui.Text("Fan "+unit.FanSpeed).Style(theme.FHelp, theme.FTabular)
						}
					})
					renderLabeledUsageBar("GPU", gpuPct/100, fmt.Sprintf("%.0f%%", gpuPct), theme.CAccent)
					renderLabeledUsageBar("VRAM", vramPct/100, fmt.Sprintf("%.0f/%.0f MiB", unit.Memory.Used, unit.Memory.Total), theme.CSeries2)
				})
			})
		})
	})
}
