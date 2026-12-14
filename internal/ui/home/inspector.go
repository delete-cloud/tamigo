package home

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/monitor"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	tabOverview   = "overview"
	tabProcesses  = "processes"
	tabContainers = "containers"
	tabActivity   = "activity"
)

var (
	inspectorPanelStyle = s.Of(
		s.Width(440),
		s.Height(s.Fill),
		s.Padding(theme.SpaceLG),
		s.Gap(theme.SpaceMD),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(s.Palette.Border),
	)
	inspectorCompactPanelStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceMD),
		s.Background(s.Palette.Surface),
	)
	inspectorSubCardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(theme.RadiusMD),
	)
	confirmBannerStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceSM),
		s.Background(s.Palette.SurfaceHover),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Danger),
		s.Radius(theme.RadiusMD),
	)
	logBoxStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Gap(theme.SpaceXS),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.BorderStrong),
		s.Radius(theme.RadiusMD),
	)
)

type inspectorState struct {
	tab               *ui.Signal[string]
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
}

func newInspectorState() *inspectorState {
	return &inspectorState{
		tab:               ui.NewSignal(tabOverview),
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

func (is *inspectorState) resetTransient() {
	is.processes.Set([]domain.ProcessInfo{})
	is.processesErr.Set("")
	is.confirmKillPID.Set(0)
	is.containers.Set([]domain.ContainerInfo{})
	is.containerRuntime.Set("")
	is.containersErr.Set("")
	is.containerLogs.Set("")
	is.containerLogsName.Set("")
}

func renderInspector(app *state.AppState, is *inspectorState, machineID uuid.UUID, compact bool) {
	panelStyle := inspectorPanelStyle
	if compact {
		panelStyle = inspectorCompactPanelStyle
	}

	ui.Column().Style(panelStyle).Children(func() {
		// Inspector header.
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					for _, m := range app.Machines.Get() {
						if m.ID == machineID {
							return MachineDisplayTitle(m)
						}
					}
					return machineID.String()
				}).Style(theme.SectionTitleStyle)
				ui.Text(func() string {
					for _, m := range app.Machines.Get() {
						if m.ID == machineID {
							return fmt.Sprintf("%s@%s:%s", m.LoginUsername(nil), m.RemoteAddress, m.RemotePort)
						}
					}
					return ""
				}).Style(theme.SubtitleStyle)
			})
			ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(func() {
				theme.Button("Refresh", theme.ButtonSecondary, func() {
					uiCtx := ui.Current()
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
						defer cancel()
						if _, err := app.RefreshMetrics(ctx, machineID, domain.MonitorScopeFull); err != nil {
							uiCtx.Post(func() {
								app.ShowToast("Metrics refresh failed: "+err.Error(), theme.ToneDanger)
							})
							return
						}
						uiCtx.Post(func() {
							app.ShowToast("Metrics updated", theme.ToneOK)
						})
					}()
				})
				closeLabel := "Close"
				if compact {
					closeLabel = "Back"
				}
				theme.Button(closeLabel, theme.ButtonGhost, func() {
					is.confirmKillPID.Set(0)
					app.SelectMachine(nil)
				})
			})
		})

		// Quick action buttons.
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Align(s.Center)).Children(func() {
			theme.Button("Open Terminal", theme.ButtonPrimary, func() {
				app.OpenTerminalForMachine(machineID)
			})
			theme.Button("Open SFTP", theme.ButtonSecondary, func() {
				app.OpenSFTPForMachine(machineID)
			})
		})

		// 4-tab switcher: Overview | Processes | Containers | Activity.
		theme.TabStrip([]theme.TabItem{
			{ID: tabOverview, Label: "Overview"},
			{ID: tabProcesses, Label: "Processes"},
			{ID: tabContainers, Label: "Containers"},
			{ID: tabActivity, Label: "Activity"},
		}, is.tab, func(selected string) {
			if selected == tabProcesses && len(is.processes.Peek()) == 0 && !is.processesLoading.Peek() {
				refreshProcesses(app, is, machineID)
			} else if selected == tabContainers && len(is.containers.Peek()) == 0 && !is.containersLoading.Peek() {
				refreshContainers(app, is, machineID)
			}
		})

		// Scrollable tab content body.
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.DynamicOn(is.tab.Get, func(tab string) {
				switch tab {
				case tabProcesses:
					renderProcessesTab(app, is, machineID)
				case tabContainers:
					renderContainersTab(app, is, machineID)
				case tabActivity:
					renderActivityTab(app, machineID)
				default:
					renderOverviewTab(app, machineID)
				}
			})
		})
	})
}

