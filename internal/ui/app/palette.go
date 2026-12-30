package app

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type jump struct {
	title, section string
	icon           theme.IconName
	goTo           func()
}

// Navigation only. Do not search or run snippet bodies, or start SSH sessions.
func jumps(st *state.AppState, query string) []jump {
	q := strings.ToLower(strings.TrimSpace(query))
	zh := st.Locale.Get() == i18n.LocaleZHCN
	tr := func(en, cn string) string {
		if zh {
			return cn
		}
		return en
	}
	var out []jump
	add := func(j jump, extra string) {
		if strings.Contains(strings.ToLower(j.title+" "+j.section+" "+extra), q) {
			out = append(out, j)
		}
	}
	if st.ServerRedaction.Get() == domain.RedactedNone {
		ctrl := terminal.Shared(st)
		for _, tab := range ctrl.Tabs.Get() {
			title := strings.TrimSpace(tab.Title.Get())
			if title == "" {
				title = tab.HostLabel
			}
			add(jump{title, tr("Session", "会话"), theme.IconSquareTerminal, func() {
				if !st.Locked.Peek() {
					ctrl.SelectTab(tab.ID)
					st.Navigate(state.RouteTerminal)
				}
			}}, tab.HostLabel)
		}
		for _, m := range st.Machines.Get() {
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = m.RemoteAddress
			}
			id := m.ID
			add(jump{name, tr("Server", "服务器"), theme.IconServer, func() { st.SelectMachine(&id); st.Navigate(state.RouteHome) }}, m.Group+" "+m.RemoteAddress)
		}
	}
	for _, sn := range st.Snippets.Get() {
		name := sn.Name
		add(jump{name, tr("Snippet", "命令片段"), theme.IconCodeXML, func() { st.SnippetSearch.Set(name); st.Navigate(state.RouteSnippets) }}, sn.Group)
	}
	for _, item := range []struct{ id, en, cn string }{
		{"general", "General", "通用"}, {"connection", "Connection", "连接"}, {"backup", "OpenDAL Backup", "备份"}, {"mcp", "MCP & Approvals", "MCP 与审批"},
		{"text", "Terminal Text", "终端文本"}, {"colors", "Colors", "颜色"}, {"cursor", "Cursor", "光标"}, {"window", "Window", "窗口"}, {"input", "Mouse & Clipboard", "鼠标与剪贴板"}, {"keyboard", "Keyboard", "键盘"}, {"advanced", "Advanced", "高级"}, {"about", "About", "关于"},
	} {
		add(jump{tr(item.en, item.cn), tr("Settings", "设置"), theme.IconSettings, func() { st.OpenSettingsTab(item.id) }}, item.en+" "+item.cn)
	}
	return out
}

func renderPalette(st *state.AppState) {
	open := ui.NewSignal(false)
	blocked := func() bool { return st.Locked.Get() || st.PendingApproval.Get() != nil || st.EditorTarget.Get() != nil }
	ui.Watch(blocked, func(b, _ bool) {
		if b {
			open.Set(false)
		}
	})
	ctx := ui.Current()
	ui.Shortcut(ui.Cmd, ui.KeyK, func() {
		if !ui.Untrack(blocked) && (open.Peek() || !ctx.FocusTakesText()) {
			open.Set(!open.Peek())
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(theme.SheetBackdrop(theme.Compact, 24))
		panel.Style(theme.DialogMotion(), s.Width(s.Fill), s.MaxWidth(560), s.MaxHeight(s.Fill), s.Padding(12), s.Gap(8), s.Radius(16), s.Background(theme.CSurfaceSolid))
		q := ui.NewSignal("")
		index := ui.NewSignal(0)
		results := ui.NewMemoFunc(func() []jump { return jumps(st, q.Get()) }, nil)
		scroll := ui.NewScrollState()
		ui.Watch(q.Get, func(_, _ string) { index.Set(0); scroll.ScrollTo(0, 0) })
		choose := func(i int) {
			if !open.Peek() || ui.Untrack(blocked) {
				return
			}
			a := results.Peek()
			if i < 0 || i >= len(a) {
				return
			}
			open.Set(false)
			a[i].goTo()
		}
		move := func(d int) {
			n := len(results.Peek())
			if n == 0 {
				return
			}
			i := (index.Peek() + n + d) % n
			index.Set(i)
			scroll.ScrollTo(0, max(0, float32(i-2)*44))
		}
		prompt, empty := "Search servers, sessions, snippets and settings", "No matches"
		if st.Locale.Peek() == i18n.LocaleZHCN {
			prompt, empty = "搜索服务器、会话、命令片段和设置", "没有匹配项"
		}
		ui.SearchField(q).Placeholder(prompt).OnSubmit(func() { choose(index.Peek()) }).Element.Label(prompt).AutoFocus().Style(s.Width(s.Fill), s.Height(40), s.Radius(9), s.PaddingX(10), s.Background(theme.CFill6))
		panel.OverlayShortcut(0, ui.KeyDown, func() { move(1) }).OverlayShortcut(0, ui.KeyUp, func() { move(-1) })
		theme.Hairline(false)
		ui.Show(func() bool { return len(results.Get()) == 0 }, func() { ui.Text(empty).Style(theme.FHelp, s.Padding(12)) })
		ui.ScrollView().TrackScroll(scroll).Style(s.Width(s.Fill), s.Height(func() float32 { return float32(min(7, len(results.Get()))) * 44 }), s.MinHeight(0)).Children(func() {
			ui.Dynamic(func() {
				items := results.Get()
				for i, item := range items {
					selected := func() bool { return index.Get() == i }
					ui.ButtonBase().Label(item.title).Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.Radius(8), s.PaddingX(12), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Cursor(s.CursorPointer), s.Hover(s.Background(theme.CFill6))).OnClick(func() { choose(i) }).Children(func() {
						theme.Indicator(index, selected, theme.CAccentFill, 8)
						theme.Icon(item.icon, 16, theme.CAccent)
						ui.Text(item.title).Style(theme.FBodyStrong, s.SingleLine(true), s.MinWidth(0), s.Grow(1))
						ui.Text(item.section).Style(theme.FHelp, s.SingleLine(true))
					})
				}
			})
		})
	})
}
