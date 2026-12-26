package servers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const redactedText = "••••••"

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

// textFor picks the copy of loc for strings that only this page uses.
func textFor(loc i18n.Locale, en, zh string) string {
	if loc == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (c *controller) text(en, zh string) string { return textFor(c.app.Locale.Peek(), en, zh) }

// compactBar is the phone header: everything but New Server and search moves
// into the "…" menu, and groups become one scrolling line of chips.
func (c *controller) compactBar(groups *ui.Memo[[]string], effectiveGroup *ui.Memo[string]) *theme.CompactBar {
	return &theme.CompactBar{
		Title: func() string { return c.app.T(i18n.KeyNavServers) },
		Trailing: func() {
			theme.MoreButton(func() string { return textFor(c.app.Locale.Get(), "List Options", "列表选项") }, func(m *ui.Menu) {
				m.Item(c.app.TPeek(i18n.KeyServersImportSSHConfig)).Icon(theme.MenuIcon(theme.IconImport)).OnClick(c.openImport)
				m.Separator()
				c.redactionItems(m)
			})
		},
		Filters: func() {
			ui.Show(func() bool { return len(groups.Get()) > 1 }, func() {
				theme.ChipRow(func() {
					ui.For(groups, func(g string) string { return g }, func(g string) {
						theme.Chip(func() string {
							if g == groupAll {
								return textFor(c.app.Locale.Get(), "All", "全部")
							}
							return g
						}, "", func() bool { return effectiveGroup.Get() == g }, func() { c.selectedGroup.Set(g) })
					})
				})
			})
		},
	}
}

// compactList renders the servers under their groups. A row connects; all
// else, with Delete set apart, is behind its "…" button and a long press.
func (c *controller) compactList(filtered *ui.Memo[[]domain.Machine]) {
	openRowID := ui.NewSignal("")
	confirmReq := ui.NewSignal[*theme.MSwipeConfirm](nil)
	theme.MSwipeConfirmDialog(confirmReq)
	ui.Watch(func() string {
		return c.query.Get() + "\x00" + c.selectedGroup.Get() + "\x00" + fmt.Sprint(c.redaction.Get())
	}, func(string, string) { openRowID.Set("") })
	ui.Watch(func() int { return len(c.selectedIDs.Get()) }, func(n int, _ int) {
		if n > 0 {
			openRowID.Set("")
		}
	})
	inGroup := func(group string) []domain.Machine {
		out := make([]domain.Machine, 0, 8)
		for _, m := range filtered.Get() {
			if strings.TrimSpace(m.Group) == group {
				out = append(out, m)
			}
		}
		return out
	}
	groups := ui.NewMemoFunc(func() []string {
		var out []string
		for _, m := range filtered.Get() {
			if g := strings.TrimSpace(m.Group); !slices.Contains(out, g) {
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
		mswipeParityCompactSelectionBar(c, filtered, confirmReq)
		ui.For(groups, func(g string) string { return g }, func(group string) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						if group == "" {
							return textFor(c.app.Locale.Get(), "Ungrouped", "未分组")
						}
						return group
					}).Style(theme.FHelp, s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
					ui.Text(func() string { return fmt.Sprintf("%d", len(inGroup(group))) }).Style(theme.FHelp, theme.FTabular, s.Shrink(0))
				})
				theme.CardChrome(func() {
					ui.For(func() []domain.Machine { return inGroup(group) }, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
						c.compactRow(m, openRowID, confirmReq, filtered)
					})
				})
			})
		})
	})
}

