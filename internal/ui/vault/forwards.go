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

type forwardsController struct {
	app        *state.AppState
	query      *ui.Signal[string]
	selectedID *ui.Signal[uuid.UUID]

	// Editor sheet signals.
	editorOpen  *ui.Signal[bool]
	editingID   *ui.Signal[uuid.UUID]
	orientation *ui.Signal[domain.ForwardOrientation]
	machineID   *ui.Signal[string]
	bindPort    *ui.Signal[string]
	targetHost  *ui.Signal[string]
	targetPort  *ui.Signal[string]
	editorErr   *ui.Signal[string]
}

func newForwardsController(app *state.AppState) *forwardsController {
	return &forwardsController{
		app:         app,
		query:       ui.NewSignal(""),
		selectedID:  ui.NewSignal(uuid.Nil),
		editorOpen:  ui.NewSignal(false),
		editingID:   ui.NewSignal(uuid.Nil),
		orientation: ui.NewSignal(domain.ForwardLocal),
		machineID:   ui.NewSignal(""),
		bindPort:    ui.NewSignal("8080"),
		targetHost:  ui.NewSignal("127.0.0.1"),
		targetPort:  ui.NewSignal("80"),
		editorErr:   ui.NewSignal(""),
	}
}

func (c *forwardsController) openCreate() {
	c.editingID.Set(uuid.Nil)
	c.orientation.Set(domain.ForwardLocal)
	if all := c.app.Machines.Peek(); len(all) > 0 {
		c.machineID.Set(all[0].ID.String())
	} else {
		c.machineID.Set("")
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
		c.orientation.Set(domain.ForwardRemote)
	} else {
		c.orientation.Set(domain.ForwardLocal)
	}
	if pf.UsingMachine != nil {
		c.machineID.Set(pf.UsingMachine.String())
	} else {
		c.machineID.Set("")
	}
	c.bindPort.Set(strconv.Itoa(pf.BindPort))
	c.targetHost.Set(pf.TargetHost)
	c.targetPort.Set(strconv.Itoa(pf.TargetPort))
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *forwardsController) save(startAfter bool) {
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
	rawMID := strings.TrimSpace(c.machineID.Peek())
	mid, err := uuid.Parse(rawMID)
	if err != nil || mid == uuid.Nil {
		c.editorErr.Set("Select a target SSH server for this port forward")
		return
	}

	id := c.editingID.Peek()
	if id == uuid.Nil {
		id = uuid.New()
	}
	pf := domain.PortForward{
		ID:                 id,
		ForwardOrientation: c.orientation.Peek(),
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

	if startAfter {
		c.startForwardAsync(pf.ID)
	}
}

func (c *forwardsController) startForwardAsync(id uuid.UUID) {
	uiCtx := ui.Current()
	go func() {
		if err := c.app.StartPortForward(context.Background(), id); err != nil {
			uiCtx.Post(func() {
				c.app.ShowToast("Start tunnel failed: "+err.Error(), theme.ToneDanger)
			})
		}
	}()
}

func (c *forwardsController) toggleForward(id uuid.UUID) {
	m := c.app.ForwardStatuses.Peek()
	st := tunnel.StateStopped
	if ts, ok := m[id]; ok {
		st = ts.State
	}
	if st == tunnel.StateActive || st == tunnel.StateStarting {
		if err := c.app.StopPortForward(id); err != nil {
			c.app.ShowToast("Stop tunnel failed: "+err.Error(), theme.ToneDanger)
		}
		return
	}
	c.startForwardAsync(id)
}

func (c *forwardsController) stopAll() {
	stopped := 0
	for id, ts := range c.app.ForwardStatuses.Peek() {
		if ts.State == tunnel.StateActive || ts.State == tunnel.StateStarting {
			if err := c.app.StopPortForward(id); err == nil {
				stopped++
			}
		}
	}
	if stopped > 0 {
		c.app.ShowToast(fmt.Sprintf("Stopped %d active tunnel(s)", stopped), theme.ToneOK)
	}
}

func (c *forwardsController) duplicateForward(pf domain.PortForward) {
	cp := pf.SyncContent()
	cp.ID = uuid.New()
	if err := c.app.SavePortForward(cp); err != nil {
		c.app.ShowToast("Duplicate failed: "+err.Error(), theme.ToneDanger)
		return
	}
	c.app.ShowToast("Duplicated port forward", theme.ToneOK)
}

func (c *forwardsController) machineNameFor(pf domain.PortForward) string {
	if pf.UsingMachine == nil {
		return "No server"
	}
	if m, ok := c.app.MachineByID(*pf.UsingMachine); ok {
		if name := strings.TrimSpace(m.Name); name != "" {
			return name
		}
		return m.RemoteAddress
	}
	return "Unknown"
}

func (c *forwardsController) sshForwardCommand(pf domain.PortForward) string {
	if pf.UsingMachine == nil {
		return ""
	}
	m, ok := c.app.MachineByID(*pf.UsingMachine)
	if !ok {
		return ""
	}
	flag := "-L"
	if pf.ForwardOrientation == domain.ForwardRemote {
		flag = "-R"
	}
	return fmt.Sprintf("ssh -N %s %d:%s:%d %s", flag, pf.BindPort, pf.TargetHost, pf.TargetPort, m.SSHCommand(nil, false))
}

func (c *forwardsController) page() ui.Element {
	filteredMemo := ui.NewMemoFunc(func() []domain.PortForward {
		q := strings.ToLower(strings.TrimSpace(c.query.Get()))
		all := c.app.PortForwards.Get()
		if q == "" {
			return all
		}
		out := make([]domain.PortForward, 0, len(all))
		for _, pf := range all {
			mName := c.machineNameFor(pf)
			hay := strings.ToLower(fmt.Sprintf("%s %d %s %d %s", pf.ForwardOrientation, pf.BindPort, pf.TargetHost, pf.TargetPort, mName))
			if strings.Contains(hay, q) {
				out = append(out, pf)
			}
		}
		return out
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Trailing: func() {
					theme.ButtonWith(c.app.TLoc(loc, i18n.KeyCommonStop), theme.IconCircleStop, theme.ButtonSecondary, theme.ButtonRegular, c.stopAll)
				},
				Primary: &theme.ToolbarAction{
					Title:   c.app.TLoc(loc, i18n.KeyForwardsNewTitle),
					Icon:    theme.IconPlus,
					Primary: true,
					OnClick: c.openCreate,
				},
				Search:       c.query,
				SearchPrompt: c.app.TLoc(loc, i18n.KeyForwardsSearch),
			}

			theme.PageScaffold("", tb, true, func() {
				theme.PageTitle(c.app.TLoc(loc, i18n.KeyNavPortForwards), "")
			}, func() {
				ui.Show(func() bool { return len(c.app.PortForwards.Get()) == 0 }, func() {
					theme.EmptyStateIcon(
						theme.IconArrowLeftRight,
						c.app.TLoc(loc, i18n.KeyForwardsEmptyTitle),
						c.app.TLoc(loc, i18n.KeyForwardsEmptyDesc),
						c.app.TLoc(loc, i18n.KeyForwardsNewTitle),
						c.openCreate,
					)
				}, func() {
					ui.Show(func() bool { return len(filteredMemo.Get()) == 0 }, func() {
						theme.EmptyStateIcon(
							theme.IconSearch,
							c.app.TLoc(loc, i18n.KeyCommonNoMatches),
							c.app.TLoc(loc, i18n.KeyCommonTryAnotherSearch),
							"",
							nil,
						)
					}, func() {
						ui.Show(isCompact, func() {
							c.compactCards(filteredMemo)
						}, func() {
							c.desktopTable(filteredMemo)
						})
					})
				})
			})
		})

		c.editorDialog()
	})
}

