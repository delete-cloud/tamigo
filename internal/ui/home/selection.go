package home

import (
	"maps"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// homeConfirm is a lane-local modal confirmation supporting non-destructive
// (Duplicate / Forget Host Key) and destructive (Delete) primary buttons.
type homeConfirm struct {
	Title       string
	Message     string
	Cancel      string
	Action      string
	Destructive bool
	OnConfirm   func()
}

func homeConfirmDialog(req *ui.Signal[*homeConfirm]) {
	ui.DialogFor(req, func(c *homeConfirm, panel ui.Element) {
		panel.Style(s.Width(s.Fill), s.MaxWidth(400), s.Padding(theme.S5), s.Gap(theme.S4), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusCard))
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
			ui.Text(c.Title).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(3))
			if c.Message != "" {
				ui.Text(c.Message).Style(theme.FBody, s.TextColor(s.Palette.TextMuted))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
			theme.Button(c.Cancel, theme.ButtonSecondary, func() {
				if req.Peek() != c {
					return
				}
				req.Set(nil)
			})
			variant := theme.ButtonPrimary
			if c.Destructive {
				variant = theme.ButtonDanger
			}
			theme.Button(c.Action, variant, func() {
				if req.Peek() != c {
					return
				}
				req.Set(nil)
				if c.OnConfirm != nil {
					c.OnConfirm()
				}
			})
		})
	})
}

// Single selection belongs to the inspector. Only a selection of two or
// more is kept locally, so closing the inspector also deselects its card.
type cardSelection struct {
	app       *state.AppState
	inspector *inspectorState
	visible   *ui.Memo[[]domain.Machine]
	batch     *ui.Signal[map[uuid.UUID]bool]
	anchor    uuid.UUID
	confirm   *ui.Signal[*homeConfirm]
}

func newCardSelection(app *state.AppState, inspector *inspectorState, visible *ui.Memo[[]domain.Machine], compact *ui.Memo[bool]) *cardSelection {
	c := &cardSelection{
		app: app, inspector: inspector, visible: visible,
		batch:   ui.NewSignalFunc[map[uuid.UUID]bool](nil, nil),
		confirm: ui.NewSignal[*homeConfirm](nil),
	}
	uiCtx := ui.Current()
	deferPost := func(fn func()) {
		if uiCtx != nil {
			uiCtx.Post(fn)
			return
		}
		fn()
	}
	// Watch runs its callback eagerly; AppState.Navigate holds sigMu across the
	// flush that mounts Page, so SelectMachine must never run synchronously here.
	// Skipping the initial compact callback also preserves drill-in selection.
	initialCompact := true
	ui.Watch(compact.Get, func(small, _ bool) {
		if initialCompact {
			initialCompact = false
			return
		}
		if small {
			c.batch.Set(nil)
			c.anchor = uuid.Nil
			c.confirm.Set(nil)
			deferPost(func() {
				if app.SelectedMachineID.Peek() != nil {
					app.SelectMachine(nil)
				}
			})
		}
	})
	ui.Watch(app.SelectedMachineID.Get, func(id, _ *uuid.UUID) {
		if id != nil && len(c.batch.Peek()) > 0 {
			c.batch.Set(nil)
		}
	})
	ui.WatchFunc(visible.Get, func(machines, _ []domain.Machine) {
		if compact.Peek() {
			return
		}
		current := c.current()
		if len(current) == 0 {
			return
		}
		keep := make(map[uuid.UUID]bool)
		for _, m := range machines {
			if current[m.ID] {
				keep[m.ID] = true
			}
		}
		if len(keep) != len(current) {
			anchor := c.anchor
			if !keep[anchor] {
				anchor = uuid.Nil
			}
			deferPost(func() {
				if compact.Peek() || !maps.Equal(c.current(), current) {
					return
				}
				c.confirm.Set(nil)
				c.apply(keep, anchor)
			})
		}
	}, nil)
	return c
}

func (c *cardSelection) single() uuid.UUID {
	if id := c.app.SelectedMachineID.Peek(); id != nil {
		return *id
	}
	return uuid.Nil
}

func (c *cardSelection) current() map[uuid.UUID]bool {
	if ids := c.batch.Peek(); len(ids) > 0 {
		return ids
	}
	if id := c.single(); id != uuid.Nil {
		return map[uuid.UUID]bool{id: true}
	}
	return nil
}

func (c *cardSelection) isSelectedTracked(id uuid.UUID) bool {
	if c.batch.Get()[id] {
		return true
	}
	sel := c.app.SelectedMachineID.Get()
	return sel != nil && *sel == id
}

// Keep all actions in displayed order and never target a hidden card.
func (c *cardSelection) orderedSelected() []uuid.UUID {
	return selection.MachineIDs(c.visible.Peek(), c.current())
}