func mswipeParityCompactSelectionBar(c *controller, filtered *ui.Memo[[]domain.Machine], confirmReq *ui.Signal[*theme.MSwipeConfirm]) {
	ui.Show(func() bool { return len(c.selectedIDs.Get()) > 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.Gap(theme.S2)).Children(func() {
			ui.Text(func() string { return c.app.Tf(i18n.KeyHomeSelectedCount, len(c.selectedIDs.Get())) }).
				Style(theme.FHelp, theme.FTabular, s.TextColor(s.Palette.TextMuted))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.S2)).Children(func() {
				theme.SmallButton(func() string { return c.app.T(i18n.KeyHomeOpenTerminals) }, theme.ButtonSecondary, func() { c.openSelected(filtered.Peek()) })
				theme.SmallButton(func() string { return c.app.T(i18n.KeyHomeCopyAddresses) }, theme.ButtonSecondary, func() { c.copySelected(filtered.Peek()) })
				theme.SmallButton(func() string { return c.app.T(i18n.KeyCommonDelete) }, theme.ButtonDanger, func() {
					ids := selection.MachineIDs(filtered.Peek(), c.selectedIDs.Peek())
					if len(ids) == 0 {
						return
					}
					name := ""
					for _, m := range filtered.Peek() {
						if c.selectedIDs.Peek()[m.ID] {
							name = displayMachineName(m)
							if c.redaction.Peek() == domain.RedactedAll {
								name = redactedText
							}
							break
						}
					}
					title := c.app.TfPeek(mswipeParityKeyDeleteNamedTitle, name)
					if len(ids) > 1 {
						title = c.app.TfPeek(mswipeParityKeyDeleteServersTitle, len(ids))
					}
					confirmReq.Set(&theme.MSwipeConfirm{
						Title: title, Message: c.app.TPeek(mswipeParityKeyDeleteForwardsNote),
						Cancel: c.app.TPeek(i18n.KeyCommonCancel), Action: c.app.TPeek(i18n.KeyCommonDelete), Destructive: true,
						OnConfirm: func() { selection.DeleteConfirmed(c.app, ids); c.clearMultiSelect() },
					})
				})
				theme.SmallButton(func() string { return c.app.T(i18n.KeyServersClearSelection) }, theme.ButtonGhost, func() { c.clearMultiSelect() })
			})
		})
	})
}

