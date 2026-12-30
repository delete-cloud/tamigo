package home

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/monitor"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	tabOverview   = "overview"
	tabProcesses  = "processes"
	tabContainers = "containers"
	tabActivity   = "activity"

	procSortCPU = "cpu"
	procSortMem = "mem"
	procSortCmd = "cmd"
)

var (
	inspectorSlideAnim = ui.Animate(&ui.Transition{
		Animation: theme.DetailAnimation(220 * time.Millisecond),
		Opacity:   true,
		Pose:      true,
	})
	confirmBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.S3),
		s.Gap(theme.S2),
		s.Background(theme.CDangerFill),
		s.Radius(theme.RadiusBox),
	)
	procRowHoverStyle = s.Hover(s.Background(theme.CRowHover))
)

type inspectorState struct {
	target            domain.Machine
	tab               *ui.Signal[string]
	virtualExpanded   *ui.Signal[bool]
	procSort          *ui.Signal[string]
	processes         *ui.Signal[[]domain.ProcessInfo]
	processesLoading  *ui.Signal[bool]
	processesErr      *ui.Signal[string]
	confirmKillPID    *ui.Signal[int]
	confirmKillSignal *ui.Signal[string]
	containers        *ui.Signal[[]domain.ContainerInfo]
	containerRuntime  *ui.Signal[string]
	containersLoading *ui.Signal[bool]
	containersErr     *ui.Signal[string]
	containerLogs     *ui.Signal[string]
	containerLogsName *ui.Signal[string]

	selectionSeq atomic.Uint64
	fetchMu      sync.Mutex
	fetchCancel  context.CancelFunc
}

func newInspectorState() *inspectorState {
	return &inspectorState{
		tab:               ui.NewSignal(tabOverview),
		virtualExpanded:   ui.NewSignal(false),
		procSort:          ui.NewSignal(procSortCPU),
		processes:         ui.NewSignalFunc([]domain.ProcessInfo{}, nil),
		processesLoading:  ui.NewSignal(false),
		processesErr:      ui.NewSignal(""),
		confirmKillPID:    ui.NewSignal(0),
		confirmKillSignal: ui.NewSignal("TERM"),
		containers:        ui.NewSignalFunc([]domain.ContainerInfo{}, nil),
		containerRuntime:  ui.NewSignal(""),
		containersLoading: ui.NewSignal(false),
		containersErr:     ui.NewSignal(""),
		containerLogs:     ui.NewSignal(""),
		containerLogsName: ui.NewSignal(""),
	}
}

func (is *inspectorState) startFetchContext(timeout time.Duration) (uint64, context.Context, context.CancelFunc) {
	seq := is.selectionSeq.Load()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	is.fetchMu.Lock()
	prev := is.fetchCancel
	is.fetchCancel = cancel
	is.fetchMu.Unlock()
	if prev != nil {
		prev()
	}
	return seq, ctx, cancel
}

func (is *inspectorState) dispose() {
	is.selectionSeq.Add(1)
	is.fetchMu.Lock()
	cancel := is.fetchCancel
	is.fetchCancel = nil
	is.fetchMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func inspectorDesktopWidth(pageWidth float32) float32 {
	if pageWidth <= 0 {
		return theme.InspectorWidth
	}
	pageW := float32(math.Round(float64(pageWidth)))
	if pageW < 600 {
		pageW = 600
	}
	avail := pageW - theme.StatusCardMinWidth - theme.S4*2
	if avail < 300 {
		avail = 300
	}
	if avail > theme.InspectorWidth {
		return theme.InspectorWidth
	}
	return avail
}

func renderInspector(app *state.AppState, hist *historyStore, clock *telemetryClock, machineID uuid.UUID, compact bool, pageWidthFn func() float32) {
	// The selected UUID can survive a redirect. Rebuild the entire inspector
	// (including pending native confirmations) for each saved configuration.
	// Local banner and last-connection updates must not reset the active tab.
	target := ui.NewMemoFunc(func() *domain.Machine {
		for _, m := range app.Machines.Get() {
			if m.ID == machineID {
				snapshot := m.SyncContent()
				return &snapshot
			}
		}
		return nil
	}, func(a, b *domain.Machine) bool { return reflect.DeepEqual(a, b) })
	ui.DynamicOn(target.Get, func(m *domain.Machine) {
		if m != nil {
			renderInspectorTarget(app, hist, clock, *m, compact, pageWidthFn)
		}
	})
}

func renderInspectorTarget(app *state.AppState, hist *historyStore, clock *telemetryClock, target domain.Machine, compact bool, pageWidthFn func() float32) {
	machineID := target.ID
	is := newInspectorState()
	is.target = target
	ui.OnCleanup(is.dispose)
	closeInspector := func() {
		is.confirmKillPID.Set(0)
		app.SelectMachine(nil)
	}

	refreshMetrics := func() {
		uiCtx := ui.Current()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, err := app.RefreshMetrics(ctx, machineID, domain.MonitorScopeFull); err != nil {
				uiCtx.Post(func() {
					app.ShowToast(app.TfPeek(i18n.KeyInspectorMetricsFailed, err.Error()), theme.ToneDanger)
				})
				return
			}
			uiCtx.Post(func() {
				app.ShowToast(app.TPeek(i18n.KeyInspectorMetricsUpdated), theme.ToneOK)
			})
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

	// Lazily load processes or containers on first visit to those tabs.
	ui.Effect(func() {
		tab := is.tab.Get()
		if tab == tabProcesses && len(is.processes.Peek()) == 0 && !is.processesLoading.Peek() {
			refreshProcesses(app, is)
		} else if tab == tabContainers && len(is.containers.Peek()) == 0 && !is.containersLoading.Peek() {
			refreshContainers(app, is)
		}
	})

	outerAttrs := []s.Attr{
		s.Height(s.Fill),
		s.MinHeight(0),
		s.Shrink(0),
	}
	if compact {
		outerAttrs = append(outerAttrs, s.Width(s.Fill))
	} else {
		outerAttrs = append(outerAttrs,
			s.Width(func() s.Length {
				pw := float32(0)
				if pageWidthFn != nil {
					pw = pageWidthFn()
				}
				if pw <= 0 {
					pw = ui.Current().Size().Get().Width
				}
				return s.Length(inspectorDesktopWidth(pw))
			}),
			s.PaddingRight(theme.S3),
			s.PaddingBottom(theme.S4),
			inspectorSlideAnim,
			s.Enter(s.Opacity(0.6), s.X(22)),
			s.Exit(s.Opacity(0), s.X(22)),
		)
	}

	innerAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinHeight(0),
	}
	if compact {
		innerAttrs = append(innerAttrs, s.Background(s.Palette.Background))
	} else {
		innerAttrs = append(innerAttrs,
			s.Background(s.Palette.Surface.Alpha(0.60)),
			s.Radius(theme.RadiusCard),
			s.Overflow(s.Clip),
		)
	}

	ui.Box().Style(outerAttrs...).Children(func() {
		ui.Column().Style(innerAttrs...).Children(func() {
			if compact {
				inspectorMobileHeader(app, machineID, findMachine, closeInspector, refreshMetrics)
			} else {
				inspectorDesktopHeader(app, machineID, findMachine, closeInspector, refreshMetrics)
			}

			// 4-tab Segmented switcher: Overview | Processes | Containers | Activity.
			ui.Box().Style(
				s.Width(s.Fill),
				s.PaddingX(theme.S4),
				s.PaddingTop(theme.S2),
				s.PaddingBottom(theme.S3),
			).Children(func() {
				ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
					theme.Segmented(is.tab, []theme.Option[string]{
						{Value: tabOverview, Label: app.TLoc(loc, i18n.KeyInspectorOverview)},
						{Value: tabProcesses, Label: app.TLoc(loc, i18n.KeyInspectorProcesses)},
						{Value: tabContainers, Label: app.TLoc(loc, i18n.KeyInspectorContainers)},
						{Value: tabActivity, Label: app.TLoc(loc, i18n.KeyInspectorActivity)},
					}, true)
				})
			})

			// Scrollable tab body.
			type tabLocaleKey struct {
				tab string
				loc i18n.Locale
			}
			tabLoc := ui.NewMemo(func() tabLocaleKey {
				return tabLocaleKey{tab: is.tab.Get(), loc: app.Locale.Get()}
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.PaddingX(theme.S4),
					s.PaddingBottom(theme.S4),
					s.Gap(theme.S3),
					theme.RevealMotion(is.tab.Get),
				).Children(func() {
					ui.DynamicOn(tabLoc.Get, func(k tabLocaleKey) {
						switch k.tab {
						case tabProcesses:
							renderProcessesTab(app, is, machineID, k.loc)
						case tabContainers:
							renderContainersTab(app, is, machineID, k.loc)
						case tabActivity:
							renderActivityTab(app, machineID)
						default:
							renderOverviewTab(app, is, hist, clock, machineID, k.loc)
						}
					})
				})
			})
		})
	})
}

