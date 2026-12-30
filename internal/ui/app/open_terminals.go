package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// OpenTerminalsRequests increments to open the shell's multi-select Open Terminals dialog.
// Alias of theme.OpenTerminalsRequests so feature pages can trigger it without importing app.
var OpenTerminalsRequests = theme.OpenTerminalsRequests

// RequestOpenTerminals asks the shell to present the Open Terminals picker on the UI thread.
func RequestOpenTerminals() {
	theme.RequestOpenTerminals()
}

func openTerminalsFiltered(all []domain.Machine, q string) []domain.Machine {
	out := make([]domain.Machine, 0, len(all))
	for _, m := range all {
		if q == "" || m.MatchesSearch(q) {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func renderOpenTerminalsHost(app *state.AppState) {
	open := ui.NewSignal(false)
	query := ui.NewSignal("")
	selected := ui.NewSignalFunc(map[uuid.UUID]bool(nil), nil)

	lastReq := OpenTerminalsRequests.Peek()
	ui.Watch(OpenTerminalsRequests.Get, func(v, _ int) {
		if v == lastReq {
			return
		}
		lastReq = v
		if app.Locked.Peek() {
			return
		}
		query.Set("")
		selected.Set(map[uuid.UUID]bool{})
		open.Set(true)
	})
	ui.Watch(app.Locked.Get, func(locked, _ bool) {
		if locked {
			open.Set(false)
		}
	})

	filtered := func() []domain.Machine {
		return openTerminalsFiltered(app.Machines.Get(), query.Get())
	}
	selectedCount := func() int {
		n := 0
		for _, on := range selected.Get() {
			if on {
				n++
			}
		}
		return n
	}
	allFilteredSelected := func() bool {
		list := filtered()
		if len(list) == 0 {
			return false
		}
		sel := selected.Get()
		for _, m := range list {
			if !sel[m.ID] {
				return false
			}
		}
		return true
	}
	toggleAllFiltered := func() {
		list := openTerminalsFiltered(app.Machines.Peek(), query.Peek())
		if len(list) == 0 {
			return
		}
		cur := selected.Peek()
		next := make(map[uuid.UUID]bool, len(cur)+len(list))
		for k, on := range cur {
			if on {
				next[k] = true
			}
		}
		allOn := true
		for _, m := range list {
			if !cur[m.ID] {
				allOn = false
				break
			}
		}
		if allOn {
			for _, m := range list {
				delete(next, m.ID)
			}
		} else {
			for _, m := range list {
				next[m.ID] = true
			}
		}
		selected.Set(next)
	}
	confirm := func() {
		sel := selected.Peek()
		if len(sel) == 0 {
			return
		}
		var picked []domain.Machine
		for _, m := range app.Machines.Peek() {
			if sel[m.ID] {
				picked = append(picked, m)
			}
		}
		if len(picked) == 0 {
			return
		}
		open.Set(false)
		for _, m := range picked {
			app.OpenTerminalSnapshot(m, "", false)
		}
	}

	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(
			s.Background(theme.CScrim),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Padding(theme.S4),
		)
		panel.Style(
			theme.DialogMotion(),
			s.Width(520),
			s.MaxWidth(s.Fill),
			s.Height(470),
			s.MaxHeight(s.Fill),
			s.Padding(0),
			s.Background(theme.CSurfaceSolid),
			s.Radius(theme.RadiusCard),
			s.BorderWidth(0.5),
			s.BorderColor(theme.CHairlineSolid),
			s.Shadow(s.BoxShadow{Y: 16, Blur: 60, Color: s.RGBA(0, 0, 0, 0.22)}),
			s.Overflow(s.Clip),
		).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(
					s.Width(s.Fill),
					s.Shrink(0),
					s.PaddingTop(theme.S4),
					s.PaddingX(theme.S5),
					s.PaddingBottom(theme.S3),
				).Children(func() {
					ui.Text(func() string { return app.T(i18n.KeyShellOpenTerminalsTitle) }).Style(theme.FSheetTitle)
				})
				pickerHairline()

				ui.Row().Style(
					s.Width(s.Fill),
					s.Shrink(0),
					s.PaddingX(theme.S5),
					s.PaddingTop(theme.S4),
					s.Align(s.Center),
					s.Gap(theme.S2),
				).Children(func() {
					ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.DynamicOn(app.Locale.Get, func(i18n.Locale) {
							theme.SearchField(query, app.TPeek(i18n.KeyShellSearchServers), 0)
						})
					})
					selectLabel := func() string {
						if allFilteredSelected() {
							return app.T(i18n.KeyCommonDeselectAll)
						}
						return app.T(i18n.KeyCommonSelectAll)
					}
					theme.Button(selectLabel, theme.ButtonSecondary, toggleAllFiltered).
						Disabled(func() bool { return len(filtered()) == 0 })
				})

				ui.Box().Style(
					s.Width(s.Fill),
					s.Grow(1),
					s.MinHeight(0),
					s.PaddingX(theme.S5),
					s.PaddingTop(theme.S3),
					s.PaddingBottom(theme.S4),
				).Children(func() {
					ui.Column().Style(
						s.Width(s.Fill),
						s.Height(s.Fill),
						s.Radius(theme.RadiusLG),
						s.BorderWidth(1),
						s.BorderColor(theme.CHairlineSolid),
						s.Overflow(s.Clip),
					).Children(func() {
						ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(4), s.Gap(2)).Children(func() {
								ui.For(filtered, func(m domain.Machine) string {
									return fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%s", m.ID, m.Name, m.RemoteAddress, m.RemotePort, m.Group)
								}, func(m domain.Machine) {
									renderOpenTerminalsRow(selected, m)
								})
							})
						})
					})
				})

				pickerHairline()
				ui.Box().Style(
					s.Width(s.Fill),
					s.Shrink(0),
					s.PaddingX(theme.S5),
					s.PaddingBottom(theme.S3),
				).Children(func() {
					ui.Row().Style(
						s.Width(s.Fill),
						s.Height(44),
						s.Align(s.Center),
						s.Gap(theme.S2),
					).Children(func() {
						countLabel := func() string {
							n := selectedCount()
							if n == 1 {
								return app.T(i18n.KeyShellOpenTerminalsOne)
							}
							return app.Tf(i18n.KeyShellOpenTerminalsCount, n)
						}
						ui.Text(countLabel).Style(
							s.FontSize(theme.FontBody),
							s.TextColor(s.Palette.TextMuted),
							theme.FTabular,
						)
						ui.Spacer()
						theme.Button(func() string { return app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
							open.Set(false)
						})
						theme.Button(func() string { return app.T(i18n.KeyCommonOpen) }, theme.ButtonPrimary, confirm).
							Disabled(func() bool { return selectedCount() == 0 })
					})
				})
			})
		})
	})
}

