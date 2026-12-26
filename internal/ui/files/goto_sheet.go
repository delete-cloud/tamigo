package files

import (
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderGoToFolderSheet(app *state.AppState, ctrl *Controller) {
	visible := ui.NewSignal(ctrl.GoToFolderOpen.Peek())
	ui.Watch(ctrl.GoToFolderOpen.Get, func(open, _ bool) { visible.Set(open) })
	ui.Watch(visible.Get, func(show, _ bool) {
		if !show && ctrl.GoToFolderOpen.Peek() {
			ctrl.CloseGoToFolder()
			visible.Set(ctrl.GoToFolderOpen.Peek())
		}
	})
	ui.DialogBase(visible, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.CScrim), theme.SafeAreaPadding(theme.S2))
		panel.Style(s.Width(s.Fill), s.MaxWidth(440), s.MaxHeight(s.Fill))
		ui.DynamicOn(func() i18n.Locale { return currentLocale(app) }, func(loc i18n.Locale) {
			theme.Sheet(trLoc(app, loc, i18n.KeyFilesGoToFolderTitle), "", func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						c := ctrl.goToFolderTarget()
						if c == nil {
							return ""
						}
						return paneSourceName(ctrl, c)
					}).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					theme.TextField(ctrl.GoToFolderPath, trLoc(app, loc, i18n.KeyFilesGoToFolderPlaceholder), false).
						OnSubmit(func() { ctrl.SubmitGoToFolder() }).
						Style(s.Width(s.Fill)).AutoFocus()
					ui.Show(func() bool { return ctrl.GoToFolderError.Get() != "" }, func() {
						ui.Text(ctrl.GoToFolderError.Get).Style(theme.FHelp, s.TextColor(theme.CDanger))
					})
				})
			}, func() {
				theme.Button(func() string { return tr(ctrl.app, i18n.KeyCommonCancel) }, theme.ButtonGhost, ctrl.CloseGoToFolder)
				theme.Button(func() string { return tr(ctrl.app, i18n.KeyFilesOK) }, theme.ButtonPrimary, ctrl.SubmitGoToFolder)
			})
		})
	})
}
