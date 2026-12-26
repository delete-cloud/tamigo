package files

import (
	"fmt"
	"path"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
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

// compactNow reports whether the page is laid out for a phone, for code that
// is mounted again when that changes.
func compactNow() bool { return theme.IsCompactSize(ui.Current().Size().Peek()) }

func activePaneReactive(ctrl *Controller) *PaneState {
	if ctrl.ActivePaneID.Get() == "left" {
		return ctrl.Left
	}
	return ctrl.Right
}

func paneReady(pane *PaneState) bool {
	return pane.Kind.Peek() == PaneLocal || pane.MachineID.Peek() != uuid.Nil
}

// paneSourceName names what pane shows: this device or a server.
func paneSourceName(ctrl *Controller, pane *PaneState) string {
	if pane.Kind.Get() == PaneLocal {
		return tr(ctrl.app, i18n.KeyFilesLocal)
	}
	id := pane.MachineID.Get()
	if id == uuid.Nil {
		return tr(ctrl.app, i18n.KeyFilesNoServer)
	}
	name := ctrl.MachineName(id)
	if flag := theme.Flag(name); flag != "" {
		return flag + " " + name
	}
	return name
}

// compactFilesBar is the phone header of Files: the title chooses what the
// visible pane shows, and one menu holds what the desktop toolbar, the pane
// header and the column header offer.
func compactFilesBar(app *state.AppState, ctrl *Controller, toolSig *ui.Signal[state.ServerTool], uiCtx *ui.Context) *theme.CompactBar {
	return &theme.CompactBar{
		Title: func() string {
			pane := activePaneReactive(ctrl)
			if pane.MachineID.Get() == uuid.Nil {
				return tr(app, i18n.KeyNavFiles)
			}
			return paneSourceName(ctrl, pane)
		},
		Subtitle: func() string {
			pane := activePaneReactive(ctrl)
			folder := path.Base(strings.ReplaceAll(pane.CurrentPath.Get(), "\\", "/"))
			if folder == "." {
				folder = ""
			}
			if pane.MachineID.Get() == uuid.Nil {
				if folder != "" && pane.Kind.Get() == PaneLocal {
					return paneSourceName(ctrl, pane) + " · " + folder
				}
				return paneSourceName(ctrl, pane)
			}
			return folder
		},
		TitleMenu: func(m *ui.Menu) { sourceItems(ctrl, ctrl.ActivePane(), m) },
		Trailing: func() {
			if app != nil {
				ui.Show(func() bool { return activePaneReactive(ctrl).MachineID.Get() != uuid.Nil }, func() {
					ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
						theme.ToolSwitch(toolSig, []theme.Option[state.ServerTool]{
							{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
							{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
							{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
						})
					})
				})
			}
			theme.MoreButton(func() string { return tr(app, i18n.KeyHomeMoreActions) }, func(m *ui.Menu) {
				compactFilesMenu(app, ctrl, uiCtx, m)
			})
		},
	}
}

func compactFilesMenu(app *state.AppState, ctrl *Controller, uiCtx *ui.Context, m *ui.Menu) {
	pane := ctrl.ActivePane()
	if paneReady(pane) {
		paneActionItems(app, ctrl, pane, uiCtx, m)
		m.Separator()
		m.Submenu(ctrl.editorLabel("Sort By", "排序方式"), func(sub *ui.Menu) {
			for _, col := range []struct {
				key i18n.Key
				by  SortColumn
			}{
				{i18n.KeyFilesColName, SortName},
				{i18n.KeyFilesColModified, SortModified},
				{i18n.KeyFilesColSize, SortSize},
				{i18n.KeyFilesColKind, SortKind},
			} {
				label := trPeek(app, col.key)
				if pane.SortBy.Peek() == col.by {
					if pane.SortAsc.Peek() {
						label += " ↑"
					} else {
						label += " ↓"
					}
				}
				sub.Item(label).Checked(pane.SortBy.Peek() == col.by).OnClick(func() { ctrl.ToggleSort(pane, col.by) })
			}
		})
		if len(pane.BackStack.Peek()) > 0 {
			m.Item(ctrl.editorLabel("Previous Folder", "上一个目录")).Icon(theme.MenuIcon(theme.IconChevronLeft)).OnClick(func() { ctrl.GoBack(pane) })
		}
		if len(pane.ForwardStack.Peek()) > 0 {
			m.Item(ctrl.editorLabel("Next Folder", "下一个目录")).Icon(theme.MenuIcon(theme.IconChevronRight)).OnClick(func() { ctrl.GoForward(pane) })
		}
		m.Separator()
	}
	m.Submenu(ctrl.editorLabel("If a File Exists", "文件已存在时"), func(sub *ui.Menu) {
		loc := i18n.CurrentLocale()
		if app != nil {
			loc = app.Locale.Peek()
		}
		for _, opt := range localizedCollisionOptions(app, loc) {
			sub.Item(opt.Label).Checked(ctrl.Collision.Peek() == opt.Value).OnClick(func() { ctrl.Collision.Set(opt.Value) })
		}
	})
	m.Item(trPeek(app, i18n.KeyFilesTransfers)).Icon(theme.MenuIcon(theme.IconArrowUpDown)).Checked(ctrl.QueueOpen.Peek()).OnClick(func() {
		ctrl.QueueOpen.Set(!ctrl.QueueOpen.Peek())
	})
}

// renderCompactPathBar renders the folders above the current one, which
// scroll sideways, and the filter behind a button.
func renderCompactPathBar(ctrl *Controller, pane *PaneState) {
	filtering := ui.NewSignal(pane.Filter.Peek() != "")
	ui.Row().Style(s.Width(s.Fill), s.Height(theme.TouchTarget), s.Shrink(0), s.PaddingLeft(theme.S2), s.PaddingRight(theme.S1), s.Align(s.Center)).Children(func() {
		renderCrumbs(ctrl, pane)
		ui.Show(pane.Loading.Get, func() { ui.Spinner() })
		btn := theme.IconButton(theme.IconSearch, ctrl.editorLabel("Filter files", "筛选文件"), theme.ButtonGhost, theme.ButtonRegular, func() {
			filtering.Set(!filtering.Peek())
			if !filtering.Peek() {
				pane.Filter.Set("") // a hidden filter must not keep hiding files
			}
		})
		btn.Style(s.TextColor(func() s.Color {
			if filtering.Get() {
				return theme.CAccent
			}
			return s.Palette.TextMuted
		}))
	})
	ui.Show(filtering, func() {
		ui.Box().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.PaddingBottom(theme.S2)).Children(func() {
			theme.SearchField(pane.Filter, trPeek(ctrl.app, i18n.KeyFilesFilter), 0)
		})
	})
	theme.Hairline(false)
}

// renderCompactPicker lists the servers a pane can show, one per row.
func renderCompactPicker(ctrl *Controller, pane *PaneState, paneTitle string) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingTop(theme.S3), s.PaddingBottom(theme.S6), s.Gap(theme.S4)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S1), s.Gap(theme.S1)).Children(func() {
				ui.Text(func() string { return tr(ctrl.app, i18n.KeyFilesConnectHost) }).Style(theme.FBodyStrong)
				ui.Text(func() string { return tr(ctrl.app, i18n.KeyFilesConnectHostDesc) }).Style(theme.FHelp)
			})
			ui.Show(func() bool { return len(ctrl.Machines()) > 0 }, func() {
				theme.CardChrome(func() {
					ui.For(func() []domain.Machine { return ctrl.Machines() }, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
						name := m.Name
						if name == "" {
							name = m.RemoteAddress
						}
						title := name
						if flag := theme.Flag(name); flag != "" {
							title = flag + " " + name
						}
						theme.MobileNavRow(theme.MobileRow{
							Title:   func() string { return title },
							Detail:  func() string { return strings.TrimSpace(m.Group) },
							OnClick: func() { ctrl.SetPaneRemote(pane, m.ID, "") },
						}).Label(paneTitle + " " + name)
					})
				})
			})
		})
	})
}

