package files

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

// A picker, drag, or destination lookup can outlive navigation or reconnect.
type paneLocation struct {
	pane             *PaneState
	session, machine uuid.UUID
	dir              string
	kind             PaneKind
}

func (p *PaneState) location() paneLocation {
	return paneLocation{p, p.SessionID.Peek(), p.MachineID.Peek(), p.CurrentPath.Peek(), p.Kind.Peek()}
}

func (l paneLocation) current() bool {
	return l.pane != nil && l.pane.location() == l && !l.pane.Loading.Peek()
}

type paneDragItem struct {
	source  paneLocation
	entries []sftp.FileEntry
	spring  *springTarget
}

func (c *Controller) drop(item paneDragItem, dst *PaneState, dir string) error {
	if !item.source.current() || dst.Loading.Peek() {
		return fmt.Errorf("file list changed, drag again")
	}
	src := item.source.pane
	if len(item.entries) == 0 || src == dst && dir == src.CurrentPath.Peek() {
		return nil
	}
	for _, e := range item.entries {
		if !src.validChild(e) {
			return fmt.Errorf("invalid drag source %q", e.Name)
		}
	}
	if src.Kind.Peek() == PaneRemote && dst.Kind.Peek() == PaneRemote && src.MachineID.Peek() == dst.MachineID.Peek() {
		if _, ok := c.transferMachine(src); !ok {
			return fmt.Errorf("source server changed, reconnect first")
		}
		if _, ok := c.transferMachine(dst); !ok {
			return fmt.Errorf("destination server changed, reconnect first")
		}
		return c.moveRemote(src, dst, item.entries, dir)
	}
	_, err := c.transferEntries(src, dst, item.entries, dir)
	return err
}

type remoteMover interface{ MoveNoReplace(string, string) error }

// Same-host drag is a move. The explicit Copy action remains a relay.
func (c *Controller) moveRemote(src, dst *PaneState, entries []sftp.FileEntry, dir string) error {
	rc := src.connectedClient()
	mover, ok := rc.(remoteMover)
	if !ok || dst.connectedClient() == nil {
		return fmt.Errorf("remote move unavailable")
	}
	dir = path.Clean(dir)
	if path.Clean(src.CurrentPath.Peek()) == dir {
		return nil
	}
	for _, e := range entries {
		if e.IsDir && (dir == e.Path || strings.HasPrefix(dir, e.Path+"/")) {
			return fmt.Errorf("cannot move %q into itself", e.Name)
		}
	}
	source, target := src.location(), dst.location()
	go func() {
		moved := false
		existing, err := rc.ListDir(dir)
		if err == nil {
			occupied := make(map[string]bool, len(existing))
			for _, e := range existing {
				occupied[e.Name] = true
			}
			for _, e := range entries {
				if occupied[e.Name] {
					err = fmt.Errorf("%q already exists in %q", e.Name, dir)
					break
				}
			}
		}
		if err == nil {
			for _, e := range entries {
				if err = mover.MoveNoReplace(e.Path, path.Join(dir, e.Name)); err != nil {
					err = fmt.Errorf("move %q: %w", e.Name, err)
					break
				}
				moved = true
			}
		}
		c.post(func() {
			if moved && source.current() {
				src.clearSelection()
				c.RefreshPane(src)
			}
			if moved && dst != src && target.current() {
				c.RefreshPane(dst)
			}
			c.report(dst, err)
		})
	}()
	return nil
}

// TransferEntry copies one item into the opposite pane.
func (c *Controller) TransferEntry(src, dst *PaneState, entry sftp.FileEntry) (uuid.UUID, error) {
	return c.transferEntries(src, dst, []sftp.FileEntry{entry}, dst.CurrentPath.Peek())
}

func (c *Controller) copySelection(src, dst *PaneState, entry sftp.FileEntry) {
	_, err := c.transferEntries(src, dst, c.actionEntries(src, entry), dst.CurrentPath.Peek())
	c.report(src, err)
}

// HandleFileDrop navigates a local pane on a single directory drop and
// transfers files dropped from the system into the displayed directory.
func (c *Controller) HandleFileDrop(p *PaneState, paths []string) error {
	if p == nil || len(paths) == 0 {
		return nil
	}
	if p.Kind.Peek() == PaneLocal && len(paths) == 1 {
		if info, err := os.Stat(paths[0]); err == nil && info.IsDir() {
			c.Navigate(p, paths[0])
			return nil
		}
	}
	return c.externalDrop(p, p.CurrentPath.Peek(), paths)
}

func (c *Controller) UploadLocalPaths(dst *PaneState, paths []string) error {
	if dst == nil || dst.Kind.Peek() != PaneRemote {
		return fmt.Errorf("select a destination server first")
	}
	return c.externalDrop(dst, dst.CurrentPath.Peek(), paths)
}

func (c *Controller) externalDrop(dst *PaneState, dir string, paths []string) error {
	var entries []sftp.FileEntry
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("invalid file path %q", p)
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		p = filepath.Clean(p)
		entries = append(entries, sftp.FileEntry{Name: filepath.Base(p), Path: p, IsDir: info.IsDir(), IsSymlink: info.Mode()&os.ModeSymlink != 0})
	}
	_, err := c.transferEntries(nil, dst, entries, dir)
	return err
}