func (c *cardSelection) click(id uuid.UUID, toggle, extend bool) {
	cur := c.current()
	anchor := c.anchor
	if len(cur) == 0 {
		anchor = uuid.Nil
	}
	visible := c.visible.Peek()
	order := make([]uuid.UUID, 0, len(visible))
	for _, m := range visible {
		order = append(order, m.ID)
		if anchor == uuid.Nil && cur[m.ID] {
			anchor = m.ID
		}
	}
	next, nextAnchor := selection.Click(order, cur, anchor, id, toggle, extend)
	c.apply(next, nextAnchor)
}

func (c *cardSelection) apply(ids map[uuid.UUID]bool, anchor uuid.UUID) {
	c.anchor = anchor
	var target uuid.UUID
	if len(ids) == 1 {
		for id := range ids {
			target = id
		}
		ids = nil
	}
	c.batch.Set(ids)
	if c.single() != target {
		c.inspector.resetTransient()
		c.app.SelectMachine(&target) // SelectMachine maps uuid.Nil to no inspector.
	}
}

func (c *cardSelection) clear() { c.apply(nil, uuid.Nil) }

func (c *cardSelection) selectAll() {
	ids := make(map[uuid.UUID]bool)
	for _, m := range c.visible.Peek() {
		ids[m.ID] = true
	}
	c.apply(ids, c.anchor)
}

func (c *cardSelection) shortcuts(grid ui.Element) {
	grid.Focusable().
		OnShortcut(ui.Cmd, ui.KeyA, c.selectAll).
		OnShortcut(0, ui.KeyEscape, func() {
			if c.confirm.Peek() == nil {
				c.clear()
			}
		}).
		OnShortcut(0, ui.KeyBackspace, c.askDelete).
		OnShortcut(ui.Cmd, ui.KeyBackspace, c.askDelete).
		OnShortcut(0, ui.KeyDelete, c.askDelete)
}

func (c *cardSelection) openTerminals() {
	ids := c.orderedSelected()
	for _, id := range ids {
		if m, ok := c.app.MachineByID(id); ok {
			c.app.OpenTerminalSnapshot(m, "", true)
		}
	}
	c.clear()
}

func (c *cardSelection) copyAddresses() {
	selection.CopyAddresses(c.app, c.visible.Peek(), c.current())
}

func (c *cardSelection) askDelete() {
	c.askDeleteIDs(c.orderedSelected())
}

func (c *cardSelection) askDeleteIDs(rawIDs []uuid.UUID) {
	if c.confirm.Peek() != nil {
		return
	}
	var ids []uuid.UUID
	for _, id := range rawIDs {
		if _, ok := c.app.MachineByID(id); ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	count := len(ids)
	var title, message string
	if count == 1 {
		name := ids[0].String()
		if m, ok := c.app.MachineByID(ids[0]); ok {
			name = m.Name
			if strings.TrimSpace(name) == "" {
				name = MachineBaseName(m)
			}
		}
		title = c.app.TfPeek("home.parity.delete_title_one", name)
		message = c.app.TPeek("home.parity.delete_msg_one")
	} else {
		title = c.app.TfPeek("home.parity.delete_title_n", count)
		message = c.app.TPeek("home.parity.delete_msg_many")
	}
	c.confirm.Set(&homeConfirm{
		Title:       title,
		Message:     message,
		Cancel:      c.app.TPeek(i18n.KeyCommonCancel),
		Action:      c.app.TPeek(i18n.KeyCommonDelete),
		Destructive: true,
		OnConfirm: func() {
			c.clear()
			selection.DeleteConfirmed(c.app, ids)
		},
	})
}

func (c *cardSelection) actionBar() {
	t := func(key i18n.Key) func() string { return func() string { return c.app.T(key) } }
	ui.Show(func() bool { return len(c.batch.Get()) > 1 }, func() {
		ui.Row().Style(
			s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingY(theme.S2),
			s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true), s.Background(theme.CAccentFill), s.Shrink(0),
		).Children(func() {
			ui.Text(func() string { return c.app.Tf(i18n.KeyHomeSelectedCount, len(c.batch.Get())) }).Style(theme.FBodyStrong, s.TextColor(theme.CAccent))
			theme.ButtonWith(t(i18n.KeyHomeOpenTerminals), theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonSmall, c.openTerminals)
			theme.ButtonWith(t(i18n.KeyHomeCopyAddresses), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, c.copyAddresses)
			theme.ButtonWith(func() string { return c.app.T("home.parity.delete_ellipsis") }, theme.IconTrash, theme.ButtonDanger, theme.ButtonSmall, c.askDelete)
			theme.SmallButton(t(i18n.KeyCommonDeselectAll), theme.ButtonGhost, c.clear)
		})
	})
}