// renderCompactEntry renders a file on two lines. A folder opens; a file, or
// anything once a selection was started, is selected, and what to do with
// the selection is asked at the bottom of the screen.
func renderCompactEntry(app *state.AppState, ctrl *Controller, pane *PaneState, entry sftp.FileEntry, menu func(m *ui.Menu)) ui.Element {
	color := s.Palette.TextMuted
	if entry.IsDir {
		color = theme.CFolder
	} else if entry.IsSymlink {
		color = theme.CWarning
	}
	var meta []string
	if !entry.IsDir {
		meta = append(meta, FormatBytes(entry.Size))
	}
	if !entry.ModTime.IsZero() {
		meta = append(meta, entry.ModTime.Format("2006-01-02 15:04"))
	}
	if perm := entry.Mode.String(); perm != "" {
		meta = append(meta, perm)
	}
	selected := func() bool { return pane.SelectedPaths.Get()[entry.Path] }
	delReq := ui.NewSignal[*theme.MSwipeConfirm](nil)
	other := ctrl.Right
	if pane.ID == "left" {
		other = ctrl.Left
	}

	col := ui.Column().Style(s.Width(s.Fill))
	col.Children(func() {
		ui.Row().Style(
			s.Width(s.Fill),
			s.Align(s.Center),
			s.Radius(theme.RadiusLG),
			s.Background(func() s.Color {
				if selected() {
					return theme.CRowSelected
				}
				return s.Transparent
			}),
		).ContextMenu(func(m *ui.Menu) { mswipeParityFileContextMenu(app, ctrl, pane, other, entry, m, delReq) }).Children(func() {
			ui.ButtonBase().Label(entry.Name).Style(
				s.Grow(1),
				s.MinWidth(0),
				s.MinHeight(56),
				s.PaddingLeft(theme.S3),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(theme.S3),
				s.Radius(theme.RadiusLG),
				s.Background(s.Transparent),
				s.BorderWidth(0),
				s.Pressed(s.Background(theme.CFill7)),
			).OnClick(func() {
				ctrl.focusPane(pane)
				if entry.IsDir && len(ctrl.visibleSelection(pane)) == 0 {
					ctrl.Navigate(pane, entry.Path)
					return
				}
				ctrl.selectEntry(pane, entry, ui.Cmd)
			}).Children(func() {
				ui.Box().Style(s.Width(24), s.Height(24), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Show(selected, func() {
						theme.Icon(theme.IconCircleCheck, 22, theme.CAccent)
					}, func() {
						theme.Icon(FileIcon(entry), 22, color)
					})
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
					ui.Text(entry.Name).Style(s.FontSize(16), s.TextColor(s.Palette.Text), s.SingleLine(true), s.MaxWidth(s.Fill))
					ui.Text(strings.Join(meta, " · ")).Style(theme.FHelp, theme.FTabular, s.SingleLine(true), s.MaxWidth(s.Fill))
				})
			})
			theme.MoreButton(func() string { return fileLabel(app, "More actions for ", "更多操作：") + entry.Name }, func(m *ui.Menu) {
				mswipeParityFileMoreMenu(app, ctrl, pane, other, entry, m)
			})
		})
		theme.MSwipeConfirmDialog(delReq)
	})
	return col
}