func (c *Controller) transferMachine(p *PaneState) (domain.Machine, bool) {
	m, ok := c.app.MachineByID(p.MachineID.Peek())
	return m, ok && (p.snapshot.ID == uuid.Nil || reflect.DeepEqual(p.snapshot, m.SyncContent()))
}

// A nil source represents local paths supplied by the OS.
func (c *Controller) transferEntries(src, dst *PaneState, entries []sftp.FileEntry, dir string) (uuid.UUID, error) {
	if c.app == nil || c.app.Transfers() == nil {
		return uuid.Nil, fmt.Errorf("transfer queue unavailable")
	}
	if c.PendingConflict.Peek() != nil {
		return uuid.Nil, fmt.Errorf("resolve the current file conflict first")
	}
	if len(entries) == 0 || dir == "" || dst.Loading.Peek() || src != nil && src.Loading.Peek() {
		return uuid.Nil, fmt.Errorf("file list unavailable")
	}
	req := sftp.TransferRequest{Direction: sftp.DirectionLocal, Destination: dir, Collision: c.Collision.Peek()}
	if src != nil && src.Kind.Peek() == PaneRemote {
		m, ok := c.transferMachine(src)
		if !ok {
			return uuid.Nil, fmt.Errorf("source server changed, reconnect first")
		}
		req.From = &m
		req.Direction = sftp.DirectionDownload
	}
	if dst.Kind.Peek() == PaneRemote {
		m, ok := c.transferMachine(dst)
		if !ok {
			return uuid.Nil, fmt.Errorf("destination server changed, reconnect first")
		}
		req.To = &m
		req.Direction = sftp.DirectionUpload
		if req.From != nil {
			req.Direction = sftp.DirectionRelay
		}
	}
	if req.Direction == sftp.DirectionLocal {
		req.TrashLocal = c.trashReplacement
	}
	items := make([]pendingTransferItem, 0, len(entries))
	existing := make(map[string]bool)
	for _, e := range entries {
		if err := sftp.ValidateEntryName(e.Name); err != nil {
			return uuid.Nil, err
		}
		if e.IsSymlink && req.Direction != sftp.DirectionLocal {
			return uuid.Nil, fmt.Errorf("SFTP transfer of symbolic links is unsupported")
		}
		req.Sources = []string{e.Path}
		items = append(items, pendingTransferItem{name: e.Name, isDir: e.IsDir, req: req, existing: existing})
	}
	if req.Collision == sftp.CollisionAsk && req.To != nil {
		if dir != dst.CurrentPath.Peek() {
			rc := dst.connectedClient()
			if rc == nil {
				return uuid.Nil, fmt.Errorf("remote pane disconnected")
			}
			target := dst.location()
			var source paneLocation
			if src != nil {
				source = src.location()
			}
			go func() {
				listing, err := rc.ListDir(dir)
				c.post(func() {
					if err == nil && (!target.current() || src != nil && !source.current()) {
						err = fmt.Errorf("file list changed, drop again")
					}
					if err == nil && c.PendingConflict.Peek() != nil {
						err = fmt.Errorf("resolve the current file conflict first")
					}
					if err == nil {
						for _, e := range listing {
							existing[e.Name] = e.IsDir
						}
						_, err = c.submitTransferItems(items)
					}
					c.report(dst, err)
				})
			}()
			return uuid.Nil, nil
		}
		for _, e := range dst.Entries.Peek() {
			existing[e.Name] = e.IsDir
		}
	}
	return c.submitTransferItems(items)
}

// Read the system file list, never arbitrary clipboard text as local paths.
func systemClipboardFiles() ([]string, error) {
	if !mygo.App.IsReady() {
		return nil, fmt.Errorf("system clipboard unavailable")
	}
	files, err := mygo.Clipboard.ReadFiles()
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("no files on clipboard")
	}
	return files, err
}

func (c *Controller) chooseUpload(p *PaneState, title string) {
	c.requestUpload(p, func() ([]string, error) {
		if !mygo.App.IsReady() {
			return nil, fmt.Errorf("system file access unavailable")
		}
		return mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Multiple: true})
	})
}

func (c *Controller) requestUpload(p *PaneState, read func() ([]string, error)) {
	target := p.location()
	if !target.current() || target.kind != PaneRemote || target.machine == uuid.Nil {
		c.report(p, fmt.Errorf("select a destination server first"))
		return
	}
	go func() {
		files, err := read()
		c.post(func() {
			if err == nil && len(files) == 0 {
				return
			}
			if err == nil && (!target.current() || c.app != nil && c.app.Locked.Peek()) {
				err = fmt.Errorf("upload destination changed, select files again")
			}
			if err == nil {
				err = c.UploadLocalPaths(p, files)
			}
			c.report(p, err)
		})
	}()
}

// Dispatch native trash to the UI. Queue shutdown can wait for running jobs on
// that thread, so a cancelled job must not block waiting for its own UI task.
func (c *Controller) trashReplacement(ctx context.Context, name string, original os.FileInfo) error {
	done := make(chan error, 1)
	c.post(func() {
		if ctx.Err() != nil {
			return
		}
		now, err := os.Lstat(name)
		if err == nil && (!os.SameFile(original, now) || original.Size() != now.Size() || !original.ModTime().Equal(now.ModTime())) {
			err = fmt.Errorf("destination changed during copy")
		}
		if err == nil {
			err = c.trash(name)
		}
		done <- err
	})
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return sftp.ErrTransferCancelled
	case <-c.stopped:
		return sftp.ErrTransferCancelled
	}
}