func (c *controller) compactRow(machine domain.Machine, openRowID *ui.Signal[string], confirmReq *ui.Signal[*theme.MSwipeConfirm], filtered *ui.Memo[[]domain.Machine]) {
	ident := c.lookupRedactedIdentity(machine)
	_, _, auth := c.resolveAuthTag(machine, ident)
	endpoint := formatEndpoint(machine, ident)
	title := displayMachineName(machine)
	flag := theme.Flag(title)
	tags := make([]string, 0, 4)
	for _, t := range machine.Tags() {
		tags = append(tags, "#"+t)
	}
	name := func() string {
		if c.redaction.Get() == domain.RedactedAll {
			return redactedText
		}
		return title
	}
	dispName := func() string {
		if c.redaction.Peek() == domain.RedactedAll {
			return redactedText
		}
		return title
	}
	askDeleteOne := func() {
		confirmReq.Set(&theme.MSwipeConfirm{
			Title:       c.app.TfPeek(mswipeParityKeyDeleteNamedTitle, dispName()),
			Message:     c.app.TPeek(mswipeParityKeyDeleteForwardsNote),
			Cancel:      c.app.TPeek(i18n.KeyCommonCancel),
			Action:      c.app.TPeek(i18n.KeyCommonDelete),
			Destructive: true,
			OnConfirm:   func() { selection.DeleteConfirmed(c.app, []uuid.UUID{machine.ID}) },
		})
	}
	menuBuilder := func(m *ui.Menu) {
		mswipeParityServerMenu(c, m, machine, dispName(), askDeleteOne, confirmReq, openRowID, filtered)
	}

	theme.MSwipeRow(theme.MSwipeRowOptions{
		ID:        machine.ID.String(),
		OpenRowID: openRowID,
		Trailing: []theme.MSwipeAction{
			{ // Trailing[0] = 最外/最右按钮 = 全滑目标：Swift actions = [delete, edit]
				Label: c.app.TPeek(i18n.KeyCommonDelete), Background: s.LightDark(s.Hex("#FF3B30"), s.Hex("#FF453A")),
				Foreground: theme.COnAccent, Width: 88, OnTap: askDeleteOne,
			},
			{
				Label: c.app.TPeek(i18n.KeyCommonEdit), Background: theme.CAccentSolid,
				Foreground: theme.COnAccent, Width: 88,
				OnTap: func() { id := machine.ID; OpenEditor(c.app, &id) },
			},
		},
		FullSwipe: true, Background: s.Palette.Surface, Radius: 0,
		Disabled:    func() bool { return len(c.selectedIDs.Peek()) > 0 },
		ContextMenu: menuBuilder,
		Content: func() {
			ui.Row().Style(
				s.Width(s.Fill), s.Align(s.Center), s.PaddingRight(theme.S1),
				s.BorderWidth(0, 0, 0.5, 0), s.BorderColor(s.Palette.Border),
			).Children(func() {
				ui.ButtonBase().Label(func() string {
					return textFor(c.app.Locale.Get(), "Connect to ", "连接 ") + name()
				}).Style(
					s.Grow(1), s.MinWidth(0), s.MinHeight(68), s.PaddingLeft(theme.S4), s.PaddingRight(theme.S1),
					s.PaddingY(10), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(theme.S3),
					s.Background(s.Transparent), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Pressed(s.Background(theme.CFill7)),
				).OnClick(func() {
					if len(c.selectedIDs.Peek()) > 0 {
						c.selectRow(filtered.Peek(), machine.ID, 0, true)
						return
					}
					c.app.OpenTerminalForMachine(machine.ID)
				}).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3), s.Align(s.Start)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
							ui.Show(func() bool { return len(c.selectedIDs.Get()) > 0 }, func() {
								ui.Show(func() bool { return c.selectedIDs.Get()[machine.ID] }, func() {
									theme.Icon(theme.IconSquareCheck, 18, theme.CAccent)
								}, func() {
									theme.Icon(theme.IconSquare, 18, s.Palette.TextMuted)
								})
							})
							if flag != "" {
								ui.Text(flag).Style(s.FontSize(16), s.Shrink(0))
							}
							ui.Text(name).Style(theme.FBodyStrong, s.SingleLine(true), s.MinWidth(0))
							ui.Show(func() bool { return c.app.MetricsByMachine.Get()[machine.ID] != nil }, func() {
								theme.StatusDot(theme.ToneOK, 7)
							})
						})
						ui.Text(func() string {
							if c.redaction.Get() != domain.RedactedNone {
								return redactedText
							}
							return endpoint
						}).Style(s.FontSize(13), s.Font("monospace"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(s.Fill))
						if auth == theme.TagWarning {
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
								theme.Icon(theme.IconTriangleAlert, 13, theme.CWarning)
								ui.Text(func() string { return textFor(c.app.Locale.Get(), "No credentials set", "未设置登录凭据") }).
									Style(s.FontSize(13), s.TextColor(theme.CWarning), s.SingleLine(true))
							})
						} else if len(tags) > 0 {
							ui.Show(func() bool { return c.redaction.Get() == domain.RedactedNone }, func() {
								ui.Text(strings.Join(tags, "  ")).Style(theme.FHelp, s.SingleLine(true), s.MaxWidth(s.Fill))
							})
						}
					})
					ui.Box().Style(
						s.Width(theme.TouchSmallHeight), s.Height(theme.TouchSmallHeight), s.Shrink(0),
						s.Radius(theme.RadiusPill), s.Background(theme.CAccentFill), s.Align(s.Center), s.Justify(s.Center),
					).Children(func() { theme.Icon(theme.IconSquareTerminal, 18, theme.CAccent) })
				})
				theme.MoreButton(func() string {
					return textFor(c.app.Locale.Get(), "More actions for ", "更多操作：") + name()
				}, menuBuilder)
			})
		},
	})
}

