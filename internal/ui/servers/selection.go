package servers

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func (c *controller) setSelection(ids map[uuid.UUID]bool, anchor uuid.UUID) {
	c.pendingDelete.Set(nil)
	c.selectedID.Set(uuid.Nil)
	c.anchor = anchor
	c.selectedIDs.Set(ids)
}

func (c *controller) clearMultiSelect() {
	c.setSelection(nil, uuid.Nil)
}

func (c *controller) selectRow(visible []domain.Machine, id uuid.UUID, mods ui.Modifiers, checkbox bool) {
	toggle, extend := mods&ui.Cmd != 0, mods&ui.Shift != 0
	if !checkbox && !toggle && !extend {
		// Only notify the batch subscribers when leaving multi-selection.
		c.pendingDelete.Set(nil)
		if len(c.selectedIDs.Peek()) > 0 {
			c.selectedIDs.Set(nil)
		}
		c.anchor = id
		c.selectedID.Set(id)
		c.app.SelectMachine(&id)
		return
	}
	cur := c.selectedIDs.Peek()
	if single := c.selectedID.Peek(); single != uuid.Nil && !checkbox {
		cur = map[uuid.UUID]bool{single: true}
	}
	order := make([]uuid.UUID, len(visible))
	for i, m := range visible {
		order[i] = m.ID
	}
	next, anchor := selection.Click(order, cur, c.anchor, id, toggle || (checkbox && !extend), extend)
	c.setSelection(next, anchor)
}

func (c *controller) selectAll(list []domain.Machine, toggle bool) {
	cur := c.selectedIDs.Peek()
	next := make(map[uuid.UUID]bool, len(list))
	for _, m := range list {
		next[m.ID] = true
		if !cur[m.ID] {
			toggle = false
		}
	}
	if toggle || len(list) == 0 {
		c.clearMultiSelect()
		return
	}
	c.setSelection(next, list[0].ID)
}

func (c *controller) selectionKey(list []domain.Machine, k ui.KeyEvent) bool {
	switch {
	case k.Key == ui.KeySpace && k.Mods == 0:
		if c.app.Locked.Peek() || c.redaction.Peek() != domain.RedactedNone || c.selectedID.Peek() == uuid.Nil || len(c.selectedIDs.Peek()) > 1 {
			return false
		}
		for _, m := range list {
			if m.ID != c.selectedID.Peek() {
				continue
			}
			port := strings.TrimSpace(m.RemotePort)
			if port == "" {
				port = "22"
			}
			detail := "SSH · " + port
			if g := strings.TrimSpace(m.Group); g != "" {
				detail = g + "  ·  " + detail
			}
			if info := c.app.MetricsByMachine.Peek()[m.ID]; info != nil && !info.CollectedAt.IsZero() {
				// This is a snapshot, not a live subscription.
				detail += fmt.Sprintf("  ·  CPU %.0f%% (%s)", float64(info.Processor.Summary.SumUsed), info.CollectedAt.Local().Format(time.DateTime))
			}
			c.preview.Set(&theme.Preview{Icon: theme.IconServer, Title: displayMachineName(m), Value: m.RemoteAddress, Detail: detail})
			return true
		}
		return false
	case k.Key == ui.KeyA && k.Mods == ui.Cmd:
		c.selectAll(list, false)
	case k.Key == ui.KeyEscape && k.Mods == 0:
		if len(c.pendingDelete.Peek()) > 0 {
			c.pendingDelete.Set(nil)
		} else {
			if c.selectedID.Peek() == uuid.Nil && len(c.selectedIDs.Peek()) == 0 {
				return false
			}
			c.clearMultiSelect()
		}
	case (k.Key == ui.KeyDelete && k.Mods == 0) || (k.Key == ui.KeyBackspace && (k.Mods == 0 || k.Mods == ui.Cmd)):
		if single := c.selectedID.Peek(); single != uuid.Nil {
			c.setSelection(map[uuid.UUID]bool{single: true}, single)
		}
		c.askDelete(list)
		return len(c.pendingDelete.Peek()) > 0
	default:
		return false
	}
	return true
}

func (c *controller) openSelected(list []domain.Machine) {
	selection.OpenTerminals(c.app, selection.MachineIDs(list, c.selectedIDs.Peek()))
	c.clearMultiSelect()
}

