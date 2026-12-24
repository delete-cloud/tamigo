package files

import (
	"strings"

	"github.com/google/uuid"
)

// FollowDirectory is deliberately narrower than Navigate. An OSC 7 report
// comes from untrusted terminal output. It may list a directory only on the
// pane's existing SFTP connection, never open a local path, redial SSH, or
// launch a ProxyCommand. A failed listing leaves the user's view untouched.
func (c *Controller) FollowDirectory(pane *PaneState, mid uuid.UUID, dir string, current func() bool) {
	valid := func() bool {
		return current() && (c.app == nil || (pane.snapshot.ID == mid && c.app.MatchesMachine(pane.snapshot)))
	}
	if !valid() || mid == uuid.Nil || !strings.HasPrefix(dir, "/") || pane.Kind.Peek() != PaneRemote ||
		pane.MachineID.Peek() != mid || pane.Loading.Peek() || pane.CurrentPath.Peek() == dir {
		return
	}
	pane.mu.Lock()
	client, id := pane.remoteClient, pane.remoteID
	pane.mu.Unlock()
	if client == nil || id != mid {
		return
	}

	gen, _, cancel := pane.beginNav(remoteOpTimeout)
	pane.Loading.Set(true)
	go func() {
		defer cancel()
		entries, err := client.ListDir(dir)
		if err != nil && !isFilesystemErr(err) && pane.isCurrentNav(gen) {
			pane.evictRemoteClient(client)
		}
		c.post(func() {
			if !pane.isCurrentNav(gen) {
				return
			}
			defer pane.Loading.Set(false)
			if err != nil || !valid() || pane.Kind.Peek() != PaneRemote || pane.MachineID.Peek() != mid ||
				pane.NewFolderOpen.Peek() || pane.RenameTarget.Peek() != "" ||
				len(pane.ConfirmDelete.Peek()) > 0 || c.Editor.Open.Peek() || c.PendingConflict.Peek() != nil {
				return
			}
			if current := pane.CurrentPath.Peek(); current != "" {
				back := append([]string(nil), pane.BackStack.Peek()...)
				pane.BackStack.Set(append(back, current))
				pane.ForwardStack.Set(nil)
			}
			pane.clearSelection()
			pane.CurrentPath.Set(dir)
			pane.Entries.Set(entries)
		})
	}()
}
