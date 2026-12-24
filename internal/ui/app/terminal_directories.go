package app

import (
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Keep the last consumed serial in the shell so navigating elsewhere in Files
// and remounting the page won't replay an old prompt. A new report while Files
// is hidden is picked up when that server pane becomes visible again.
func watchTerminalDirectories(app *state.AppState, mode *ui.Signal[mobileMode], term *terminal.Controller, fc *files.Controller) {
	ctx := ui.Current()
	followed := make(map[uuid.UUID]uint64)
	ui.WatchFunc(app.SFTPRequests.Get, func(requests, _ []state.SFTPRequest) {
		for _, req := range requests {
			// A path explicitly chosen by the user wins over an earlier OSC 7.
			if req.InitialPath != "" {
				followed[req.MachineID] = term.DirectoryReports.Peek()[req.MachineID].Serial
			}
		}
	}, nil)

	type target struct {
		pane   *files.PaneState
		mid    uuid.UUID
		report terminal.DirectoryReport
	}
	ui.Watch(func() target {
		if app.ActiveRoute.Get() != state.RouteFiles || app.Locked.Get() ||
			(theme.IsCompact(ctx.Size().Get().Width) && mode.Get() != mobileModeRoute) ||
			len(app.SFTPRequests.Get()) != 0 {
			return target{}
		}
		pane := fc.Right
		if fc.ActivePaneID.Get() == "left" {
			pane = fc.Left
		}
		if pane.Kind.Get() != files.PaneRemote || pane.SessionID.Get() == uuid.Nil ||
			pane.Loading.Get() || pane.CurrentPath.Get() == "" || pane.HostKeyPrompt.Get() != nil || pane.Error.Get() != "" ||
			pane.NewFolderOpen.Get() || pane.RenameTarget.Get() != "" || len(pane.ConfirmDelete.Get()) != 0 ||
			fc.Editor.Open.Get() || fc.PendingConflict.Get() != nil {
			return target{}
		}
		mid := pane.MachineID.Get()
		return target{pane, mid, term.DirectoryReports.Get()[mid]}
	}, func(next, _ target) {
		if next.pane == nil || next.report.Serial == 0 || next.report.Serial == followed[next.mid] {
			return
		}
		followed[next.mid] = next.report.Serial
		fc.FollowDirectory(next.pane, next.mid, next.report.Path, func() bool {
			return term.IsCurrentDirectory(next.mid, next.report)
		})
	})
}