// inspectorDesktopHeader renders flag + uppercased server name + action icons + Close.
func inspectorDesktopHeader(app *state.AppState, machineID uuid.UUID, findMachine func() (domain.Machine, bool), closeInspector, refreshMetrics func()) {
	ui.Row().Style(
		s.Width(s.Fill),
		s.PaddingX(theme.S4),
		s.PaddingTop(theme.S3),
		s.Align(s.Center),
		s.Gap(theme.S2),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(func() string {
				if m, ok := findMachine(); ok {
					return CountryFlag(MachineBaseName(m))
				}
				return ""
			}).Style(s.FontSize(15), s.Shrink(0), s.SingleLine(true))
			ui.Text(func() string {
				if m, ok := findMachine(); ok {
					return strings.ToUpper(MachineBaseName(m))
				}
				return machineID.String()
			}).Style(
				s.FontSize(theme.FontBody),
				s.FontWeight(s.Bold),
				s.LetterSpacing(0.3),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
			theme.IconButton(theme.IconActivity, app.TPeek(i18n.KeyHomeOpenMonitor), theme.ButtonGhost, theme.ButtonSmall, func() {
				app.OpenMonitorForMachine(machineID)
			})
			termBtn := theme.IconButton(theme.IconSquareTerminal, app.TPeek(i18n.KeyHomeOpenTerminal), theme.ButtonGhost, theme.ButtonSmall, func() {
				app.OpenTerminalForMachine(machineID)
			})
			termBtn.Style(s.TextColor(theme.CAccent))
			theme.IconButton(theme.IconFolder, app.TPeek(i18n.KeyHomeOpenFiles), theme.ButtonGhost, theme.ButtonSmall, func() {
				app.OpenSFTPForMachine(machineID)
			})
			theme.IconButton(theme.IconRefreshCW, app.TPeek(i18n.KeyCommonRefresh), theme.ButtonGhost, theme.ButtonSmall, refreshMetrics)
			theme.IconButton(theme.IconX, app.TPeek(i18n.KeyCommonClose), theme.ButtonGhost, theme.ButtonSmall, closeInspector)
		})
	})
}

// inspectorMobileHeader renders the page header of a server's details on a
// phone, and under it what can be done with the server, named and thumb-sized.
func inspectorMobileHeader(app *state.AppState, machineID uuid.UUID, findMachine func() (domain.Machine, bool), back, refreshMetrics func()) {
	theme.Toolbar(theme.ToolbarSpec{Compact: &theme.CompactBar{
		Title: func() string {
			if m, ok := findMachine(); ok {
				return MachineDisplayTitle(m)
			}
			return ""
		},
		Back: &theme.BackNav{Label: func() string { return app.T(i18n.KeyCommonBack) }, Go: back},
	}})
	action := func(icon theme.IconName, label i18n.Key, primary bool, onClick func()) {
		bg, fg := theme.CFill7, s.Palette.Text
		if primary {
			bg, fg = theme.CAccentSolid, theme.COnAccent
		}
		ui.ButtonBase().Style(
			s.Grow(1),
			s.Width(0),
			s.MinWidth(0),
			s.Height(56),
			s.Direction(s.Vertical),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Gap(3),
			s.Radius(theme.RadiusCard),
			s.Background(bg),
			s.BorderWidth(0),
			s.TextColor(fg),
			theme.PressMotion, s.Pressed(s.Opacity(0.7)),
			// Sideways, the label goes beside the icon to save height.
			s.When(theme.ShortWindow, s.Direction(s.Horizontal), s.Height(theme.TouchTarget), s.Gap(6)),
		).OnClick(onClick).Children(func() {
			theme.Icon(icon, 20, fg)
			ui.Text(func() string { return app.T(label) }).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(true), s.MaxWidth(s.Fill))
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.PaddingX(theme.S4), s.PaddingBottom(theme.S1), s.Gap(theme.S2)).Children(func() {
		action(theme.IconSquareTerminal, i18n.KeyNavTerminal, true, func() { app.OpenTerminalForMachine(machineID) })
		action(theme.IconFolder, i18n.KeyNavFiles, false, func() { app.OpenSFTPForMachine(machineID) })
		action(theme.IconActivity, i18n.KeyNavMonitor, false, func() { app.OpenMonitorForMachine(machineID) })
		action(theme.IconRefreshCW, i18n.KeyCommonRefresh, false, refreshMetrics)
	})
}

// renderProcessRowMobile renders a process on two lines; tapping it offers
// what can be done with it.
func renderProcessRowMobile(proc domain.ProcessInfo, menu func(m *ui.Menu)) {
	ui.ButtonBase().Label(fmt.Sprintf("%s, PID %d", proc.Command, proc.PID)).Style(
		s.Width(s.Fill),
		s.MinHeight(48),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		theme.PressMotion, s.Pressed(s.Background(theme.CFill7)),
	).Menu(theme.MotionMenu(menu)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(1)).Children(func() {
			ui.Text(proc.Command).Style(theme.FCode, s.SingleLine(true), s.MaxWidth(s.Fill))
			ui.Text(fmt.Sprintf("PID %d", proc.PID)).Style(theme.FHelp, theme.FTabular, s.SingleLine(true))
		})
		num := func(text string) {
			ui.Text(text).Style(s.FontSize(14), theme.FTabular, s.TextColor(s.Palette.Text), s.SingleLine(true), s.Width(processNumWidth), s.TextAlign(s.End), s.Shrink(0))
		}
		num(fmt.Sprintf("%.1f", proc.CPU))
		num(FormatKiB(float64(proc.RSSKiB)))
	})
}

