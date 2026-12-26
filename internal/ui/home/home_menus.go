package home

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// appendServerCoreMenuItems appends Tamio ServerMenuBuilder's More items
// (New Terminal .. Delete…) after the caller's leading tool items.
func appendServerCoreMenuItems(app *state.AppState, menu *ui.Menu, m domain.Machine, cards *cardSelection) {
	mid := m.ID
	menu.Item(app.TPeek("home.parity.new_terminal")).Icon(theme.MenuIcon(theme.IconPlus)).OnClick(func() {
		app.OpenTerminalSnapshot(m, "", false)
	})
	if pins := app.MenuBarPins(); pins != nil {
		pinned := false
		for _, id := range pins.IDs() {
			if id == mid {
				pinned = true
				break
			}
		}
		menu.Item(app.TPeek("home.parity.show_in_menu_bar")).Checked(pinned).OnClick(func() {
			pins.Set(mid, !pinned)
		})
	}
	menu.Separator()
	menu.Item(app.TPeek("home.parity.edit_ellipsis")).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() {
		id := mid
		app.OpenServerEditor(&id)
	})
	menu.Item(app.TPeek(i18n.KeyCommonDuplicate)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		origName := m.Name
		cards.confirm.Set(&homeConfirm{
			Title:  app.TfPeek("home.parity.duplicate_title", origName),
			Cancel: app.TPeek(i18n.KeyCommonCancel),
			Action: app.TPeek(i18n.KeyCommonDuplicate),
			OnConfirm: func() {
				dup, err := app.DuplicateMachine(mid)
				if err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				if strings.TrimSpace(origName) != "" {
					dup.Name = strings.TrimSpace(origName) + " copy"
					if err := app.SaveMachine(dup); err != nil {
						app.ShowToast(err.Error(), theme.ToneDanger)
						return
					}
				}
			},
		})
	})
	menu.Item(app.TPeek("home.parity.copy_address")).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
		ui.Current().WriteClipboard(m.RemoteAddress)
		app.ShowToast(app.TPeek(i18n.KeyServersCopiedAddress), theme.ToneOK)
	})
	menu.Item(app.TPeek("home.parity.copy_ssh_command")).Icon(theme.MenuIcon(theme.IconTerminal)).OnClick(func() {
		ui.Current().WriteClipboard(m.SSHCommand(nil, true))
	})
	menu.Item(app.TPeek("home.parity.forget_host_key")).Icon(theme.MenuIcon(theme.IconKeyRound)).OnClick(func() {
		cards.confirm.Set(&homeConfirm{
			Title:   app.TfPeek("home.parity.forget_title", m.Name),
			Message: app.TPeek("home.parity.forget_message"),
			Cancel:  app.TPeek(i18n.KeyCommonCancel),
			Action:  app.TPeek("home.parity.forget_action"),
			OnConfirm: func() {
				if _, err := app.ForgetKnownHostForMachine(m); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			},
		})
	})
	menu.Separator()
	menu.Item(app.TPeek("home.parity.delete_ellipsis")).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
		cards.askDeleteIDs([]uuid.UUID{mid})
	})
}

// buildDesktopMoreMenu is the card ⋯ menu: ServerMenuBuilder.menu(includesTools: false)
// plus Tamigo's extra actions after a trailing separator.
func buildDesktopMoreMenu(app *state.AppState, menu *ui.Menu, m domain.Machine, cards *cardSelection, refreshOne, refreshAll func()) {
	appendServerCoreMenuItems(app, menu, m, cards)
	menu.Separator()
	mid := m.ID
	menu.Item(app.TPeek(i18n.KeyHomeOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		app.OpenSFTPSnapshot(m, "", true)
	})
	menu.Item(app.TPeek("home.parity.open_monitor")).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		app.OpenMonitorForMachine(mid)
	})
	menu.Item(app.TPeek(i18n.KeyHomeRefreshStatus)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshOne)
	if refreshAll != nil {
		menu.Item(app.TPeek(i18n.KeyHomeRefreshAll)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshAll)
	}
	menu.Separator()
	menu.Item(app.TPeek(i18n.KeyCommonSelectAll)).OnClick(cards.selectAll)
	if len(cards.current()) > 0 {
		menu.Item(app.TPeek(i18n.KeyCommonDeselectAll)).OnClick(cards.clear)
	}
}

// buildDesktopContextMenu builds the right-click menu for a card.
// It follows HomeViewController's onContextMenu: a card inside a multi-selection
// shows multiMenu; any other card is selected alone and shows the single menu.
func buildDesktopContextMenu(app *state.AppState, menu *ui.Menu, m domain.Machine, cards *cardSelection, refreshOne func()) {
	mid := m.ID
	sel := cards.current()
	if sel[mid] && len(sel) > 1 {
		ids := cards.orderedSelected()
		count := len(ids)
		menu.Item(app.TfPeek("home.parity.open_terminal_n", count)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
			for _, id := range ids {
				if target, ok := app.MachineByID(id); ok {
					app.OpenTerminalSnapshot(target, "", true)
				}
			}
		})
		menu.Item(app.TfPeek("home.parity.copy_addresses_n", count)).Icon(theme.MenuIcon(theme.IconCopy)).OnClick(func() {
			var addresses []string
			for _, id := range ids {
				if target, ok := app.MachineByID(id); ok {
					if addr := strings.TrimSpace(target.RemoteAddress); addr != "" {
						addresses = append(addresses, addr)
					}
				}
			}
			if len(addresses) > 0 {
				ui.Current().WriteClipboard(strings.Join(addresses, "\n"))
			}
		})
		menu.Separator()
		menu.Item(app.TfPeek("home.parity.delete_servers_n", count)).Icon(theme.MenuIcon(theme.IconTrash)).Danger().OnClick(func() {
			cards.askDeleteIDs(ids)
		})
		menu.Separator()
		menu.Item(app.TPeek(i18n.KeyCommonDeselectAll)).OnClick(cards.clear)
		return
	}
	if !sel[mid] {
		cards.click(mid, false, false)
	}
	// Single menu: includesTools: true + Tamio tools, then Tamigo extras after trailing sep.
	menu.Item(app.TPeek(i18n.KeyHomeOpenTerminal)).Icon(theme.MenuIcon(theme.IconSquareTerminal)).OnClick(func() {
		app.OpenTerminalSnapshot(m, "", true)
	})
	menu.Item(app.TPeek(i18n.KeyHomeOpenFiles)).Icon(theme.MenuIcon(theme.IconFolder)).OnClick(func() {
		app.OpenSFTPSnapshot(m, "", true)
	})
	menu.Item(app.TPeek("home.parity.open_monitor")).Icon(theme.MenuIcon(theme.IconActivity)).OnClick(func() {
		app.OpenMonitorForMachine(mid)
	})
	appendServerCoreMenuItems(app, menu, m, cards)
	menu.Separator()
	menu.Item(app.TPeek(i18n.KeyHomeRefreshStatus)).Icon(theme.MenuIcon(theme.IconRefreshCW)).OnClick(refreshOne)
}
