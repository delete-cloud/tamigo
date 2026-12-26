package home

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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

type mswipeParityHomeActions struct {
	app        *state.AppState
	mid        uuid.UUID
	selectCard func()
	req        *ui.Signal[*theme.MSwipeConfirm]
	refreshOne func()
}

func newMSwipeParityHomeActions(app *state.AppState, mid uuid.UUID, selectCard func()) *mswipeParityHomeActions {
	return &mswipeParityHomeActions{app: app, mid: mid, selectCard: selectCard, req: ui.NewSignal[*theme.MSwipeConfirm](nil)}
}

func (a *mswipeParityHomeActions) mount() {
	theme.MSwipeConfirmDialog(a.req)
}

func (a *mswipeParityHomeActions) displayName() string {
	if m, ok := a.app.MachineByID(a.mid); ok {
		return MachineBaseName(m)
	}
	return ""
}

func (a *mswipeParityHomeActions) askDuplicate() {
	a.req.Set(&theme.MSwipeConfirm{
		Title:       a.app.TfPeek(mswipeParityKeyDuplicateTitle, a.displayName()),
		Cancel:      a.app.TPeek(i18n.KeyCommonCancel),
		Action:      a.app.TPeek(mswipeParityKeyDuplicate),
		Destructive: false,
		OnConfirm: func() {
			src, ok := a.app.MachineByID(a.mid)
			if !ok {
				return
			}
			if _, err := a.app.DuplicateMachine(src.ID); err != nil {
				a.app.ShowToast(localText(a.app, "Duplicate failed: ", "复制服务器失败：")+err.Error(), theme.ToneDanger)
			}
		},
	})
}

func (a *mswipeParityHomeActions) askDelete() {
	a.req.Set(&theme.MSwipeConfirm{
		Title:       a.app.TfPeek(mswipeParityKeyDeleteNamedTitle, a.displayName()),
		Message:     a.app.TPeek(mswipeParityKeyDeleteForwardsNote),
		Cancel:      a.app.TPeek(i18n.KeyCommonCancel),
		Action:      a.app.TPeek(i18n.KeyCommonDelete),
		Destructive: true,
		OnConfirm: func() {
			if err := a.app.DeleteMachine(a.mid); err != nil {
				a.app.ShowToast(localText(a.app, "Delete failed: ", "删除失败：")+err.Error(), theme.ToneDanger)
				return
			}
			a.app.ShowToast(a.app.TPeek(i18n.KeyServersDeletedOne), theme.ToneOK)
		},
	})
}

