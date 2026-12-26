package files

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo"
	"github.com/google/uuid"
)

func systemOpenPath(p string) error {
	if !mygo.App.IsReady() {
		return fmt.Errorf("system open unavailable")
	}
	return mygo.Shell.OpenPath(p)
}

func systemRevealPath(p string) error {
	if !mygo.App.IsReady() {
		return fmt.Errorf("system file viewer unavailable")
	}
	return mygo.Shell.RevealItem(p)
}

func (c *Controller) defaultTerminalDir(pane *PaneState) (string, func() bool, bool) {
	if c.app == nil || pane == nil {
		return "", nil, false
	}
	mid := pane.MachineID.Peek()
	if mid == uuid.Nil {
		return "", nil, false
	}
	term := terminal.Shared(c.app)
	report, ok := term.DirectoryReports.Peek()[mid]
	if !ok || report.Path == "" {
		return "", nil, false
	}
	return report.Path, func() bool { return term.IsCurrentDirectory(mid, report) }, true
}

// NavigateToPath opens a local or remote directory in pane. Relative paths
// resolve against the pane's current folder and "~" expands to the user's home.
// Local targets are checked before navigation so a bad path never replaces the
// visible folder. Remote listing errors surface asynchronously on pane.Error.
func (c *Controller) NavigateToPath(pane *PaneState, targetPath string) error {
	if pane == nil {
		return fmt.Errorf("file pane unavailable")
	}
	raw := strings.TrimSpace(targetPath)
	if raw == "" {
		return fmt.Errorf("folder path is empty")
	}
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return fmt.Errorf("home directory unavailable")
		}
		raw = filepath.Join(home, strings.TrimPrefix(raw, "~/"))
	}

	if pane.Kind.Peek() == PaneLocal {
		if !filepath.IsAbs(raw) {
			raw = filepath.Join(pane.CurrentPath.Peek(), raw)
		}
		clean := filepath.Clean(raw)
		info, err := os.Stat(clean)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%q is not a folder", clean)
		}
		c.Navigate(pane, clean)
		return nil
	}

	if pane.MachineID.Peek() == uuid.Nil {
		return fmt.Errorf("select a destination server first")
	}
	dir := raw
	if !strings.HasPrefix(dir, "/") {
		dir = path.Join(pane.CurrentPath.Peek(), dir)
	}
	dir = path.Clean(dir)
	if dir == "" {
		dir = "/"
	}
	c.Navigate(pane, dir)
	return nil
}

// OpenEntry activates an item: folders navigate, local files open with the
// system handler, and remote files do nothing (matching Tamio's double-click).
func (c *Controller) OpenEntry(pane *PaneState, entry sftp.FileEntry) {
	if pane == nil {
		return
	}
	if entry.IsDir {
		c.Navigate(pane, entry.Path)
		return
	}
	if pane.Kind.Peek() == PaneLocal && c.openLocal != nil {
		if err := c.openLocal(entry.Path); err != nil {
			c.report(pane, err)
		}
	}
}

// RevealInFinder reveals the pane's current local folder in Finder.
func (c *Controller) RevealInFinder(pane *PaneState) {
	if pane == nil || pane.Kind.Peek() != PaneLocal || c.revealLocal == nil {
		return
	}
	if err := c.revealLocal(pane.CurrentPath.Peek()); err != nil {
		c.report(pane, err)
	}
}

func (c *Controller) terminalDirFor(pane *PaneState) (string, func() bool, bool) {
	if pane == nil || pane.Kind.Peek() != PaneRemote || pane.MachineID.Peek() == uuid.Nil || pane.Loading.Peek() || c.terminalDir == nil {
		return "", nil, false
	}
	dir, current, ok := c.terminalDir(pane)
	if !ok || !strings.HasPrefix(dir, "/") {
		return "", nil, false
	}
	if current == nil {
		current = func() bool { return true }
	}
	return dir, current, true
}

// GoToTerminalFolder manually navigates a remote pane to the terminal's latest
// OSC 7 working directory on its existing SFTP connection, independent of the
// automatic follow-directory preference.
func (c *Controller) GoToTerminalFolder(pane *PaneState) {
	dir, current, ok := c.terminalDirFor(pane)
	if !ok {
		return
	}
	if pane.CurrentPath.Peek() == dir {
		c.RefreshPane(pane)
		return
	}
	c.FollowDirectory(pane, pane.MachineID.Peek(), dir, current)
}

// OpenGoToFolder shows the Go to Folder prompt for pane.
func (c *Controller) OpenGoToFolder(pane *PaneState) {
	if pane == nil {
		return
	}
	c.mu.Lock()
	c.goToFolderPane = pane
	c.mu.Unlock()
	c.GoToFolderPath.Set(pane.CurrentPath.Peek())
	c.GoToFolderError.Set("")
	c.GoToFolderOpen.Set(true)
}

// CloseGoToFolder dismisses the Go to Folder prompt without navigating.
func (c *Controller) CloseGoToFolder() {
	c.GoToFolderOpen.Set(false)
	c.GoToFolderError.Set("")
}

func (c *Controller) goToFolderTarget() *PaneState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.goToFolderPane
}

// SubmitGoToFolder validates GoToFolderPath and navigates the target pane.
func (c *Controller) SubmitGoToFolder() {
	c.mu.Lock()
	pane := c.goToFolderPane
	c.mu.Unlock()
	if pane == nil {
		c.CloseGoToFolder()
		return
	}
	if err := c.NavigateToPath(pane, c.GoToFolderPath.Peek()); err != nil {
		c.GoToFolderError.Set(err.Error())
		return
	}
	c.CloseGoToFolder()
}
