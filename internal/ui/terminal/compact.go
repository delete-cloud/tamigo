package terminal

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// searchableServers is how many servers a phone lists before offering search.
const searchableServers = 8

func isChinese(app *state.AppState, reactive bool) bool {
	switch {
	case app == nil:
		return i18n.CurrentLocale() == i18n.LocaleZHCN
	case reactive:
		return app.Locale.Get() == i18n.LocaleZHCN
	default:
		return app.Locale.Peek() == i18n.LocaleZHCN
	}
}

// text picks copy that only this page uses and follows the language setting.
func text(app *state.AppState, en, zh string) string {
	if isChinese(app, true) {
		return zh
	}
	return en
}

// sessionName is the title of tab, with its server's flag.
func sessionName(tab *Tab) string {
	name := tab.Title.Get()
	if name == "" {
		name = tab.HostLabel
	}
	if flag := theme.Flag(tab.HostLabel); flag != "" {
		return flag + " " + name
	}
	return name
}

func machineLabel(m domain.Machine) string {
	if m.Name != "" {
		return m.Name
	}
	return m.RemoteAddress
}

// compactBar is the phone header of a terminal: the session, which switches
// to the others, the tools of its server, and a menu with everything else.
func compactBar(app *state.AppState, ctrl *Controller, toolSig *ui.Signal[state.ServerTool], hasTab bool, picker *ui.Signal[bool]) *theme.CompactBar {
	bar := &theme.CompactBar{
		SubtitleMono: true,
		Title: func() string {
			if tab := activeTabReactive(ctrl); tab != nil {
				return sessionName(tab)
			}
			return tr(app, i18n.KeyNavTerminal)
		},
		Subtitle: func() string {
			tab := activeTabReactive(ctrl)
			if tab == nil {
				return ""
			}
			m := tab.machine
			identityUser := ""
			if app != nil {
				for _, cand := range app.Machines.Get() {
					if cand.ID == tab.MachineID && tab.MachineID != uuid.Nil {
						m = cand
						break
					}
				}
				if id, ok, err := m.AssociatedIdentityID(); err == nil && ok {
					for _, red := range app.Identities.Get() {
						if red.ID == id {
							identityUser = red.Username
							break
						}
					}
				}
			}
			return mtermParitySessionSubtitle(m, identityUser, tab.IsLocal)
		},
		Trailing: func() {
			if app != nil {
				ui.Show(func() bool { return resolveSessionMachineIDReactive(app, ctrl) != uuid.Nil }, func() {
					ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
						theme.ToolSwitch(toolSig, []theme.Option[state.ServerTool]{
							{Value: state.ToolTerminal, Label: app.TLoc(loc, i18n.KeyNavTerminal), Icon: theme.IconSquareTerminal},
							{Value: state.ToolFiles, Label: app.TLoc(loc, i18n.KeyNavFiles), Icon: theme.IconFolder},
							{Value: state.ToolMonitor, Label: app.TLoc(loc, i18n.KeyNavMonitor), Icon: theme.IconActivity},
						})
					})
				})
			}
			if hasTab {
				theme.MoreButton(func() string { return tr(app, i18n.KeyHomeMoreActions) }, func(m *ui.Menu) {
					compactSessionMenu(app, ctrl, picker, m)
				})
			}
		},
	}
	if hasTab {
		bar.TitleMenu = func(m *ui.Menu) {
			for i, tab := range ctrl.Tabs.Peek() {
				label := tab.HostLabel
				if flag := theme.Flag(label); flag != "" {
					label = flag + " " + label
				}
				if len(ctrl.Tabs.Peek()) > 1 {
					label = fmt.Sprintf("%s (%d)", label, i+1)
				}
				m.Item(label).Icon(theme.MenuIcon(theme.IconSquareTerminal)).Checked(tab.ID == ctrl.ActiveTabID.Peek()).OnClick(func() {
					ctrl.SelectTab(tab.ID)
				})
			}
			m.Separator()
			m.Item(trPeek(app, i18n.KeyTerminalNewTerminal)).Icon(theme.MenuIcon(theme.IconPlus)).OnClick(func() { picker.Set(true) })
		}
	}
	return bar
}

// mtermParitySessionSubtitle formats the machine subtitle as user@host[:port].
// Port is omitted only for 22 (blank is treated as the default SSH port 22).
func mtermParitySessionSubtitle(m domain.Machine, identityUser string, isLocal bool) string {
	if isLocal || m.RemoteAddress == "" {
		return ""
	}
	var id *domain.Identity
	if strings.TrimSpace(identityUser) != "" {
		id = &domain.Identity{Username: strings.TrimSpace(identityUser)}
	}
	user := m.LoginUsername(id)
	text := m.RemoteAddress
	if user != "" {
		text = user + "@" + m.RemoteAddress
	}
	port := strings.TrimSpace(m.RemotePort)
	if port == "" {
		port = "22"
	}
	if port != "22" {
		text += ":" + port
	}
	return text
}

