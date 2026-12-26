package vault

import (
	"fmt"
	"slices"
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

const (
	mswipeParityKeyOpenMonitor           i18n.Key = "mswipe.parity.open_monitor"
	mswipeParityKeyOpenFiles             i18n.Key = "mswipe.parity.open_files"
	mswipeParityKeyDuplicate             i18n.Key = "mswipe.parity.duplicate"
	mswipeParityKeyCopyAddress           i18n.Key = "mswipe.parity.copy_address"
	mswipeParityKeyCopySSHCommand        i18n.Key = "mswipe.parity.copy_ssh_command"
	mswipeParityKeyForgetHostKeyEllipsis i18n.Key = "mswipe.parity.forget_host_key_ellipsis"
	mswipeParityKeyForget                i18n.Key = "mswipe.parity.forget"
	mswipeParityKeyCopyPublicKey         i18n.Key = "mswipe.parity.copy_public_key"
	mswipeParityKeyRunEllipsis           i18n.Key = "mswipe.parity.run_ellipsis"
	mswipeParityKeyCopyCommand           i18n.Key = "mswipe.parity.copy_command"
	mswipeParityKeyContinue              i18n.Key = "mswipe.parity.continue"
	mswipeParityKeyCopyName              i18n.Key = "mswipe.parity.copy_name"
	mswipeParityKeyCopyPath              i18n.Key = "mswipe.parity.copy_path"
	mswipeParityKeyRename                i18n.Key = "mswipe.parity.rename"
	mswipeParityKeyDownload              i18n.Key = "mswipe.parity.download"
	mswipeParityKeyTooLargeToEdit        i18n.Key = "mswipe.parity.too_large_to_edit"
	mswipeParityKeyNoServer              i18n.Key = "mswipe.parity.no_server"
	mswipeParityKeyDuplicateTitle        i18n.Key = "mswipe.parity.duplicate_title"
	mswipeParityKeyDeleteNamedTitle      i18n.Key = "mswipe.parity.delete_named_title"
	mswipeParityKeyDeleteServersTitle    i18n.Key = "mswipe.parity.delete_servers_title"
	mswipeParityKeyDeleteForwardsNote    i18n.Key = "mswipe.parity.delete_forwards_note"
	mswipeParityKeyForgetHostKeyTitle    i18n.Key = "mswipe.parity.forget_host_key_title"
	mswipeParityKeyForgetHostKeyMsg      i18n.Key = "mswipe.parity.forget_host_key_msg"
	mswipeParityKeyDeleteIdentityTitle   i18n.Key = "mswipe.parity.delete_identity_title"
	mswipeParityKeyIdentityUsersOne      i18n.Key = "mswipe.parity.identity_users_one"
	mswipeParityKeyIdentityUsersMany     i18n.Key = "mswipe.parity.identity_users_many"
	mswipeParityKeyIdentityNoUsers       i18n.Key = "mswipe.parity.identity_no_users"
	mswipeParityKeySnippetEmpty          i18n.Key = "mswipe.parity.snippet_empty"
	mswipeParityKeyDeleteSnippetUntitled i18n.Key = "mswipe.parity.delete_snippet_untitled"
	mswipeParityKeyDeleteForwardTitle    i18n.Key = "mswipe.parity.delete_forward_title"
	mswipeParityKeyConfirmDeleteFile     i18n.Key = "mswipe.parity.confirm_delete_file"
)

// text returns en or zh for the current language, for handlers and menus.
func text(app *state.AppState, en, zh string) string {
	return agentText(app.Locale.Peek(), en, zh)
}

// narrowForm reports, reactively, whether two fields no longer fit side by
// side. A phone held sideways still has the width for them.
func narrowForm() bool { return theme.IsCompact(ui.Current().Size().Get().Width) }

// fieldPair lays out two form fields in a row, or one under the other where
// it is narrow. A width of 0 takes the room the other field leaves.
func fieldPair(firstWidth, secondWidth float32, first, second func()) {
	column := func(width float32, field func()) {
		size := s.Of(s.Grow(1), s.MinWidth(0))
		if width > 0 {
			size = s.Of(s.Width(width), s.Shrink(0))
		}
		ui.Column().Style(size, s.When(narrowForm, s.Width(s.Fill))).Children(field)
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S3), s.When(narrowForm, s.Direction(s.Vertical))).Children(func() {
		column(firstWidth, first)
		column(secondWidth, second)
	})
}