func renderOverviewTab(app *state.AppState, machineID uuid.UUID) {
	hasMetrics := ui.NewMemo(func() bool {
		return app.MetricsByMachine.Get()[machineID] != nil
	})

	ui.Show(hasMetrics, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceMD)).Children(func() {
			// System summary card.
			ui.Column().Style(inspectorSubCardStyle).Children(func() {
				ui.Text("System").Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				theme.KeyValueRow("OS", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.System.ReleaseName != "" {
						return info.System.ReleaseName
					}
					return "—"
				})
				theme.KeyValueRow("Hostname", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.System.Hostname != "" {
						return info.System.Hostname
					}
					return "—"
				})
				theme.KeyValueRow("Uptime", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return FormatUptime(info.System.UptimeSec)
					}
					return "—"
				})
				theme.KeyValueRow("CPU Cores", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.CPUCount > 0 {
						return fmt.Sprintf("%d", info.CPUCount)
					}
					return "—"
				})
				theme.KeyValueRow("Load (1/5/15m)", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%.2f · %.2f · %.2f", info.System.Load1, info.System.Load5, info.System.Load15)
					}
					return "—"
				})
			})

			// CPU & Memory card.
			ui.Column().Style(inspectorSubCardStyle).Children(func() {
				ui.Text("Compute & Memory").Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				theme.GaugeBar("CPU", func() float64 {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return float64(info.Processor.Summary.SumUsed)
					}
					return 0
				}, func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						c := info.Processor.Summary
						return fmt.Sprintf("%.1f%% (usr %.0f%% · sys %.0f%% · io %.0f%%)", c.SumUsed, c.SumUser, c.SumSystem, c.SumIOWait)
					}
					return "—"
				})
				theme.GaugeBar("Memory", func() float64 {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return info.Memory.UsedPercent()
					}
					return 0
				}, func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return fmt.Sprintf("%s / %s (%.0f%%)", FormatKiB(info.Memory.PhyUsed), FormatKiB(info.Memory.MemTotal), info.Memory.UsedPercent())
					}
					return "—"
				})
				hasSwap := ui.NewMemo(func() bool {
					info := app.MetricsByMachine.Get()[machineID]
					return info != nil && info.Memory.SwapTotal > 0
				})
				ui.Show(hasSwap, func() {
					theme.GaugeBar("Swap", func() float64 {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Memory.SwapTotal > 0 {
							return (info.Memory.SwapUsed / info.Memory.SwapTotal) * 100
						}
						return 0
					}, func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil {
							return fmt.Sprintf("%s / %s", FormatKiB(info.Memory.SwapUsed), FormatKiB(info.Memory.SwapTotal))
						}
						return "—"
					})
				})
			})

			// Network & TCP card.
			ui.Column().Style(inspectorSubCardStyle).Children(func() {
				ui.Text("Network & TCP").Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				theme.KeyValueRow("Throughput", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						rx, tx, _, _ := AggregateNetwork(info.Network)
						return fmt.Sprintf("↓ %s  ↑ %s", FormatRate(rx), FormatRate(tx))
					}
					return "—"
				})
				theme.KeyValueRow("Totals", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						_, _, rxTot, txTot := AggregateNetwork(info.Network)
						return fmt.Sprintf("↓ %s  ↑ %s", FormatBytes(float64(rxTot)), FormatBytes(float64(txTot)))
					}
					return "—"
				})
				theme.KeyValueRow("TCP", func() string {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						t := info.TCP
						return fmt.Sprintf("active %d · passive %d · fails %d · retrans %.1f%%",
							t.ActiveOpens, t.PassiveOpens, t.AttemptFails, t.RetransmitPercent())
					}
					return "—"
				})
				ui.For(func() []domain.NetworkInterface {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return info.Network.Interfaces
					}
					return nil
				}, func(iface domain.NetworkInterface) string {
					return iface.Device
				}, func(iface domain.NetworkInterface) {
					ip := ""
					if info := app.MetricsByMachine.Peek()[machineID]; info != nil {
						ip = info.Addresses[iface.Device]
					}
					label := iface.Device
					if ip != "" {
						label = fmt.Sprintf("%s (%s)", iface.Device, ip)
					}
					theme.KeyValueRow(label, fmt.Sprintf("↓ %s · ↑ %s", FormatRate(iface.RxBytesPerSec), FormatRate(iface.TxBytesPerSec)))
				})
			})

			// Mounts & Disk I/O card.
			ui.Column().Style(inspectorSubCardStyle).Children(func() {
				ui.Text("Storage & Disk I/O").Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				ui.For(func() []domain.FileSystemMount {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return info.FileSystem.Mounts
					}
					return nil
				}, func(m domain.FileSystemMount) string {
					return m.MountPoint
				}, func(m domain.FileSystemMount) {
					pct := float64(m.Percent)
					detail := fmt.Sprintf("%s / %s (%.0f%%)", m.Used, m.Size, pct)
					theme.GaugeBar(m.MountPoint, func() float64 { return pct }, detail)
				})
				ui.For(func() []domain.DiskIODevice {
					if info := app.MetricsByMachine.Get()[machineID]; info != nil {
						return info.DiskIO.Devices
					}
					return nil
				}, func(dev domain.DiskIODevice) string {
					return dev.Name
				}, func(dev domain.DiskIODevice) {
					theme.KeyValueRow(
						"Disk "+dev.Name,
						fmt.Sprintf("R %s (%d IOPS) · W %s (%d IOPS)",
							FormatRate(dev.ReadBytesPerSec), dev.ReadOpsPerSec,
							FormatRate(dev.WriteBytesPerSec), dev.WriteOpsPerSec),
					)
				})
			})

			// NVIDIA GPU card (shown when GPU units are present).
			hasGPU := ui.NewMemo(func() bool {
				info := app.MetricsByMachine.Get()[machineID]
				return info != nil && info.Graphics != nil && len(info.Graphics.Units) > 0
			})
			ui.Show(hasGPU, func() {
				ui.Column().Style(inspectorSubCardStyle).Children(func() {
					ui.Text(func() string {
						if info := app.MetricsByMachine.Get()[machineID]; info != nil && info.Graphics != nil && info.Graphics.CUDAVersion != "" {
							return "NVIDIA GPU · CUDA " + info.Graphics.CUDAVersion
						}
						return "NVIDIA GPU"
					}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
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
						util := float64(g.Utilization.GPUUtil)
						detail := fmt.Sprintf("%.0f%% · VRAM %.0f/%.0f MiB · Fan %s", util, g.Memory.Used, g.Memory.Total, g.FanSpeed)
						theme.GaugeBar(g.Name, func() float64 { return util }, detail)
					})
				})
			})
		})
	}, func() {
		theme.EmptyState("No telemetry collected", "Click Refresh to collect live CPU, memory, network, disk, and GPU metrics.", nil)
	})
}

