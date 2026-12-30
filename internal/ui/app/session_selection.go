package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/files"
	"github.com/delete-cloud/tamigo/internal/ui/selection"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// An owner row represents exactly the sessions shown when selected. A new
// tab or pane invalidates that row's selection, but renaming a server doesn't.
type sessionRow struct {
	machine uuid.UUID
	members string
	tab     *terminal.Tab
}

func (o sessionOwner) rowKey() sessionRow {
	var members strings.Builder
	for _, t := range o.terminals {
		fmt.Fprintf(&members, "T%p,", t)
	}
	for _, p := range o.panes {
		fmt.Fprintf(&members, "F%s/%s,", p.pane.ID, p.session)
	}
	if o.monitorID != uuid.Nil {
		fmt.Fprintf(&members, "M%s", o.monitorID)
	}
	return sessionRow{machine: o.machineID, members: members.String()}
}

type sidebarSessions struct {
	app       *state.AppState
	term      *terminal.Controller
	files     *files.Controller
	owners    *ui.Memo[[]sessionOwner]
	ownersKey *ui.Memo[string]
	active    *ui.Memo[sessionRow]
	multi     *ui.Signal[map[sessionRow]bool]
	anchor    sessionRow
	pending   *ui.Signal[*sessionClose]
}

func newSidebarSessions(app *state.AppState, term *terminal.Controller, fc *files.Controller) *sidebarSessions {
	c := &sidebarSessions{
		app: app, term: term, files: fc,
		multi:   ui.NewSignalFunc(map[sessionRow]bool(nil), nil),
		pending: ui.NewSignal[*sessionClose](nil),
	}
	c.owners = ui.NewMemoFunc(func() []sessionOwner { return collectSessionOwners(app, term, fc) }, nil)
	c.ownersKey = ui.NewMemo(func() string { return sessionOwnersKey(c.owners.Get()) })
	c.active = ui.NewMemo(func() sessionRow {
		route := app.ActiveRoute.Get()
		if route.IsSession() {
			for _, o := range c.owners.Get() {
				if route == state.RouteTerminal {
					for _, t := range o.terminals {
						if t.ID == term.ActiveTabID.Get() {
							if len(o.terminals) > 1 {
								return sessionRow{tab: t}
							}
							return o.rowKey()
						}
					}
				} else if route == state.RouteFiles {
					// Either remote pane can be focused independently of the last launch.
					for _, target := range o.panes {
						if target.pane.ID == fc.ActivePaneID.Get() {
							return o.rowKey()
						}
					}
				} else if mid := app.ActiveSessionMachineID.Get(); mid != nil && *mid == o.machineID {
					return o.rowKey()
				}
			}
		}
		return sessionRow{}
	})
	ui.Watch(c.ownersKey.Get, func(_, _ string) {
		order := c.order()
		if !slices.Contains(order, c.anchor) {
			c.anchor = sessionRow{}
		}
		current := c.multi.Peek()
		next := make(map[sessionRow]bool)
		for _, key := range order {
			if current[key] {
				next[key] = true
			}
		}
		if len(next) != len(current) {
			c.multi.Set(next)
		}
	})
	ui.Watch(fc.ActivePaneID.Get, func(_, _ string) {
		if app.ActiveRoute.Peek() == state.RouteFiles {
			c.clear()
		}
	})
	ui.Watch(app.Locked.Get, func(locked, _ bool) {
		if locked {
			c.pending.Set(nil)
			c.clear()
		}
	})
	ui.Watch(app.ActiveRoute.Get, func(route, _ state.Route) {
		if !route.IsSession() {
			c.clear()
		}
	})
	return c
}

func (c *sidebarSessions) order() []sessionRow {
	var order []sessionRow
	for _, o := range c.owners.Peek() {
		order = append(order, o.rowKey())
		if len(o.terminals) > 1 {
			for _, t := range o.terminals {
				order = append(order, sessionRow{tab: t})
			}
		}
	}
	return order
}

func (c *sidebarSessions) selected(key sessionRow) bool {
	if multi := c.multi.Get(); len(multi) > 0 {
		return multi[key]
	}
	return c.active.Get() == key
}

func (c *sidebarSessions) clear() {
	c.multi.Set(nil)
	c.anchor = sessionRow{}
}

// Modifier clicks change only the sidebar selection, leaving the active tool alone.
func (c *sidebarSessions) click(key sessionRow) bool {
	mods := ui.Current().Modifiers()
	toggle, extend := mods&ui.Cmd != 0, mods&ui.Shift != 0
	if !toggle && !extend {
		c.multi.Set(nil)
		c.anchor = key
		return false
	}
	current, active := c.multi.Peek(), c.active.Peek()
	if toggle && len(current) == 0 && active != key && active != (sessionRow{}) {
		current = map[sessionRow]bool{active: true}
	}
	if c.anchor == (sessionRow{}) {
		c.anchor = active
	}
	next, anchor := selection.Click(c.order(), current, c.anchor, key, toggle, extend)
	c.anchor = anchor
	c.multi.Set(next)
	return true
}

