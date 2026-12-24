package settings

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Include historical hosts, even after deletion. IDs are authoritative;
// prefer a current display name over one saved in an activity record.
func activityHosts(entries []domain.AgentActivity, machines []domain.Machine, all string) []theme.Option[string] {
	names := make(map[string]string)
	for _, a := range entries {
		for i, id := range a.Hosts {
			if id == "" {
				continue
			}
			if _, ok := names[id]; !ok {
				names[id] = id
			}
			if i < len(a.HostNames) && strings.TrimSpace(a.HostNames[i]) != "" {
				names[id] = a.HostNames[i]
			}
		}
	}
	for _, m := range machines {
		id := m.ID.String()
		if _, ok := names[id]; ok && m.Name != "" {
			names[id] = m.Name
		}
	}
	opts := []theme.Option[string]{{Label: all}}
	counts := map[string]int{all: 1}
	for _, name := range names {
		counts[name]++
	}
	for id, name := range names {
		if counts[name] > 1 {
			name = fmt.Sprintf("%s · %s", name, id)
		}
		opts = append(opts, theme.Option[string]{Value: id, Label: name})
	}
	slices.SortFunc(opts[1:], func(a, b theme.Option[string]) int { return strings.Compare(a.Label, b.Label) })
	return opts
}

func renderAgentActivity(app *state.AppState, loc i18n.Locale) {
	selected := ui.NewSignal("")
	page := ui.NewSignal(0)
	ui.Watch(selected.Get, func(_, _ string) { page.Set(0) })
	ui.Watch(func() bool {
		id := selected.Get()
		return id == "" || slices.ContainsFunc(app.Activities.Get(), func(a domain.AgentActivity) bool { return slices.Contains(a.Hosts, id) })
	}, func(valid, _ bool) {
		if !valid {
			selected.Set("")
		}
	})
	ui.Dynamic(func() {
		entries := app.Activities.Get()
		if len(entries) == 0 {
			theme.EmptyStateIcon(theme.IconHistory, trLoc(loc, "No recorded agent activity.", "暂无智能体活动记录。"), trLoc(loc, "Cross-device audit trail of MCP tool invocations (secrets redacted).", "跨设备同步的 MCP 工具调用审计日志（已脱敏）。"), "", nil)
			return
		}
		opts := activityHosts(entries, app.Machines.Get(), trLoc(loc, "All servers", "全部服务器"))
		filter := selected.Get()
		if len(opts) > 1 {
			theme.Picker(selected, opts).Style(s.Width(s.Fill))
		}
		shown := make([]domain.AgentActivity, 0, len(entries))
		for _, a := range entries {
			if filter == "" || slices.Contains(a.Hosts, filter) {
				shown = append(shown, a)
			}
		}
		slices.SortStableFunc(shown, func(a, b domain.AgentActivity) int { return b.LastChange().Compare(a.LastChange()) })
		const pageSize = 50
		last := max(0, (len(shown)-1)/pageSize)
		current := min(page.Get(), last)
		if last > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
				theme.SmallButton(trLoc(loc, "Newer", "较新"), theme.ButtonSecondary, func() { page.Set(max(0, current-1)) }).Disabled(func() bool { return current == 0 })
				ui.Text(fmt.Sprintf("%d / %d", current+1, last+1)).Style(theme.FHelp)
				theme.SmallButton(trLoc(loc, "Older", "较早"), theme.ButtonSecondary, func() { page.Set(min(last, current+1)) }).Disabled(func() bool { return current == last })
			})
		}
		start := current * pageSize
		theme.Card(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				for _, a := range shown[start:min(len(shown), start+pageSize)] {
					renderActivityEntry(a)
				}
			})
		}, groupCardAttrs...)
	})
}

func renderActivityEntry(act domain.AgentActivity) {
	style := theme.TagNeutral
	low := strings.ToLower(act.Outcome)
	if low == "ok" || low == "approved" {
		style = theme.TagSuccess
	} else if strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "declined") {
		style = theme.TagDanger
	}
	meta := []string{act.LastChange().Local().Format("2006-01-02 15:04")}
	for _, field := range []string{act.Client, act.Device, strings.Join(act.HostNames, ", ")} {
		if field != "" {
			meta = append(meta, field)
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(10), s.Gap(theme.S1), s.BorderWidth(0, 0, 0.5, 0), s.BorderColor(s.Palette.Border)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(act.Summary).Style(theme.FBodyStrong, s.Grow(1), s.MinWidth(0))
			theme.Tag(act.Outcome, "", style)
		})
		ui.Text(strings.Join(meta, " · ")).Style(theme.FHelp)
		if strings.TrimSpace(act.Detail) != "" {
			ui.Text(act.Detail).Style(theme.FHelp, s.Font("monospace"))
		}
	})
}

func filteredDiagnostics(lines []string, query string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return lines
	}
	var result []string
	for _, line := range lines {
		if strings.Contains(strings.ToLower(line), q) {
			result = append(result, line)
		}
	}
	return result
}

func renderAppLog(app *state.AppState, loc i18n.Locale) {
	open := ui.NewSignal(false)
	query := ui.NewSignal("")
	copyText := func(text string) {
		ui.Current().WriteClipboardThen(text, func(err error) {
			if err != nil {
				app.ShowToast(trLoc(loc, "Copy failed", "复制失败"), theme.ToneDanger)
				return
			}
			app.ShowToast(trLoc(loc, "Copied", "已复制"), theme.ToneOK)
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "App log", "应用日志"), func() {
			theme.SmallButton(func() string {
				if open.Get() {
					return trLoc(loc, "Hide log", "收起日志")
				}
				return trLoc(loc, "View log", "查看日志")
			}, theme.ButtonSecondary, func() { open.Set(!open.Peek()) })
		})
		ui.Show(open, func() {
			header := fmt.Sprintf("Tamigo %s · %s/%s", app.AppVersion(), runtime.GOOS, runtime.GOARCH)
			theme.HelpText(trLoc(loc, "Last 200 events from this session only. Times are UTC.", "仅保留本次运行最近 200 条事件，时间为 UTC。"), false)
			snapshot := ui.NewSignalFunc(app.Diagnostics(), nil)
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S2), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					theme.SearchField(query, trLoc(loc, "Search log", "搜索日志"), 0)
				})
				theme.IconButton(theme.IconRefreshCW, trLoc(loc, "Refresh log", "刷新日志"), theme.ButtonGhost, theme.ButtonSmall, func() { snapshot.Set(app.Diagnostics()) })
			})
			ui.Dynamic(func() {
				lines := filteredDiagnostics(snapshot.Get(), query.Get())
				if len(lines) == 0 {
					theme.HelpText(trLoc(loc, "No matching events", "没有匹配的事件"), false)
					return
				}
				theme.SmallButton(trLoc(loc, "Copy visible log", "复制筛选结果"), theme.ButtonSecondary, func() {
					copyText(header + "\n" + strings.Join(lines, "\n"))
				})
				for _, line := range lines {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Text(line).Style(theme.FHelp, s.Font("monospace"), s.Grow(1), s.MinWidth(0))
						theme.IconButton(theme.IconCopy, trLoc(loc, "Copy event", "复制事件"), theme.ButtonGhost, theme.ButtonSmall, func() { copyText(line) })
					})
				}
			})
		})
	})
}
