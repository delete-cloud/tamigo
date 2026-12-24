package home

import (
	"slices"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Single selection belongs to the inspector. Only a selection of two or
// more is kept locally, so closing the inspector also deselects its card.
type cardSelection struct {
	app       *state.AppState
	inspector *inspectorState
	visible   *ui.Memo[[]domain.Machine]
	batch     *ui.Signal[map[uuid.UUID]bool]
	anchor    uuid.UUID
	pending   *ui.Signal[[]uuid.UUID]
}

func newCardSelection(app *state.AppState, inspector *inspectorState, visible *ui.Memo[[]domain.Machine], compact *ui.Memo[bool]) *cardSelection {
	c := &cardSelection{
		app: app, inspector: inspector, visible: visible,
		batch:   ui.NewSignalFunc[map[uuid.UUID]bool](nil, nil),
		pending: ui.NewSignalFunc[[]uuid.UUID](nil, slices.Equal[[]uuid.UUID]),
	}
	ui.Watch(compact.Get, func(small, _ bool) {
		if small {
			c.batch.Set(nil)
			c.pending.Set(nil)
			c.anchor = uuid.Nil
		}
	})
	ui.Watch(app.SelectedMachineID.Get, func(id, _ *uuid.UUID) {
		c.pending.Set(nil)
		if id != nil && len(c.batch.Peek()) > 0 {
			c.batch.Set(nil)
		}
	})
	ui.WatchFunc(visible.Get, func(machines, _ []domain.Machine) {
		if compact.Peek() {
			return
		}
		c.pending.Set(nil)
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
			c.apply(keep, uuid.Nil)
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
	next, anchor := selection.Click(order, cur, anchor, id, toggle, extend)
	c.apply(next, anchor)
}

func (c *cardSelection) apply(ids map[uuid.UUID]bool, anchor uuid.UUID) {
	c.pending.Set(nil)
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
		OnShortcut(0, ui.KeyEscape, c.clear).
		OnShortcut(0, ui.KeyBackspace, c.askDelete).
		OnShortcut(ui.Cmd, ui.KeyBackspace, c.askDelete).
		OnShortcut(0, ui.KeyDelete, c.askDelete)
}

// Return true when the batch menu replaces the normal per-server actions.
func (c *cardSelection) menu(menu *ui.Menu, id uuid.UUID) bool {
	multi := c.batch.Peek()[id]
	if !multi && len(c.batch.Peek()) > 0 {
		c.click(id, false, false)
	}
	if multi {
		menu.Item(c.app.TPeek(i18n.KeyHomeOpenTerminals)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(c.openTerminals)
		menu.Item(c.app.TPeek(i18n.KeyHomeCopyAddresses)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(c.copyAddresses)
		menu.Item(c.app.TPeek(i18n.KeyCommonDelete)).Icon(theme.MenuIcon(theme.IconTrash)).OnClick(c.askDelete)
		menu.Separator()
	}
	menu.Item(c.app.TPeek(i18n.KeyHomeToggleSelection)).Checked(c.current()[id]).OnClick(func() { c.click(id, true, false) })
	menu.Item(c.app.TPeek(i18n.KeyCommonSelectAll)).OnClick(c.selectAll)
	if multi {
		menu.Item(c.app.TPeek(i18n.KeyCommonDeselectAll)).OnClick(c.clear)
	} else {
		menu.Separator()
	}
	return multi
}

func (c *cardSelection) openTerminals() {
	selection.OpenTerminals(c.app, c.orderedSelected())
	c.clear()
}

func (c *cardSelection) copyAddresses() {
	selection.CopyAddresses(c.app, c.visible.Peek(), c.current())
}

func (c *cardSelection) askDelete() {
	c.pending.Set(c.orderedSelected())
}

func (c *cardSelection) confirmDelete() {
	pending := c.pending.Peek()
	c.pending.Set(nil)
	if len(pending) == 0 || !slices.Equal(pending, c.orderedSelected()) {
		return
	}
	c.clear()
	selection.DeleteConfirmed(c.app, pending)
}

func (c *cardSelection) actionBar() {
	t := func(key i18n.Key) func() string { return func() string { return c.app.T(key) } }
	bar := func(background s.Color) ui.Element {
		return ui.Row().Style(
			s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingY(theme.S2),
			s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true), s.Background(background),
		)
	}
	ui.Show(func() bool { return len(c.pending.Get()) > 0 }, func() {
		bar(theme.CDangerFill).Children(func() {
			ui.Text(func() string { return selection.DeletePrompt(c.app, len(c.pending.Get())) }).Style(theme.FBodyStrong, s.TextColor(theme.CDanger))
			theme.SmallButton(t(i18n.KeyCommonCancel), theme.ButtonSecondary, func() { c.pending.Set(nil) })
			theme.SmallButton(t(i18n.KeyCommonDelete), theme.ButtonDanger, c.confirmDelete)
		})
	}, func() {
		ui.Show(func() bool { return len(c.batch.Get()) > 1 }, func() {
			bar(theme.CAccentFill).Children(func() {
				ui.Text(func() string { return c.app.Tf(i18n.KeyHomeSelectedCount, len(c.batch.Get())) }).Style(theme.FBodyStrong, s.TextColor(theme.CAccent))
				theme.ButtonWith(t(i18n.KeyHomeOpenTerminals), theme.IconSquareTerminal, theme.ButtonSecondary, theme.ButtonSmall, c.openTerminals)
				theme.ButtonWith(t(i18n.KeyHomeCopyAddresses), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, c.copyAddresses)
				theme.ButtonWith(t(i18n.KeyCommonDelete), theme.IconTrash, theme.ButtonDanger, theme.ButtonSmall, c.askDelete)
				theme.SmallButton(t(i18n.KeyCommonDeselectAll), theme.ButtonGhost, c.clear)
			})
		})
	})
}