// processNumWidth is the width of the CPU and memory columns on phones.
const processNumWidth = 72

func renderOverviewTab(app *state.AppState, is *inspectorState, hist *historyStore, clock *telemetryClock, machineID uuid.UUID, loc i18n.Locale) {
	if pins := app.MenuBarPins(); pins != nil {
		theme.ButtonWith(func() string {
			if slices.Contains(pins.IDs(), machineID) {
				if loc == i18n.LocaleZHCN {
					return "从菜单栏移除"
				}
				return "Remove from Menu Bar"
			}
			if loc == i18n.LocaleZHCN {
				return "在菜单栏监控"
			}
			return "Monitor in Menu Bar"
		}, theme.IconMonitor, theme.ButtonGhost, theme.ButtonSmall, func() {
			pins.Set(machineID, !slices.Contains(pins.IDs(), machineID))
		})
	}

	hasMetrics := ui.NewMemo(func() bool {
		return app.MetricsByMachine.Get()[machineID] != nil
	})

	ui.Show(hasMetrics, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
			// OS release + hostname + uptime line (11pt secondary + 13pt OSLogo).
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(5), s.Wrap(true)).Children(func() {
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
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						if info.System.ReleaseName != "" {
							return info.System.ReleaseName
						}
					}
					return "Linux"
				}).Style(theme.FHelp)
				ui.Show(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.System.Hostname != ""
				}, func() {
					ui.Text("·").Style(theme.FHelp)
					ui.Text(func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return info.System.Hostname
						}
						return ""
					}).Style(theme.FHelp)
				})
				ui.Show(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.System.UptimeSec > 0
				}, func() {
					ui.Text(func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return "· " + FormatUptime(info.System.UptimeSec)
						}
						return ""
					}).Style(theme.FHelp)
				})
			})

			// 1. CPU Box (30pt big %, 4 facts Sys/User/IO wait/Nice, HistoryPills, Cores/Idle/Uptime + LoadRings).
			theme.Box(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.S2)).Children(func() {
					ui.Row().Style(s.Width(84), s.Shrink(0), s.Align(s.Baseline), s.Gap(2)).Children(func() {
						ui.Text(func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return fmt.Sprintf("%.0f", info.Processor.Summary.SumUsed)
							}
							return "0"
						}).Style(
							s.FontSize(30),
							s.FontWeight(s.Semibold),
							theme.FTabular,
							s.TextColor(s.Palette.Text),
							s.SingleLine(true),
						)
						ui.Text("%").Style(s.FontSize(theme.FontCode), s.TextColor(s.Palette.TextMuted))
					})
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorSys), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return fmt.Sprintf("%.0f", info.Processor.Summary.SumSystem)
						}
						return "0"
					}, staticUnit("%"), theme.CDanger)
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorUser), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return fmt.Sprintf("%.0f", info.Processor.Summary.SumUser)
						}
						return "0"
					}, staticUnit("%"), theme.CSuccess)
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorIOWait), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return fmt.Sprintf("%.0f", info.Processor.Summary.SumIOWait)
						}
						return "0"
					}, staticUnit("%"), theme.CPurple)
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorNice), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return fmt.Sprintf("%.0f", info.Processor.Summary.SumNice)
						}
						return "0"
					}, staticUnit("%"), theme.CYellow)
				})

				theme.HistoryPills(func() []float64 {
					info := app.MetricsByMachine.Get()[machineID]
					return hist.cpuSeries(machineID, info)
				})

				ui.Row().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(theme.S2)).Children(func() {
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorCores), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.CPUCount > 0 {
							return fmt.Sprintf("%d", info.CPUCount)
						}
						return "—"
					}, nil, s.Color{})
					theme.Fact(app.TLoc(loc, i18n.KeyInspectorIdle), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							idle := max(0, 100-float64(info.Processor.Summary.SumUsed))
							return fmt.Sprintf("%.0f", idle)
						}
						return "0"
					}, staticUnit("%"), s.Color{})
					theme.Fact(app.TLoc(loc, i18n.KeyMonitorUptime), func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return FormatDuration(info.System.UptimeSec)
						}
						return "—"
					}, nil, s.Color{})
					ui.Column().Style(s.Align(s.End), s.Gap(2), s.Shrink(0)).Children(func() {
						ui.Text(app.TLoc(loc, i18n.KeyInspectorLoad)).Style(
							s.FontSize(theme.FontAxis),
							s.FontWeight(s.Medium),
							s.LetterSpacing(0.4),
							s.TextColor(s.Palette.TextMuted),
						)
						renderLoadRings(app, machineID)
					})
				})
			})

			// 2. Memory Box (Free / Used / Cache + RingGauge; Swap + 120pt UsageBar).
			theme.Box(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					memoryFact := func(label string, get func(domain.MemoryInfo) float64, dot s.Color) {
						value, unit := metricParts(func() (string, string) {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return FormatKiBParts(get(info.Memory))
							}
							return "0", "B"
						})
						theme.Fact(label, value, unit, dot)
					}
					memoryFact(app.TLoc(loc, i18n.KeyInspectorFree), func(m domain.MemoryInfo) float64 { return m.MemFree }, s.Color{})
					memoryFact(app.TLoc(loc, i18n.KeyInspectorUsed), func(m domain.MemoryInfo) float64 { return m.PhyUsed }, theme.CSuccess)
					memoryFact(app.TLoc(loc, i18n.KeyInspectorCache), MemoryCacheKiB, theme.CInkTertiary)
					theme.RingGauge(
						func() float64 {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return info.Memory.UsedPercent() / 100
							}
							return 0
						},
						func() float64 {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return MemoryCacheFraction(info.Memory)
							}
							return 0
						},
						nil,
					)
				})

				hasSwap := ui.NewMemo(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.Memory.SwapTotal > 0
				})
				ui.Show(hasSwap, func() {
					theme.Hairline(false)
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
						value, unit := metricParts(func() (string, string) {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								v, u := FormatKiBParts(info.Memory.SwapUsed)
								return v, u + " of " + FormatKiB(info.Memory.SwapTotal)
							}
							return "0", ""
						})
						theme.Fact(app.TLoc(loc, i18n.KeyInspectorSwap), value, unit, s.Color{})
						ui.Box().Style(s.Width(120), s.Shrink(0)).Children(func() {
							theme.UsageBar(func() float64 {
								if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Memory.SwapTotal > 0 {
									return info.Memory.SwapUsed / info.Memory.SwapTotal
								}
								return 0
							}, theme.CSuccess, true, 6)
						})
					})
				})
			})

			// 3. Network Box (↑/s, ↓/s, totals + ShareRing, Sparkline, TCP row, per-interface rows, Virtual Interfaces disclosure).
			theme.Box(func() {
				renderTrafficRow(
					func() (int64, int64, int64, int64) {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return AggregateNetwork(info.Network)
						}
						return 0, 0, 0, 0
					},
				)

				// Subtle receive throughput sparkline.
				theme.Sparkline(func() []float64 {
					info := app.MetricsByMachine.Get()[machineID]
					return hist.rxSeries(machineID, info)
				}, theme.CSeries2, theme.CSeries2Fill)

				// TCP counters row.
				hasTCP := ui.NewMemo(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.TCP.OutSegments > 0
				})
				ui.Show(hasTCP, func() {
					theme.Hairline(false)
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
						theme.Fact(app.TLoc(loc, i18n.KeyInspectorRetrans), func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return fmt.Sprintf("%.1f", info.TCP.RetransmitPercent())
							}
							return "0.0"
						}, staticUnit("%"), s.Color{})
						theme.Fact(app.TLoc(loc, i18n.KeyInspectorActive), func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return FormatCompactCount(info.TCP.ActiveOpens)
							}
							return "0"
						}, nil, s.Color{})
						theme.Fact(app.TLoc(loc, i18n.KeyInspectorPassive), func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return FormatCompactCount(info.TCP.PassiveOpens)
							}
							return "0"
						}, nil, s.Color{})
						theme.Fact(app.TLoc(loc, i18n.KeyInspectorFails), func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								return FormatCompactCount(info.TCP.AttemptFails)
							}
							return "0"
						}, nil, s.Color{})
					})
				})

				// Physical interfaces with IPv4 addresses.
				ui.For(func() []domain.NetworkInterface {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						phys, _ := SplitInterfaces(info.Network)
						return phys
					}
					return nil
				}, func(iface domain.NetworkInterface) string {
					return iface.Device
				}, func(iface domain.NetworkInterface) {
					dev := iface
					theme.Hairline(false)
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							ic := theme.IconNetwork
							if strings.HasPrefix(strings.ToLower(dev.Device), "w") {
								ic = theme.IconWifi
							}
							theme.Icon(ic, 11, theme.CSuccess)
							ui.Text(dev.Device).Style(theme.FCode)
							ui.Spacer()
							ui.Text(func() string {
								if info := app.MetricsByMachine.Get()[machineID]; info != nil {
									return info.Addresses[dev.Device]
								}
								return ""
							}).Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
						})
						renderTrafficRow(func() (int64, int64, int64, int64) {
							return dev.RxBytesPerSec, dev.TxBytesPerSec, dev.RxBytesTotal, dev.TxBytesTotal
						})
					})
				})

				// Virtual interfaces collapsible disclosure.
				hasVirtual := ui.NewMemo(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					if info == nil {
						return false
					}
					_, virt := SplitInterfaces(info.Network)
					return len(virt) > 0
				})
				ui.Show(hasVirtual, func() {
					theme.Hairline(false)
					ui.ButtonBase().Style(
						s.Width(s.Fill),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(6),
						s.Cursor(s.CursorPointer),
					).OnClick(func() {
						is.virtualExpanded.Set(!is.virtualExpanded.Peek())
					}).Children(func() {
						ui.DynamicOn(is.virtualExpanded.Get, func(open bool) {
							ic := theme.IconChevronRight
							if open {
								ic = theme.IconChevronDown
							}
							theme.Icon(ic, 12, s.Palette.TextMuted)
						})
						theme.CapsLabel(app.TLoc(loc, i18n.KeyInspectorVirtualIfaces), s.Palette.TextMuted)
						ui.Spacer()
						ui.Text(func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil {
								_, virt := SplitInterfaces(info.Network)
								return fmt.Sprintf("%d", len(virt))
							}
							return "0"
						}).Style(theme.FHelp, theme.FTabular)
					})
					ui.Show(is.virtualExpanded, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.For(func() []domain.NetworkInterface {
								if info := app.MetricsByMachine.Get()[machineID]; info != nil {
									_, virt := SplitInterfaces(info.Network)
									return virt
								}
								return nil
							}, func(iface domain.NetworkInterface) string {
								return iface.Device
							}, func(iface domain.NetworkInterface) {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
									ui.Text(iface.Device).Style(theme.FCode)
									ui.Text(fmt.Sprintf("↑ %s  ↓ %s", FormatRate(iface.TxBytesPerSec), FormatRate(iface.RxBytesPerSec))).
										Style(theme.FHelp, theme.FTabular)
								})
							})
						})
					})
				})
			})

			// 4. Mount Boxes (one Box per mount: mountPoint 14pt bold mono, FillPill, inline Disk I/O grid).
			ui.For(func() []domain.FileSystemMount {
				if info := app.MetricsByMachine.Get()[machineID]; info != nil {
					return info.FileSystem.Mounts
				}
				return nil
			}, func(m domain.FileSystemMount) string {
				return m.MountPoint
			}, func(m domain.FileSystemMount) {
				mount := m
				theme.Box(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
						ui.Text(mount.MountPoint).Style(
							s.FontSize(14),
							s.FontWeight(s.Bold),
							s.Font("monospace"),
							s.TextColor(s.Palette.Text),
						)
						ui.Spacer()
						ui.Column().Style(s.Align(s.End), s.Gap(2)).Children(func() {
							ui.Text(fmt.Sprintf("%s / %s", mount.Used, mount.Size)).Style(
								s.FontSize(theme.FontBody),
								s.FontWeight(s.Bold),
								theme.FTabular,
								s.TextColor(s.Palette.Text),
							)
							freeText := mount.Free
							if freeText == "" {
								freeText = "—"
							}
							ui.Text(app.TfLoc(loc, i18n.KeyInspectorMountUsedFree, mount.Percent, freeText)).Style(
								s.FontSize(theme.FontAxis),
								s.TextColor(s.Palette.TextMuted),
							)
						})
						theme.FillPill(func() float64 { return float64(mount.Percent) / 100 })
					})

					// Inline Disk I/O table on root mount when a single block device is present.
					ui.Show(func() bool {
						info := app.MetricsByMachine.Get()[machineID]
						return mount.MountPoint == "/" && info != nil && len(info.DiskIO.Devices) == 1
					}, func() {
						ui.DynamicOn(func() string {
							if info := app.MetricsByMachine.Get()[machineID]; info != nil && len(info.DiskIO.Devices) == 1 {
								d := info.DiskIO.Devices[0]
								return fmt.Sprintf("%s:%d:%d", d.Name, d.ReadBytesPerSec, d.WriteBytesPerSec)
							}
							return ""
						}, func(_ string) {
							info := app.MetricsByMachine.Peek()[machineID]
							if info == nil || len(info.DiskIO.Devices) != 1 {
								return
							}
							renderDiskIOGrid(app, info.DiskIO.Devices[0])
						})
					})
				})
			})

			// Additional Disk I/O Box when there are multiple block devices (or no "/" mount).
			hasExtraDiskIO := ui.NewMemo(func() bool {
				info := app.MetricsByMachine.Get()[machineID]
				if info == nil || len(info.DiskIO.Devices) == 0 {
					return false
				}
				if len(info.DiskIO.Devices) > 1 {
					return true
				}
				for _, m := range info.FileSystem.Mounts {
					if m.MountPoint == "/" {
						return false
					}
				}
				return true
			})
			ui.Show(hasExtraDiskIO, func() {
				theme.Box(func() {
					theme.CapsLabel(app.TLoc(loc, i18n.KeyInspectorDiskIO), s.Palette.TextMuted)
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
			})

			// 5. GPU Box (every GPU: use, VRAM, temperature, trend) and
			// 6. Workloads Box (shown when the host reports workloads, or
			// as a one-line hint on how to when it has GPUs).
			hasGPU := ui.NewMemo(func() bool {
				return gpuCount(app.MetricsByMachine.Get()[machineID]) > 0
			})
			ui.Show(hasGPU, func() {
				theme.Box(func() {
					renderGPUDetail(app, clock, hist, machineID, loc, true)
				})
			})
			showWorkloads := ui.NewMemo(func() bool {
				info := app.MetricsByMachine.Get()[machineID]
				return info != nil && (len(info.Workloads) > 0 || gpuCount(info) > 0)
			})
			ui.Show(showWorkloads, func() {
				theme.Box(func() {
					renderWorkloadsDetail(app, clock, machineID, loc, true)
				})
			})
		})
	}, func() {
		theme.EmptyStateIcon(
			theme.IconActivity,
			app.TLoc(loc, i18n.KeyInspectorNoTelemetry),
			app.TLoc(loc, i18n.KeyInspectorNoTelemetryDesc),
			"",
			nil,
		)
	})
}