func renderProcessesTab(app *state.AppState, is *inspectorState, machineID uuid.UUID) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if is.processesLoading.Get() {
					return "Loading processes…"
				}
				return fmt.Sprintf("Top Processes (%d)", len(is.processes.Get()))
			}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
			theme.Button("Refresh Processes", theme.ButtonSecondary, func() {
				refreshProcesses(app, is, machineID)
			})
		})

		ui.Show(func() bool { return is.processesErr.Get() != "" }, func() {
			theme.Badge(func() string { return is.processesErr.Get() }, theme.ToneDanger)
		})

		// Confirmation bar before sending SIGTERM/SIGKILL.
		ui.Show(func() bool { return is.confirmKillPID.Get() > 0 }, func() {
			ui.Column().Style(confirmBannerStyle).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("Confirm sending SIG%s to PID %d?", is.confirmKillSignal.Get(), is.confirmKillPID.Get())
				}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				ui.Row().Style(s.Gap(theme.SpaceSM)).Children(func() {
					theme.Button("Confirm Kill", theme.ButtonDanger, func() {
						pid := is.confirmKillPID.Peek()
						sig := is.confirmKillSignal.Peek()
						is.confirmKillPID.Set(0)
						executeKillProcess(app, is, machineID, pid, sig)
					})
					theme.Button("Cancel", theme.ButtonSecondary, func() {
						is.confirmKillPID.Set(0)
					})
				})
			})
		})

		hasProcs := ui.NewMemo(func() bool { return len(is.processes.Get()) > 0 })
		ui.Show(hasProcs, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.For(is.processes.Get, func(p domain.ProcessInfo) int {
					return p.PID
				}, func(p domain.ProcessInfo) {
					pid := p.PID
					ui.Column().Style(inspectorSubCardStyle).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
							ui.Text(fmt.Sprintf("PID %d · %s", p.PID, p.User)).Style(theme.MonoStyle, s.FontWeight(s.Semibold))
							ui.Text(fmt.Sprintf("CPU %.1f%% · %s", p.CPU, FormatKiB(float64(p.RSSKiB)))).Style(theme.MutedStyle)
						})
						ui.Text(p.Command).Style(theme.MonoStyle)
						ui.Row().Style(s.Gap(theme.SpaceXS)).Children(func() {
							theme.Button(fmt.Sprintf("SIGTERM %d", pid), theme.ButtonSecondary, func() {
								is.confirmKillSignal.Set("TERM")
								is.confirmKillPID.Set(pid)
							})
							theme.Button(fmt.Sprintf("SIGKILL %d", pid), theme.ButtonDanger, func() {
								is.confirmKillSignal.Set("KILL")
								is.confirmKillPID.Set(pid)
							})
						})
					})
				})
			})
		}, func() {
			theme.EmptyState("No process snapshot", "Click Refresh Processes to list active remote processes.", nil)
		})
	})
}

