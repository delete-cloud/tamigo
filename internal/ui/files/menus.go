package files

import (
	"path"
	"sort"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func paneTransferIcon(pane *PaneState) theme.IconName {
	if pane.ID == "right" {
		return theme.IconArrowLeft
	}
	return theme.IconArrowRight
}

// paneSourceNamePeek is paneSourceName for menu builders and event handlers.
func paneSourceNamePeek(ctrl *Controller, pane *PaneState) string {
	if pane.Kind.Peek() == PaneLocal {
		return trPeek(ctrl.app, i18n.KeyFilesLocal)
	}
	id := pane.MachineID.Peek()
	if id == uuid.Nil {
		return trPeek(ctrl.app, i18n.KeyFilesNoServer)
	}
	name := ctrl.MachineName(id)
	if flag := theme.Flag(name); flag != "" {
		return flag + " " + name
	}
	return name
}

// visibleEntriesPeek mirrors VisibleEntriesFor without subscribing to signals.
func (c *Controller) visibleEntriesPeek(pane *PaneState) []sftp.FileEntry {
	base := FilterEntries(pane.Entries.Peek(), c.ShowHidden.Peek())
	needle := strings.ToLower(strings.TrimSpace(pane.Filter.Peek()))
	sortCol := pane.SortBy.Peek()
	asc := pane.SortAsc.Peek()

	out := make([]sftp.FileEntry, 0, len(base))
	for _, e := range base {
		if needle != "" && !strings.Contains(strings.ToLower(e.Name), needle) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		var less bool
		switch sortCol {
		case SortModified:
			less = out[i].ModTime.Before(out[j].ModTime)
		case SortSize:
			less = out[i].Size < out[j].Size
		case SortKind:
			less = strings.ToLower(FileKind(out[i])) < strings.ToLower(FileKind(out[j]))
		default:
			less = strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		if !asc {
			return !less
		}
		return less
	})
	return out
}

func (c *Controller) visibleSelectionPeek(pane *PaneState) []sftp.FileEntry {
	selected := pane.SelectedPaths.Peek()
	if len(selected) == 0 {
		return nil
	}
	var out []sftp.FileEntry
	for _, e := range c.visibleEntriesPeek(pane) {
		if selected[e.Path] {
			out = append(out, e)
		}
	}
	return out
}

func copyPathToClipboard(app *state.AppState, uiCtx *ui.Context, p string) {
	if uiCtx != nil {
		uiCtx.Clipboard().SetText(p)
	}
	if app != nil {
		app.ShowToast(trPeek(app, i18n.KeyFilesCopiedPath), theme.ToneOK)
	}
}

func addGoToFolderItem(app *state.AppState, ctrl *Controller, pane *PaneState, m *ui.Menu) {
	m.Item(trPeek(app, i18n.KeyFilesGoToFolderEllipsis)).Icon(theme.MenuIcon(theme.IconFolderOpen)).Disabled(!paneReady(pane)).OnClick(func() {
		ctrl.focusPane(pane)
		ctrl.OpenGoToFolder(pane)
	})
}

func addGoToTerminalFolderItem(app *state.AppState, ctrl *Controller, pane *PaneState, m *ui.Menu) {
	_, _, ok := ctrl.terminalDirFor(pane)
	m.Item(trPeek(app, i18n.KeyFilesGoToTerminalFolder)).Disabled(!ok).OnClick(func() {
		ctrl.focusPane(pane)
		ctrl.GoToTerminalFolder(pane)
	})
}

func addShowHiddenItem(app *state.AppState, ctrl *Controller, m *ui.Menu) {
	m.Item(trPeek(app, i18n.KeyFilesShowHidden)).Checked(ctrl.ShowHidden.Peek()).OnClick(func() {
		ctrl.SetShowHidden(!ctrl.ShowHidden.Peek())
	})
}

// desktopPaneActionItems mirrors Tamio's pane Actions menu (650-684) and keeps
// Tamigo's collision policy and transfer queue controls in a submenu/section.
func desktopPaneActionItems(app *state.AppState, ctrl *Controller, pane, other *PaneState, uiCtx *ui.Context, m *ui.Menu) {
	m.Item(trPeek(app, i18n.KeyFilesNewFolderEllipsis)).Icon(theme.MenuIcon(theme.IconFolderPlus)).Disabled(!paneReady(pane)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.NewFolderOpen.Set(true)
	})
	if pane.Kind.Peek() == PaneRemote {
		m.Item(trPeek(app, i18n.KeyFilesUploadFiles)).Disabled(pane.MachineID.Peek() == uuid.Nil).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.chooseUpload(pane, trPeek(app, i18n.KeyFilesUploadFiles))
		})
	}
	if other != nil {
		if sel := ctrl.visibleSelectionPeek(pane); len(sel) > 0 && paneReady(other) {
			peerName := paneSourceNamePeek(ctrl, other)
			peerDir := other.CurrentPath.Peek()
			m.Item(trfPeek(app, i18n.KeyFilesCopyCountTo, len(sel), peerName)).Icon(theme.MenuIcon(paneTransferIcon(pane))).OnClick(func() {
				_, err := ctrl.transferEntries(pane, other, sel, peerDir)
				ctrl.report(pane, err)
			})
		}
	}
	m.Separator()

	addGoToFolderItem(app, ctrl, pane, m)
	addGoToTerminalFolderItem(app, ctrl, pane, m)

	m.Item(trPeek(app, i18n.KeyCommonRefresh)).Icon(theme.MenuIcon(theme.IconRefreshCW)).Disabled(!paneReady(pane)).OnClick(func() {
		ctrl.focusPane(pane)
		ctrl.RefreshPane(pane)
	})
	addShowHiddenItem(app, ctrl, m)
	m.Item(trPeek(app, i18n.KeyFilesCopyPath)).Icon(theme.MenuIcon(theme.IconCopy)).Disabled(pane.CurrentPath.Peek() == "").OnClick(func() {
		copyPathToClipboard(app, uiCtx, pane.CurrentPath.Peek())
	})
	if pane.Kind.Peek() == PaneLocal {
		m.Item(trPeek(app, i18n.KeyFilesShowInFinder)).Disabled(!paneReady(pane)).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.RevealInFinder(pane)
		})
	} else if pane.Kind.Peek() == PaneRemote && pane.MachineID.Peek() != uuid.Nil && app != nil {
		mid, dir := pane.MachineID.Peek(), pane.CurrentPath.Peek()
		m.Item(trPeek(app, i18n.KeyFilesOpenTerminalHere)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			app.OpenTerminalWithSnippet(mid, "cd "+shellQuote(dir))
		})
	}

	m.Separator()
	m.Submenu(trPeek(app, i18n.KeyFilesCollisionPolicy), func(sub *ui.Menu) {
		loc := currentLocale(app)
		if app != nil {
			loc = app.Locale.Peek()
		}
		for _, opt := range localizedCollisionOptions(app, loc) {
			o := opt
			sub.Item(o.Label).Radio(ctrl.Collision.Peek() == o.Value).OnClick(func() { ctrl.Collision.Set(o.Value) })
		}
	})
	m.Item(trPeek(app, i18n.KeyFilesTransfers)).Icon(theme.MenuIcon(theme.IconArrowUpDown)).Checked(ctrl.QueueOpen.Peek()).OnClick(func() {
		ctrl.QueueOpen.Set(!ctrl.QueueOpen.Peek())
	})
}

