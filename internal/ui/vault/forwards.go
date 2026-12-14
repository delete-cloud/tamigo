package vault

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/tunnel"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const (
	orientOptionLocal  = "Local (-L)"
	orientOptionRemote = "Remote (-R)"
)

var orientOptions = []string{orientOptionLocal, orientOptionRemote}

type forwardsController struct {
	app *state.AppState

	editorOpen    *ui.Signal[bool]
	editingID     *ui.Signal[uuid.UUID]
	orientation   *ui.Signal[string]
	machineChoice *ui.Signal[string]
	bindPort      *ui.Signal[string]
	targetHost    *ui.Signal[string]
	targetPort    *ui.Signal[string]
	editorErr     *ui.Signal[string]
}

func newForwardsController(app *state.AppState) *forwardsController {
	return &forwardsController{
		app:           app,
		editorOpen:    ui.NewSignal(false),
		editingID:     ui.NewSignal(uuid.Nil),
		orientation:   ui.NewSignal(orientOptionLocal),
		machineChoice: ui.NewSignal(""),
		bindPort:      ui.NewSignal("8080"),
		targetHost:    ui.NewSignal("127.0.0.1"),
		targetPort:    ui.NewSignal("80"),
		editorErr:     ui.NewSignal(""),
	}
}

func (c *forwardsController) openCreate() {
	c.editingID.Set(uuid.Nil)
	c.orientation.Set(orientOptionLocal)
	if all := c.app.Machines.Peek(); len(all) > 0 {
		c.machineChoice.Set(machineOptionLabel(all[0]))
	} else {
		c.machineChoice.Set("")
	}
	c.bindPort.Set("8080")
	c.targetHost.Set("127.0.0.1")
	c.targetPort.Set("80")
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *forwardsController) openEdit(pf domain.PortForward) {
	c.editingID.Set(pf.ID)
	if pf.ForwardOrientation == domain.ForwardRemote {
		c.orientation.Set(orientOptionRemote)
	} else {
		c.orientation.Set(orientOptionLocal)
	}
	if pf.UsingMachine != nil {
		if m, ok := c.app.MachineByID(*pf.UsingMachine); ok {
			c.machineChoice.Set(machineOptionLabel(m))
		}
	}
	c.bindPort.Set(strconv.Itoa(pf.BindPort))
	c.targetHost.Set(pf.TargetHost)
	c.targetPort.Set(strconv.Itoa(pf.TargetPort))
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *forwardsController) save() {
	bindPort, err := strconv.Atoi(strings.TrimSpace(c.bindPort.Peek()))
	if err != nil {
		c.editorErr.Set("Bind port must be a valid integer (1-65535)")
		return
	}
	targetPort, err := strconv.Atoi(strings.TrimSpace(c.targetPort.Peek()))
	if err != nil {
		c.editorErr.Set("Target port must be a valid integer (1-65535)")
		return
	}
	mid, ok := c.resolveMachineByLabel(c.machineChoice.Peek())
	if !ok {
		c.editorErr.Set("Select a target SSH server for this port forward")
		return
	}

	orient := domain.ForwardLocal
	if c.orientation.Peek() == orientOptionRemote {
		orient = domain.ForwardRemote
	}
	id := c.editingID.Peek()
	if id == uuid.Nil {
		id = uuid.New()
	}
	pf := domain.PortForward{
		ID:                 id,
		ForwardOrientation: orient,
		BindPort:           bindPort,
		TargetHost:         strings.TrimSpace(c.targetHost.Peek()),
		TargetPort:         targetPort,
		UsingMachine:       &mid,
	}
	if err := pf.Validate(); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	if err := c.app.SavePortForward(pf); err != nil {
		c.editorErr.Set(err.Error())
		return
	}
	c.editorErr.Set("")
	c.editorOpen.Set(false)
	c.app.ShowToast("Saved port forward rule", theme.ToneOK)
}

func (c *forwardsController) view() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				return fmt.Sprintf("%d port forwarding rules", len(c.app.PortForwards.Get()))
			}).Style(theme.MutedStyle)
			theme.Button("Add Port Forward", theme.ButtonPrimary, c.openCreate)
		})

		ui.Show(c.editorOpen, func() { c.editorPanel() })

		ui.ScrollView().Style(scrollFillStyle).Children(func() {
			ui.Show(func() bool { return len(c.app.PortForwards.Get()) == 0 }, func() {
				theme.EmptyState(
					"No port forwards yet",
					"Create Local (-L) or Remote (-R) SSH tunnels to securely expose services.",
					func() {
						theme.Button("Add Port Forward", theme.ButtonPrimary, c.openCreate)
					},
				)
			}, func() {
				ui.Column().Style(listColStyle).Children(func() {
					ui.For(c.app.PortForwards, func(pf domain.PortForward) uuid.UUID { return pf.ID }, func(pf domain.PortForward) {
						c.forwardRow(pf)
					})
				})
			})
		})
	})
}

