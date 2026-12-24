package app

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func mobileText(locale i18n.Locale, en, zh string) string {
	if locale == i18n.LocaleZHCN {
		return zh
	}
	return en
}

// Capture the displayed session identities, including both panes on the
// same host. The shared confirmation rechecks those identities on apply.
func (c *sidebarSessions) closeAllMobile() {
	if c.app.Locked.Peek() || c.pending.Peek() != nil || c.term.PendingCloseTabID.Peek() != "" {
		return
	}
	rows := make(map[sessionRow]bool)
	for _, o := range c.owners.Peek() {
		rows[o.rowKey()] = true
	}
	p := c.plan(rows)
	if c.mobileEditorOpen(p) {
		return
	}
	// Unlike individual close, mobile Close All prompts for any terminal,
	// including a connecting or disconnected tab.
	if len(p.tabs) > 0 && !c.app.Preferences.Peek().DisableConfirmation {
		c.pending.Set(p)
		return
	}
	c.request(p)
}

func (c *sidebarSessions) mobileEditorOpen(p *sessionClose) bool {
	e := c.files.Editor
	for _, target := range p.panes {
		if e.Open.Peek() && e.MachineID.Peek() == target.machine {
			c.app.ShowToast(mobileText(c.app.Locale.Peek(), "Close the file editor in Files first.", "请先在文件页关闭编辑器。"), theme.ToneWarn)
			return true
		}
	}
	return false
}

func (c *sidebarSessions) renderMobileList(open func(state.Route)) {
	app := c.app
	ui.DynamicOn(func() struct {
		key string
		loc i18n.Locale
	} {
		return struct {
			key string
			loc i18n.Locale
		}{c.ownersKey.Get(), app.Locale.Get()}
	}, func(cur struct {
		key string
		loc i18n.Locale
	}) {
		if cur.key == "" {
			theme.EmptyStateIcon(theme.IconSquareTerminal,
				func() string { return app.T(i18n.KeyShellNoActiveSessions) },
				func() string { return app.T(i18n.KeyShellNoActiveDesc) }, "", nil)
			return
		}
		var terms, monitors, panes []func()
		for _, o := range c.owners.Peek() {
			for i, tab := range o.terminals {
				terms = append(terms, func() {
					title := func() string {
						if name := strings.TrimSpace(tab.Title.Get()); name != "" {
							return name
						}
						return o.title
					}
					detail := func() string {
						parts := make([]string, 0, 3)
						if title() != o.title {
							parts = append(parts, o.title)
						}
						if len(o.terminals) > 1 {
							parts = append(parts, fmt.Sprintf("#%d", i+1))
						}
						return strings.Join(parts, " · ")
					}
					tone := func() theme.Tone {
						if tab.Status.Get() == terminal.StatusConnected {
							return theme.ToneOK
						}
						return theme.ToneWarn
					}
					closeLabel := fmt.Sprintf("%s %s #%d", app.TPeek(i18n.KeyCommonClose), tab.HostLabel, i+1)
					renderMobileSessionRow(theme.IconSquareTerminal, title, detail, tone, closeLabel, func() {
						if c.term.FindTab(tab.ID) == tab {
							c.term.SelectTab(tab.ID)
							open(state.RouteTerminal)
						}
					}, func() { c.closeRow(sessionRow{tab: tab}) })
				})
			}
			if o.monitorID != uuid.Nil {
				monitors = append(monitors, func() {
					renderMobileSessionRow(theme.IconActivity, func() string { return o.title }, nil, nil,
						app.TPeek(i18n.KeyCommonClose)+" "+app.TPeek(i18n.KeyNavMonitor)+" "+o.title, func() {
							if app.MonitorSessionID(o.machineID) == o.monitorID {
								app.SetActiveSessionMachine(&o.machineID)
								open(state.RouteMonitor)
							}
						}, func() {
							c.request(&sessionClose{count: 1, monitors: map[uuid.UUID]uuid.UUID{o.machineID: o.monitorID}})
						})
				})
			}
			for _, target := range o.panes {
				panes = append(panes, func() {
					side := i18n.KeyFilesRightPane
					if target.pane == c.files.Left {
						side = i18n.KeyFilesLeftPane
					}
					renderMobileSessionRow(theme.IconFolder, func() string { return o.title }, func() string { return app.T(side) }, nil,
						app.TPeek(i18n.KeyCommonClose)+" "+app.TPeek(side)+" "+o.title, func() {
							if target.pane.SessionID.Peek() == target.session && target.pane.MachineID.Peek() == target.machine {
								c.files.ShowPane(target.pane)
								app.SetActiveSessionMachine(&target.machine)
								open(state.RouteFiles)
							}
						}, func() {
							p := &sessionClose{count: 1, panes: []paneSession{target}}
							if !c.mobileEditorOpen(p) {
								c.request(p)
							}
						})
				})
			}
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S5)).Children(func() {
			section := func(en, zh string, rows []func()) {
				if len(rows) > 0 {
					theme.MobileGroup(mobileText(cur.loc, en, zh), "", rows...)
				}
			}
			section("Terminals", "终端会话", terms)
			section("Monitors", "监控会话", monitors)
			section("File Transfers", "文件传输", panes)
		})
	})
}

// renderMobileSessionRow renders one open session: the row reopens it, the
// trailing button, set apart by a divider, closes it.
func renderMobileSessionRow(icon theme.IconName, title, detail func() string, tone func() theme.Tone, closeLabel string, open, closeSession func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingRight(theme.S1)).Children(func() {
		ui.ButtonBase().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(60),
			s.PaddingLeft(theme.S4),
			s.PaddingRight(theme.S2),
			s.PaddingY(theme.S2),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(theme.S3),
			s.Background(s.Transparent),
			s.BorderWidth(0),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Background(theme.CFill7)),
		).OnClick(open).Children(func() {
			theme.SymbolTile(icon, 32, true)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2), s.Align(s.Start)).Children(func() {
				ui.Text(title).Style(theme.FBody, s.SingleLine(true), s.MaxWidth(s.Fill))
				if detail != nil {
					ui.Show(func() bool { return detail() != "" }, func() {
						ui.Text(detail).Style(theme.FHelp, theme.FTabular, s.SingleLine(true), s.MaxWidth(s.Fill))
					})
				}
			})
			if tone != nil {
				theme.DynamicStatusDot(tone, 8)
			}
		})
		ui.Box().Style(s.Width(1), s.Height(24), s.Shrink(0), s.Background(s.Palette.Border))
		theme.IconButton(theme.IconX, closeLabel, theme.ButtonGhost, theme.ButtonRegular, closeSession)
	})
}