func (c *forwardsController) desktopTable(filteredMemo *ui.Memo[[]domain.PortForward]) {
	theme.CardChrome(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Height(theme.TableHeaderHeight),
			s.PaddingX(theme.S3),
			s.Align(s.Center),
			s.Gap(theme.S2),
		).Children(func() {
			ui.Row().Style(s.Width(54), s.Shrink(0)).Children(func() {
				theme.CapsLabel("State", s.Color{})
			})
			ui.Row().Style(s.Width(104), s.Shrink(0)).Children(func() {
				theme.CapsLabel("Direction", s.Color{})
			})
			ui.Row().Style(s.Width(76), s.Shrink(0)).Children(func() {
				theme.CapsLabel("Bind", s.Color{})
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(180)).Children(func() {
				theme.CapsLabel("Route", s.Color{})
			})
			ui.Row().Style(s.Width(210), s.Shrink(0)).Children(func() {
				theme.CapsLabel("Traffic", s.Color{})
			})
			ui.Row().Style(s.Width(148), s.Shrink(0), s.Justify(s.End)).Children(func() {
				theme.CapsLabel("Actions", s.Color{})
			})
		})

		theme.Hairline(false)

		ui.Column().Style(s.Width(s.Fill), s.PaddingTop(theme.S1), s.Gap(2)).Children(func() {
			ui.For(filteredMemo, func(pf domain.PortForward) uuid.UUID { return pf.ID }, func(pf domain.PortForward) {
				c.desktopRow(pf)
			})
		})
	}, s.Padding(theme.S2))
}