// confirmDelete runs del, on a phone only once it was confirmed: there it
// sits in a menu under a finger instead of behind a precise pointer.
func confirmDelete(app *state.AppState, req *ui.Signal[*theme.Confirm], name, detail string, del func()) {
	if !theme.IsCompactSize(ui.Current().Size().Peek()) {
		del()
		return
	}
	message := text(app, "This can't be undone.", "此操作无法撤销。")
	if detail != "" {
		message = detail + "\n" + message
	}
	req.Set(&theme.Confirm{
		Title:     fmt.Sprintf(text(app, "Delete “%s”?", "删除“%s”？"), name),
		Message:   message,
		Cancel:    app.TPeek(i18n.KeyCommonCancel),
		Action:    app.TPeek(i18n.KeyCommonDelete),
		OnConfirm: del,
	})
}

func moreActionsLabel(app *state.AppState, name string) func() string {
	return func() string {
		return agentText(app.Locale.Get(), "More actions for ", "更多操作：") + name
	}
}

// tapArea is the part of a phone card that opens the item for editing.
func tapArea(label string, onClick func(), children func()) {
	ui.ButtonBase().Label(label).Style(
		s.Grow(1),
		s.MinWidth(0),
		s.MinHeight(theme.TouchTarget),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Start),
		s.Gap(theme.S3),
		s.Radius(theme.RadiusLG),
		s.Background(s.Transparent),
		s.BorderWidth(0),
		s.Pressed(s.Background(theme.CFill7)),
	).OnClick(onClick).Children(children)
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// Snippets

func (c *snippetsController) groupLabel(loc i18n.Locale, group string) string {
	if group == snippetGroupAll {
		return c.app.TLoc(loc, i18n.KeyCommonAll)
	}
	return group
}

func (c *snippetsController) groupChips(loc i18n.Locale, groups *ui.Memo[[]string], effective *ui.Memo[string]) {
	ui.Show(func() bool { return len(groups.Get()) > 1 }, func() {
		theme.ChipRow(func() {
			ui.For(groups, func(g string) string { return g }, func(g string) {
				theme.Chip(c.groupLabel(loc, g), "", func() bool { return effective.Get() == g }, func() { c.selectedGroup.Set(g) })
			})
		})
	})
}

