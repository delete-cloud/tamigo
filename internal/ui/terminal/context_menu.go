package terminal

import (
	"runtime"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// buildTerminalContextMenu appends Tamigo's terminal context-menu items. Callers
// that append to MyGo's built-in menu add a separator before calling this.
func (c *Controller) buildTerminalContextMenu(m *ui.Menu, tab *Tab) {
	if m == nil {
		return
	}
	app := c.app

	m.Item(trPeek(app, i18n.KeyTerminalFindEllipsis)).
		Icon(theme.MenuIcon(theme.IconSearch)).
		Shortcut(ui.Cmd, ui.KeyF).
		OnClick(func() { c.OpenFindBar() })

	m.Item(trPeek(app, i18n.KeyNavSnippets)).
		Icon(theme.MenuIcon(theme.IconPanelRight)).
		Checked(c.SnippetDrawer.Peek()).
		OnClick(func() { c.ToggleSnippets() })

	m.Item(trPeek(app, i18n.KeyTerminalNewSnippetEllipsis)).
		Icon(theme.MenuIcon(theme.IconPlus)).
		OnClick(func() { c.OpenSnippetEditor(nil) })

	m.Separator()

	m.Item(trPeek(app, i18n.KeyTerminalDuplicate)).
		Icon(theme.MenuIcon(theme.IconCopyPlus)).
		Disabled(tab == nil).
		OnClick(func() { c.DuplicateTab(tab) })

	m.Item(trPeek(app, i18n.KeyTerminalQuickConnect)).
		Icon(theme.MenuIcon(theme.IconPlug)).
		Checked(c.QuickConnect.Peek()).
		OnClick(func() {
			c.QuickConnect.Set(!c.QuickConnect.Peek())
			if app != nil {
				app.Navigate(state.RouteTerminal)
			}
		})

	if runtime.GOOS != "ios" && runtime.GOOS != "android" {
		m.Item(trPeek(app, i18n.KeyTerminalOpenLocalTerminal)).
			Icon(theme.MenuIcon(theme.IconLaptop)).
			OnClick(func() {
				c.OpenLocalTab()
				if app != nil {
					app.Navigate(state.RouteTerminal)
				}
			})
	}

	if app != nil {
		m.Submenu(trPeek(app, i18n.KeyTerminalNewSessionOn), func(sm *ui.Menu) {
			machines := app.Machines.Peek()
			if len(machines) == 0 {
				sm.Item(trPeek(app, i18n.KeyTerminalNoSavedServers)).Disabled(true)
				return
			}
			for _, mc := range machines {
				m := mc
				sm.Item(machineLabel(m)).OnClick(func() {
					c.OpenTab(m.ID, "")
				})
			}
		}).Icon(theme.MenuIcon(theme.IconPlus))
	}

	if tabs := c.Tabs.Peek(); len(tabs) > 0 {
		activeID := c.ActiveTabID.Peek()
		m.Submenu(trPeek(app, i18n.KeyTerminalSwitchSession), func(sm *ui.Menu) {
			for _, t := range tabs {
				t := t
				sm.Item(t.Title.Peek()).Checked(t.ID == activeID).OnClick(func() {
					c.SelectTab(t.ID)
				})
			}
		}).Icon(theme.MenuIcon(theme.IconTerminal))
	}

	if tab != nil && !tab.IsLocal && app != nil {
		m.Item(trPeek(app, i18n.KeyTerminalOpenInSFTP)).
			Icon(theme.MenuIcon(theme.IconFolder)).
			Disabled(!c.matchesTarget(tab)).
			OnClick(func() {
				if !c.matchesTarget(tab) {
					return
				}
				app.OpenSFTPSnapshot(tab.machine, tab.CurrentDir.Peek(), false)
			})
	}

	m.Separator()

	if tab != nil {
		switch tab.Status.Peek() {
		case StatusConnected, StatusConnecting:
			m.Item(trPeek(app, i18n.KeyCommonDisconnect)).
				Icon(theme.MenuIcon(theme.IconPlug)).
				OnClick(func() { c.DisconnectTab(tab.ID) })
		case StatusDisconnected, StatusError, StatusHostKeyPrompt:
			m.Item(trPeek(app, i18n.KeyCommonReconnect)).
				Icon(theme.MenuIcon(theme.IconRotateCW)).
				OnClick(func() { c.ReconnectTab(tab.ID) })
		}
	}

	m.Item(trPeek(app, i18n.KeyTerminalCloseSession)).
		Icon(theme.MenuIcon(theme.IconX)).
		Danger().
		Disabled(tab == nil).
		OnClick(func() {
			if tab != nil {
				c.RequestCloseTab(tab.ID)
			}
		})
}