// Value and unit are tracked independently. Read the current sample in
// each callback so a unit change does not require remounting the view.
func metricParts(read func() (string, string)) (value, unit func() string) {
	return func() string { v, _ := read(); return v },
		func() string { _, u := read(); return u }
}

func renderTrafficRow(read func() (rxRate, txRate, rxTotal, txTotal int64)) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
		txValue, txUnit := metricParts(func() (string, string) {
			_, tx, _, _ := read()
			return FormatRateParts(tx)
		})
		theme.Fact("↑/s", txValue, txUnit, s.Color{})
		rxValue, rxUnit := metricParts(func() (string, string) {
			rx, _, _, _ := read()
			return FormatRateParts(rx)
		})
		theme.Fact("↓/s", rxValue, rxUnit, s.Color{})
		txTotal := func() float64 {
			_, _, _, tx := read()
			return float64(tx)
		}
		rxTotal := func() float64 {
			_, _, rx, _ := read()
			return float64(rx)
		}
		ui.Column().Style(s.Grow(1), s.Align(s.End), s.Gap(2)).Children(func() {
			renderTotalPillLine("↑", txTotal, theme.COrange)
			renderTotalPillLine("↓", rxTotal, theme.CSuccess)
		})
		theme.ShareRing(txTotal, rxTotal)
	})
}