func (c *forwardsController) desktopRow(pf domain.PortForward) {
	rule := pf
	machineName := c.machineNameFor(rule)
	dirLabel, dirIcon, dirStyle := forwardDirectionBadge(rule.ForwardOrientation)

	statusFn := func() tunnel.TunnelStatus {
		m := c.app.ForwardStatuses.Get()
		if ts, ok := m[rule.ID]; ok {
			return ts
		}
		return tunnel.TunnelStatus{ID: rule.ID, State: tunnel.StateStopped}
	}
	toneFn := func() theme.Tone {
		return tunnelTone(statusFn().State)
	}
	isRunning := func() bool {
		st := statusFn().State
		return st == tunnel.StateActive || st == tunnel.StateStarting
	}

	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(48),
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S1),
		s.Radius(theme.RadiusLG),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if c.selectedID.Get() == rule.ID {
				return theme.CRowSelected
			}
			return s.Transparent
		}),
		s.Hover(s.Background(theme.CRowHover)),
	).OnClick(func() {
		c.selectedID.Set(rule.ID)
	}).ContextMenu(func(m *ui.Menu) {
		c.buildForwardContextMenu(m, rule)
	}).Children(func() {
		// StatusDotHalo
		ui.Row().Style(s.Width(54), s.Shrink(0), s.Align(s.Center)).Children(func() {
			theme.StatusDotHalo(toneFn)
		})

		// Direction Tag
		ui.Row().Style(s.Width(104), s.Shrink(0), s.Align(s.Center)).Children(func() {
			theme.Tag(dirLabel, dirIcon, dirStyle)
		})

		// Bind port (monospace tabular)
		ui.Row().Style(s.Width(76), s.Shrink(0), s.Align(s.Center)).Children(func() {
			ui.Text(fmt.Sprintf(":%d", rule.BindPort)).Style(theme.FCode, s.FontWeight(s.Semibold), theme.FTabular)
		})

		// Route: → server → host:port
		ui.Column().Style(s.Grow(1), s.MinWidth(180), s.Gap(2)).Children(func() {
			ui.Text(fmt.Sprintf("→ %s → %s:%d", machineName, rule.TargetHost, rule.TargetPort)).
				Style(theme.FCode, s.SingleLine(true))
			ui.Show(func() bool { return statusFn().State == tunnel.StateError }, func() {
				ui.Text(func() string { return "Error: " + statusFn().Error }).
					Style(theme.FHelp, s.TextColor(theme.CDanger), s.SingleLine(true))
			})
		})

		// Live tabular connections & bytes stats
		ui.Column().Style(s.Width(210), s.Shrink(0), s.Gap(1)).Children(func() {
			ui.Text(func() string {
				return formatTunnelStatsLine(statusFn())
			}).Style(
				s.FontSize(theme.FontCode),
				theme.FTabular,
				s.SingleLine(true),
				s.TextColor(func() s.Color {
					switch statusFn().State {
					case tunnel.StateActive:
						return theme.CSuccess
					case tunnel.StateStarting:
						return theme.CWarning
					case tunnel.StateError:
						return theme.CDanger
					default:
						return s.Palette.TextMuted
					}
				}),
			)
		})

		// Start/Stop capsule toggle + Edit + Delete
		ui.Row().Style(s.Width(148), s.Shrink(0), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S1)).Children(func() {
			theme.SmallButton(func() string {
				if isRunning() {
					return "Stop"
				}
				return "Start"
			}, theme.ButtonPrimary, func() {
				c.toggleForward(rule.ID)
			})
			theme.IconButton(theme.IconPencil, "Edit", theme.ButtonGhost, theme.ButtonSmall, func() {
				c.openEdit(rule)
			})
			theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
				if err := c.app.DeletePortForward(rule.ID); err != nil {
					c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
					return
				}
				c.app.ShowToast("Deleted port forward", theme.ToneOK)
			})
		})
	})
}