func renderContainersTab(app *state.AppState, is *inspectorState, machineID uuid.UUID) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceSM), s.Align(s.Center)).Children(func() {
				ui.Text(func() string {
					if is.containersLoading.Get() {
						return "Loading containers…"
					}
					return fmt.Sprintf("Containers (%d)", len(is.containers.Get()))
				}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				ui.Show(func() bool { return is.containerRuntime.Get() != "" }, func() {
					theme.Badge(is.containerRuntime.Get, theme.ToneAccent)
				})
			})
			theme.Button("Refresh Containers", theme.ButtonSecondary, func() {
				refreshContainers(app, is, machineID)
			})
		})

		ui.Show(func() bool { return is.containersErr.Get() != "" }, func() {
			theme.Badge(is.containersErr.Get, theme.ToneWarn)
		})

		// Inline container logs output when fetched.
		ui.Show(func() bool { return is.containerLogs.Get() != "" }, func() {
			ui.Column().Style(logBoxStyle).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					ui.Text(func() string { return "Logs · " + is.containerLogsName.Get() }).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
					theme.Button("Clear Logs", theme.ButtonGhost, func() {
						is.containerLogs.Set("")
						is.containerLogsName.Set("")
					})
				})
				ui.Text(is.containerLogs.Get).Style(theme.MonoStyle)
			})
		})

		hasContainers := ui.NewMemo(func() bool { return len(is.containers.Get()) > 0 })
		ui.Show(hasContainers, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.For(is.containers.Get, func(c domain.ContainerInfo) string {
					return c.ID + ":" + c.State
				}, func(c domain.ContainerInfo) {
					cid := c.ID
					cname := c.Name
					tone := theme.ToneWarn
					if c.Running() {
						tone = theme.ToneOK
					} else if strings.Contains(strings.ToLower(c.State), "dead") || strings.Contains(strings.ToLower(c.Status), "unhealthy") {
						tone = theme.ToneDanger
					}
					ui.Column().Style(inspectorSubCardStyle).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
							ui.Text(c.Name).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
							theme.Badge(c.State, tone)
						})
						if c.Status != "" || c.Image != "" {
							ui.Text(strings.TrimSpace(c.Image + " · " + c.Status)).Style(theme.MutedStyle)
						}
						if c.CPU != "" || c.Memory != "" {
							ui.Text(fmt.Sprintf("CPU %s · MEM %s · Net %s · Block %s", c.CPU, c.Memory, c.NetIO, c.BlockIO)).Style(theme.MonoStyle)
						}
						ui.Row().Style(s.Gap(theme.SpaceXS), s.Wrap(true)).Children(func() {
							theme.Button("Start", theme.ButtonSecondary, func() {
								runContainerAction(app, is, machineID, "start", cid, cname)
							})
							theme.Button("Stop", theme.ButtonSecondary, func() {
								runContainerAction(app, is, machineID, "stop", cid, cname)
							})
							theme.Button("Restart", theme.ButtonSecondary, func() {
								runContainerAction(app, is, machineID, "restart", cid, cname)
							})
							theme.Button("Logs", theme.ButtonGhost, func() {
								fetchContainerLogs(app, is, machineID, cid, cname)
							})
						})
					})
				})
			})
		}, func() {
			theme.EmptyState("No containers", "Docker or Podman containers on this host will appear here.", nil)
		})
	})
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
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
			ui.For(filtered, func(a domain.AgentActivity) string {
				return fmt.Sprintf("%s:%d", a.ID, a.LastChange().UnixNano())
			}, func(a domain.AgentActivity) {
				tone := theme.ToneOK
				lowerOut := strings.ToLower(a.Outcome)
				if strings.Contains(lowerOut, "declined") || strings.Contains(lowerOut, "fail") || strings.Contains(lowerOut, "error") {
					tone = theme.ToneDanger
				}
				title := a.Summary
				if a.Task != nil && strings.TrimSpace(*a.Task) != "" {
					title = *a.Task
				}
				ui.Column().Style(inspectorSubCardStyle).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM)).Children(func() {
						ui.Text(title).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
						theme.Badge(a.Outcome, tone)
					})
					ui.Text(fmt.Sprintf("%s · %s · %s", a.Client, a.Device, a.LastChange().UTC().Format("2006-01-02 15:04"))).Style(theme.MutedStyle)
					if a.Detail != "" {
						ui.Text(a.Detail).Style(theme.MonoStyle)
					}
					for _, st := range a.Steps {
						ui.Text(fmt.Sprintf("• %s (%s)", domain.StepLine(st), st.Outcome)).Style(theme.MutedStyle)
					}
					for _, res := range a.Results {
						if res.Tail != "" {
							ui.Text(res.Tail).Style(theme.MonoStyle)
						}
					}
				})
			})
		})
	}, func() {
		theme.EmptyState("No agent activity", "Commands and changes performed by MCP agents on this server will appear here.", nil)
	})
}