func mswipeParityFileContextMenu(app *state.AppState, ctrl *Controller, pane, other *PaneState, entry sftp.FileEntry, m *ui.Menu, delReq *ui.Signal[*theme.MSwipeConfirm]) {
	// FileTransferView.swift.txt:356-409: flat items, no separators among Tamio items.
	if entry.IsDir {
		m.Item(app.TPeek(i18n.KeyCommonOpen)).Icon(theme.MenuIcon(theme.IconArrowRight)).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.Navigate(pane, entry.Path)
		})
	} else {
		tooLarge := entry.Size > sftp.DefaultMaxEditFileBytes
		editable := !tooLarge && pane.Kind.Peek() == PaneRemote
		label := app.TPeek(i18n.KeyCommonEdit)
		if tooLarge {
			label = app.TPeek(mswipeParityKeyTooLargeToEdit)
		}
		m.Item(label).Icon(theme.MenuIcon(theme.IconPencil)).Disabled(!editable).OnClick(func() {
			if editable {
				ctrl.OpenRemoteEditor(pane, entry.Path)
			}
		})
	}
	m.Item(app.TPeek(mswipeParityKeyCopyName)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		ui.Current().WriteClipboard(entry.Name)
		app.ShowToast(fileLabel(app, "Copied name", "已复制名称"), theme.ToneOK)
	})
	m.Item(app.TPeek(mswipeParityKeyCopyPath)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		ui.Current().WriteClipboard(entry.Path)
		app.ShowToast(app.TPeek(i18n.KeyFilesCopiedPath), theme.ToneOK)
	})
	m.Item(app.TPeek(mswipeParityKeyRename)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		mswipeParityStartRename(ctrl, pane, entry)
	})
	if pane.Kind.Peek() == PaneRemote && other != nil {
		m.Item(app.TPeek(mswipeParityKeyDownload)).Icon(theme.MenuIcon(theme.IconDownload)).OnClick(func() {
			ctrl.copySelection(pane, other, entry)
		})
	}
	m.Item(app.TPeek(i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		delReq.Set(&theme.MSwipeConfirm{
			Title:       app.TfPeek(mswipeParityKeyConfirmDeleteFile, entry.Path),
			Cancel:      app.TPeek(i18n.KeyCommonCancel),
			Action:      app.TPeek(mswipeParityKeyContinue),
			Destructive: true,
			OnConfirm:   func() { ctrl.deleteEntries(pane, []sftp.FileEntry{entry}) },
		})
	})
	// Tamigo extras after a separator.
	m.Separator()
	m.Item(fileLabel(app, "Select", "选择")).Checked(pane.SelectedPaths.Peek()[entry.Path]).OnClick(func() {
		ctrl.focusPane(pane)
		ctrl.selectEntry(pane, entry, ui.Cmd)
	})
	if other != nil {
		m.Item(app.TPeek(i18n.KeyFilesCopyToPeer)).OnClick(func() { ctrl.copySelection(pane, other, entry) })
	}
	m.Item(app.TPeek(i18n.KeyFilesNewFolderEllipsis)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.NewFolderOpen.Set(true)
	})
	m.Item(app.TPeek(i18n.KeyCommonRefresh)).OnClick(func() { ctrl.RefreshPane(pane) })
}