// snippetCard is the phone form of a snippet: what it runs, the two ways to
// run it as full-size buttons, and everything else in a menu.
func (c *snippetsController) snippetCard(item domain.Snippet) {
	card := theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
			tapArea(item.Name, func() { c.openEdit(item) }, func() {
				theme.SymbolTile(resolveSnippetIcon(item), 36, true)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
					ui.Text(item.Name).Style(s.FontSize(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(2))
					if sub := joinNonEmpty(item.Group, item.Comment); sub != "" {
						ui.Text(sub).Style(theme.FHelp, s.MaxLines(2))
					}
				})
			})
			theme.MoreButton(moreActionsLabel(c.app, item.Name), func(m *ui.Menu) { c.snippetItems(m, item) })
		})

		ui.Box().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.PaddingY(9), s.Radius(theme.RadiusLG),
			s.Background(theme.CSnippetBg), s.BorderWidth(.5), s.BorderColor(theme.CFill6)).Children(func() {
			ui.Text(strings.TrimSpace(item.Code)).Style(s.Font("monospace"), s.FontSize(13), s.TextColor(theme.CSnippetFg), s.MaxLines(3))
		})

		// One clear primary action per card; batch run sits beside it as a
		// quiet text action so a list of cards does not read as a wall of pills.
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
			// Keep both labels intact on a 320pt phone without shrinking the hit areas.
			narrow := s.When(func() bool { return ui.Current().Size().Get().Width < 360 }, s.PaddingX(theme.S1), s.Gap(theme.S1))
			runStyle := s.Of(s.Grow(1), s.MinWidth(0), s.PaddingX(theme.S3), s.Background(theme.CAccentFill),
				s.TextColor(s.LightDark(s.Hex("#3937AF"), s.Hex("#BCBBFF"))), s.FontWeight(s.Semibold), s.Pressed(s.Opacity(.72)), narrow)
			run := func() string { return c.app.T(i18n.KeySnippetsRunInTerm) }
			// With several servers, ask which one: the command runs at once.
			ui.Show(func() bool { return len(c.app.Machines.Get()) > 1 }, func() {
				theme.ButtonWith(run, theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonRegular, nil).Label(run).Style(runStyle).Menu(func(m *ui.Menu) {
					for _, mach := range c.app.Machines.Peek() {
						m.Item(machineDisplayName(mach)).Icon(theme.MenuIcon(theme.IconServer)).OnClick(func() {
							c.app.OpenTerminalWithSnippet(mach.ID, item.Code)
						})
					}
				})
			}, func() {
				theme.ButtonWith(run, theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonRegular, func() { c.runInTerminal(item) }).Label(run).Style(runStyle)
			})
			batch := func() string { return c.app.T(i18n.KeySnippetsBatchRun) }
			theme.ButtonWith(batch, theme.IconPlay, theme.ButtonGhost, theme.ButtonRegular, func() {
				c.openBatch(item)
			}).Label(batch).Style(s.Shrink(0), s.PaddingX(theme.S3), s.Background(s.Transparent), s.TextColor(s.Palette.Text),
				s.FontWeight(s.Medium), s.Pressed(s.Background(theme.CFill6)), narrow)
		})
	})
	card.ContextMenu(func(m *ui.Menu) { mswipeParitySnippetContextMenu(c, m, item) })
}

func machineDisplayName(m domain.Machine) string {
	if name := strings.TrimSpace(m.Name); name != "" {
		return name
	}
	return m.RemoteAddress
}

func mswipeParityRunSnippet(c *snippetsController, item domain.Snippet) {
	if strings.TrimSpace(item.Code) == "" {
		c.app.ShowToast(c.app.TPeek(mswipeParityKeySnippetEmpty), theme.ToneDanger)
		return
	}
	c.runInTerminal(item)
}

func mswipeParitySnippetContextMenu(c *snippetsController, m *ui.Menu, item domain.Snippet) {
	app := c.app
	// SnippetView.swift.txt:149-167: flat 5 items, NO internal separators.
	m.Item(app.TPeek(mswipeParityKeyRunEllipsis)).Icon(theme.MenuIcon(theme.IconPlay)).OnClick(func() {
		mswipeParityRunSnippet(c, item)
	})
	m.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		c.openEdit(item)
	})
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateSnippet(item) // real SaveSnippet copy + toast, no fake confirm
	})
	m.Item(app.TPeek(mswipeParityKeyCopyCommand)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		c.copyCommand(item) // WriteClipboard(item.Code) + generic "Copied command" toast
	})
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		c.deleteSnippet(item) // compact confirmDelete -> Delete “name”? + Danger Delete
	})
	// Tamigo extras after one separator.
	m.Separator()
	m.Item(app.TPeek(i18n.KeySnippetsRunInTerm)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		mswipeParityRunSnippet(c, item)
	})
	m.Item(app.TPeek(i18n.KeySnippetsBatchRun)).Icon(theme.MenuIcon(theme.IconPlay)).OnClick(func() {
		c.openBatch(item)
	})
}