func (c *controller) copySelected(list []domain.Machine) {
	selection.CopyAddresses(c.app, list, c.selectedIDs.Peek())
}

func (c *controller) askDelete(list []domain.Machine) {
	c.pendingDelete.Set(selection.MachineIDs(list, c.selectedIDs.Peek()))
}

func (c *controller) deleteSelected(list []domain.Machine) {
	pending := c.pendingDelete.Peek()
	c.pendingDelete.Set(nil)
	if len(pending) == 0 || !slices.Equal(pending, selection.MachineIDs(list, c.selectedIDs.Peek())) {
		return
	}
	c.clearMultiSelect()
	selection.DeleteConfirmed(c.app, pending)
}

func (c *controller) selectionMenu(menu *ui.Menu, visible *ui.Memo[[]domain.Machine]) {
	n := len(c.selectedIDs.Peek())
	menu.Item(c.app.TfPeek("servers.parity.openTerminalCount", n)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() { c.openSelected(visible.Peek()) })
	menu.Item(c.app.TfPeek("servers.parity.copyAddressesCount", n)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() { c.copySelected(visible.Peek()) })
	menu.Separator()
	menu.Item(c.app.TfPeek("servers.parity.deleteServersCount", n)).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() { c.askDelete(visible.Peek()) })
	menu.Separator()
	menu.Item(c.app.TPeek(i18n.KeyCommonDeselectAll)).OnClick(func() { c.clearMultiSelect() })
}

// Row actions always target just that row, even when a batch is selected.
func (c *controller) singleDeleteDialog(visible *ui.Memo[[]domain.Machine]) {
	ui.DialogFor(c.singleDelete, func(id uuid.UUID, panel ui.Element) {
		panel.Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(400), s.Padding(theme.S5), s.Gap(theme.S3), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusBox), s.BorderWidth(0.5), s.BorderColor(theme.CHairlineSolid))
		ui.Text(func() string {
			name := redactedText
			if m, ok := c.app.MachineByID(id); ok && c.redaction.Get() == domain.RedactedNone {
				name = displayMachineName(m)
			}
			return c.app.Tf("servers.parity.deleteOneTitle", name)
		}).Style(theme.FBodyStrong, s.FontSize(14), s.TextColor(s.Palette.Text))
		ui.Text(func() string { return c.app.T("servers.parity.deleteOneInformative") }).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() { c.singleDelete.Set(uuid.Nil) })
			theme.Button(func() string { return c.app.T(i18n.KeyCommonDelete) }, theme.ButtonDanger, func() {
				if c.singleDelete.Peek() != id {
					return
				}
				c.singleDelete.Set(uuid.Nil)
				if !c.app.Locked.Peek() && slices.ContainsFunc(visible.Peek(), func(m domain.Machine) bool { return m.ID == id }) {
					selection.DeleteConfirmed(c.app, []uuid.UUID{id})
				}
			})
		})
	})
}

func (c *controller) askConfirm(title, message, action string, destructive bool, onConfirm func()) {
	c.confirmBox.Set(&serverConfirm{Title: title, Message: message, Action: action, Destructive: destructive, OnConfirm: onConfirm})
}

func (c *controller) confirmDialog() {
	ui.DialogFor(c.confirmBox, func(item *serverConfirm, panel ui.Element) {
		if item == nil {
			return
		}
		panel.Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(400), s.Padding(theme.S5), s.Gap(theme.S3), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusBox), s.BorderWidth(0.5), s.BorderColor(theme.CHairlineSolid))
		ui.Text(item.Title).Style(theme.FBodyStrong, s.FontSize(14), s.TextColor(s.Palette.Text))
		if item.Message != "" {
			ui.Text(item.Message).Style(theme.FHelp, s.TextColor(s.Palette.TextMuted))
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
			theme.Button(func() string { return c.app.T(i18n.KeyCommonCancel) }, theme.ButtonSecondary, func() {
				if c.confirmBox.Peek() == item {
					c.confirmBox.Set(nil)
				}
			})
			variant := theme.ButtonPrimary
			if item.Destructive {
				variant = theme.ButtonDanger
			}
			theme.Button(item.Action, variant, func() {
				if c.confirmBox.Peek() != item {
					return
				}
				c.confirmBox.Set(nil)
				if item.OnConfirm != nil {
					item.OnConfirm()
				}
			})
		})
	})
}
