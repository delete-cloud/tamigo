package settings

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type previewColors struct {
	bg, fg             s.Color
	cursor, cursorText s.Color
	selBg, selText     s.Color
	pal                [16]s.Color
}

func parseHexColor(value string) (s.Color, bool) {
	nc, ok := normalizeGhosttyHexInput(value)
	if !ok || nc == "" {
		return s.Color{}, false
	}
	c, err := s.ParseHex(nc)
	if err != nil || c.A == 0 {
		return s.Color{}, false
	}
	return c, true
}

// tamigoPreviewTheme mirrors tamigoTerminalTheme in internal/ui/terminal/view_desktop.go
// with concrete sRGB colors so preview matches the real Ghostty default theme.
func tamigoPreviewTheme(dark bool) *pluginterm.Theme {
	bg := s.Hex("#16171A")
	if dark {
		bg = s.Hex("#121316")
	}
	return &pluginterm.Theme{
		Foreground: theme.CTerminalFg,
		Background: bg,
		Cursor:     theme.CTerminalCursor,
		CursorText: bg,
		Selection:  s.RGBA(0x85, 0x83, 0xFF, 0.35),
		Palette: [16]s.Color{
			s.Hex("#2E3138"),
			theme.CTerminalRed,
			theme.CTerminalGreen,
			theme.CTerminalYellow,
			theme.CTerminalBlue,
			s.Hex("#9B8CFF"),
			s.Hex("#56C7E8"),
			theme.CTerminalFg,
			theme.CTerminalMuted,
			s.Hex("#FF948C"),
			s.Hex("#7BE09B"),
			s.Hex("#F3D382"),
			s.Hex("#99C9FF"),
			theme.CTerminalCursor,
			s.Hex("#82DCF5"),
			theme.COnAccent,
		},
	}
}

// resolvePreviewTheme mirrors resolveTerminalThemes in view_desktop.go for the
// window's current light/dark appearance, then applies Ghostty hex overrides.
func resolvePreviewTheme(th *ui.Theme, gs domain.GhosttySettings) previewColors {
	darkWin := th.Dark
	var base *pluginterm.Theme
	switch strings.ToLower(strings.TrimSpace(gs.Theme)) {
	case "", "tamigo":
		base = tamigoPreviewTheme(darkWin)
	case "auto", "system":
		if darkWin {
			base = pluginterm.DarkTheme()
		} else {
			base = pluginterm.LightTheme()
		}
	case "dark":
		base = pluginterm.DarkTheme()
	case "light":
		base = pluginterm.LightTheme()
	default:
		if bt, err := pluginterm.GhosttyTheme(strings.TrimSpace(gs.Theme)); err == nil && bt != nil {
			base = bt
		} else {
			base = tamigoPreviewTheme(darkWin)
		}
	}

	fallbackPal := tamigoPreviewTheme(darkWin).Palette
	resolveOr := func(c s.Color, fallback s.Color) s.Color {
		if rc := th.Resolve(c); rc.A > 0 {
			return rc
		}
		return fallback
	}
	withOverride := func(raw string, baseC s.Color) s.Color {
		if hc, ok := parseHexColor(raw); ok {
			return th.Resolve(hc)
		}
		return baseC
	}

	out := previewColors{}
	out.bg = withOverride(gs.Background, resolveOr(base.Background, s.Hex("#16171A")))
	out.fg = withOverride(gs.Foreground, resolveOr(base.Foreground, s.Hex("#E6E7EA")))
	out.cursor = withOverride(gs.CursorColor, resolveOr(base.Cursor, out.fg))
	out.cursorText = withOverride(gs.CursorText, resolveOr(base.CursorText, out.bg))
	out.selBg = withOverride(gs.SelectionBackground, resolveOr(base.Selection, out.fg.Alpha(0.33)))
	out.selText = withOverride(gs.SelectionText, resolveOr(base.SelectionText, out.fg))
	for i := 0; i < 16; i++ {
		pc := resolveOr(base.Palette[i], resolveOr(fallbackPal[i], out.fg))
		out.pal[i] = withOverride(gs.Palette[i], pc)
	}
	return out
}

type previewModel struct {
	gs   domain.GhosttySettings
	font int
	loc  i18n.Locale
	col  previewColors
}

func drawCheckerboard(p *ui.Painter, r ui.Rect) {
	const sq = 10
	c1 := s.Hex("#C9CDD6")
	c2 := s.Hex("#B3B8C4")
	cols := int(r.W/sq) + 2
	rows := int(r.H/sq) + 2
	for gy := 0; gy < rows; gy++ {
		for gx := 0; gx < cols; gx++ {
			c := c1
			if (gx+gy)%2 == 1 {
				c = c2
			}
			p.Fill(ui.Rect{
				X: r.X + float32(gx*sq),
				Y: r.Y + float32(gy*sq),
				W: sq,
				H: sq,
			}, c, 0)
		}
	}
}