func compactSessionMenu(app *state.AppState, ctrl *Controller, picker *ui.Signal[bool], m *ui.Menu) {
	active := ctrl.ActiveTab()
	if active == nil {
		return
	}
	if app != nil {
		m.Item(trPeek(app, i18n.KeyNavSnippets)).Icon(theme.MenuIcon(theme.IconCodeXML)).OnClick(func() {
			ctrl.SnippetDrawer.Set(!ctrl.SnippetDrawer.Peek())
		})
		m.Separator()
	}
	m.Item(trPeek(app, i18n.KeyTerminalNewTerminal)).Icon(theme.MenuIcon(theme.IconPlus)).OnClick(func() { picker.Set(true) })
	m.Item(trPeek(app, i18n.KeyTerminalDuplicate)).Icon(theme.MenuIcon(theme.IconCopyPlus)).OnClick(func() { ctrl.DuplicateActiveTab() })
	m.Item(trPeek(app, i18n.KeyCommonReconnect)).Icon(theme.MenuIcon(theme.IconRotateCW)).OnClick(func() { ctrl.ReconnectTab(active.ID) })
	m.Separator()
	m.Item(trPeek(app, i18n.KeyTerminalLargerText)).Icon(theme.MenuIcon(theme.IconTextLarger)).OnClick(func() { ctrl.AdjustFontSize(1) })
	m.Item(trPeek(app, i18n.KeyTerminalSmallerText)).Icon(theme.MenuIcon(theme.IconTextSmaller)).OnClick(func() { ctrl.AdjustFontSize(-1) })
	m.Separator()
	m.Item(trPeek(app, i18n.KeyTerminalCloseSession)).Icon(theme.MenuIcon(theme.IconX)).Danger().OnClick(func() { ctrl.RequestCloseTab(active.ID) })
}

// sessionStatusLine stands in for the desktop status bar: where the shell is
// or how loaded the server is while connected, and otherwise what is wrong.
func sessionStatusLine(app *state.AppState, tab *Tab) string {
	if tab == nil {
		return ""
	}
	switch tab.Status.Get() {
	case StatusConnecting:
		return text(app, "Connecting…", "正在连接…")
	case StatusHostKeyPrompt:
		return tr(app, i18n.KeyTerminalVerifyFP)
	case StatusDisconnected:
		return tr(app, i18n.KeyTerminalConnClosed)
	case StatusError:
		return text(app, "Connection failed", "连接失败")
	}
	if dir := tab.CurrentDir.Get(); dir != "" {
		return dir
	}
	if app != nil {
		if info := app.MetricsByMachine.Get()[tab.MachineID]; info != nil && !info.CollectedAt.IsZero() {
			return fmt.Sprintf(text(app, "CPU %d%% · Mem %d%%", "CPU %d%% · 内存 %d%%"),
				int(math.Round(float64(info.Processor.Summary.SumUsed))), int(math.Round(info.Memory.UsedPercent())))
		}
	}
	return text(app, "Connected", "已连接")
}

// renderPhonePicker mounts the page a phone picks a session or server on. It
// is a modal layer, so the terminal under it keeps its size and connection.
func renderPhonePicker(app *state.AppState, ctrl *Controller, open *ui.Signal[bool]) {
	// A connection opened from here, or a desktop-sized window, closes it.
	ui.Watch(ctrl.ActiveTabID.Get, func(_, _ string) { open.Set(false) })
	ui.Watch(theme.Compact, func(compact, _ bool) {
		if !compact {
			open.Set(false)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.CWindow), theme.SafeAreaPadding(0))
		panel.Style(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0))
		theme.Toolbar(theme.ToolbarSpec{Compact: &theme.CompactBar{
			Title: func() string { return tr(app, i18n.KeyTerminalNewTerminal) },
			Back:  &theme.BackNav{Label: func() string { return tr(app, i18n.KeyCommonBack) }, Go: func() { open.Set(false) }},
		}})
		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingBottom(theme.S6), s.Gap(theme.S5)).Children(func() {
				ui.Show(func() bool { return len(ctrl.Tabs.Get()) > 0 }, func() {
					renderPhoneSessions(app, ctrl, open)
				})
				renderPhoneServers(app, ctrl, func() { open.Set(false) })
			})
		})
	})
}

func phoneGroupCaption(label func() string) {
	ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.TextColor(s.Palette.TextMuted), s.PaddingX(theme.S4))
}

