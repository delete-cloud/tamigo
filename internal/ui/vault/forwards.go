package vault

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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

	// Bumped on tunnel start/stop failures so switches can resync to actual status
	// even when the running/stopped boolean in ForwardStatuses never changed.
	opTick *ui.Signal[int]

	confirm *ui.Signal[*theme.Confirm]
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
		bindPort:    ui.NewSignal(""),
		targetHost:  ui.NewSignal("127.0.0.1"),
		targetPort:  ui.NewSignal(""),
		editorErr:   ui.NewSignal(""),
		opTick:      ui.NewSignal(0),
		confirm:     ui.NewSignal[*theme.Confirm](nil),
	}
}

func (c *forwardsController) openCreate() {
	c.editingID.Set(uuid.Nil)
	c.orientation.Set(domain.ForwardLocal)
	c.machineID.Set("")
	c.bindPort.Set("")
	c.targetHost.Set("127.0.0.1")
	c.targetPort.Set("")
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
	if pf.BindPort > 0 {
		c.bindPort.Set(strconv.Itoa(pf.BindPort))
	} else {
		c.bindPort.Set("")
	}
	c.targetHost.Set(pf.TargetHost)
	if pf.TargetPort > 0 {
		c.targetPort.Set(strconv.Itoa(pf.TargetPort))
	} else {
		c.targetPort.Set("")
	}
	c.editorErr.Set("")
	c.editorOpen.Set(true)
}