func renderTotalPillLine(arrow string, bytesFn func() float64, barColor s.Color) {
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
		ui.Text(arrow).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
		value, unit := metricParts(func() (string, string) { return FormatBytesParts(bytesFn()) })
		ui.Text(value).Style(s.FontSize(theme.FontBody), s.FontWeight(s.Bold), theme.FTabular, s.TextColor(s.Palette.Text))
		ui.Text(unit).Style(s.FontSize(theme.FontAxis), s.TextColor(s.Palette.TextMuted))
		ui.Box().Style(s.Size(3, 9), s.Shrink(0), s.Radius(1.5), s.Background(barColor))
	})
}

func renderDiskIOGrid(app *state.AppState, dev domain.DiskIODevice) {
	theme.Hairline(false)
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(dev.Name).Style(s.FontSize(theme.FontCaption), s.Font("monospace"), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.Grow(1))
			ui.Text(func() string { return app.T(i18n.KeyInspectorIOSpeed) }).Style(ioHeaderStyle, s.Width(68))
			ui.Text(func() string { return app.T(i18n.KeyInspectorIOTotal) }).Style(ioHeaderStyle, s.Width(62))
			ui.Text("IOPS").Style(ioHeaderStyle, s.Width(42))
			ui.Text(func() string { return app.T(i18n.KeyInspectorIOWaitCol) }).Style(ioHeaderStyle, s.Width(52))
		})
		renderIORow("R", dev.ReadBytesPerSec, dev.ReadBytesTotal, dev.ReadOpsPerSec, dev.ReadWaitMs)
		renderIORow("W", dev.WriteBytesPerSec, dev.WriteBytesTotal, dev.WriteOpsPerSec, dev.WriteWaitMs)
	})
}

var ioHeaderStyle = s.Of(
	s.FontSize(theme.FontAxis),
	s.FontWeight(s.Medium),
	s.LetterSpacing(0.4),
	s.TextColor(s.Palette.TextMuted),
	s.TextAlign(s.End),
	s.Shrink(0),
)

func renderIORow(label string, rate, total, ops int64, waitMs float64) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
		ui.Text(label).Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.Grow(1))
		ui.Text(FormatRate(rate)).Style(s.FontSize(theme.FontCode), theme.FTabular, s.TextColor(s.Palette.Text), s.TextAlign(s.End), s.Width(68), s.Shrink(0))
		ui.Text(FormatBytes(float64(total))).Style(s.FontSize(theme.FontCode), s.FontWeight(s.Semibold), theme.FTabular, s.TextColor(s.Palette.Text), s.TextAlign(s.End), s.Width(62), s.Shrink(0))
		ui.Text(fmt.Sprintf("%d", ops)).Style(s.FontSize(theme.FontCode), s.FontWeight(s.Semibold), theme.FTabular, s.TextColor(s.Palette.Text), s.TextAlign(s.End), s.Width(42), s.Shrink(0))
		ui.Text(fmt.Sprintf("%.1f ms", waitMs)).Style(s.FontSize(theme.FontCode), theme.FTabular, s.TextColor(s.Palette.TextMuted), s.TextAlign(s.End), s.Width(52), s.Shrink(0))
	})
}

func staticUnit(u string) func() string {
	return func() string { return u }
}