func renderPhoneSessions(app *state.AppState, ctrl *Controller, open *ui.Signal[bool]) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		phoneGroupCaption(func() string { return text(app, "Open sessions", "已打开的会话") })
		theme.CardChrome(func() {
			ui.For(func() []*Tab { return ctrl.Tabs.Get() }, func(t *Tab) string { return t.ID }, func(tab *Tab) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingRight(theme.S1)).Children(func() {
					ui.ButtonBase().Label(tab.HostLabel).Style(
						s.Grow(1),
						s.MinWidth(0),
						s.MinHeight(56),
						s.PaddingLeft(theme.S4),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(theme.S3),
						s.Background(s.Transparent),
						s.BorderWidth(0),
						s.Pressed(s.Background(theme.CFill7)),
					).OnClick(func() {
						ctrl.SelectTab(tab.ID)
						open.Set(false)
					}).Children(func() {
						theme.DynamicStatusDot(func() theme.Tone { return StatusTone(tab.Status.Get()) }, 8)
						ui.Text(func() string { return sessionName(tab) }).Style(s.FontSize(16), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Show(func() bool { return ctrl.ActiveTabID.Get() == tab.ID }, func() {
							theme.Icon(theme.IconCheck, 18, theme.CAccent)
						})
					})
					theme.IconButton(theme.IconX, "Close "+tab.HostLabel, theme.ButtonGhost, theme.ButtonRegular, func() {
						// The question is asked on the page under this one.
						open.Set(false)
						ctrl.RequestCloseTab(tab.ID)
					})
				})
			})
		})
	})
}

// renderPhoneServers lists the saved servers to connect to, one per row. Like
// the desktop panel it shows names, never addresses, which may be hidden.
func renderPhoneServers(app *state.AppState, ctrl *Controller, opened func()) {
	if app == nil {
		return
	}
	query := ui.NewSignal("")
	matching := ui.NewMemoFunc(func() []domain.Machine {
		q := strings.ToLower(strings.TrimSpace(query.Get()))
		var out []domain.Machine
		for _, m := range app.Machines.Get() {
			if q == "" || strings.Contains(strings.ToLower(machineLabel(m)), q) || strings.Contains(strings.ToLower(m.Group), q) {
				out = append(out, m)
			}
		}
		slices.SortStableFunc(out, func(a, b domain.Machine) int {
			return strings.Compare(strings.ToLower(machineLabel(a)), strings.ToLower(machineLabel(b)))
		})
		return out
	}, nil)

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
		if runtime.GOOS != "ios" && runtime.GOOS != "android" {
			theme.CardChrome(func() {
				theme.MobileNavRow(theme.MobileRow{
					Icon:  theme.IconLaptop,
					Title: func() string { return text(app, "Local Terminal", "本地终端") },
					OnClick: func() {
						opened()
						ctrl.OpenLocalTab()
					},
				})
			})
		}
		ui.Show(func() bool { return len(app.Machines.Get()) == 0 }, func() {
			theme.ButtonWith(func() string { return tr(app, i18n.KeyTerminalGoToServers) }, theme.IconServer, theme.ButtonPrimary, theme.ButtonRegular, func() {
				opened()
				app.Navigate(state.RouteServers)
			})
		}, func() {
			ui.Show(func() bool { return len(app.Machines.Get()) > searchableServers }, func() {
				theme.SearchField(query, app.TPeek(i18n.KeyHomeSearchServers), 0)
			})
			ui.Show(func() bool { return len(matching.Get()) == 0 }, func() {
				ui.Text(func() string { return tr(app, i18n.KeyCommonNoMatches) }).Style(theme.FHelp, s.PaddingX(theme.S4))
			}, func() {
				theme.CardChrome(func() {
					ui.For(matching, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
						label := machineLabel(m)
						title := label
						if flag := theme.Flag(label); flag != "" {
							title = flag + " " + label
						}
						group := strings.TrimSpace(m.Group)
						theme.MobileNavRow(theme.MobileRow{
							Title:  func() string { return title },
							Detail: func() string { return group },
							OnClick: func() {
								opened()
								ctrl.OpenTab(m.ID, "")
							},
						}).Label(func() string { return text(app, "Connect to ", "连接 ") + label })
					})
				})
			})
		})
	})
}

// renderPhoneEmptyState is the terminal page of a phone without a session:
// the list of servers itself, instead of a button for each of them.
func renderPhoneEmptyState(app *state.AppState, ctrl *Controller) {
	ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.PaddingTop(theme.S2), s.PaddingBottom(theme.S6), s.Gap(theme.S4)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S1), s.Gap(theme.S1)).Children(func() {
				ui.Text(func() string { return tr(app, i18n.KeyTerminalNoActive) }).Style(theme.FBodyStrong)
				ui.Text(func() string { return tr(app, i18n.KeyTerminalNoActiveDesc) }).Style(theme.FHelp)
			})
			renderPhoneServers(app, ctrl, func() {})
		})
	})
}