func (c *forwardsController) save(startAfter bool) {
	bindPort, err := strconv.Atoi(strings.TrimSpace(c.bindPort.Peek()))
	if err != nil {
		c.editorErr.Set(text(c.app, "Bind port must be a valid integer (1-65535)", "监听端口必须是 1-65535 的整数"))
		return
	}
	targetPort, err := strconv.Atoi(strings.TrimSpace(c.targetPort.Peek()))
	if err != nil {
		c.editorErr.Set(text(c.app, "Target port must be a valid integer (1-65535)", "目标端口必须是 1-65535 的整数"))
		return
	}
	rawMID := strings.TrimSpace(c.machineID.Peek())
	mid, err := uuid.Parse(rawMID)
	if err != nil || mid == uuid.Nil {
		c.editorErr.Set(text(c.app, "Select a target SSH server for this port forward", "请选择用于转发的 SSH 服务器"))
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

	if startAfter {
		c.startForwardAsync(pf.ID)
	}
}

func (c *forwardsController) startForwardAsync(id uuid.UUID) {
	uiCtx := ui.Current()
	go func() {
		if err := c.app.StartPortForward(context.Background(), id); err != nil {
			uiCtx.Post(func() {
				c.app.ShowToast(text(c.app, "Start tunnel failed: ", "启动隧道失败：")+err.Error(), theme.ToneDanger)
				c.opTick.Set(c.opTick.Peek() + 1)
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
			c.app.ShowToast(text(c.app, "Stop tunnel failed: ", "停止隧道失败：")+err.Error(), theme.ToneDanger)
			c.opTick.Set(c.opTick.Peek() + 1)
		}
		return
	}
	c.startForwardAsync(id)
}

func (c *forwardsController) stopAll() {
	for id, ts := range c.app.ForwardStatuses.Peek() {
		if ts.State == tunnel.StateActive || ts.State == tunnel.StateStarting {
			if err := c.app.StopPortForward(id); err != nil {
				c.app.ShowToast(text(c.app, "Stop tunnel failed: ", "停止隧道失败：")+err.Error(), theme.ToneDanger)
			}
		}
	}
}

func (c *forwardsController) duplicateForward(pf domain.PortForward) {
	cp := pf.SyncContent()
	cp.ID = uuid.New()
	if err := c.app.SavePortForward(cp); err != nil {
		c.app.ShowToast(text(c.app, "Duplicate failed: ", "复制副本失败：")+err.Error(), theme.ToneDanger)
	}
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
	return fmt.Sprintf("ssh %s %d:%s:%d %s", flag, pf.BindPort, pf.TargetHost, pf.TargetPort, m.SSHCommand(nil, false))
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
	if err != nil || mid == uuid.Nil {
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

func (c *forwardsController) fwdParityPickerOptions() []theme.Option[string] {
	loc := c.app.Locale.Get()
	opts := []theme.Option[string]{{Value: "", Label: c.app.TLoc(loc, fwdParityChooseServer)}}
	for _, m := range c.app.Machines.Get() {
		opts = append(opts, theme.Option[string]{Value: m.ID.String(), Label: m.Name})
	}
	return opts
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
			mName := ""
			if pf.UsingMachine != nil {
				for _, m := range c.app.Machines.Get() {
					if m.ID == *pf.UsingMachine {
						mName = m.Name
						break
					}
				}
			}
			hay := strings.ToLower(strings.Join([]string{
				mName,
				strconv.Itoa(pf.BindPort),
				pf.TargetHost,
				strconv.Itoa(pf.TargetPort),
			}, " "))
			if strings.Contains(hay, q) {
				out = append(out, pf)
			}
		}
		return out
	}, nil)

	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})

	return ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
			ui.DynamicOn(isCompact.Get, func(compact bool) {
				if compact {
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
						Compact: &theme.CompactBar{
							Title: func() string { return c.app.TLoc(loc, i18n.KeyNavPortForwards) },
							Subtitle: func() string {
								if n := c.activeCount(); n > 0 {
									if loc == i18n.LocaleZHCN {
										return fmt.Sprintf("%d 条运行中", n)
									}
									return fmt.Sprintf("%d running", n)
								}
								return ""
							},
							Trailing: func() {
								ui.Show(func() bool { return c.activeCount() > 0 }, func() {
									help := "Stop All Tunnels"
									if loc == i18n.LocaleZHCN {
										help = "停止全部隧道"
									}
									theme.IconButton(theme.IconCircleStop, help, theme.ButtonGhost, theme.ButtonRegular, c.stopAll)
								})
							},
						},
					}

					theme.PageScaffold("", tb, true, func() {
						theme.DesktopPageTitle(c.app.TLoc(loc, i18n.KeyNavPortForwards))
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
								c.compactCards(loc, filteredMemo)
							})
						})
					})
					return
				}

				tbDesktop := theme.ToolbarSpec{
					Trailing: func() {
						theme.IconButton(theme.IconCircleStop, c.app.TLoc(loc, fwdParityStopAll), theme.ButtonGhost, theme.ButtonRegular, c.stopAll).Disabled(func() bool { return c.activeCount() == 0 })
					},
					Primary: &theme.ToolbarAction{
						Title:   c.app.TLoc(loc, i18n.KeyForwardsNewTitle),
						Icon:    theme.IconPlus,
						Primary: true,
						OnClick: c.openCreate,
					},
					Search:       c.query,
					SearchPrompt: c.app.TLoc(loc, i18n.KeyForwardsSearch),
					Compact:      nil,
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
					theme.Toolbar(tbDesktop)
					ui.Column().Style(
						s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
						s.PaddingLeft(theme.S6), s.PaddingRight(theme.S6),
						s.PaddingTop(theme.S3), s.PaddingBottom(theme.S6), s.Gap(0),
					).Children(func() {
						ui.Text(c.app.TLoc(loc, fwdParityPageTitle)).Style(theme.FPageTitle, s.TextColor(theme.CInk), s.Height(31), s.Shrink(0), s.SingleLine(true))
						ui.DynamicOn(func() [2]int { return [2]int{len(c.app.PortForwards.Get()), len(filteredMemo.Get())} }, func(st [2]int) {
							switch {
							case st[0] > 0 && st[1] > 0:
								c.fwdParityDesktopTable(loc, filteredMemo)
							case st[0] == 0:
								theme.CardChrome(func() {
									ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S3)).Children(func() {
										theme.Icon(theme.IconArrowRight, 32, theme.CInkTertiary)
										ui.Text(c.app.TLoc(loc, fwdParityEmptyAll)).Style(theme.FSheetTitle, s.TextColor(theme.CInk))
										theme.Button(c.app.TLoc(loc, i18n.KeyForwardsNewTitle), theme.ButtonPrimary, c.openCreate)
									})
								}, s.Width(s.Fill), s.Height(200), s.MarginTop(theme.S5), s.Shrink(0))
							default:
								theme.CardChrome(func() {
									ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.S3)).Children(func() {
										theme.Icon(theme.IconSearch, 32, theme.CInkTertiary)
										ui.Text(c.app.TLoc(loc, i18n.KeyCommonNoMatches)).Style(theme.FSheetTitle, s.TextColor(theme.CInk))
									})
								}, s.Width(s.Fill), s.Height(200), s.MarginTop(theme.S5), s.Shrink(0))
							}
						})
					})
				})
			})
		})

		c.editorDialog()
		theme.ConfirmDialog(c.confirm)
	})
}