func (c *snippetsController) snippetItems(m *ui.Menu, item domain.Snippet) {
	app := c.app
	// More menu mirrors Tamio actions first, then Tamigo Batch Run; keeps exact "Delete" label.
	m.Item(app.TPeek(mswipeParityKeyRunEllipsis)).Icon(theme.MenuIcon(theme.IconPlay)).OnClick(func() {
		mswipeParityRunSnippet(c, item)
	})
	m.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		c.openEdit(item)
	})
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateSnippet(item)
	})
	m.Item(app.TPeek(mswipeParityKeyCopyCommand)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		c.copyCommand(item)
	})
	m.Item(app.TPeek(i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		c.deleteSnippet(item)
	})
	m.Separator()
	m.Item(app.TPeek(i18n.KeySnippetsBatchRun)).Icon(theme.MenuIcon(theme.IconPlay)).OnClick(func() {
		c.openBatch(item)
	})
}

func (c *snippetsController) copyCommand(item domain.Snippet) {
	ui.Current().WriteClipboard(item.Code)
	c.app.ShowToast(text(c.app, "Copied command", "已复制命令"), theme.ToneOK)
}

func (c *snippetsController) deleteSnippet(item domain.Snippet) {
	confirmDelete(c.app, c.confirm, item.Name, "", func() {
		if err := c.app.DeleteSnippet(item.ID); err != nil {
			c.app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
			return
		}
		c.app.ShowToast(text(c.app, "Deleted snippet ", "已删除片段 ")+item.Name, theme.ToneOK)
	})
}

// Port forwards

func forwardRunning(st tunnel.TunnelState) bool {
	return st == tunnel.StateActive || st == tunnel.StateStarting
}

func (c *forwardsController) activeCount() int {
	n := 0
	for _, ts := range c.app.ForwardStatuses.Get() {
		if forwardRunning(ts.State) {
			n++
		}
	}
	return n
}

// statsLine describes a tunnel's state in the current language.
func (c *forwardsController) statsLine(ts tunnel.TunnelStatus) string {
	if c.app.Locale.Get() != i18n.LocaleZHCN {
		return formatTunnelStatsLine(ts)
	}
	switch ts.State {
	case tunnel.StateActive:
		return fmt.Sprintf("运行中 · %d 个连接 · %s ↓ / %s ↑", ts.ActiveConns, formatBytesShort(ts.BytesIn), formatBytesShort(ts.BytesOut))
	case tunnel.StateStarting:
		return "正在启动…"
	case tunnel.StateError:
		return "出错"
	default:
		return "已停止"
	}
}

func (c *forwardsController) deleteForward(rule domain.PortForward) {
	name := fmt.Sprintf(":%d → %s:%d", rule.BindPort, rule.TargetHost, rule.TargetPort)
	detail := ""
	if forwardRunning(c.app.ForwardStatuses.Peek()[rule.ID].State) {
		detail = text(c.app, "The running tunnel is stopped.", "正在运行的隧道会被停止。")
	}
	confirmDelete(c.app, c.confirm, name, detail, func() {
		if err := c.app.DeletePortForward(rule.ID); err != nil {
			c.app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
			return
		}
		c.app.ShowToast(text(c.app, "Deleted port forward", "已删除端口转发"), theme.ToneOK)
	})
}