func renderProcessesTab(app *state.AppState, is *inspectorState, machineID uuid.UUID, loc i18n.Locale) {
	sortedProcs := func() []domain.ProcessInfo {
		list := append([]domain.ProcessInfo(nil), is.processes.Get()...)
		switch is.procSort.Get() {
		case procSortMem:
			slices.SortFunc(list, func(a, b domain.ProcessInfo) int {
				if a.RSSKiB > b.RSSKiB {
					return -1
				}
				if a.RSSKiB < b.RSSKiB {
					return 1
				}
				return a.PID - b.PID
			})
		case procSortCmd:
			slices.SortFunc(list, func(a, b domain.ProcessInfo) int {
				return strings.Compare(strings.ToLower(a.Command), strings.ToLower(b.Command))
			})
		default:
			slices.SortFunc(list, func(a, b domain.ProcessInfo) int {
				if a.CPU > b.CPU {
					return -1
				}
				if a.CPU < b.CPU {
					return 1
				}
				return a.PID - b.PID
			})
		}
		return list
	}

	// On phones the banner would be off-screen above a long list, so the
	// same question is asked in a dialog that names the process.
	compact := theme.IsCompactSize(ui.Current().Size().Peek())
	killConfirm := ui.NewSignal[*theme.Confirm](nil)
	requestKill := func(proc domain.ProcessInfo, sig string) {
		if !compact {
			is.confirmKillSignal.Set(sig)
			is.confirmKillPID.Set(proc.PID)
			return
		}
		killConfirm.Set(&theme.Confirm{
			Title:     app.TfLoc(loc, i18n.KeyInspectorConfirmKillPrompt, sig, proc.PID),
			Message:   proc.Command,
			Cancel:    app.TLoc(loc, i18n.KeyCommonCancel),
			Action:    app.TLoc(loc, i18n.KeyInspectorConfirmKill),
			OnConfirm: func() { executeKillProcess(app, is, machineID, proc.PID, sig) },
		})
	}
	theme.ConfirmDialog(killConfirm)

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		// Top bar: count + Refresh button.
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if is.processesLoading.Get() {
					return app.TLoc(loc, i18n.KeyInspectorLoadingProcesses)
				}
				return app.TfLoc(loc, i18n.KeyInspectorTopProcesses, len(is.processes.Get()))
			}).Style(theme.FBodyStrong)
			theme.IconButton(theme.IconRefreshCW, app.TLoc(loc, i18n.KeyInspectorRefreshProcesses), theme.ButtonGhost, theme.ButtonSmall, func() {
				refreshProcesses(app, is)
			})
		})

		ui.Show(func() bool { return is.processesErr.Get() != "" }, func() {
			theme.Tag(is.processesErr.Get, theme.IconTriangleAlert, theme.TagDanger)
		})

		// Inline destructive confirmation banner before sending SIGTERM/SIGKILL.
		ui.Show(func() bool { return is.confirmKillPID.Get() > 0 }, func() {
			ui.Column().Style(confirmBannerStyle).Children(func() {
				ui.Text(func() string {
					return app.TfLoc(loc, i18n.KeyInspectorConfirmKillPrompt, is.confirmKillSignal.Get(), is.confirmKillPID.Get())
				}).Style(theme.FBodyStrong, s.TextColor(theme.CDanger))
				ui.Row().Style(s.Gap(theme.S2)).Children(func() {
					theme.SmallButton(app.TLoc(loc, i18n.KeyInspectorConfirmKill), theme.ButtonDanger, func() {
						pid := is.confirmKillPID.Peek()
						sig := is.confirmKillSignal.Peek()
						is.confirmKillPID.Set(0)
						executeKillProcess(app, is, machineID, pid, sig)
					})
					theme.SmallButton(app.TLoc(loc, i18n.KeyCommonCancel), theme.ButtonSecondary, func() {
						is.confirmKillPID.Set(0)
					})
				})
			})
		})

		hasProcs := ui.NewMemo(func() bool { return len(is.processes.Get()) > 0 })
		ui.Show(hasProcs, func() {
			theme.Box(func() {
				// Sortable header row: PID/Process | CPU% (60) | Mem (64).
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					renderProcHeader(app.TLoc(loc, i18n.KeyInspectorColProcess), procSortCmd, is.procSort, true)
					renderProcHeader(app.TLoc(loc, i18n.KeyInspectorColCPU), procSortCPU, is.procSort, false)
					renderProcHeader(app.TLoc(loc, i18n.KeyInspectorColMem), procSortMem, is.procSort, false)
				})
				theme.Hairline(false)
				ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
					ui.For(sortedProcs, func(p domain.ProcessInfo) int {
						return p.PID
					}, func(p domain.ProcessInfo) {
						proc := p
						menu := func(m *ui.Menu) {
							m.Item(app.TPeek(i18n.KeyInspectorCopyPID)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
								pidText := fmt.Sprintf("%d", proc.PID)
								if uiCtx := ui.Current(); uiCtx != nil {
									uiCtx.WriteClipboardThen(pidText, func(err error) {
										if err != nil {
											app.ShowToast("Copy PID failed: "+err.Error(), theme.ToneDanger)
											return
										}
										app.ShowToast(app.TfPeek(i18n.KeyInspectorCopiedPID, pidText), theme.ToneOK)
									})
								}
							})
							m.Separator()
							m.Item(app.TPeek(i18n.KeyInspectorKillTerm)).Danger().OnClick(func() { requestKill(proc, "TERM") })
							m.Item(app.TPeek(i18n.KeyInspectorKillKill)).Danger().OnClick(func() { requestKill(proc, "KILL") })
						}
						if compact {
							renderProcessRowMobile(proc, menu)
							return
						}
						row := ui.Row().Style(
							s.Width(s.Fill),
							s.MinHeight(28),
							s.PaddingX(4),
							s.Radius(theme.RadiusMD),
							s.Align(s.Center),
							s.Gap(theme.S2),
							procRowHoverStyle,
						).Children(func() {
							ui.Text(fmt.Sprintf("%d", proc.PID)).Style(
								s.FontSize(theme.FontCaption),
								s.Font("monospace"),
								theme.FTabular,
								s.TextColor(s.Palette.TextMuted),
								s.Width(44),
								s.Shrink(0),
							)
							ui.Text(proc.Command).Style(
								theme.FCode,
								s.SingleLine(true),
								s.Grow(1),
								s.MinWidth(0),
							).Tooltip(proc.Command)
							ui.Text(fmt.Sprintf("%.1f", proc.CPU)).Style(
								s.FontSize(theme.FontCode),
								theme.FTabular,
								s.TextColor(s.Palette.Text),
								s.Width(46),
								s.TextAlign(s.End),
								s.Shrink(0),
							)
							ui.Text(FormatKiB(float64(proc.RSSKiB))).Style(
								s.FontSize(theme.FontCode),
								theme.FTabular,
								s.TextColor(s.Palette.TextMuted),
								s.Width(58),
								s.TextAlign(s.End),
								s.Shrink(0),
							)
							theme.IconButton(theme.IconCircleStop, fmt.Sprintf("SIGTERM %d", proc.PID), theme.ButtonGhost, theme.ButtonSmall, func() {
								requestKill(proc, "TERM")
							})
						})
						row.ContextMenu(theme.MotionMenu(menu))
					})
				})
			})
		}, func() {
			ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
				theme.EmptyStateIcon(
					theme.IconCPU,
					app.TLoc(loc, i18n.KeyInspectorNoProcesses),
					app.TLoc(loc, i18n.KeyInspectorNoProcessesDesc),
					app.TLoc(loc, i18n.KeyInspectorRefreshProcesses),
					func() { refreshProcesses(app, is) },
				)
			})
		})
	})
}

func renderProcHeader(label, key string, active *ui.Signal[string], grow bool) {
	attrs := []s.Attr{
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(2),
		s.Cursor(s.CursorPointer),
	}
	if grow {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	} else if key == procSortCPU {
		attrs = append(attrs, s.Width(60), s.Justify(s.End), s.Shrink(0))
	} else {
		attrs = append(attrs, s.Width(64), s.Justify(s.End), s.Shrink(0))
	}
	if grow {
		attrs = append(attrs, s.When(theme.Compact, s.Height(theme.TouchTarget)))
	} else {
		attrs = append(attrs, s.When(theme.Compact, s.Height(theme.TouchTarget), s.Width(processNumWidth)))
	}
	ui.ButtonBase().Style(attrs...).OnClick(func() {
		active.Set(key)
	}).Children(func() {
		ui.Text(func() string {
			if active.Get() == key {
				if key == procSortCmd {
					return label + " ↑"
				}
				return label + " ↓"
			}
			return label
		}).Style(
			s.FontSize(theme.FontCaption),
			s.FontWeight(s.Medium),
			s.TextColor(func() s.Color {
				if active.Get() == key {
					return s.Palette.Text
				}
				return s.Palette.TextMuted
			}),
		)
	})
}