func fwdParityColumnAttrs(col int) []s.Attr {
	switch col {
	case 0:
		return []s.Attr{s.Width(120), s.Shrink(0)}
	case 1:
		return []s.Attr{s.Width(90), s.Shrink(0)}
	case 2:
		return []s.Attr{s.Width(180), s.Shrink(0)}
	case 3:
		return []s.Attr{s.Width(200), s.Grow(1), s.Shrink(1), s.MinWidth(80)}
	case 4:
		return []s.Attr{s.Width(100), s.Shrink(0)}
	default:
		return []s.Attr{s.Width(60), s.Shrink(0)}
	}
}

func (c *forwardsController) fwdParityDesktopTable(loc i18n.Locale, filteredMemo *ui.Memo[[]domain.PortForward]) {
	theme.CardChrome(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Height(theme.TableHeaderHeight), s.Shrink(0),
				s.Align(s.Center), s.PaddingLeft(theme.S1), s.PaddingRight(theme.S1),
			).Children(func() {
				keys := []i18n.Key{fwdParityColDirection, fwdParityColBind, fwdParityColThrough, fwdParityColTarget, fwdParityColStatus}
				for col, key := range keys {
					ui.Row().Style(append(fwdParityColumnAttrs(col), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
						ui.Text(c.app.TLoc(loc, key)).Style(s.FontSize(12), s.TextColor(theme.CInkTertiary), s.SingleLine(true))
					})
				}
				ui.Column().Style(fwdParityColumnAttrs(5)...)
			})

			theme.Hairline(false)

			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
					ui.For(filteredMemo, func(pf domain.PortForward) uuid.UUID { return pf.ID }, func(pf domain.PortForward) {
						c.fwdParityDesktopRow(loc, pf)
					})
				})
			})
		})
	}, s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.MarginTop(theme.S5), s.Padding(theme.S2)).Focusable().OnShortcut(ui.Cmd, ui.KeyBackspace, func() {
		c.fwdParityDeleteSelected()
	})
}