func mswipeParityStartRename(ctrl *Controller, pane *PaneState, entry sftp.FileEntry) {
	ctrl.focusPane(pane)
	pane.RenameTarget.Set(entry.Path)
	pane.RenameName.Set(entry.Name)
}

func mswipeParityFileMoreMenu(app *state.AppState, ctrl *Controller, pane, other *PaneState, entry sftp.FileEntry, m *ui.Menu) {
	// Keeps exact "Rename…" / "Delete…" contract labels from TestCompactFilesMenusAndBarsFit.
	m.Item(app.TPeek(i18n.KeyFilesRenameEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		mswipeParityStartRename(ctrl, pane, entry)
	})
	m.Item(app.TPeek(mswipeParityKeyCopyName)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		ui.Current().WriteClipboard(entry.Name)
		app.ShowToast(fileLabel(app, "Copied name", "已复制名称"), theme.ToneOK)
	})
	m.Item(app.TPeek(mswipeParityKeyCopyPath)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		ui.Current().WriteClipboard(entry.Path)
		app.ShowToast(app.TPeek(i18n.KeyFilesCopiedPath), theme.ToneOK)
	})
	m.Item(app.TPeek(i18n.KeyFilesDeleteEllipsis)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
		pane.ConfirmDelete.Set(ctrl.actionEntries(pane, entry)) // inline ConfirmDelete bar ("Permanently delete ...?")
	})
	m.Separator()
	if other != nil {
		m.Item(app.TPeek(i18n.KeyFilesCopyToPeer)).OnClick(func() { ctrl.copySelection(pane, other, entry) })
	}
	m.Item(app.TPeek(i18n.KeyFilesNewFolderEllipsis)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.NewFolderOpen.Set(true)
	})
	m.Item(app.TPeek(i18n.KeyCommonRefresh)).OnClick(func() { ctrl.RefreshPane(pane) })
}

