package settings

import (
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func mobileAppearance(app *state.AppState, loc i18n.Locale, appearance *ui.Signal[domain.AppearanceMode], language *ui.Signal[i18n.Locale]) {
	theme.MobileGroup(trLoc(loc, "Theme", "主题模式"), "", func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(theme.S3), s.Gap(theme.S2)).Children(func() {
			for _, opt := range []theme.Option[domain.AppearanceMode]{
				{Value: domain.AppearanceSystem, Label: trLoc(loc, "System", "跟随系统")},
				{Value: domain.AppearanceLight, Label: trLoc(loc, "Light", "浅色")},
				{Value: domain.AppearanceDark, Label: trLoc(loc, "Dark", "深色")},
			} {
				selected := func() bool { return appearance.Get() == opt.Value }
				ui.ButtonBase().Label(opt.Label).Checked(selected).Style(
					s.Direction(s.Vertical), s.PaddingX(0), s.When(func() bool { return theme.ShortWindow() && ui.Current().Size().Get().Width >= 640 }, s.Direction(s.Horizontal)),
					s.Width(0), s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2),
					s.PaddingY(theme.S3), s.Radius(12), s.BorderWidth(1.5),
					// The border and check mark carry the selection; no tinted
					// slab, so the three previews compare on equal footing.
					s.BorderColor(s.Transparent), s.Background(s.Transparent),
					s.Checked(s.BorderColor(theme.CAccent)),
					theme.PressMotion, s.Pressed(s.Opacity(.75)),
				).OnClick(func() { appearance.Set(opt.Value) }).Children(func() {
					themeSample(opt.Value)
					ui.Text(opt.Label).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.TextColor(func() s.Color {
						if selected() {
							return theme.CAccent
						}
						return s.Palette.Text
					}))
					ui.Show(selected, func() { theme.Icon(theme.IconCircleCheck, 18, theme.CAccent) }, func() { theme.Icon(theme.IconCircle, 18, theme.CInkTertiary) })
				})
			}
		})
	})
	enabled := ui.NewSignal(!app.Preferences.Peek().MobileGlassDisabled)
	label := trLoc(loc, "Liquid Glass", "液态玻璃")
	theme.MobileGroup(trLoc(loc, "Effects", "视觉效果"), "", func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(64), s.PaddingX(theme.S4), s.Gap(theme.S3), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.PaddingY(theme.S3), s.Gap(2)).Children(func() {
				ui.Text(label).Style(theme.FBody)
				ui.Show(func() bool { return !theme.GlassAllowed() }, func() {
					ui.Text(trLoc(loc, "Paused for accessibility", "辅助功能已暂停此效果")).Style(theme.FHelp)
				}, func() {
					ui.Text(trLoc(loc, "Translucent bars and controls", "半透明导航栏与控件")).Style(theme.FHelp, s.MaxLines(2))
				})
			})
			// MyGo's 20pt track needs 12pt on each side for a 44pt target.
			ui.Switch(enabled, "").Label(label).Style(s.HitSlop(12)).OnChange(func() {
				if err := app.SetMobileGlass(enabled.Peek()); err != nil {
					enabled.Set(!enabled.Peek())
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			})
		})
	})
	option := func(lang i18n.Locale, label string) func() {
		return func() {
			ui.ButtonBase().Label(label).Checked(func() bool { return language.Get() == lang }).Style(s.Width(s.Fill), s.Height(56), s.Direction(s.Horizontal), s.Align(s.Center),
				s.PaddingX(theme.S4), s.Background(s.Transparent), s.BorderWidth(0), theme.PressMotion, s.Pressed(s.Background(theme.CFill7)),
			).OnClick(func() { language.Set(lang) }).Children(func() {
				ui.Text(label).Style(theme.FBody)
				ui.Spacer()
				ui.Show(func() bool { return language.Get() == lang }, func() { theme.Icon(theme.IconCheck, 22, theme.CAccent) })
			})
		}
	}
	theme.MobileGroup(trLoc(loc, "Language", "界面语言"), trLoc(loc, "Changes take effect immediately", "切换后立即生效"),
		option(i18n.LocaleEN, "English"), option(i18n.LocaleZHCN, "简体中文"))
}

// Miniature list surfaces stay light or dark independently of the active theme.
func themeSample(mode domain.AppearanceMode) {
	ui.Row().Style(s.Size(54, 76), s.Radius(9), s.Overflow(s.Clip), s.BorderWidth(.5), s.BorderColor(theme.CFill6), s.When(theme.ShortWindow, s.Height(48))).Children(func() {
		for _, dark := range []bool{false, true} {
			if dark && mode == domain.AppearanceLight || !dark && mode == domain.AppearanceDark {
				continue
			}
			bg, fg := s.Hex("#E6E8F1"), s.Hex("#FFFFFF")
			if dark {
				bg, fg = s.Hex("#1B1C20"), s.Hex("#41424D")
			}
			ui.Column().Style(s.Width(0), s.Grow(1), s.Height(s.Fill), s.Background(bg), s.PaddingY(9), s.Gap(5)).Children(func() {
				ui.Box().Style(s.Height(5), s.Radius(3), s.Width(15), s.MarginLeft(6), s.Background(theme.CAccentSolid))
				for range 3 {
					ui.Box().Style(s.Height(11), s.Radius(3), s.MarginX(5), s.Background(fg))
				}
			})
		}
	})
}