func (c *forwardsController) fwdParityDesktopRow(loc i18n.Locale, pf domain.PortForward) {
	ui.Row().Style(s.Width(s.Fill), s.Height(theme.TableRowHeight), s.Shrink(0), s.PaddingLeft(4), s.PaddingRight(4), s.Align(s.Center)).Children(func() {
		ui.Row().Style(
			s.Width(s.Fill), s.Grow(1), s.Height(38), s.Radius(7), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(func() s.Color {
				if c.selectedID.Get() == pf.ID {
					return theme.CRowSelected
				}
				return s.Transparent
			}),
		).OnClick(func() {
			c.selectedID.Set(pf.ID)
		}).ContextMenu(func(m *ui.Menu) {
			c.fwdParityDesktopMenu(m, loc, pf)
		}).Children(func() {
			ui.Row().Style(append(fwdParityColumnAttrs(0), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
				if pf.ForwardOrientation == domain.ForwardRemote {
					theme.Tag(c.app.TLoc(loc, fwdParityRemoteTag), "", theme.TagNeutral)
				} else {
					theme.Tag(c.app.TLoc(loc, fwdParityLocalTag), "", theme.TagAccent)
				}
			})
			ui.Row().Style(append(fwdParityColumnAttrs(1), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
				ui.Text(fmt.Sprintf(":%d", pf.BindPort)).Style(theme.FCode, s.TextColor(theme.CInk))
			})
			ui.Row().Style(append(fwdParityColumnAttrs(2), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
				ui.Text(func() string {
					for _, m := range c.app.Machines.Get() {
						if pf.UsingMachine != nil && m.ID == *pf.UsingMachine {
							if m.Name != "" {
								return m.Name
							}
							return "—"
						}
					}
					return "—"
				}).Style(theme.FBody, s.TextColor(theme.CInk), s.SingleLine(true))
			})
			ui.Row().Style(append(fwdParityColumnAttrs(3), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
				ui.Text(fmt.Sprintf("%s:%d", pf.TargetHost, pf.TargetPort)).Style(theme.FCode, s.TextColor(theme.CInk), s.SingleLine(true))
			})
			ui.Row().Style(append(fwdParityColumnAttrs(4), s.PaddingLeft(6), s.Align(s.Center), s.Justify(s.Start))...).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Shrink(0), s.Background(func() s.Color {
						if forwardRunning(c.app.ForwardStatuses.Get()[pf.ID].State) {
							return theme.CSuccess
						}
						return theme.CInkTertiary
					}))
					ui.Text(func() string {
						if forwardRunning(c.app.ForwardStatuses.Get()[pf.ID].State) {
							return c.app.TLoc(loc, fwdParityActive)
						}
						return c.app.TLoc(loc, fwdParityOff)
					}).Style(theme.FHelp, s.TextColor(func() s.Color {
						if forwardRunning(c.app.ForwardStatuses.Get()[pf.ID].State) {
							return theme.CSuccess
						}
						return theme.CInkTertiary
					}), s.SingleLine(true))
				})
			})
			ui.Row().Style(append(fwdParityColumnAttrs(5), s.PaddingLeft(0), s.PaddingRight(8), s.Justify(s.End), s.Align(s.Center))...).Children(func() {
				ui.DynamicOn(func() bool { return forwardRunning(c.app.ForwardStatuses.Get()[pf.ID].State) }, func(on bool) {
					localSig := ui.NewSignal(on)
					ui.Watch(func() int { return c.opTick.Get() }, func(tick, _ int) {
						if tick > 0 {
							localSig.Set(forwardRunning(c.app.ForwardStatuses.Peek()[pf.ID].State))
						}
					})
					ui.Switch(localSig, "").Label(fmt.Sprintf("Toggle forward :%d", pf.BindPort)).OnChange(func() {
						if forwardRunning(c.app.ForwardStatuses.Peek()[pf.ID].State) != localSig.Peek() {
							c.toggleForward(pf.ID)
						}
					})
				})
			})
		})
	})
}

func (c *forwardsController) fwdParityDesktopMenu(m *ui.Menu, loc i18n.Locale, pf domain.PortForward) {
	m.Item(c.app.TLoc(loc, fwdParityEditEllipsis)).Disabled(forwardRunning(c.app.ForwardStatuses.Peek()[pf.ID].State)).OnClick(func() { c.openEdit(pf) })
	m.Item(c.app.TLoc(loc, fwdParityDuplicate)).OnClick(func() { c.duplicateForward(pf) })
	cmd := c.sshForwardCommand(pf)
	m.Item(c.app.TLoc(loc, fwdParityCopySSH)).Disabled(cmd == "").OnClick(func() { ui.Current().WriteClipboard(cmd) })
	m.Separator()
	m.Item(c.app.TLoc(loc, fwdParityDeleteEllipsis)).Danger().OnClick(func() { c.deleteForwardDesktop(pf) })
}