// visibleSelection returns the selected files that the filter leaves shown.
func (c *Controller) visibleSelection(pane *PaneState) []sftp.FileEntry {
	selected := pane.SelectedPaths.Get()
	if len(selected) == 0 {
		return nil
	}
	var out []sftp.FileEntry
	for _, e := range c.VisibleEntriesFor(pane) {
		if selected[e.Path] {
			out = append(out, e)
		}
	}
	return out
}

// copyToLabel names the destination of a copy, which on a phone is out of sight.
func copyToLabel(ctrl *Controller, other *PaneState) string {
	return fileLabel(ctrl.app, "Copy to ", "复制到 ") + paneSourceName(ctrl, other)
}

// renderSelectionBar offers what can be done with the selected files.
func renderSelectionBar(ctrl *Controller, pane, other *PaneState) {
	ui.Show(func() bool { return len(ctrl.visibleSelection(pane)) > 0 && len(pane.ConfirmDelete.Get()) == 0 }, func() {
		theme.Hairline(false)
		ui.Row().Style(
			s.Width(s.Fill),
			s.Shrink(0),
			s.MinHeight(56),
			s.PaddingLeft(theme.S4),
			s.PaddingRight(theme.S2),
			s.Align(s.Center),
			s.Gap(theme.S2),
			s.Background(s.Palette.Surface),
		).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf(fileLabel(ctrl.app, "%d selected", "已选 %d 项"), len(ctrl.visibleSelection(pane)))
				}).Style(theme.FBodyStrong, theme.FTabular, s.SingleLine(true))
				ui.Text(func() string { return copyToLabel(ctrl, other) }).Style(theme.FHelp, s.SingleLine(true))
			})
			act := func(fn func(entries []sftp.FileEntry)) func() {
				return func() {
					if entries := ctrl.visibleSelection(pane); len(entries) > 0 {
						fn(entries)
					}
				}
			}
			theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyCommonCopy) }, theme.ButtonPrimary, act(func(entries []sftp.FileEntry) {
				ctrl.copySelection(pane, other, entries[0])
			}))
			theme.SmallButton(func() string { return tr(ctrl.app, i18n.KeyFilesDeleteEllipsis) }, theme.ButtonSecondary, act(func(entries []sftp.FileEntry) {
				pane.ConfirmDelete.Set(ctrl.actionEntries(pane, entries[0]))
			})).Style(s.TextColor(theme.CDanger))
			theme.IconButton(theme.IconX, ctrl.editorLabel("Clear Selection", "取消选择"), theme.ButtonGhost, theme.ButtonRegular, func() {
				pane.SelectedPaths.Set(nil)
				pane.SelectedPath.Set("")
			})
		})
	})
}

// inlineBarStyle lays out a question above the file list: side by side, or
// on a phone with the buttons under a field or text of full width.
func inlineBarStyle(bg s.Color) s.Attr {
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Shrink(0),
		s.PaddingX(theme.S3),
		s.PaddingY(theme.S2),
		s.Gap(theme.S2),
		s.Background(bg),
	}
	if compactNow() {
		attrs = append(attrs, s.Direction(s.Vertical), s.Align(s.Stretch))
	} else {
		attrs = append(attrs, s.Direction(s.Horizontal), s.Align(s.Center))
	}
	return s.Of(attrs...)
}

// inlineBarButtons groups the answers of an inline bar at its end.
func inlineBarButtons(children func()) {
	ui.Row().Style(s.Align(s.Center), s.Justify(s.End), s.Gap(theme.S2), s.Shrink(0)).Children(children)
}