// compactCards renders the rules on a phone: the port and its direction,
// the route in full, and one button that starts or stops the tunnel.
func (c *forwardsController) compactCards(loc i18n.Locale, rules *ui.Memo[[]domain.PortForward]) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		ui.For(rules, func(pf domain.PortForward) uuid.UUID { return pf.ID }, func(rule domain.PortForward) {
			status := func() tunnel.TunnelStatus {
				if ts, ok := c.app.ForwardStatuses.Get()[rule.ID]; ok {
					return ts
				}
				return tunnel.TunnelStatus{ID: rule.ID, State: tunnel.StateStopped}
			}
			port := fmt.Sprintf(":%d", rule.BindPort)
			_, dirIcon, dirStyle := forwardDirectionBadge(rule.ForwardOrientation)
			direction := c.app.TLoc(loc, i18n.KeyForwardsLocalL)
			if rule.ForwardOrientation == domain.ForwardRemote {
				direction = c.app.TLoc(loc, i18n.KeyForwardsRemoteR)
			}

			card := theme.Card(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
					tapArea(c.app.TLoc(loc, i18n.KeyForwardsEditTitle)+" "+port, func() {
						if !forwardRunning(status().State) {
							c.openEdit(rule)
						}
					}, func() {
						theme.StatusDotHalo(func() theme.Tone { return tunnelTone(status().State) })
						ui.Text(port).Style(s.Font("monospace"), s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), theme.FTabular)
						theme.Tag(direction, dirIcon, dirStyle)
					})
					theme.MoreButton(moreActionsLabel(c.app, port), func(m *ui.Menu) { mswipeParityForwardMoreMenu(c, m, rule) })
				})
				ui.Text(func() string {
					name := c.machineNameFor(rule)
					if rule.UsingMachine == nil {
						name = c.app.TLoc(loc, mswipeParityKeyNoServer)
					}
					return fmt.Sprintf("→ %s → %s:%d", name, rule.TargetHost, rule.TargetPort)
				}).Style(theme.FCode)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						ts := status()
						if ts.State == tunnel.StateError && ts.Error != "" {
							return c.statsLine(ts) + " · " + ts.Error
						}
						return c.statsLine(ts)
					}).Style(theme.FHelp, theme.FTabular, s.Grow(1), s.MinWidth(0), s.MaxLines(3), s.TextColor(func() s.Color {
						if status().State == tunnel.StateError {
							return theme.CDanger
						}
						return s.Palette.TextMuted
					}))
					on := ui.NewSignal(false)
					ui.Watch(func() bool { return forwardRunning(status().State) }, func(running bool, _ bool) { on.Set(running) })
					ui.Watch(func() int { return c.opTick.Get() }, func(tick, _ int) {
						if tick > 0 {
							on.Set(forwardRunning(c.app.ForwardStatuses.Peek()[rule.ID].State))
						}
					})
					toggleLabel := func() string {
						if forwardRunning(status().State) {
							return c.app.T(i18n.KeyCommonStop)
						}
						return c.app.T(i18n.KeyCommonStart)
					}
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.Shrink(0)).Children(func() {
						ui.Switch(on, "").Label(toggleLabel).Style(
							s.Width(44), s.Height(44), s.Shrink(0), s.Direction(s.Horizontal), s.Justify(s.Center), s.Align(s.Center),
						).OnChange(func() { c.toggleForward(rule.ID) })
						ui.Text(toggleLabel).Style(theme.FHelp, s.FontWeight(s.Medium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(0))
					})
				})
			})
			card.ContextMenu(func(m *ui.Menu) { mswipeParityForwardContextMenu(c, m, rule) })
		})
	})
}

func mswipeParityForwardMoreMenu(c *forwardsController, m *ui.Menu, rule domain.PortForward) {
	app := c.app
	running := forwardRunning(app.ForwardStatuses.Peek()[rule.ID].State)
	m.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).Disabled(running).OnClick(func() {
		if forwardRunning(app.ForwardStatuses.Peek()[rule.ID].State) {
			return
		}
		c.openEdit(rule)
	})
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateForward(rule)
	})
	if cmd := c.sshForwardCommand(rule); cmd != "" {
		m.Item(app.TPeek(mswipeParityKeyCopySSHCommand)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			ui.Current().WriteClipboard(cmd)
			app.ShowToast(text(c.app, "Copied SSH command", "已复制 SSH 命令"), theme.ToneOK)
		})
	}
	m.Separator()
	// Exact "Delete" label + existing confirmDelete flow required by vault_test.go.
	m.Item(app.TPeek(i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		c.deleteForward(rule)
	})
}