// desktopRowMenu mirrors Tamio's item context menu (980-1013) with remote edit.
func desktopRowMenu(app *state.AppState, ctrl *Controller, pane, other *PaneState, entry sftp.FileEntry, uiCtx *ui.Context, m *ui.Menu) {
	if entry.IsDir {
		m.Item(trPeek(app, i18n.KeyCommonOpen)).Icon(theme.MenuIcon(theme.IconFolderOpen)).OnClick(func() {
			ctrl.Navigate(pane, entry.Path)
		})
	} else if pane.Kind.Peek() == PaneLocal {
		m.Item(trPeek(app, i18n.KeyCommonOpen)).Icon(theme.MenuIcon(theme.IconFileText)).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.OpenEntry(pane, entry)
		})
	}
	if other != nil {
		peerName := paneSourceNamePeek(ctrl, other)
		m.Item(trfPeek(app, i18n.KeyFilesCopyTo, peerName)).Icon(theme.MenuIcon(paneTransferIcon(pane))).Disabled(!paneReady(other)).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.copySelection(pane, other, entry)
		})
	}
	m.Separator()
	m.Item(trPeek(app, i18n.KeyFilesRenameEllipsis)).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.RenameTarget.Set(entry.Path)
		pane.RenameName.Set(entry.Name)
	})
	m.Item(trPeek(app, i18n.KeyFilesCopyPath)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		copyPathToClipboard(app, uiCtx, entry.Path)
	})
	if !entry.IsDir && pane.Kind.Peek() == PaneRemote {
		session := pane.SessionID.Peek()
		m.Separator()
		m.Item(trPeek(app, i18n.KeyFilesEditRemoteFile)).Icon(theme.MenuIcon(theme.IconFileText)).OnClick(func() {
			if pane.SessionID.Peek() == session {
				ctrl.OpenRemoteEditor(pane, entry.Path)
			}
		})
	}
	m.Separator()
	m.Item(trPeek(app, i18n.KeyFilesDeleteEllipsis)).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
		ctrl.focusPane(pane)
		pane.ConfirmDelete.Set(ctrl.actionEntries(pane, entry))
	})
}