func renderContainersTab(app *state.AppState, is *inspectorState, machineID uuid.UUID, loc i18n.Locale) {
	compact := theme.IsCompactSize(ui.Current().Size().Peek())
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(theme.S2), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if is.containersLoading.Get() {
						return app.TLoc(loc, i18n.KeyInspectorLoadingContainers)
					}
					return app.TfLoc(loc, i18n.KeyInspectorContainersCount, len(is.containers.Get()))
				}).Style(theme.FBodyStrong)
				ui.Show(func() bool { return is.containerRuntime.Get() != "" }, func() {
					theme.Tag(is.containerRuntime.Get, theme.IconContainer, theme.TagAccent)
				})
			})
			theme.IconButton(theme.IconRefreshCW, app.TLoc(loc, i18n.KeyInspectorRefreshContainers), theme.ButtonGhost, theme.ButtonSmall, func() {
				refreshContainers(app, is)
			})
		})

		ui.Show(func() bool { return is.containersErr.Get() != "" }, func() {
			theme.Tag(is.containersErr.Get, theme.IconTriangleAlert, theme.TagWarning)
		})

		// Inline container logs output when fetched.
		ui.Show(func() bool { return is.containerLogs.Get() != "" }, func() {
			theme.Box(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { return app.TfLoc(loc, i18n.KeyInspectorLogsFor, is.containerLogsName.Get()) }).Style(theme.FBodyStrong)
					theme.SmallButton(app.TLoc(loc, i18n.KeyInspectorClearLogs), theme.ButtonGhost, func() {
						is.containerLogs.Set("")
						is.containerLogsName.Set("")
					})
				})
				ui.Text(is.containerLogs.Get).Style(theme.FCode)
			})
		})

		hasContainers := ui.NewMemo(func() bool { return len(is.containers.Get()) > 0 })
		ui.Show(hasContainers, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
				ui.For(is.containers.Get, func(c domain.ContainerInfo) string {
					return c.ID + ":" + c.State
				}, func(c domain.ContainerInfo) {
					ct := c
					tagStyle := theme.TagWarning
					if ct.Running() {
						tagStyle = theme.TagSuccess
					} else if strings.Contains(strings.ToLower(ct.State), "dead") || strings.Contains(strings.ToLower(ct.Status), "unhealthy") {
						tagStyle = theme.TagDanger
					}
					theme.Box(func() {
						// Container title + state tag + icon action controls (Start/Stop/Restart/Logs).
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
							ui.Text(ct.Name).Style(theme.FBodyStrong, s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							theme.Tag(ct.State, "", tagStyle)
							if compact {
								theme.MoreButton(app.TLoc(loc, i18n.KeyHomeMoreActions)+" "+ct.Name, func(m *ui.Menu) {
									run := func(icon theme.IconName, label i18n.Key, action string) {
										m.Item(app.TPeek(label)).Icon(theme.MenuIcon(icon)).OnClick(func() {
											runContainerAction(app, is, machineID, action, ct.ID, ct.Name)
										})
									}
									m.Item(app.TPeek(i18n.KeyInspectorLogs)).Icon(theme.MenuIcon(theme.IconFileText)).OnClick(func() {
										fetchContainerLogs(app, is, machineID, ct.ID, ct.Name)
									})
									m.Separator()
									run(theme.IconPlay, i18n.KeyCommonStart, "start")
									run(theme.IconRotateCW, i18n.KeyCommonRestart, "restart")
									run(theme.IconSquare, i18n.KeyCommonStop, "stop")
								})
								return
							}
							ui.Row().Style(s.Align(s.Center), s.Gap(2), s.Shrink(0)).Children(func() {
								theme.IconButton(theme.IconPlay, app.TLoc(loc, i18n.KeyCommonStart), theme.ButtonGhost, theme.ButtonSmall, func() {
									runContainerAction(app, is, machineID, "start", ct.ID, ct.Name)
								})
								theme.IconButton(theme.IconSquare, app.TLoc(loc, i18n.KeyCommonStop), theme.ButtonGhost, theme.ButtonSmall, func() {
									runContainerAction(app, is, machineID, "stop", ct.ID, ct.Name)
								})
								theme.IconButton(theme.IconRotateCW, app.TLoc(loc, i18n.KeyCommonRestart), theme.ButtonGhost, theme.ButtonSmall, func() {
									runContainerAction(app, is, machineID, "restart", ct.ID, ct.Name)
								})
								theme.IconButton(theme.IconFileText, app.TLoc(loc, i18n.KeyInspectorLogs), theme.ButtonGhost, theme.ButtonSmall, func() {
									fetchContainerLogs(app, is, machineID, ct.ID, ct.Name)
								})
							})
						})

						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
							launch := func(cmd string, err error) {
								if err != nil {
									app.ShowToast(app.TLoc(loc, i18n.KeyInspectorInvalidContainer), theme.ToneDanger)
									return
								}
								if is.canAct(app, machineID) {
									app.OpenTerminalSnapshot(is.target, cmd, false)
								}
							}
							if ct.Running() {
								theme.SmallButton(app.TLoc(loc, i18n.KeyInspectorShell), theme.ButtonSecondary, func() {
									launch(monitor.BuildContainerShellCommand(is.containerRuntime.Peek(), ct.ID))
								})
							}
							theme.SmallButton(app.TLoc(loc, i18n.KeyInspectorFollowLogs), theme.ButtonSecondary, func() {
								launch(monitor.BuildContainerLogsCommand(is.containerRuntime.Peek(), ct.ID, 200, true))
							})
						})

						if ct.Image != "" || ct.Status != "" {
							ui.Text(strings.TrimSpace(strings.Join(nonEmpty(ct.Image, ct.Status), " · "))).Style(theme.FHelp, s.SingleLine(true))
						}

						// Tamio-style container telemetry strip: RingGauge + Mem / Block / Net.
						cpuVal := parsePercentString(ct.CPU)
						running := ct.Running()
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
							theme.RingGauge(
								func() float64 { return cpuVal / 100 },
								nil,
								func() bool { return !running },
							)
							memShort := strings.Split(ct.Memory, " / ")[0]
							if strings.TrimSpace(memShort) == "" {
								memShort = "—"
							}
							renderContainerCol(app.TLoc(loc, i18n.KeyInspectorColMem), memShort)
							renderContainerCol(app.TLoc(loc, i18n.KeyInspectorBlockIO), ct.BlockIO)
							renderContainerCol(app.TLoc(loc, i18n.KeyInspectorNetIO), ct.NetIO)
						})
					})
				})
			})
		}, func() {
			theme.EmptyStateIcon(
				theme.IconPackage,
				app.TLoc(loc, i18n.KeyInspectorNoContainers),
				app.TLoc(loc, i18n.KeyInspectorNoContainersDesc),
				app.TLoc(loc, i18n.KeyInspectorRefreshContainers),
				func() { refreshContainers(app, is) },
			)
		})
	})
}

func renderContainerCol(title, val string) {
	if strings.TrimSpace(val) == "" {
		val = "—"
	}
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
		ui.Text(strings.ToUpper(title)).Style(
			s.FontSize(theme.FontAxis),
			s.FontWeight(s.Medium),
			s.LetterSpacing(0.4),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		)
		ui.Text(val).Style(
			s.FontSize(theme.FontCode),
			s.FontWeight(s.Semibold),
			theme.FTabular,
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
		)
	})
}