func mswipeParityForwardContextMenu(c *forwardsController, m *ui.Menu, rule domain.PortForward) {
	app := c.app
	running := forwardRunning(app.ForwardStatuses.Peek()[rule.ID].State)
	m.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).Disabled(running).OnClick(func() {
		if forwardRunning(app.ForwardStatuses.Peek()[rule.ID].State) {
			return
		}
		c.openEdit(rule)
	})
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		c.duplicateForward(rule)
	})
	if cmd := c.sshForwardCommand(rule); cmd != "" {
		m.Item(app.TPeek(mswipeParityKeyCopySSHCommand)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			ui.Current().WriteClipboard(cmd)
			app.ShowToast(text(c.app, "Copied SSH command", "已复制 SSH 命令"), theme.ToneOK)
		})
	}
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		c.confirm.Set(&theme.Confirm{
			Title:  app.TfPeek(mswipeParityKeyDeleteForwardTitle, rule.BindPort),
			Cancel: app.TPeek(i18n.KeyCommonCancel),
			Action: app.TPeek(i18n.KeyCommonDelete),
			OnConfirm: func() {
				if err := app.DeletePortForward(rule.ID); err != nil {
					app.ShowToast(text(c.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
					return
				}
				app.ShowToast(text(c.app, "Deleted port forward", "已删除端口转发"), theme.ToneOK)
			},
		})
	})
}

// Identities

func (c *identitiesController) copyPublicKey(pub string) {
	ui.Current().WriteClipboard(pub)
	c.app.ShowToast(c.app.TPeek(i18n.KeyIdentitiesCopiedPubKey), theme.ToneOK)
}

// askDeleteIdentity names the servers that sign in with the identity.
func (c *identitiesController) askDeleteIdentity(red domain.RedactedIdentity) {
	users := c.machinesUsingIdentityPeek(red.ID)
	var msg string
	switch len(users) {
	case 0:
		msg = c.app.TPeek("identities.parity.delete_unused")
	case 1:
		msg = c.app.TPeek("identities.parity.delete_used_one")
	default:
		msg = c.app.TfPeek("identities.parity.delete_used_many", len(users))
	}
	c.confirm.Set(&theme.Confirm{
		Title:     c.app.TfPeek("identities.parity.delete_identity_title", red.DisplayName),
		Message:   msg,
		Cancel:    c.app.TPeek(i18n.KeyCommonCancel),
		Action:    c.app.TPeek(i18n.KeyCommonDelete),
		OnConfirm: func() { c.deleteIdentity(red) },
	})
}

// compactList renders the identities on a phone grouped like Tamio: tapping one edits it.
func (c *identitiesController) compactList(loc i18n.Locale, identities *ui.Memo[[]domain.RedactedIdentity]) {
	inGroup := func(group string) []domain.RedactedIdentity {
		var out []domain.RedactedIdentity
		for _, red := range identities.Get() {
			if strings.TrimSpace(red.Group) == group {
				out = append(out, red)
			}
		}
		rows := append([]domain.RedactedIdentity(nil), out...)
		slices.SortFunc(rows, func(a, b domain.RedactedIdentity) int {
			return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
		})
		return rows
	}
	groups := ui.NewMemoFunc(func() []string {
		var out []string
		for _, red := range identities.Get() {
			if g := strings.TrimSpace(red.Group); !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
		slices.SortFunc(out, func(a, b string) int {
			if (a == "") != (b == "") {
				if a == "" {
					return 1
				}
				return -1
			}
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		})
		return out
	}, slices.Equal)

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S4)).Children(func() {
		ui.For(groups, func(g string) string { return g }, func(group string) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				if group != "" {
					ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.Align(s.Center)).Children(func() {
						ui.Text(group).Style(theme.FHelp, s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
					})
				}
				theme.CardChrome(func() {
					ui.For(func() []domain.RedactedIdentity { return inGroup(group) }, func(id domain.RedactedIdentity) uuid.UUID { return id.ID }, func(red domain.RedactedIdentity) {
						title, subtitle := c.app.IdentityLabels(loc, red)
						user := red.Username
						if user == red.DisplayName {
							user = ""
						}
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingLeft(theme.S3), s.PaddingY(theme.S1)).
							ContextMenu(func(m *ui.Menu) { mswipeParityIdentityContextMenu(c, m, red) }).Children(func() {
							tapArea(title, func() { c.openEdit(red) }, func() {
								theme.SymbolTile(identityIcon(red), 36, red.AuthKind == domain.IdentityAuthKey)
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
									ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text), s.MaxLines(2))
									if subtitle != "" {
										ui.Text(subtitle).Style(theme.FHelp, s.MaxLines(2))
									}
									ui.Text(func() string {
										count := c.app.TLoc(loc, i18n.KeyIdentitiesUnused)
										switch n := len(c.machinesUsingIdentity(red.ID)); {
										case n == 1:
											count = c.app.TLoc(loc, i18n.KeyIdentitiesServerCountOne)
										case n > 1:
											count = c.app.TfLoc(loc, i18n.KeyIdentitiesServerCountMany, n)
										}
										return joinNonEmpty(user, red.Group, count)
									}).Style(theme.FHelp, theme.FTabular, s.MaxLines(2))
								})
							})
							theme.MoreButton(moreActionsLabel(c.app, title), func(m *ui.Menu) { mswipeParityIdentityMoreMenu(c, m, red) })
						})
					})
				})
			})
		})
	})
}