func (c *forwardsController) compactCards(filteredMemo *ui.Memo[[]domain.PortForward]) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		ui.For(filteredMemo, func(pf domain.PortForward) uuid.UUID { return pf.ID }, func(pf domain.PortForward) {
			rule := pf
			machineName := c.machineNameFor(rule)
			dirLabel, dirIcon, dirStyle := forwardDirectionBadge(rule.ForwardOrientation)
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
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						theme.StatusDotHalo(func() theme.Tone { return tunnelTone(statusFn().State) })
						theme.Tag(dirLabel, dirIcon, dirStyle)
						ui.Text(fmt.Sprintf(":%d", rule.BindPort)).Style(theme.FCode, s.FontWeight(s.Semibold), theme.FTabular)
					})
					theme.SmallButton(func() string {
						if isRunning() {
							return "Stop"
						}
						return "Start"
					}, theme.ButtonPrimary, func() {
						c.toggleForward(rule.ID)
					})
				})

				ui.Text(fmt.Sprintf("→ %s → %s:%d", machineName, rule.TargetHost, rule.TargetPort)).Style(theme.FCode)

				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string { return formatTunnelStatsLine(statusFn()) }).Style(theme.FHelp, theme.FTabular)
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
						theme.IconButton(theme.IconPencil, "Edit", theme.ButtonGhost, theme.ButtonSmall, func() {
							c.openEdit(rule)
						})
						theme.IconButton(theme.IconTrash, "Delete", theme.ButtonGhost, theme.ButtonSmall, func() {
							if err := c.app.DeletePortForward(rule.ID); err != nil {
								c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
								return
							}
							c.app.ShowToast("Deleted port forward", theme.ToneOK)
						})
					})
				})
			})
		})
	})
}

func (c *forwardsController) buildForwardContextMenu(m *ui.Menu, rule domain.PortForward) {
	pf := rule
	m.Item("Edit…").Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		c.openEdit(pf)
	})
	m.Item("Duplicate").Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateForward(pf)
	})
	if cmd := c.sshForwardCommand(pf); cmd != "" {
		m.Item("Copy SSH Command").Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			ui.Current().WriteClipboard(cmd)
			c.app.ShowToast("Copied SSH command", theme.ToneOK)
		})
	}
	m.Separator()
	m.Item("Delete").Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		if err := c.app.DeletePortForward(pf.ID); err != nil {
			c.app.ShowToast("Delete failed: "+err.Error(), theme.ToneDanger)
			return
		}
		c.app.ShowToast("Deleted port forward", theme.ToneOK)
	})
}

func (c *forwardsController) editorDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompact(winSize.Get().Width)
	})

	ui.DialogBase(c.editorOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.PaddingTop(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Top
				}
				return theme.S5
			}),
			s.PaddingBottom(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Bottom
				}
				return theme.S5
			}),
			s.PaddingLeft(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Left
				}
				return theme.S5
			}),
			s.PaddingRight(func() float32 {
				if isCompact.Get() {
					return ui.Current().SafeArea().Get().Right
				}
				return theme.S5
			}),
		)
		panel.Style(
			s.Width(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(520)
			}),
			s.Height(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Auto
			}),
			s.MaxHeight(func() s.Length {
				if isCompact.Get() {
					return s.Fill
				}
				return s.Px(740)
			}),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		loc := c.app.Locale.Peek()
		title := c.app.TLoc(loc, i18n.KeyForwardsNewTitle)
		if c.editingID.Peek() != uuid.Nil {
			title = c.app.TLoc(loc, i18n.KeyForwardsEditTitle)
		}

		theme.Sheet(
			title,
			"",
			func() {
				ui.ScrollView().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.MaxHeight(func() s.Length {
						if isCompact.Get() {
							return s.Fill
						}
						return s.Px(500)
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
						// Dynamic route hint matching Tamio PortForwardEditorSheet lead
						ui.Text(func() string {
							if c.orientation.Get() == domain.ForwardRemote {
								return "Server :port → this device → target"
							}
							return "This device :port → server → target"
						}).Style(theme.SubtitleStyle)

						ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
							ui.Row().Style(errorBannerStyle).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
								ui.Text(c.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
							})
						})

						fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsOrientation), func() {
							theme.Segmented(c.orientation, []theme.Option[domain.ForwardOrientation]{
								{Value: domain.ForwardLocal, Label: c.app.TLoc(loc, i18n.KeyForwardsLocalL)},
								{Value: domain.ForwardRemote, Label: c.app.TLoc(loc, i18n.KeyForwardsRemoteR)},
							}, true)
						})

						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
							ui.Column().Style(s.Width(120), s.Shrink(0)).Children(func() {
								fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsBindPort), func() {
									theme.TextField(c.bindPort, "8080", true).Label("Bind Port")
								})
							})
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								ui.DynamicOn(c.machinesDigest, func(_ string) {
									fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsThrough), func() {
										theme.Picker(c.machineID, c.machinePickerOptions()).Style(s.Width(s.Fill))
									})
								})
							})
						})

						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
								fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsTargetHost), func() {
									theme.TextField(c.targetHost, "127.0.0.1", true).Label("Target Host")
								})
							})
							ui.Column().Style(s.Width(120), s.Shrink(0)).Children(func() {
								fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsTargetPort), func() {
									theme.TextField(c.targetPort, "80", true).Label("Target Port")
								})
							})
						})

						// Live equivalent SSH command preview
						ui.Show(func() bool { return c.previewCommand() != "" }, func() {
							fieldBlock(c.app.TLoc(loc, i18n.KeyForwardsEquivCmd), func() {
								theme.Box(func() {
									ui.Text(c.previewCommand).Style(theme.FCode)
								})
							})
						})
					})
				})
			},
			func() {
				theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
					c.editorOpen.Set(false)
				})
				theme.Button(func() string { return c.app.T(i18n.KeyCommonSave) }, theme.ButtonSecondary, func() {
					c.save(false)
				})
				theme.Button(func() string { return c.app.T(i18n.KeyForwardsSaveAndStart) }, theme.ButtonPrimary, func() {
					c.save(true)
				})
			},
		)
	})
}