func nonEmpty(parts ...string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func renderActivityTab(app *state.AppState, machineID uuid.UUID) {
	targetID := machineID.String()
	filtered := func() []domain.AgentActivity {
		all := app.Activities.Get()
		out := make([]domain.AgentActivity, 0)
		for _, a := range all {
			if slices.Contains(a.Hosts, targetID) {
				out = append(out, a.Trimmed())
			}
		}
		// Newest first (matching Tamio Activity timeline).
		slices.Reverse(out)
		return out
	}

	hasAct := ui.NewMemo(func() bool { return len(filtered()) > 0 })
	ui.Show(hasAct, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
			ui.For(filtered, func(a domain.AgentActivity) string {
				return fmt.Sprintf("%s:%d", a.ID, a.LastChange().UnixNano())
			}, func(a domain.AgentActivity) {
				tagStyle := theme.TagSuccess
				lowerOut := strings.ToLower(a.Outcome)
				if strings.Contains(lowerOut, "declined") || strings.Contains(lowerOut, "fail") || strings.Contains(lowerOut, "error") {
					tagStyle = theme.TagDanger
				}
				title := a.Summary
				if a.Task != nil && strings.TrimSpace(*a.Task) != "" {
					title = *a.Task
				}
				theme.Box(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Text(title).Style(theme.FBodyStrong, s.Grow(1), s.MinWidth(0))
						theme.Tag(a.Outcome, "", tagStyle)
					})
					ui.Text(fmt.Sprintf("%s · %s · %s", a.Client, a.Device, a.LastChange().UTC().Format("2006-01-02 15:04"))).Style(theme.FHelp)
					if a.Detail != "" {
						ui.Text(a.Detail).Style(theme.FCode)
					}
					for _, st := range a.Steps {
						ui.Text(fmt.Sprintf("• %s (%s)", domain.StepLine(st), st.Outcome)).Style(theme.FHelp)
					}
					for _, res := range a.Results {
						if res.Tail != "" {
							ui.Text(res.Tail).Style(theme.FCode)
						}
					}
				})
			})
		})
	}, func() {
		theme.EmptyStateIcon(
			theme.IconSparkles,
			func() string { return app.T(i18n.KeyInspectorNoActivity) },
			func() string { return app.T(i18n.KeyInspectorNoActivityDesc) },
			"",
			nil,
		)
	})
}

func refreshProcesses(app *state.AppState, is *inspectorState) {
	uiCtx := ui.Current()
	seq, ctx, cancel := is.startFetchContext(15 * time.Second)
	is.processesLoading.Set(true)
	is.processesErr.Set("")
	go func() {
		defer cancel()
		procs, err := app.FetchProcesses(ctx, is.target)
		uiCtx.Post(func() {
			if is.selectionSeq.Load() != seq {
				return
			}
			is.processesLoading.Set(false)
			if err != nil {
				is.processesErr.Set(err.Error())
				return
			}
			is.processes.Set(procs)
		})
	}()
}

// A context menu or native confirmation may outlive the view that opened
// it. A saved server can also be redirected without changing its UUID.
func (is *inspectorState) canAct(app *state.AppState, id uuid.UUID) bool {
	current := app.SelectedMachineID.Peek()
	return is.selectionSeq.Load() == 0 && !app.Locked.Peek() && current != nil && *current == id &&
		is.target.ID == id && app.MatchesMachine(is.target)
}

func executeKillProcess(app *state.AppState, is *inspectorState, machineID uuid.UUID, pid int, sig string) {
	if !is.canAct(app, machineID) {
		return
	}
	cmd, err := monitor.BuildKillCommand(pid, sig)
	if err != nil {
		app.ShowToast("Invalid kill request: "+err.Error(), theme.ToneDanger)
		return
	}
	uiCtx := ui.Current()
	seq := is.selectionSeq.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, stderr, code, runErr := app.RunCommandSnapshot(ctx, is.target, cmd)
		uiCtx.Post(func() {
			if runErr != nil || code != 0 {
				msg := strings.TrimSpace(stderr)
				if runErr != nil {
					msg = runErr.Error()
				}
				app.ShowToast(fmt.Sprintf("Kill PID %d failed: %s", pid, msg), theme.ToneDanger)
				return
			}
			app.ShowToast(app.TfPeek(i18n.KeyInspectorSentSignal, sig, pid), theme.ToneOK)
			if is.selectionSeq.Load() == seq {
				refreshProcesses(app, is)
			}
		})
	}()
}

func refreshContainers(app *state.AppState, is *inspectorState) {
	uiCtx := ui.Current()
	seq, ctx, cancel := is.startFetchContext(15 * time.Second)
	is.containersLoading.Set(true)
	is.containersErr.Set("")
	go func() {
		defer cancel()
		list, rt, err := app.FetchContainers(ctx, is.target)
		uiCtx.Post(func() {
			if is.selectionSeq.Load() != seq {
				return
			}
			is.containersLoading.Set(false)
			if err != nil {
				is.containersErr.Set(err.Error())
				return
			}
			is.containerRuntime.Set(rt)
			is.containers.Set(list)
		})
	}()
}

func runContainerAction(app *state.AppState, is *inspectorState, machineID uuid.UUID, action, containerID, containerName string) {
	if !is.canAct(app, machineID) {
		return
	}
	rt := is.containerRuntime.Peek()
	if rt == "" {
		rt = monitor.RuntimeDocker
	}
	cmd, err := monitor.BuildContainerActionCommand(rt, action, containerID)
	if err != nil {
		app.ShowToast("Invalid container action: "+err.Error(), theme.ToneDanger)
		return
	}
	uiCtx := ui.Current()
	seq := is.selectionSeq.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, stderr, code, runErr := app.RunCommandSnapshot(ctx, is.target, cmd)
		uiCtx.Post(func() {
			if runErr != nil || code != 0 {
				msg := strings.TrimSpace(stderr)
				if runErr != nil {
					msg = runErr.Error()
				}
				app.ShowToast(fmt.Sprintf("%s %s failed: %s", action, containerName, msg), theme.ToneDanger)
				return
			}
			app.ShowToast(fmt.Sprintf("Container %s: %s succeeded", containerName, action), theme.ToneOK)
			if is.selectionSeq.Load() == seq {
				refreshContainers(app, is)
			}
		})
	}()
}

func fetchContainerLogs(app *state.AppState, is *inspectorState, machineID uuid.UUID, containerID, containerName string) {
	if !is.canAct(app, machineID) {
		return
	}
	rt := is.containerRuntime.Peek()
	if rt == "" {
		rt = monitor.RuntimeDocker
	}
	cmd, err := monitor.BuildContainerLogsCommand(rt, containerID, 100, false)
	if err != nil {
		app.ShowToast("Invalid logs command: "+err.Error(), theme.ToneDanger)
		return
	}
	uiCtx := ui.Current()
	seq := is.selectionSeq.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		stdout, stderr, _, runErr := app.RunCommandSnapshot(ctx, is.target, cmd)
		uiCtx.Post(func() {
			if is.selectionSeq.Load() != seq {
				return
			}
			if runErr != nil {
				app.ShowToast("Fetch logs failed: "+runErr.Error(), theme.ToneDanger)
				return
			}
			combined := strings.TrimSpace(stdout)
			if combined == "" {
				combined = strings.TrimSpace(stderr)
			}
			if combined == "" {
				combined = app.TPeek(i18n.KeyInspectorNoLogs)
			}
			is.containerLogsName.Set(containerName)
			is.containerLogs.Set(combined)
		})
	}()
}
