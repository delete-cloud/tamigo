package files

import (
	"fmt"
	"path"
	"path/filepath"

	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (p *PaneState) clearSelection() {
	p.SelectedPath.Set("")
	p.SelectedPaths.Set(nil)
	p.ConfirmDelete.Set(nil)
}

func (c *Controller) selectEntry(p *PaneState, entry sftp.FileEntry, mods ui.Modifiers) {
	if p.Loading.Peek() {
		return
	}
	toggle, extend := mods&ui.Cmd != 0, mods&ui.Shift != 0
	if entry.IsDir && !toggle && !extend {
		c.Navigate(p, entry.Path)
		return
	}
	var order []string
	for _, e := range c.VisibleEntriesFor(p) {
		order = append(order, e.Path)
	}
	selected, anchor := selection.Click(order, p.SelectedPaths.Peek(), p.SelectedPath.Peek(), entry.Path, toggle, extend)
	p.SelectedPath.Set(anchor)
	p.SelectedPaths.Set(selected)
	p.ConfirmDelete.Set(nil)
}

// Only act on selected rows visible under the current filter, in display
// order. A quick action on a different row targets only that row.
func (c *Controller) actionEntries(p *PaneState, entry sftp.FileEntry) []sftp.FileEntry {
	if p.Loading.Peek() {
		return nil
	}
	selected := p.SelectedPaths.Peek()
	var entries []sftp.FileEntry
	found := false
	for _, e := range c.VisibleEntriesFor(p) {
		if e.Path == entry.Path {
			if !selected[e.Path] {
				return []sftp.FileEntry{e}
			}
			found = true
		}
		if selected[e.Path] {
			entries = append(entries, e)
		}
	}
	if !found {
		return nil
	}
	return entries
}

func systemTrash(name string) error {
	if !mygo.App.IsReady() {
		return fmt.Errorf("system trash unavailable")
	}
	return mygo.Shell.TrashItem(name)
}

func (c *Controller) report(p *PaneState, err error) {
	if err == nil {
		return
	}
	p.Error.Set(err.Error())
	if c.app != nil {
		c.app.ShowToast(err.Error(), theme.ToneDanger)
	}
}

// DeleteEntry trashes a local item or permanently removes a remote item.
func (c *Controller) DeleteEntry(p *PaneState, target string) {
	for _, e := range p.Entries.Peek() {
		if e.Path == target {
			c.deleteEntries(p, []sftp.FileEntry{e})
			return
		}
	}
}

func (p *PaneState) validChild(e sftp.FileEntry) bool {
	if sftp.ValidateEntryName(e.Name) != nil {
		return false
	}
	if p.Kind.Peek() == PaneLocal {
		return filepath.Join(p.CurrentPath.Peek(), e.Name) == e.Path
	}
	return path.Join(p.CurrentPath.Peek(), e.Name) == e.Path
}

func (c *Controller) deleteEntries(p *PaneState, entries []sftp.FileEntry) {
	if p.Loading.Peek() || len(entries) == 0 {
		return
	}
	p.ConfirmDelete.Set(nil)
	visible := map[string]sftp.FileEntry{}
	for _, e := range c.VisibleEntriesFor(p) {
		visible[e.Path] = e
	}
	for _, e := range entries {
		if !p.validChild(e) || visible[e.Path] != e {
			c.report(p, fmt.Errorf("file list changed, select the files again"))
			return
		}
	}
	p.clearSelection()
	if p.Kind.Peek() == PaneLocal {
		var err error
		for _, e := range entries {
			if err = c.trash(e.Path); err != nil {
				err = fmt.Errorf("move %q to trash: %w", e.Name, err)
				break
			}
		}
		c.RefreshPane(p)
		c.report(p, err)
		return
	}
	rc := p.connectedClient()
	if rc == nil {
		c.report(p, fmt.Errorf("remote pane disconnected"))
		return
	}
	session := p.SessionID.Peek()
	go func() {
		var err error
		for _, e := range entries {
			if err = rc.Remove(e.Path); err != nil {
				err = fmt.Errorf("delete %q: %w", e.Name, err)
				break
			}
		}
		c.post(func() {
			if p.SessionID.Peek() != session || p.connectedClient() != rc {
				return
			}
			if !p.Loading.Peek() {
				c.RefreshPane(p)
			}
			c.report(p, err)
		})
	}()
}

// Use the client belonging to the visible session. Never reconnect to a
// different server to finish a delayed drag, delete, or directory lookup.
func (p *PaneState) connectedClient() RemoteClient {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Kind.Peek() != PaneRemote || p.remoteID != p.MachineID.Peek() {
		return nil
	}
	return p.remoteClient
}