func (c *forwardsController) machinesDigest() string {
	var b strings.Builder
	for _, m := range c.app.Machines.Get() {
		b.WriteString(m.ID.String())
		b.WriteByte(':')
		b.WriteString(m.Name)
		b.WriteByte(':')
		b.WriteString(m.RemoteAddress)
		b.WriteByte(';')
	}
	return b.String()
}

func (c *forwardsController) machinePickerOptions() []theme.Option[string] {
	all := c.app.Machines.Peek()
	if len(all) == 0 {
		return []theme.Option[string]{{Value: "", Label: "No servers available"}}
	}
	opts := make([]theme.Option[string], 0, len(all))
	for _, m := range all {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = m.RemoteAddress
		}
		opts = append(opts, theme.Option[string]{
			Value: m.ID.String(),
			Label: name,
			Icon:  theme.IconServer,
		})
	}
	return opts
}

func (c *forwardsController) previewCommand() string {
	bp, err1 := strconv.Atoi(strings.TrimSpace(c.bindPort.Get()))
	tp, err2 := strconv.Atoi(strings.TrimSpace(c.targetPort.Get()))
	th := strings.TrimSpace(c.targetHost.Get())
	rawMID := strings.TrimSpace(c.machineID.Get())
	if err1 != nil || err2 != nil || bp < 1 || bp > 65535 || tp < 1 || tp > 65535 || th == "" || rawMID == "" {
		return ""
	}
	mid, err := uuid.Parse(rawMID)
	if err != nil {
		return ""
	}
	pf := domain.PortForward{
		ID:                 uuid.Nil,
		ForwardOrientation: c.orientation.Get(),
		BindPort:           bp,
		TargetHost:         th,
		TargetPort:         tp,
		UsingMachine:       &mid,
	}
	return c.sshForwardCommand(pf)
}

func forwardDirectionBadge(orient domain.ForwardOrientation) (string, theme.IconName, theme.TagStyle) {
	if orient == domain.ForwardRemote {
		return "Remote (-R)", theme.IconArrowLeft, theme.TagWarning
	}
	return "Local (-L)", theme.IconArrowRight, theme.TagAccent
}

func tunnelTone(st tunnel.TunnelState) theme.Tone {
	switch st {
	case tunnel.StateActive:
		return theme.ToneOK
	case tunnel.StateStarting:
		return theme.ToneWarn
	case tunnel.StateError:
		return theme.ToneDanger
	default:
		return theme.ToneNeutral
	}
}

func formatTunnelStatsLine(ts tunnel.TunnelStatus) string {
	switch ts.State {
	case tunnel.StateActive:
		return fmt.Sprintf("Active · %d conns · %s ↓ / %s ↑", ts.ActiveConns, formatBytesShort(ts.BytesIn), formatBytesShort(ts.BytesOut))
	case tunnel.StateStarting:
		return "Starting…"
	case tunnel.StateError:
		return "Error"
	default:
		return "Stopped"
	}
}

func formatBytesShort(b int64) string {
	if b < 0 {
		b = 0
	}
	switch {
	case b >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", float64(b)/(1024*1024*1024))
	case b >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(b)/(1024*1024))
	case b >= 1024:
		return fmt.Sprintf("%.1f KB", float64(b)/1024)
	default:
		return fmt.Sprintf("%d B", b)
	}
}