// blankAreaMenu is the desktop context menu for non-entry space and the parent
// ".." row, where Tamio (972-979) offers New Folder and Refresh.
func blankAreaMenu(app *state.AppState, ctrl *Controller, pane *PaneState, uiCtx *ui.Context, m *ui.Menu) {
	m.Item(trPeek(app, i18n.KeyFilesNewFolderEllipsis)).Icon(theme.MenuIcon(theme.IconFolderPlus)).Disabled(!paneReady(pane)).OnClick(func() {
		ctrl.focusPane(pane)
		pane.NewFolderOpen.Set(true)
	})
	if pane.Kind.Peek() == PaneRemote {
		noServer := pane.MachineID.Peek() == uuid.Nil
		m.Item(trPeek(app, i18n.KeyFilesUploadFiles)).Disabled(noServer).OnClick(func() {
			ctrl.focusPane(pane)
			ctrl.chooseUpload(pane, trPeek(app, i18n.KeyFilesUploadFiles))
		})
		paste := m.Item(trPeek(app, i18n.KeyFilesPasteFiles)).Shortcut(ui.Cmd, ui.KeyV).Disabled(noServer)
		if app != nil && app.Locked.Peek() {
			paste.Disabled(true)
		}
		paste.OnClick(func() { ctrl.requestUpload(pane, ctrl.readClipboard) })
	}
	m.Separator()

	addGoToFolderItem(app, ctrl, pane, m)
	addGoToTerminalFolderItem(app, ctrl, pane, m)
	m.Item(trPeek(app, i18n.KeyCommonRefresh)).Icon(theme.MenuIcon(theme.IconRefreshCW)).Disabled(!paneReady(pane)).OnClick(func() {
		ctrl.focusPane(pane)
		ctrl.RefreshPane(pane)
	})
	addShowHiddenItem(app, ctrl, m)
}

// entryKindText matches Tamio's FileEntry.kind lowercase strings (FileBrowser.swift:25).
func entryKindText(entry sftp.FileEntry) string {
	if entry.IsDir {
		return "folder"
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(entry.Name)), ".")
	if ext == "" {
		if entry.IsSymlink {
			return "alias"
		}
		return "file"
	}
	switch ext {
	case "txt", "md", "log", "conf", "cfg", "ini", "yml", "yaml", "json", "toml", "xml", "csv":
		return ext
	case "sh", "bash", "zsh", "py", "rb", "js", "ts", "go", "rs", "swift", "c", "h", "cpp", "java", "php":
		return "script"
	case "png", "jpg", "jpeg", "gif", "webp", "heic", "svg":
		return "image"
	case "zip", "gz", "tgz", "bz2", "xz", "zst", "tar", "7z", "rar":
		return "archive"
	case "mp4", "mov", "mkv", "webm":
		return "video"
	case "mp3", "flac", "wav", "m4a":
		return "audio"
	case "pdf":
		return "pdf"
	default:
		return ext
	}
}