func refreshProcesses(app *state.AppState, is *inspectorState, machineID uuid.UUID) {
	uiCtx := ui.Current()
	is.processesLoading.Set(true)
	is.processesErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		procs, err := app.FetchProcesses(ctx, machineID)
		uiCtx.Post(func() {
			is.processesLoading.Set(false)
			if err != nil {
				is.processesErr.Set(err.Error())
				return
			}
			is.processes.Set(procs)
		})
	}()
}

func executeKillProcess(app *state.AppState, is *inspectorState, machineID uuid.UUID, pid int, sig string) {
	cmd, err := monitor.BuildKillCommand(pid, sig)
	if err != nil {
		app.ShowToast("Invalid kill request: "+err.Error(), theme.ToneDanger)
		return
	}
	uiCtx := ui.Current()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, stderr, code, runErr := app.RunRemoteCommand(ctx, machineID, cmd)
		uiCtx.Post(func() {
			if runErr != nil || code != 0 {
				msg := strings.TrimSpace(stderr)
				if runErr != nil {
					msg = runErr.Error()
				}
				app.ShowToast(fmt.Sprintf("Kill PID %d failed: %s", pid, msg), theme.ToneDanger)
				return
			}
			app.ShowToast(fmt.Sprintf("Sent SIG%s to PID %d", sig, pid), theme.ToneOK)
			refreshProcesses(app, is, machineID)
		})
	}()
}

func refreshContainers(app *state.AppState, is *inspectorState, machineID uuid.UUID) {
	uiCtx := ui.Current()
	is.containersLoading.Set(true)
	is.containersErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, rt, err := app.FetchContainers(ctx, machineID)
		uiCtx.Post(func() {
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, stderr, code, runErr := app.RunRemoteCommand(ctx, machineID, cmd)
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
			refreshContainers(app, is, machineID)
		})
	}()
}

func fetchContainerLogs(app *state.AppState, is *inspectorState, machineID uuid.UUID, containerID, containerName string) {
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		stdout, stderr, _, runErr := app.RunRemoteCommand(ctx, machineID, cmd)
		uiCtx.Post(func() {
			if runErr != nil {
				app.ShowToast("Fetch logs failed: "+runErr.Error(), theme.ToneDanger)
				return
			}
			combined := strings.TrimSpace(stdout)
			if combined == "" {
				combined = strings.TrimSpace(stderr)
			}
			if combined == "" {
				combined = "(no logs)"
			}
			is.containerLogsName.Set(containerName)
			is.containerLogs.Set(combined)
		})
	}()
}