func pickerHairline() {
	ui.Box().Style(
		s.Width(s.Fill),
		s.Height(0.5),
		s.Shrink(0),
		s.Background(theme.CHairlineSolid),
	)
}

func renderOpenTerminalsRow(selected *ui.Signal[map[uuid.UUID]bool], m domain.Machine) {
	isSel := func() bool { return selected.Get()[m.ID] }
	ui.ButtonBase().Label(m.Name).Style(
		s.Width(s.Fill),
		s.Height(40),
		s.Shrink(0),
		s.Radius(6),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.PaddingX(theme.S2),
		s.Gap(theme.S3),
		s.Cursor(s.CursorPointer),
		theme.SelectionMotion,
		s.Background(func() s.Color {
			if isSel() {
				return theme.CRowSelected
			}
			return s.Transparent
		}),
		s.When(func() bool { return !isSel() }, s.Hover(s.Background(theme.CFill6))),
	).OnClick(func() {
		cur := selected.Peek()
		next := make(map[uuid.UUID]bool, len(cur)+1)
		for k, on := range cur {
			if on {
				next[k] = true
			}
		}
		if next[m.ID] {
			delete(next, m.ID)
		} else {
			next[m.ID] = true
		}
		selected.Set(next)
	}).Children(func() {
		ui.DynamicOn(isSel, func(on bool) {
			icon := theme.IconSquare
			col := theme.CControlBorder
			if on {
				icon = theme.IconSquareCheck
				col = theme.CAccent
			}
			ui.Box().Style(s.Width(15), s.Height(15), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				theme.Icon(icon, 15, col)
			})
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(m.Name).Style(s.FontSize(theme.FontBody), s.TextColor(theme.CInk), s.SingleLine(true))
			ui.Text(m.RemoteAddress+":"+m.RemotePort).Style(
				s.FontSize(theme.FontCode),
				s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true),
			)
		})
		if m.Group != "" {
			theme.Tag(m.Group, "", theme.TagNeutral)
		}
	})
}