func mswipeParityServerMenu(c *controller, m *ui.Menu, machine domain.Machine, dispName string, askDelete func(), confirmReq *ui.Signal[*theme.MSwipeConfirm], openRowID *ui.Signal[string], filtered *ui.Memo[[]domain.Machine]) {
	app := c.app
	// Section 1 (includesTools: true), ServersView.swift.txt:288-305.
	m.Item(app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		app.OpenTerminalForMachine(machine.ID)
	})
	m.Item(app.TPeek(mswipeParityKeyOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		if startDir := strings.TrimSpace(machine.FileTransferLoginPath()); startDir != "" {
			app.OpenSFTPAtPath(machine.ID, startDir)
			return
		}
		app.OpenSFTPForMachine(machine.ID)
	})
	m.Item(app.TPeek(mswipeParityKeyOpenMonitor)).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		app.OpenMonitorForMachine(machine.ID)
	})
	m.Item(app.TPeek(i18n.KeyTerminalNewTerminal)).Icon(theme.MenuIcon(theme.IconSquarePlus)).OnClick(func() {
		app.OpenTerminalSnapshot(machine, "", false) // force new session (Swift force: true)
	})
	m.Separator()
	// Section 2, ServersView.swift.txt:307-324.
	m.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		id := machine.ID
		OpenEditor(app, &id)
	})
	m.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() {
		confirmReq.Set(&theme.MSwipeConfirm{
			Title: app.TfPeek(mswipeParityKeyDuplicateTitle, dispName), Cancel: app.TPeek(i18n.KeyCommonCancel),
			Action: app.TPeek(mswipeParityKeyDuplicate), Destructive: false,
			OnConfirm: func() { c.duplicateMachine(machine) }, // DuplicateMachine 内部保留 Tamigo " Copy" 命名
		})
	})
	m.Item(app.TPeek(mswipeParityKeyCopyAddress)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		if addr := strings.TrimSpace(machine.RemoteAddress); addr != "" {
			ui.Current().WriteClipboard(addr)
			app.ShowToast(app.TPeek(i18n.KeyServersCopiedAddress), theme.ToneOK)
		}
	})
	sshCmd := machine.SSHCommand(nil, true)
	m.Item(app.TPeek(mswipeParityKeyCopySSHCommand)).Icon(theme.MenuIcon(theme.IconTerminal)).Disabled(sshCmd == "").OnClick(func() {
		if sshCmd != "" {
			ui.Current().WriteClipboard(sshCmd)
			app.ShowToast(c.text("Copied SSH command", "已复制 SSH 命令"), theme.ToneOK)
		}
	})
	m.Item(app.TPeek(mswipeParityKeyForgetHostKeyEllipsis)).Icon(theme.MenuIcon(theme.IconKeyRound)).OnClick(func() {
		confirmReq.Set(&theme.MSwipeConfirm{
			Title: app.TfPeek(mswipeParityKeyForgetHostKeyTitle, dispName), Message: app.TPeek(mswipeParityKeyForgetHostKeyMsg),
			Cancel: app.TPeek(i18n.KeyCommonCancel), Action: app.TPeek(mswipeParityKeyForget), Destructive: false,
			OnConfirm: func() {
				removed, err := app.ForgetKnownHostForMachine(machine)
				if err != nil {
					app.ShowToast(c.text("Forget host key failed: ", "忘记主机密钥失败：")+err.Error(), theme.ToneDanger)
					return
				}
				if removed {
					app.ShowToast(c.text("Removed saved host key", "已移除保存的主机密钥"), theme.ToneOK)
				} else {
					app.ShowToast(c.text("No saved host key for this server", "该服务器没有已保存的主机密钥"), theme.ToneNeutral)
				}
			},
		})
	})
	m.Separator()
	// Section 3, ServersView.swift.txt:326-330.
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(askDelete)
	// Tamigo extras after a separator (never interleaved into Tamio's 3 sections).
	m.Separator()
	m.Item(app.TPeek(i18n.KeyHomeToggleSelection)).Icon(theme.MenuIcon(theme.IconSquareCheck)).Checked(c.selectedIDs.Peek()[machine.ID]).OnClick(func() {
		openRowID.Set("")
		c.selectRow(filtered.Peek(), machine.ID, 0, true)
	})
	m.Item(app.TPeek(i18n.KeyCommonSelectAll)).Icon(theme.MenuIcon(theme.IconSquareCheck)).OnClick(func() {
		openRowID.Set("")
		c.selectAll(filtered.Peek(), false)
	})
	if len(c.selectedIDs.Peek()) > 0 {
		m.Item(app.TPeek(i18n.KeyCommonDeselectAll)).Icon(theme.MenuIcon(theme.IconSquare)).OnClick(func() { c.clearMultiSelect() })
	}
}

// redactionItems adds the privacy choices, shared by the desktop toolbar
// button and the phone's "…" menu.
func (c *controller) redactionItems(m *ui.Menu) {
	cur := c.redaction.Peek()
	for _, it := range []struct {
		level  domain.RedactedLevel
		icon   theme.IconName
		en, zh string
	}{
		{domain.RedactedNone, theme.IconEye, "Show Everything", "显示全部信息"},
		{domain.RedactedSensitive, theme.IconEyeOff, "Hide Addresses", "隐藏地址"},
		{domain.RedactedAll, theme.IconEyeOff, "Hide Names and Addresses", "隐藏名称与地址"},
	} {
		m.Item(c.text(it.en, it.zh)).Icon(theme.MenuIcon(it.icon)).Checked(cur == it.level).OnClick(func() {
			c.redaction.Set(it.level)
		})
	}
}