func (c *forwardsController) deleteForwardDesktop(pf domain.PortForward) {
	loc := c.app.Locale.Peek()
	c.confirm.Set(&theme.Confirm{
		Title:   fmt.Sprintf(c.app.TLoc(loc, fwdParityDeleteMsg), pf.BindPort),
		Message: "",
		Cancel:  c.app.TLoc(loc, i18n.KeyCommonCancel),
		Action:  c.app.TLoc(loc, i18n.KeyCommonDelete),
		OnConfirm: func() {
			if err := c.app.DeletePortForward(pf.ID); err != nil {
				c.app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
			}
		},
	})
}

func (c *forwardsController) fwdParityDeleteSelected() {
	if c.selectedID.Peek() == uuid.Nil || c.editorOpen.Peek() || c.app.Locked.Peek() {
		return
	}
	for _, pf := range c.app.PortForwards.Peek() {
		if pf.ID == c.selectedID.Peek() {
			c.deleteForwardDesktop(pf)
			return
		}
	}
}

func (c *forwardsController) buildForwardContextMenu(m *ui.Menu, rule domain.PortForward) {
	pf := rule
	m.Item(text(c.app, "Edit…", "编辑…")).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		c.openEdit(pf)
	})
	m.Item(c.app.TPeek(i18n.KeyCommonDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateForward(pf)
	})
	if cmd := c.sshForwardCommand(pf); cmd != "" {
		m.Item(text(c.app, "Copy SSH Command", "复制 SSH 命令")).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			ui.Current().WriteClipboard(cmd)
			c.app.ShowToast(text(c.app, "Copied SSH command", "已复制 SSH 命令"), theme.ToneOK)
		})
	}
	m.Separator()
	m.Item(c.app.TPeek(i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		c.deleteForward(pf)
	})
}