func mswipeParityIdentityContextMenu(c *identitiesController, m *ui.Menu, red domain.RedactedIdentity) {
	app := c.app
	hasCreds := red.HasPassword || red.HasPrivateKey || red.UsesAgent
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).Disabled(!hasCreds).OnClick(func() {
		if hasCreds {
			c.duplicateIdentity(red.ID)
		}
	})
	if red.PublicKey != "" {
		m.Item(app.TPeek(mswipeParityKeyCopyPublicKey)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			c.copyPublicKey(red.PublicKey)
		})
	}
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		mswipeParityAskDeleteIdentityTamio(c, red)
	})
}

// mswipeParityAskDeleteIdentityTamio builds Tamio's informative confirmation
// (DoubleConfirm requiresConfirmation title + informative) without touching
// c.askDeleteIdentity (More's exact "Delete" item keeps the legacy flow).
func mswipeParityAskDeleteIdentityTamio(c *identitiesController, red domain.RedactedIdentity) {
	app := c.app
	n := len(c.machinesUsingIdentityPeek(red.ID))
	informative := app.TPeek(mswipeParityKeyIdentityNoUsers)
	switch {
	case n == 1:
		informative = app.TPeek(mswipeParityKeyIdentityUsersOne)
	case n > 1:
		informative = app.TfPeek(mswipeParityKeyIdentityUsersMany, n)
	}
	c.confirm.Set(&theme.Confirm{
		Title:     app.TfPeek(mswipeParityKeyDeleteIdentityTitle, red.DisplayName),
		Message:   informative,
		Cancel:    app.TPeek(i18n.KeyCommonCancel),
		Action:    app.TPeek(i18n.KeyCommonDelete),
		OnConfirm: func() { c.deleteIdentity(red) },
	})
}

func mswipeParityIdentityMoreMenu(c *identitiesController, m *ui.Menu, red domain.RedactedIdentity) {
	app := c.app
	hasCreds := red.HasPassword || red.HasPrivateKey || red.UsesAgent
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).Disabled(!hasCreds).OnClick(func() {
		if hasCreds {
			c.duplicateIdentity(red.ID)
		}
	})
	if red.PublicKey != "" {
		m.Item(app.TPeek(mswipeParityKeyCopyPublicKey)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			c.copyPublicKey(red.PublicKey)
		})
	}
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		mswipeParityAskDeleteIdentityTamio(c, red)
	})
	m.Separator()
	m.Item(app.TPeek(i18n.KeyCommonEdit)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() { c.openEdit(red) })
	m.Item(app.TPeek(i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() { c.askDeleteIdentity(red) })
}
