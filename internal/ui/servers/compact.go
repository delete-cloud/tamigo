package servers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

const redactedText = "••••••"

// textFor picks the copy of loc for strings that only this page uses.
func textFor(loc i18n.Locale, en, zh string) string {
	if loc == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (c *controller) text(en, zh string) string { return textFor(c.app.Locale.Peek(), en, zh) }

// compactBar is the phone header: everything but New Server and search moves
// into the "…" menu, and groups become one scrolling line of chips.
func (c *controller) compactBar(groups *ui.Memo[[]string], effectiveGroup *ui.Memo[string]) *theme.CompactBar {
	return &theme.CompactBar{
		Title: func() string { return c.app.T(i18n.KeyNavServers) },
		Trailing: func() {
			theme.MoreButton(func() string { return textFor(c.app.Locale.Get(), "List Options", "列表选项") }, func(m *ui.Menu) {
				m.Item(c.app.TPeek(i18n.KeyServersImportSSHConfig)).Icon(theme.MenuIcon(theme.IconImport)).OnClick(c.openImport)
				m.Separator()
				c.redactionItems(m)
			})
		},
		Filters: func() {
			ui.Show(func() bool { return len(groups.Get()) > 1 }, func() {
				theme.ChipRow(func() {
					ui.For(groups, func(g string) string { return g }, func(g string) {
						theme.Chip(func() string {
							if g == groupAll {
								return textFor(c.app.Locale.Get(), "All", "全部")
							}
							return g
						}, "", func() bool { return effectiveGroup.Get() == g }, func() { c.selectedGroup.Set(g) })
					})
				})
			})
		},
	}
}

// compactList renders the servers under their groups. A row connects; all
// else, with Delete set apart, is behind its "…" button and a long press.
func (c *controller) compactList(filtered *ui.Memo[[]domain.Machine]) {
	inGroup := func(group string) []domain.Machine {
		out := make([]domain.Machine, 0, 8)
		for _, m := range filtered.Get() {
			if strings.TrimSpace(m.Group) == group {
				out = append(out, m)
			}
		}
		return out
	}
	groups := ui.NewMemoFunc(func() []string {
		var out []string
		for _, m := range filtered.Get() {
			if g := strings.TrimSpace(m.Group); !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
		slices.SortFunc(out, func(a, b string) int {
			// Ungrouped servers come last.
			if (a == "") != (b == "") {
				if a == "" {
					return 1
				}
				return -1
			}
			return strings.Compare(strings.ToLower(a), strings.ToLower(b))
		})
		return out
	}, slices.Equal)

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S4)).Children(func() {
		ui.For(groups, func(g string) string { return g }, func(group string) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.PaddingX(theme.S4), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					ui.Text(func() string {
						if group == "" {
							return textFor(c.app.Locale.Get(), "Ungrouped", "未分组")
						}
						return group
					}).Style(theme.FHelp, s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
					ui.Text(func() string { return fmt.Sprintf("%d", len(inGroup(group))) }).Style(theme.FHelp, theme.FTabular, s.Shrink(0))
				})
				theme.CardChrome(func() {
					ui.For(func() []domain.Machine { return inGroup(group) }, func(m domain.Machine) uuid.UUID { return m.ID }, func(m domain.Machine) {
						c.compactRow(m)
					})
				})
			})
		})
	})
}

func (c *controller) compactRow(machine domain.Machine) {
	ident := c.lookupRedactedIdentity(machine)
	_, _, auth := c.resolveAuthTag(machine, ident)
	endpoint := formatEndpoint(machine, ident)
	title := displayMachineName(machine)
	flag := theme.Flag(title)
	tags := make([]string, 0, 4)
	for _, t := range machine.Tags() {
		tags = append(tags, "#"+t)
	}
	name := func() string {
		if c.redaction.Get() == domain.RedactedAll {
			return redactedText
		}
		return title
	}

	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.PaddingRight(theme.S1),
		s.BorderWidth(0, 0, 0.5, 0),
		s.BorderColor(s.Palette.Border),
	).ContextMenu(func(m *ui.Menu) { c.buildContextMenu(m, machine) }).Children(func() {
		ui.ButtonBase().Label(func() string {
			return textFor(c.app.Locale.Get(), "Connect to ", "连接 ") + name()
		}).Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(68),
			s.PaddingLeft(theme.S4),
			s.PaddingRight(theme.S1),
			s.PaddingY(10),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(theme.S3),
			s.Background(s.Transparent),
			s.BorderWidth(0),
			s.Cursor(s.CursorPointer),
			s.Pressed(s.Background(theme.CFill7)),
		).OnClick(func() { c.app.OpenTerminalForMachine(machine.ID) }).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3), s.Align(s.Start)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.MinWidth(0)).Children(func() {
					if flag != "" {
						ui.Text(flag).Style(s.FontSize(16), s.Shrink(0))
					}
					ui.Text(name).Style(theme.FBodyStrong, s.SingleLine(true), s.MinWidth(0))
					ui.Show(func() bool { return c.app.MetricsByMachine.Get()[machine.ID] != nil }, func() {
						theme.StatusDot(theme.ToneOK, 7)
					})
				})
				ui.Text(func() string {
					if c.redaction.Get() != domain.RedactedNone {
						return redactedText
					}
					return endpoint
				}).Style(s.FontSize(13), s.Font("monospace"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(s.Fill))
				if auth == theme.TagWarning {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S1)).Children(func() {
						theme.Icon(theme.IconTriangleAlert, 13, theme.CWarning)
						ui.Text(func() string { return textFor(c.app.Locale.Get(), "No credentials set", "未设置登录凭据") }).
							Style(s.FontSize(13), s.TextColor(theme.CWarning), s.SingleLine(true))
					})
				} else if len(tags) > 0 {
					ui.Show(func() bool { return c.redaction.Get() == domain.RedactedNone }, func() {
						ui.Text(strings.Join(tags, "  ")).Style(theme.FHelp, s.SingleLine(true), s.MaxWidth(s.Fill))
					})
				}
			})
			ui.Box().Style(
				s.Width(theme.TouchSmallHeight),
				s.Height(theme.TouchSmallHeight),
				s.Shrink(0),
				s.Radius(theme.RadiusPill),
				s.Background(theme.CAccentFill),
				s.Align(s.Center),
				s.Justify(s.Center),
			).Children(func() { theme.Icon(theme.IconSquareTerminal, 18, theme.CAccent) })
		})
		theme.MoreButton(func() string {
			return textFor(c.app.Locale.Get(), "More actions for ", "更多操作：") + name()
		}, func(m *ui.Menu) { c.buildContextMenu(m, machine) })
	})
}

// redactionItems adds the privacy choices, shared by the desktop toolbar
// button and the phone's "…" menu.
func (c *controller) redactionItems(m *ui.Menu) {
	cur := c.redaction.Peek()
	for _, it := range []struct {
		level  domain.RedactedLevel
		icon   theme.IconName
		en, zh string
	}{
		{domain.RedactedNone, theme.IconEye, "Show Everything", "显示全部信息"},
		{domain.RedactedSensitive, theme.IconEyeOff, "Hide Addresses", "隐藏地址"},
		{domain.RedactedAll, theme.IconEyeOff, "Hide Names and Addresses", "隐藏名称与地址"},
	} {
		m.Item(c.text(it.en, it.zh)).Icon(theme.MenuIcon(it.icon)).Checked(cur == it.level).OnClick(func() {
			c.redaction.Set(it.level)
		})
	}
}