func (c *forwardsController) forwardRow(pf domain.PortForward) {
	rule := pf
	machineName := "Unknown"
	if rule.UsingMachine != nil {
		if m, ok := c.app.MachineByID(*rule.UsingMachine); ok && strings.TrimSpace(m.Name) != "" {
			machineName = m.Name
		}
	}
	dirBadge := "Local (-L)"
	if rule.ForwardOrientation == domain.ForwardRemote {
		dirBadge = "Remote (-R)"
	}

	statusFn := func() tunnel.TunnelStatus {
		m := c.app.ForwardStatuses.Get()
		if ts, ok := m[rule.ID]; ok {
			return ts
		}
		return tunnel.TunnelStatus{ID: rule.ID, State: tunnel.StateStopped}
	}

	isRunning := func() bool {
		st := statusFn().State
		return st == tunnel.StateActive || st == tunnel.StateStarting
	}

	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
					theme.DynamicStatusDot(func() theme.Tone {
						switch statusFn().State {
						case tunnel.StateActive:
							return theme.ToneOK
						case tunnel.StateStarting:
							return theme.ToneWarn
						case tunnel.StateError:
							return theme.ToneDanger
						default:
							return theme.ToneNeutral
						}
					}, 9)
					theme.Badge(dirBadge, theme.ToneAccent)
					ui.Text(rule.ShortDescription(machineName)).Style(theme.MonoStyle, s.FontWeight(s.Semibold))
				})
				ui.Text(func() string {
					ts := statusFn()
					switch ts.State {
					case tunnel.StateActive:
						return fmt.Sprintf("Active (%s) · %d active conns · %d B in / %d B out",
							ts.ListenAddr, ts.ActiveConns, ts.BytesIn, ts.BytesOut)
					case tunnel.StateStarting:
						return "Starting tunnel…"
					case tunnel.StateError:
						return "Error: " + ts.Error
					default:
						return "Stopped"
					}
				}).Style(theme.MutedStyle)
			})

			ui.Row().Style(s.Gap(theme.SpaceXS), s.Align(s.Center)).Children(func() {
				theme.Button(func() string {
					if isRunning() {
						return "Stop"
					}
					return "Start"
				}, theme.ButtonPrimary, func() {
					m := c.app.ForwardStatuses.Peek()
					st := tunnel.StateStopped
					if ts, ok := m[rule.ID]; ok {
						st = ts.State
					}
					if st == tunnel.StateActive || st == tunnel.StateStarting {
						if err := c.app.StopPortForward(rule.ID); err != nil {
							c.app.ShowToast("Stop tunnel failed: "+err.Error(), theme.ToneDanger)
						}
						return
					}
					uiCtx := ui.Current()
					go func() {
						if err := c.app.StartPortForward(context.Background(), rule.ID); err != nil {
							uiCtx.Post(func() {
								c.app.ShowToast("Start tunnel failed: "+err.Error(), theme.ToneDanger)
							})
						}
					}()
				})
				theme.Button("Edit", theme.ButtonGhost, func() { c.openEdit(rule) })
				theme.Button("Delete", theme.ButtonDanger, func() {
					if err := c.app.DeletePortForward(rule.ID); err != nil {
						c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
						return
					}
					c.app.ShowToast("Deleted port forward", theme.ToneOK)
				})
			})
		})
	})
}

func (c *forwardsController) editorPanel() {
	machineOptions := func() []string {
		all := c.app.Machines.Get()
		opts := make([]string, 0, len(all))
		for _, m := range all {
			opts = append(opts, machineOptionLabel(m))
		}
		return opts
	}

	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text(func() string {
				if c.editingID.Get() == uuid.Nil {
					return "New Port Forward"
				}
				return "Edit Port Forward"
			}).Style(theme.SectionTitleStyle)
			theme.Button("Close", theme.ButtonGhost, func() { c.editorOpen.Set(false) })
		})

		ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
			ui.Row().Style(errorBannerStyle).Children(func() {
				ui.Text(c.editorErr).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true), s.Align(s.End)).Children(func() {
			ui.Field("Direction", func() {
				ui.Select(c.orientation, orientOptions)
			}).Style(s.MinWidth(160))
			ui.Field("SSH Server", func() {
				ui.Select(c.machineChoice, machineOptions)
			}).Style(s.MinWidth(220), s.Grow(1))
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM), s.Wrap(true)).Children(func() {
			labeledField("Bind Port", c.bindPort, "8080", 120)
			labeledField("Target Host", c.targetHost, "127.0.0.1", 200)
			labeledField("Target Port", c.targetPort, "80", 120)
		})

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.SpaceSM)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
				c.editorOpen.Set(false)
			})
			theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, c.save)
		})
	})
}

func machineOptionLabel(m domain.Machine) string {
	name := strings.TrimSpace(m.Name)
	if name == "" {
		name = m.RemoteAddress
	}
	return fmt.Sprintf("%s [%s]", name, m.ID.String()[:8])
}

func (c *forwardsController) resolveMachineByLabel(label string) (uuid.UUID, bool) {
	for _, m := range c.app.Machines.Peek() {
		if machineOptionLabel(m) == label {
			return m.ID, true
		}
	}
	return uuid.Nil, false
}