// contextMenu is the strict long-press menu: ServerMenuBuilder(includesTools: true)
// then a separator and Tamigo batch extras.
func (a *mswipeParityHomeActions) contextMenu(cards *cardSelection, mn *ui.Menu) {
	m, ok := a.app.MachineByID(a.mid)
	if !ok {
		return
	}
	app := a.app
	mn.Item(app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		app.OpenTerminalForMachine(a.mid)
	})
	mn.Item(app.TPeek(mswipeParityKeyOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		if startDir := strings.TrimSpace(m.FileTransferLoginPath()); startDir != "" {
			app.OpenSFTPAtPath(a.mid, startDir)
			return
		}
		app.OpenSFTPForMachine(a.mid)
	})
	mn.Item(app.TPeek(mswipeParityKeyOpenMonitor)).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		app.OpenMonitorForMachine(a.mid)
	})
	mn.Item(app.TPeek(i18n.KeyTerminalNewTerminal)).Icon(theme.MenuIcon(theme.IconSquarePlus)).OnClick(func() {
		app.OpenTerminalSnapshot(m, "", false)
	})
	mn.Separator()
	mn.Item(app.TPeek(i18n.KeyTerminalEditSnippetEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		idCopy := a.mid
		app.OpenServerEditor(&idCopy)
	})
	mn.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(a.askDuplicate)
	mn.Item(app.TPeek(mswipeParityKeyCopyAddress)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		if addr := strings.TrimSpace(m.RemoteAddress); addr != "" {
			ui.Current().WriteClipboard(addr)
			app.ShowToast(app.TPeek(i18n.KeyServersCopiedAddress), theme.ToneOK)
		}
	})
	sshCmd := m.SSHCommand(nil, true)
	mn.Item(app.TPeek(mswipeParityKeyCopySSHCommand)).Icon(theme.MenuIcon(theme.IconTerminal)).Disabled(sshCmd == "").OnClick(func() {
		if sshCmd != "" {
			ui.Current().WriteClipboard(sshCmd)
			app.ShowToast(localText(app, "Copied SSH command", "已复制 SSH 命令"), theme.ToneOK)
		}
	})
	mn.Item(app.TPeek(mswipeParityKeyForgetHostKeyEllipsis)).Icon(theme.MenuIcon(theme.IconKeyRound)).OnClick(func() {
		a.req.Set(&theme.MSwipeConfirm{
			Title: app.TfPeek(mswipeParityKeyForgetHostKeyTitle, a.displayName()), Message: app.TPeek(mswipeParityKeyForgetHostKeyMsg),
			Cancel: app.TPeek(i18n.KeyCommonCancel), Action: app.TPeek(mswipeParityKeyForget), Destructive: false,
			OnConfirm: func() {
				cur, exists := app.MachineByID(a.mid)
				if !exists {
					return
				}
				removed, err := app.ForgetKnownHostForMachine(cur)
				if err != nil {
					app.ShowToast(localText(app, "Forget host key failed: ", "忘记主机密钥失败：")+err.Error(), theme.ToneDanger)
					return
				}
				if removed {
					app.ShowToast(localText(app, "Removed saved host key", "已移除保存的主机密钥"), theme.ToneOK)
				} else {
					app.ShowToast(localText(app, "No saved host key for this server", "该服务器没有已保存的主机密钥"), theme.ToneNeutral)
				}
			},
		})
	})
	mn.Separator()
	mn.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(a.askDelete)

	mn.Separator()
	mn.Item(app.TPeek(i18n.KeyHomeInspect)).Icon(theme.MenuIcon(theme.IconGauge)).OnClick(a.selectCard)
	mn.Item(app.TPeek(i18n.KeyHomeToggleSelection)).Icon(theme.MenuIcon(theme.IconSquareCheck)).Checked(cards.current()[a.mid]).OnClick(func() {
		cards.click(a.mid, true, false)
	})
	if cards.batch.Peek()[a.mid] {
		mn.Item(app.TPeek(i18n.KeyHomeOpenTerminals)).OnClick(func() { cards.openTerminals() })
		mn.Item(app.TPeek(i18n.KeyHomeCopyAddresses)).OnClick(func() { cards.copyAddresses() })
	}
}

// moreMenu satisfies TestHomeCompactGroupsAndCardActions labels and appends extras.
func (a *mswipeParityHomeActions) moreMenu(cards *cardSelection, mn *ui.Menu) {
	app := a.app
	mn.Item(app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		app.OpenTerminalForMachine(a.mid)
	})
	mn.Item(app.TPeek(i18n.KeyHomeOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		app.OpenSFTPForMachine(a.mid)
	})
	mn.Item(app.TPeek(i18n.KeyHomeOpenMonitor)).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		app.OpenMonitorForMachine(a.mid)
	})
	if m, ok := app.MachineByID(a.mid); ok {
		mn.Item(app.TPeek(i18n.KeyTerminalNewTerminal)).Icon(theme.MenuIcon(theme.IconSquarePlus)).OnClick(func() {
			app.OpenTerminalSnapshot(m, "", false)
		})
	}
	mn.Separator()
	mn.Item(app.TPeek(i18n.KeyHomeEditServer)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		idCopy := a.mid
		app.OpenServerEditor(&idCopy)
	})
	mn.Item(app.TPeek(mswipeParityKeyDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(a.askDuplicate)
	mn.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(a.askDelete)
	mn.Separator()
	mn.Item(app.TPeek(i18n.KeyHomeInspect)).Icon(theme.MenuIcon(theme.IconGauge)).OnClick(a.selectCard)
	if a.refreshOne != nil {
		mn.Item(app.TPeek(i18n.KeyHomeRefreshStatus)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(a.refreshOne)
	}
	mn.Item(app.TPeek(i18n.KeyHomeToggleSelection)).Icon(theme.MenuIcon(theme.IconSquareCheck)).Checked(cards.current()[a.mid]).OnClick(func() {
		cards.click(a.mid, true, false)
	})
}
