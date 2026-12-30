package files

import (
	"io"
	"os"
	"slices"
	"time"

	"github.com/delete-cloud/tamigo/internal/sftp"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const previewLimit = 16 << 10

// Preview is opt-in via Space. Never follow a listed link, start a new
// connection, or read an entire large file for a transient panel.
func readPreview(e sftp.FileEntry, remote bool, rc RemoteClient) string {
	if e.IsDir || e.IsSymlink || !e.Mode.IsRegular() || e.Size < 0 || e.Size > previewLimit {
		return ""
	}
	var data []byte
	var err error
	if remote {
		if rc == nil {
			return ""
		}
		data, err = rc.ReadTextFile(e.Path, previewLimit)
	} else {
		info, statErr := os.Lstat(e.Path)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > previewLimit {
			return ""
		}
		f, openErr := os.Open(e.Path)
		if openErr != nil {
			return ""
		}
		defer f.Close()
		if actual, statErr := f.Stat(); statErr != nil || !os.SameFile(info, actual) {
			return ""
		}
		data, err = io.ReadAll(io.LimitReader(f, previewLimit+1))
	}
	if err != nil || sftp.ValidateTextFile(data, previewLimit) != nil {
		return ""
	}
	return string(data)
}

// Capture the original target at key-down. A directory round trip must
// retire the dialog even if the read finishes back at the original path.
func (c *Controller) previewBody(p *PaneState, e sftp.FileEntry, look *theme.Preview, preview *ui.Signal[*theme.Preview]) func() {
	at, rc, machine := p.location(), p.connectedClient(), p.snapshot
	valid := func() bool {
		selected := p.SelectedPaths.Get()
		if c.ActivePaneID.Get() != p.ID || len(selected) != 1 || !selected[e.Path] ||
			p.Loading.Get() || p.SessionID.Get() != at.session || p.MachineID.Get() != at.machine ||
			p.CurrentPath.Get() != at.dir || p.Kind.Get() != at.kind || !p.validChild(e) ||
			!slices.Contains(c.VisibleEntriesFor(p), e) || c.app != nil && c.app.Locked.Get() {
			return false
		}
		if at.kind == PaneRemote {
			if rc == nil || p.connectedClient() != rc || machine.ID != at.machine {
				return false
			}
			if c.app != nil {
				c.app.Machines.Get() // Invalidate on edits and sync, including same-ID redirects.
				return c.app.MatchesMachine(machine)
			}
		}
		return true
	}
	return func() {
		if preview.Peek() != look {
			return
		}
		ctx := ui.Current()
		text := ui.NewSignal("")
		active := true
		ui.Watch(valid, func(ok, _ bool) {
			if !ok {
				active = false
				text.Set("")
				if preview.Peek() == look {
					preview.Set(nil)
				}
			}
		})
		if !active || !ui.Untrack(valid) {
			return
		}
		expire := ctx.After(6*time.Second, func() { active = false })
		ui.OnCleanup(func() { active = false; expire() })
		go func() {
			body := readPreview(e, at.kind == PaneRemote, rc)
			if body == "" {
				return
			}
			ctx.Post(func() {
				if active && preview.Peek() == look && ui.Untrack(valid) {
					text.Set(body)
				}
			})
		}()
		ui.Show(func() bool { return text.Get() != "" }, func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0), s.MaxHeight(270), s.Padding(12), s.Background(theme.CFill6), s.Radius(8)).Children(func() {
				ui.Text(text).Style(theme.FCode, s.Width(s.Fill))
			})
		})
	}
}