func (c *sidebarSessions) multiMenu(m *ui.Menu, key sessionRow) bool {
	current := c.multi.Peek()
	if len(current) < 2 || !current[key] {
		c.clear()
		return false
	}
	p := c.plan(current)
	m.Item(c.app.TfPeek(i18n.KeyShellCloseSelectedSessions, p.count)).Danger().OnClick(func() { c.request(p) })
	m.Separator()
	m.Item(c.app.TPeek(i18n.KeyShellDeselectAll)).OnClick(c.clear)
	return true
}

type paneSession struct {
	pane             *files.PaneState
	machine, session uuid.UUID
}

type sessionClose struct {
	count    int
	tabs     []*terminal.Tab
	panes    []paneSession
	monitors map[uuid.UUID]uuid.UUID
}

// Resolve both parent and child rows in one pass. Each underlying tab is
// included once even if the range contains its owner and the child itself.
func (c *sidebarSessions) plan(rows map[sessionRow]bool) *sessionClose {
	p := &sessionClose{monitors: make(map[uuid.UUID]uuid.UUID)}
	for _, o := range c.owners.Peek() {
		owner := rows[o.rowKey()]
		if owner {
			p.panes = append(p.panes, o.panes...)
			if o.monitorID != uuid.Nil {
				p.monitors[o.machineID] = o.monitorID
			}
		}
		for _, t := range o.terminals {
			if owner || rows[sessionRow{tab: t}] {
				p.tabs = append(p.tabs, t)
			}
		}
	}
	p.count = len(p.tabs) + len(p.panes) + len(p.monitors)
	return p
}

func (c *sidebarSessions) closeAll() {
	rows := make(map[sessionRow]bool)
	for _, o := range c.owners.Peek() {
		rows[o.rowKey()] = true
	}
	c.request(c.plan(rows))
}

func (c *sidebarSessions) closeRow(key sessionRow) { c.request(c.plan(map[sessionRow]bool{key: true})) }

func (c *sidebarSessions) request(p *sessionClose) {
	if p.count == 0 || c.app.Locked.Peek() || c.pending.Peek() != nil || c.term.PendingCloseTabID.Peek() != "" {
		return
	}
	if !c.app.Preferences.Peek().DisableConfirmation {
		for _, t := range p.tabs {
			if t.Status.Peek() == terminal.StatusConnected {
				c.pending.Set(p)
				return
			}
		}
	}
	c.apply(p)
}

func (c *sidebarSessions) apply(p *sessionClose) {
	app := c.app
	route := app.ActiveRoute.Peek()
	focused := c.files.ActivePane()
	closedActive := false
	for _, target := range p.panes {
		pane := target.pane
		if pane.Kind.Peek() != files.PaneRemote || pane.MachineID.Peek() != target.machine || pane.SessionID.Peek() != target.session {
			continue
		}
		c.files.DisconnectPane(pane)
		if route == state.RouteFiles && pane == focused {
			closedActive = true
		}
	}
	for id, session := range p.monitors {
		app.CloseMonitorSession(id, session)
	}
	for _, tab := range p.tabs {
		if c.term.FindTab(tab.ID) == tab {
			c.term.CloseTab(tab.ID)
		}
	}
	if closedActive {
		for _, other := range []*files.PaneState{c.files.Left, c.files.Right} {
			if id := other.MachineID.Peek(); other.Kind.Peek() == files.PaneRemote && id != uuid.Nil {
				c.files.ShowPane(other)
				app.SetActiveSessionMachine(&id)
				closedActive = false
				break
			}
		}
	}
	if closedActive || (route == state.RouteTerminal && len(c.term.Tabs.Peek()) == 0) {
		app.SetActiveSessionMachine(nil)
		app.Navigate(state.RouteHome)
	}
	c.clear()
}

func (c *sidebarSessions) renderConfirmation() {
	ui.DialogFor(c.pending, func(p *sessionClose, panel ui.Element) {
		panel.Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(400), s.Padding(theme.S6), s.Gap(theme.S4), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusCard))
		ui.Text(func() string {
			if p.count == 1 && len(p.tabs) == 1 {
				tab := p.tabs[0]
				name := strings.TrimSpace(tab.Title.Get())
				if name == "" {
					name = tab.HostLabel
				}
				return c.app.Tf(i18n.KeyShellConfirmCloseTerminal, name)
			}
			return c.app.Tf(i18n.KeyShellConfirmCloseSessions, p.count)
		}).Style(theme.FBody)
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
			theme.Button(c.app.TPeek(i18n.KeyCommonCancel), theme.ButtonSecondary, func() { c.pending.Set(nil) })
			theme.Button(c.app.TPeek(i18n.KeyCommonClose), theme.ButtonDanger, func() {
				if c.pending.Peek() == p && !c.app.Locked.Peek() {
					c.pending.Set(nil)
					c.apply(p)
				}
			})
		})
	})
}
