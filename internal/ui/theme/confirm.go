package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Confirm asks before an action that can't be undone.
type Confirm struct {
	Title     string
	Message   string
	Cancel    string
	Action    string // names what happens, never just "OK"
	OnConfirm func()
}

// ConfirmDialog mounts the dialog that shows while req holds a Confirm.
// Dismissing it any other way than through its action does nothing.
func ConfirmDialog(req *ui.Signal[*Confirm]) {
	ui.DialogFor(req, func(c *Confirm, panel ui.Element) {
		panel.Style(DialogMotion(), s.Width(s.Fill), s.MaxWidth(400), s.Padding(S5), s.Gap(S4), s.Background(CSurfaceSolid), s.Radius(RadiusCard))
		ui.Column().Style(s.Width(s.Fill), s.Gap(S2)).Children(func() {
			ui.Text(c.Title).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(3))
			if c.Message != "" {
				ui.Text(c.Message).Style(FBody, s.TextColor(s.Palette.TextMuted))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(S2), s.Wrap(true)).Children(func() {
			Button(c.Cancel, ButtonSecondary, func() { req.Set(nil) })
			Button(c.Action, ButtonDanger, func() {
				if req.Peek() != c {
					return
				}
				req.Set(nil)
				c.OnConfirm()
			})
		})
	})
}