// renderTerminalPreview renders Tamio's right-hand live terminal preview with
// deterministic MyGo elements (no PTY, no GPU window, no timers/animations).
func renderTerminalPreview(app *state.AppState) {
	ui.Column().Label("SettingsTerminalPreview").Style(
		s.Width(320),
		s.Shrink(0),
		s.AlignSelf(s.Start),
		s.Background(theme.CSurfaceSolid),
		s.Radius(theme.RadiusCard),
		s.BorderWidth(0.5),
		s.BorderColor(theme.CFill8),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(func() previewModel {
			th := ui.Current().Theme()
			p := app.Preferences.Get()
			gs := domain.ParseGhosttySettings(p.GhosttyConfig)
			font := p.TerminalFontSize
			if font <= 0 {
				font = 13
			}
			return previewModel{
				gs:   gs,
				font: font,
				loc:  app.Locale.Get(),
				col:  resolvePreviewTheme(th, gs),
			}
		}, func(k previewModel) {
			renderPreviewBody(app, k)
		})
	})
}

func renderPreviewBody(app *state.AppState, k previewModel) {
	loc := k.loc
	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S3), s.Gap(2)).Children(func() {
		ui.Text(tLoc(app, loc, i18n.KeySettingsPreviewTitle)).Style(
			s.FontSize(theme.FontBody),
			s.FontWeight(s.Medium),
			s.TextColor(s.Palette.Text),
		)
		ui.Text(tLoc(app, loc, i18n.KeySettingsPreviewSubtitle)).Style(theme.FHelp)
	})

	fontSize := float32(k.font)
	if fontSize < 8 {
		fontSize = 8
	} else if fontSize > 48 {
		fontSize = 48
	}
	gs := k.gs
	lineH := fontSize * 1.3 * gs.CellHeight
	if lineH < fontSize*1.05 {
		lineH = fontSize * 1.05
	}
	fam := strings.TrimSpace(gs.FontFamily)
	if fam == "" {
		fam = "monospace"
	}
	opacity := clampFloat32(gs.BackgroundOpacity, 0.1, 1)
	padX := gs.WindowPaddingX
	if padX <= 0 {
		padX = 6
	}
	padY := gs.WindowPaddingY
	if padY <= 0 {
		padY = 4
	}

	monoAttrs := func(col s.Color, size float32, lh float32) []s.Attr {
		attrs := []s.Attr{
			s.Font(fam),
			s.FontSize(size),
			s.FixedLineHeight(lh),
			s.SingleLine(true),
			s.TextColor(col),
			s.Shrink(0),
		}
		if strings.TrimSpace(gs.FontFeatures) != "" {
			attrs = append(attrs, s.FontFeatures(strings.TrimSpace(gs.FontFeatures)))
		}
		if gs.CellWidth != 1 {
			attrs = append(attrs, s.LetterSpacing((gs.CellWidth-1)*fontSize*0.55))
		}
		return attrs
	}

	ui.Column().Style(s.Width(s.Fill), s.PaddingX(theme.S3), s.PaddingTop(theme.S2)).Children(func() {
		ui.Column().Style(
			s.Width(s.Fill),
			s.Radius(8),
			s.Overflow(s.Clip),
			s.BorderWidth(0.5),
			s.BorderColor(s.Hex("#343740")),
		).Draw(drawCheckerboard).Children(func() {
			padColor := k.col.bg.Alpha(opacity)
			extendMode := gs.WindowPaddingColor == "extend" || gs.WindowPaddingColor == "extend-always"
			if extendMode {
				padColor = k.col.bg.Mix(k.col.pal[4], 0.38).Alpha(opacity)
			}
			ui.Column().Style(
				s.Width(s.Fill),
				s.PaddingX(padX),
				s.PaddingY(padY),
				s.Background(padColor),
			).Children(func() {
				gridAttrs := []s.Attr{s.Width(s.Fill), s.Gap(1), s.Overflow(s.Clip)}
				if extendMode {
					gridAttrs = append(gridAttrs, s.Background(k.col.bg.Alpha(opacity)), s.Radius(3), s.Padding(2))
				}
				ui.Column().Style(gridAttrs...).Children(func() {
					// Prompt + command: exact "~/tamigo" text node scales with font size.
					ui.Row().Style(s.Wrap(false), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
						ui.Text("~/tamigo").Style(monoAttrs(k.col.pal[4], fontSize, lineH)...)
						ui.Text(" main").Style(monoAttrs(k.col.pal[2], fontSize, lineH)...)
						ui.Text(" $ ls -la").Style(monoAttrs(k.col.fg, fontSize, lineH)...)
					})
					ui.Row().Style(s.Wrap(false), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
						ui.Text("drwxr-xr-x  ").Style(monoAttrs(k.col.pal[6], fontSize, lineH)...)
						ui.Text("internal/").Style(monoAttrs(k.col.pal[4], fontSize, lineH)...)
						ui.Text("  src").Style(monoAttrs(k.col.pal[4].Alpha(0.85), fontSize, lineH)...)
					})
					ui.Row().Style(s.Wrap(false), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
						ui.Text("-rw-r--r--  ").Style(monoAttrs(k.col.pal[3], fontSize, lineH)...)
						ui.Text("README.md").Style(monoAttrs(k.col.fg, fontSize, lineH)...)
						ui.Text("  4.2K").Style(monoAttrs(k.col.fg.Alpha(0.6), fontSize, lineH)...)
					})
					ui.Row().Style(s.Wrap(false), s.Overflow(s.Clip), s.Align(s.Center)).Children(func() {
						ui.Text("error:").Style(monoAttrs(k.col.pal[1], fontSize, lineH)...)
						ui.Text(" warn").Style(monoAttrs(k.col.pal[5], fontSize, lineH)...)
						ui.Text(" ok").Style(monoAttrs(k.col.pal[2], fontSize, lineH)...)
					})

					// Selection highlight sample.
					ui.Row().Style(s.Align(s.Center), s.Wrap(false), s.Overflow(s.Clip), s.PaddingTop(2)).Children(func() {
						ui.Text("$ ").Style(monoAttrs(k.col.fg, fontSize, lineH)...)
						ui.Row().Style(
							s.Background(k.col.selBg),
							s.Radius(2),
							s.PaddingX(3),
							s.Shrink(0),
						).Children(func() {
							ui.Text(tLoc(app, loc, i18n.KeySettingsPreviewSelectionSample)).Style(
								monoAttrs(k.col.selText, fontSize*0.92, lineH)...,
							)
						})
						ui.Text(" | rg ui").Style(monoAttrs(k.col.fg, fontSize, lineH)...)
					})

					// Cursor shape, color, and static blink label (no timer).
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2), s.PaddingTop(2)).Children(func() {
						cw := fontSize * 0.62
						ch := fontSize * 1.25
						switch gs.CursorStyle {
						case domain.TerminalCursorBar:
							ui.Box().Label("TerminalPreviewCursor").Style(
								s.Width(2.5), s.Height(ch), s.Shrink(0), s.Radius(1), s.Background(k.col.cursor),
							)
						case domain.TerminalCursorUnderline:
							ui.Column().Label("TerminalPreviewCursor").Style(
								s.Width(cw), s.Height(ch), s.Shrink(0), s.Justify(s.End),
							).Children(func() {
								ui.Box().Style(s.Width(s.Fill), s.Height(2), s.Background(k.col.cursor))
							})
						default:
							ui.Row().Label("TerminalPreviewCursor").Style(
								s.Width(cw), s.Height(ch), s.Shrink(0), s.Radius(2),
								s.Background(k.col.cursor), s.Align(s.Center), s.Justify(s.Center),
							).Children(func() {
								ui.Text("a").Style(monoAttrs(k.col.cursorText, fontSize*0.85, fontSize)...)
							})
						}
						blinkText := trLoc(loc, "Blink on", "闪烁：开")
						if !gs.CursorBlink {
							blinkText = trLoc(loc, "Blink off", "闪烁：关")
						}
						ui.Text(blinkText).Style(
							s.FontSize(theme.FontCaption),
							s.TextColor(k.col.fg.Alpha(0.82)),
							s.SingleLine(true),
						)
					})
				})
			})
		})
	})

	ui.Column().Style(s.Width(s.Fill), s.Padding(theme.S3), s.Gap(theme.S2)).Children(func() {
		ui.Text(tLoc(app, loc, i18n.KeySettingsPreviewPalette)).Style(theme.FHelp)
		ui.Row().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			for i := 0; i < 16; i++ {
				idx := i
				ui.Box().Label(fmt.Sprintf("PreviewPaletteSwatch%d", idx)).Style(
					s.Grow(1),
					s.Height(16),
					s.Radius(3),
					s.BorderWidth(0.5),
					s.BorderColor(theme.CFill8),
					s.Background(k.col.pal[idx]),
				)
			}
		})
		summary := fmt.Sprintf(
			trLoc(loc, "%.0f pt · opacity %.2f · pad %.0f×%.0f", "%.0f pt · 不透明度 %.2f · 内边距 %.0f×%.0f"),
			fontSize, opacity, padX, padY,
		)
		ui.Text(summary).Style(theme.FHelp, s.FontSize(theme.FontCaption), s.SingleLine(true), s.TextColor(s.Palette.TextMuted))
		if gs.WindowPaddingColor != "background" && gs.WindowPaddingColor != "" {
			ui.Text(trLoc(loc, "Padding tint simplified for preview.", "预览中的内边距颜色为简化示意。")).Style(theme.FHelp, s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
		}
		ui.Text(tLoc(app, loc, i18n.KeySettingsPreviewSampleNote)).Style(theme.FHelp, s.FontSize(theme.FontCaption))
	})
}