func (c *forwardsController) editorDialog() {
	winSize := ui.Current().Size()
	isCompact := ui.NewMemo(func() bool {
		return theme.IsCompactSize(winSize.Get())
	})
	validMemo := ui.NewMemo(func() bool {
		bp, e1 := strconv.Atoi(strings.TrimSpace(c.bindPort.Get()))
		tp, e2 := strconv.Atoi(strings.TrimSpace(c.targetPort.Get()))
		mid, e3 := uuid.Parse(strings.TrimSpace(c.machineID.Get()))
		orient := c.orientation.Get()
		return e1 == nil && bp >= 1 && bp <= 65535 &&
			e2 == nil && tp >= 1 && tp <= 65535 &&
			strings.TrimSpace(c.targetHost.Get()) != "" &&
			e3 == nil && mid != uuid.Nil &&
			(orient == domain.ForwardLocal || orient == domain.ForwardRemote)
	})
	optsMemo := ui.NewMemoFunc(func() []theme.Option[string] { return c.fwdParityPickerOptions() }, nil)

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
				return s.Px(420)
			}),
			s.MaxWidth(s.Fill),
			s.MaxHeight(s.Fill),
			s.Padding(0),
			s.Gap(0),
			s.Background(theme.CSurfaceSolid),
			s.Radius(theme.RadiusCard),
			s.Overflow(s.Clip),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Opacity: true, Pose: true}),
			s.Enter(s.Opacity(0), s.Scale(0.96)),
			s.Exit(s.Opacity(0), s.Scale(0.96)),
		)

		panel.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(0)).Children(func() {
				ui.DynamicOn(c.app.Locale.Get, func(loc i18n.Locale) {
					ui.Column().Style(
						s.Width(s.Fill), s.Shrink(0),
						s.PaddingTop(16), s.PaddingLeft(20), s.PaddingRight(20),
						s.Gap(2), s.MarginBottom(theme.S3),
					).Children(func() {
						ui.Text(func() string {
							if c.editingID.Get() == uuid.Nil {
								return c.app.TLoc(loc, i18n.KeyForwardsNewTitle)
							}
							return c.app.TLoc(loc, i18n.KeyForwardsEditTitle)
						}).Style(theme.FSheetTitle, s.TextColor(theme.CInk))
						ui.Text(func() string {
							if c.orientation.Get() == domain.ForwardRemote {
								return c.app.TLoc(loc, fwdParityLeadRemote)
							}
							return c.app.TLoc(loc, fwdParityLeadLocal)
						}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
					})
					theme.Hairline(false)

					ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
						ui.Column().Style(
							s.Width(s.Fill), s.Gap(14),
							s.PaddingLeft(theme.S5), s.PaddingRight(theme.S5),
							s.PaddingTop(theme.S4), s.PaddingBottom(theme.S2),
						).Children(func() {
							ui.Show(func() bool { return c.editorErr.Get() != "" }, func() {
								ui.Row().Style(errorBannerStyle).Children(func() {
									theme.Icon(theme.IconTriangleAlert, 14, theme.CDanger)
									ui.Text(c.editorErr).Style(theme.FHelp, s.TextColor(theme.CDanger))
								})
							})

							snipParityFormField(c.app.TLoc(loc, fwdParityOrientationCaption), func() {
								theme.Tabs(c.orientation, []theme.Option[domain.ForwardOrientation]{
									{Value: domain.ForwardLocal, Label: c.app.TLoc(loc, fwdParityListenLocal)},
									{Value: domain.ForwardRemote, Label: c.app.TLoc(loc, fwdParityListenRemote)},
								}).Style(s.Width(s.Fill), s.Height(28))
							}, s.Shrink(0))

							ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Shrink(0)).Children(func() {
								snipParityFormField(c.app.TLoc(loc, fwdParityBindPortCaption), func() {
									theme.TextField(c.bindPort, "5433", true).Label("Bind Port")
								}, s.Grow(1), s.MinWidth(0))
								snipParityFormField(c.app.TLoc(loc, fwdParityForwardThrough), func() {
									ui.DynamicOn(func() string {
										opts := optsMemo.Get()
										var b strings.Builder
										for _, o := range opts {
											b.WriteString(o.Value)
											b.WriteByte('=')
											b.WriteString(o.Label)
											b.WriteByte('\n')
										}
										return b.String()
									}, func(_ string) {
										theme.Picker(c.machineID, optsMemo.Peek()).Style(s.Width(s.Fill))
									})
								}, s.Grow(1), s.MinWidth(0))
							})

							ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Shrink(0)).Children(func() {
								snipParityFormField(c.app.TLoc(loc, fwdParityTargetHostCaption), func() {
									theme.TextField(c.targetHost, "127.0.0.1", true).Label("Target Host")
								}, s.Grow(1), s.MinWidth(0))
								snipParityFormField(c.app.TLoc(loc, fwdParityTargetPortCaption), func() {
									theme.TextField(c.targetPort, "5432", true).Label("Target Port")
								}, s.Grow(1), s.MinWidth(0))
							})

							snipParityFormField(c.app.TLoc(loc, fwdParityEquivCaption), func() {
								ui.Row().Style(
									s.Width(s.Fill), s.Height(28), s.PaddingLeft(8), s.PaddingRight(8),
									s.Radius(theme.RadiusLG), s.Background(theme.CFill6), s.Align(s.Center),
								).Children(func() {
									ui.Text(func() string { return c.previewCommand() }).Style(theme.FCode, s.SingleLine(true), s.TextColor(theme.CInk))
								})
							}, s.Shrink(0))
						})
					})
					theme.Hairline(false)

					ui.Column().Style(
						s.Width(s.Fill), s.Height(56), s.Shrink(0),
						s.PaddingLeft(20), s.PaddingRight(20), s.PaddingBottom(12), s.Justify(s.End),
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
							ui.Spacer()
							theme.Button(c.app.TLoc(loc, i18n.KeyCommonCancel), theme.ButtonSecondary, func() {
								c.editorErr.Set("")
								c.editorOpen.Set(false)
							})
							theme.Button(c.app.TLoc(loc, i18n.KeyCommonSave), theme.ButtonSecondary, func() {
								c.save(false)
							}).Disabled(func() bool { return !validMemo.Get() })
							theme.Button(c.app.TLoc(loc, i18n.KeyForwardsSaveAndStart), theme.ButtonPrimary, func() {
								c.save(true)
							}).Disabled(func() bool { return !validMemo.Get() })
						})
					})
				})
			})
		})
	})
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
