package settings

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func parseGhosttyTracked(app *state.AppState) domain.GhosttySettings {
	return domain.ParseGhosttySettings(app.Preferences.Get().GhosttyConfig)
}

func parseGhosttyPeek(app *state.AppState) domain.GhosttySettings {
	return domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig)
}

func updateGhostty(app *state.AppState, fn func(*domain.GhosttySettings)) error {
	return app.UpdatePreferences(func(p *domain.Preferences) {
		p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, fn)
	})
}

func normalizeGhosttyHexInput(val string) (string, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(val), "#")
	if h == "" {
		return "", true
	}
	if len(h) != 6 && len(h) != 8 {
		return "", false
	}
	if _, err := strconv.ParseUint(h, 16, 32); err != nil {
		return "", false
	}
	return "#" + strings.ToLower(h), true
}

func clampFloat32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func renderGSSwitchRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, localizedDesc string,
	get func(domain.GhosttySettings) bool,
	set func(*domain.GhosttySettings, bool),
) {
	renderPrefSwitchRow(app, loc, titleEN, titleZH, localizedDesc, localizedDesc,
		func(p domain.Preferences) bool { return get(domain.ParseGhosttySettings(p.GhosttyConfig)) },
		func(p *domain.Preferences, v bool) {
			p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
				set(gs, v)
			})
		})
}

func newSessionDesc(app *state.AppState, loc i18n.Locale, en, zh string) string {
	note := tLoc(app, loc, i18n.KeySettingsNoteNewSession)
	base := trLoc(loc, en, zh)
	if strings.TrimSpace(base) == "" {
		return note
	}
	return strings.TrimSpace(base) + " " + note
}

// renderGeneralCategory combines Tamio's General page (appearance/language,
// sessions, files) with Tamigo's existing preference switches and a real link
// into OpenDAL Backup & Sync.
func renderGeneralCategory(app *state.AppState, loc i18n.Locale, openBackup func()) {
	renderAppearanceSection(app, loc)
	renderGroup(
		trLoc(loc, "Sessions", "会话"),
		nil,
		func() {
			renderPrefSwitchRow(app, loc,
				"Show session automatically", "连接后自动打开会话界面",
				"Switch to Terminal or Files automatically when opening a server session.", "从首页或服务器列表发起连接时自动切换到终端或文件界面。",
				func(p domain.Preferences) bool { return p.OpenInterfaceAutomatically },
				func(p *domain.Preferences, v bool) { p.OpenInterfaceAutomatically = v })
		},
		func() {
			renderPrefSwitchRow(app, loc,
				"Ask before closing active session", "关闭活动会话前确认",
				"Confirm before closing a connected terminal tab to prevent losing running commands.", "关闭已连接的终端标签页前弹出确认提示，避免误中断任务。",
				func(p domain.Preferences) bool { return !p.DisableConfirmation },
				func(p *domain.Preferences, v bool) { p.DisableConfirmation = !v })
		},
	)
	renderGroup(
		trLoc(loc, "Files", "文件"),
		nil,
		func() {
			renderPrefSwitchRow(app, loc,
				"Show hidden files", "SFTP 显示隐藏文件",
				"Show files whose names start with a dot in SFTP panes.", "在 SFTP 文件浏览器中显示以点号开头的隐藏文件。",
				func(p domain.Preferences) bool { return p.ShowHiddenFiles },
				func(p *domain.Preferences, v bool) { p.ShowHiddenFiles = v })
		},
	)
	renderGroup(
		trLoc(loc, "Backup & Sync", "备份与同步"),
		nil,
		func() {
			theme.FormRow(
				trLoc(loc, "Encrypted cloud backup", "OpenDAL 加密云备份"),
				trLoc(loc, "OpenDAL profiles, E2EE passphrase, legacy import, and sync controls.", "OpenDAL 存储配置、端到端加密口令、旧版导入与同步控制。"),
				func() {
					theme.SmallButton(tLoc(app, loc, i18n.KeySettingsActionOpen), theme.ButtonSecondary, openBackup).
						Label(trLoc(loc, "Open OpenDAL Backup settings", "打开 OpenDAL 备份设置"))
				},
			)
		},
	)
}

func renderGSFloatStepperRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, desc string,
	unit string,
	minVal, maxVal, step float32,
	get func(domain.GhosttySettings) float32,
	set func(*domain.GhosttySettings, float32),
) {
	preferenceRow(trLoc(loc, titleEN, titleZH), desc, func() {
		ui.Row().Style(rowCenterGapStyle).Children(func() {
			theme.SmallButton("-", theme.ButtonSecondary, func() {
				cur := get(parseGhosttyPeek(app))
				next := clampFloat32(float32(math.Round(float64(cur-step)*1000))/1000, minVal, maxVal)
				if next == cur {
					return
				}
				if err := updateGhostty(app, func(gs *domain.GhosttySettings) { set(gs, next) }); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			}).Label(trLoc(loc, "Decrease "+titleEN, "减小"+titleZH))
			ui.Text(func() string {
				v := get(parseGhosttyTracked(app))
				return strconv.FormatFloat(float64(v), 'f', -1, 32) + unit
			}).Style(theme.FCode, theme.FTabular, s.MinWidth(54), s.TextAlign(s.Center))
			theme.SmallButton("+", theme.ButtonSecondary, func() {
				cur := get(parseGhosttyPeek(app))
				next := clampFloat32(float32(math.Round(float64(cur+step)*1000))/1000, minVal, maxVal)
				if next == cur {
					return
				}
				if err := updateGhostty(app, func(gs *domain.GhosttySettings) { set(gs, next) }); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			}).Label(trLoc(loc, "Increase "+titleEN, "增大"+titleZH))
		})
	})
}

func renderGSSegmentedRow[T comparable](
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, desc string,
	opts []theme.Option[T],
	get func(domain.GhosttySettings) T,
	set func(*domain.GhosttySettings, T),
) {
	sig := ui.NewSignal(get(parseGhosttyPeek(app)))
	ui.Watch(func() T {
		return get(parseGhosttyTracked(app))
	}, func(want, _ T) {
		if sig.Peek() != want {
			sig.Set(want)
		}
	})
	ui.Watch(sig.Get, func(sel, _ T) {
		if sel != get(parseGhosttyPeek(app)) {
			if err := updateGhostty(app, func(gs *domain.GhosttySettings) { set(gs, sel) }); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})
	preferenceRow(trLoc(loc, titleEN, titleZH), desc, func() {
		theme.Segmented(sig, opts, compactSettings())
	})
}

func renderGSHexColorRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH string,
	desc string,
	inputLabel, resetLabel string,
	get func(domain.GhosttySettings) string,
	set func(*domain.GhosttySettings, string),
	swatchDefault func(*ui.Theme, domain.GhosttySettings) s.Color,
) {
	write := func(val string) {
		if err := updateGhostty(app, func(gs *domain.GhosttySettings) { set(gs, val) }); err != nil {
			app.ShowToast(err.Error(), theme.ToneDanger)
			return
		}
	}
	sig := ui.NewSignal(get(parseGhosttyPeek(app)))
	ui.Watch(func() string {
		return get(parseGhosttyTracked(app))
	}, func(want, _ string) {
		cur := sig.Peek()
		if nc, ok := normalizeGhosttyHexInput(cur); ok && nc == want {
			return
		}
		if cur != want {
			sig.Set(want)
		}
	})
	preferenceRow(trLoc(loc, titleEN, titleZH), desc, func() {
		ui.Row().Style(rowCenterGapStyle, s.Wrap(true)).Children(func() {
			ui.Box().Style(
				s.Width(18),
				s.Height(18),
				s.Shrink(0),
				s.Radius(4),
				s.BorderWidth(0.5),
				s.BorderColor(theme.CFill8),
				s.Background(func() s.Color {
					gs := parseGhosttyTracked(app)
					if raw, ok := normalizeGhosttyHexInput(get(gs)); ok && raw != "" {
						if c, err := s.ParseHex(raw); err == nil {
							return c
						}
					}
					return swatchDefault(ui.Current().Theme(), gs)
				}),
			)
			inp := theme.TextField(sig, "#rrggbb", true)
			inp.Label(inputLabel)
			inp.Style(s.Width(108), s.Shrink(0))
			inp.OnChange(func() {
				nc, ok := normalizeGhosttyHexInput(sig.Peek())
				if !ok {
					return
				}
				write(nc)
			})
			theme.SmallButton(tLoc(app, loc, i18n.KeySettingsActionResetDefault), theme.ButtonGhost, func() {
				sig.Set("")
				write("")
			}).Label(resetLabel)
		})
	})
}

func renderGSTextFieldRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH string,
	desc, placeholder string,
	inputLabel, resetLabel string,
	get func(domain.GhosttySettings) string,
	set func(*domain.GhosttySettings, string),
) {
	write := func(val string) {
		if err := updateGhostty(app, func(gs *domain.GhosttySettings) { set(gs, val) }); err != nil {
			app.ShowToast(err.Error(), theme.ToneDanger)
		}
	}
	sig := ui.NewSignal(get(parseGhosttyPeek(app)))
	ui.Watch(func() string {
		return get(parseGhosttyTracked(app))
	}, func(want, _ string) {
		cur := sig.Peek()
		if strings.TrimSpace(cur) == strings.TrimSpace(want) {
			return
		}
		sig.Set(want)
	})
	preferenceRow(trLoc(loc, titleEN, titleZH), desc, func() {
		ui.Row().Style(rowCenterGapStyle, s.Wrap(true)).Children(func() {
			inp := theme.TextField(sig, placeholder, true)
			inp.Label(inputLabel)
			inp.Style(s.Width(190), s.Shrink(0))
			inp.OnChange(func() {
				write(strings.TrimSpace(sig.Peek()))
			})
			theme.SmallButton(tLoc(app, loc, i18n.KeySettingsActionResetDefault), theme.ButtonGhost, func() {
				sig.Set("")
				write("")
			}).Label(resetLabel)
		})
	})
}

func renderTextCategory(app *state.AppState, loc i18n.Locale) {
	renderGroup(trLoc(loc, "Font", "字体"), nil,
		func() {
			renderGSTextFieldRow(app, loc,
				"Font family", "字体族",
				trLoc(loc, "Comma-separated font family list (font-family). Empty uses system monospace.", "逗号分隔的字体族列表（font-family），留空使用系统等宽字体。"),
				"monospace",
				"Font family input", "Reset Font family",
				func(gs domain.GhosttySettings) string { return gs.FontFamily },
				func(gs *domain.GhosttySettings, v string) { gs.FontFamily = v },
			)
		},
		func() {
			renderPrefStepperRow(app, loc,
				"Size", "字号",
				"Terminal font size in points (8–48 pt, default 13). Updates open tabs immediately.", "终端字号（8–48 pt，默认 13 pt），立即应用到已打开标签页。",
				"pt", 8, 48, 1,
				func(p domain.Preferences) int { return p.TerminalFontSize },
				func(p *domain.Preferences, v int) { p.TerminalFontSize = v })
		},
	)
	renderGroup(trLoc(loc, "Features and Variations", "特性与变体"), nil,
		func() {
			renderGSTextFieldRow(app, loc,
				"OpenType features", "OpenType 特性",
				trLoc(loc, "Comma-separated font features such as calt=0, liga=0 (font-feature).", "逗号分隔的 OpenType 特性，例如 calt=0, liga=0（font-feature）。"),
				"calt=1, liga=1",
				"Font features input", "Reset Font features",
				func(gs domain.GhosttySettings) string { return gs.FontFeatures },
				func(gs *domain.GhosttySettings, v string) { gs.FontFeatures = v },
			)
		},
	)
	renderGroup(trLoc(loc, "Cell Metrics", "单元格尺寸"), nil,
		func() {
			renderGSFloatStepperRow(app, loc,
				"Cell width", "单元格宽度",
				trLoc(loc, "Horizontal cell spacing multiplier (adjust-cell-width, default 1).", "水平单元格间距倍率（adjust-cell-width，默认 1）。"),
				"×", 0.5, 2.0, 0.05,
				func(gs domain.GhosttySettings) float32 { return gs.CellWidth },
				func(gs *domain.GhosttySettings, v float32) { gs.CellWidth = v })
		},
		func() {
			renderGSFloatStepperRow(app, loc,
				"Cell height", "单元格高度",
				trLoc(loc, "Row height multiplier (adjust-cell-height, default 1).", "行高倍率（adjust-cell-height，默认 1）。"),
				"×", 0.5, 2.5, 0.05,
				func(gs domain.GhosttySettings) float32 { return gs.CellHeight },
				func(gs *domain.GhosttySettings, v float32) { gs.CellHeight = v })
		},
	)
}

var popularGhosttyThemes = []string{
	"Catppuccin Mocha", "Catppuccin Latte", "Dracula", "TokyoNight", "TokyoNight Storm", "TokyoNight Day",
	"Nord", "Gruvbox Dark", "Gruvbox Light", "Rose Pine", "Rose Pine Dawn", "One Half Dark",
	"One Half Light", "GitHub Dark", "GitHub Dark Default", "Monokai Pro", "Night Owl", "Ayu Mirage",
}

func presetOptionLabel(loc i18n.Locale, name string) string {
	switch name {
	case "tamigo":
		return trLoc(loc, "Tamigo", "Tamigo 默认")
	case "auto":
		return trLoc(loc, "Auto", "跟随系统")
	case "light":
		return trLoc(loc, "Light", "浅色")
	case "dark":
		return trLoc(loc, "Dark", "深色")
	}
	return name
}

func themeLabelForPreset(loc i18n.Locale, name string) string {
	switch name {
	case "tamigo":
		return trLoc(loc, "Tamigo Default", "Tamigo 默认")
	case "auto":
		return trLoc(loc, "Auto (System)", "跟随系统")
	case "light":
		return trLoc(loc, "Light", "浅色")
	case "dark":
		return trLoc(loc, "Dark", "深色")
	}
	return name
}

func renderColorsCategory(app *state.AppState, loc i18n.Locale) {
	writeTheme := func(name string) {
		if err := updateGhostty(app, func(gs *domain.GhosttySettings) { gs.Theme = name }); err != nil {
			app.ShowToast(err.Error(), theme.ToneDanger)
		}
	}

	// Deduplicate bundled Ghostty theme names case-insensitively once per mount.
	rawNames := pluginterm.GhosttyThemes()
	seenNames := make(map[string]bool, len(rawNames))
	var allNames []string
	for _, n := range rawNames {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		key := strings.ToLower(n)
		if !seenNames[key] {
			seenNames[key] = true
			allNames = append(allNames, n)
		}
	}
	slices.Sort(allNames)

	themeFilter := ui.NewSignal("")
	paletteOpen := ui.NewSignal(false)

	renderGroup(
		trLoc(loc, "Theme", "配色主题"),
		nil,
		func() {
			renderGSSegmentedRow[string](app, loc,
				"Preset", "预设",
				trLoc(loc, "Built-in Tamigo palette, window appearance, or fixed light/dark (theme).", "内置 Tamigo 配色、跟随窗口外观，或固定浅色/深色（theme）。"),
				[]theme.Option[string]{
					{Value: "tamigo", Label: presetOptionLabel(loc, "tamigo")},
					{Value: "auto", Label: presetOptionLabel(loc, "auto")},
					{Value: "light", Label: presetOptionLabel(loc, "light")},
					{Value: "dark", Label: presetOptionLabel(loc, "dark")},
				},
				func(gs domain.GhosttySettings) string { return gs.Theme },
				func(gs *domain.GhosttySettings, v string) { gs.Theme = v },
			)
		},
		func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
				ui.Text(func() string {
					cur := parseGhosttyTracked(app).Theme
					return trLoc(loc, "Current theme: ", "当前主题：") + themeLabelForPreset(loc, cur)
				}).Style(theme.FBodyStrong)
				ui.Text(trLoc(loc, "Popular Ghostty themes (click to apply):", "常用 Ghostty 主题（点击应用）：")).Style(theme.FHelp)
				ui.DynamicOn(func() string { return parseGhosttyTracked(app).Theme }, func(cur string) {
					ui.Show(func() bool { return strings.TrimSpace(themeFilter.Get()) == "" }, func() {
						ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.S2)).Children(func() {
							for _, name := range popularGhosttyThemes {
								tn := name
								variant := theme.ButtonSecondary
								if cur == tn {
									variant = theme.ButtonPrimary
								}
								theme.SmallButton(tn, variant, func() { writeTheme(tn) }).Label(tn)
							}
						})
					})
				})
			})
		},
		func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				preferenceRow(
					trLoc(loc, "All Ghostty themes", "全部 Ghostty 主题"),
					fmt.Sprintf(trLoc(loc, "Filter %d bundled Ghostty themes by name (theme).", "按名称筛选内置的 %d 个 Ghostty 主题（theme）。"), len(allNames)),
					func() {
						ui.Row().Style(rowCenterGapStyle, s.Wrap(true)).Children(func() {
							inp := theme.TextField(themeFilter, trLoc(loc, "Theme name…", "主题名称…"), false)
							inp.Label("Ghostty theme filter")
							inp.Style(s.Width(180), s.Shrink(0))
							ui.Show(func() bool { return strings.TrimSpace(themeFilter.Get()) != "" }, func() {
								theme.SmallButton(trLoc(loc, "Clear", "清空"), theme.ButtonGhost, func() { themeFilter.Set("") }).
									Label("Clear theme filter")
							})
						})
					},
				)
				ui.DynamicOn(func() string { return strings.ToLower(strings.TrimSpace(themeFilter.Get())) }, func(q string) {
					ui.Column().Style(s.Width(s.Fill), s.PaddingBottom(theme.S3), s.Gap(theme.S2)).Children(func() {
						if q == "" {
							ui.Text(trLoc(loc, "Enter part of a theme name to browse all bundled themes.", "输入主题名称的一部分即可浏览全部内置主题。")).Style(theme.FHelp)
							return
						}
						var matches []string
						for _, n := range allNames {
							if strings.Contains(strings.ToLower(n), q) {
								matches = append(matches, n)
							}
						}
						if len(matches) == 0 {
							ui.Text(trLoc(loc, "No Ghostty theme matches this filter.", "没有匹配的 Ghostty 主题。")).Style(theme.FHelp)
							return
						}
						limit := len(matches)
						if limit > 40 {
							limit = 40
						}
						ui.DynamicOn(func() string { return parseGhosttyTracked(app).Theme }, func(cur string) {
							ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.S2)).Children(func() {
								for _, m := range matches[:limit] {
									mn := m
									variant := theme.ButtonSecondary
									if cur == mn {
										variant = theme.ButtonPrimary
									}
									theme.SmallButton(mn, variant, func() { writeTheme(mn) }).Label(mn)
								}
							})
						})
						if len(matches) > limit {
							ui.Text(fmt.Sprintf(trLoc(loc, "Showing %d of %d matches — refine filter.", "显示 %d / %d 个匹配项，请细化筛选。"), limit, len(matches))).Style(theme.FHelp)
						} else {
							ui.Text(fmt.Sprintf(trLoc(loc, "%d matching theme(s).", "%d 个匹配主题。"), len(matches))).Style(theme.FHelp)
						}
					})
				})
			})
		},
	)

	renderGroup(trLoc(loc, "Text and Background", "文字与背景"), nil,
		func() {
			renderGSHexColorRow(app, loc,
				"Foreground", "前景色",
				trLoc(loc, "Default text color (#rrggbb or #rrggbbaa, foreground). Empty follows theme.", "默认文字颜色（#rrggbb 或 #rrggbbaa，foreground），留空跟随主题。"),
				"Foreground hex value", "Reset Foreground",
				func(gs domain.GhosttySettings) string { return gs.Foreground },
				func(gs *domain.GhosttySettings, v string) { gs.Foreground = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).fg },
			)
		},
		func() {
			renderGSHexColorRow(app, loc,
				"Background color", "背景色",
				trLoc(loc, "Default terminal background color (background). Empty follows theme.", "终端默认背景颜色（background），留空跟随主题。"),
				"Background hex value", "Reset Background",
				func(gs domain.GhosttySettings) string { return gs.Background },
				func(gs *domain.GhosttySettings, v string) { gs.Background = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).bg },
			)
		},
		func() {
			renderGSFloatStepperRow(app, loc,
				"Minimum contrast", "最小对比度",
				trLoc(loc, "Least WCAG contrast between text and background (minimum-contrast, 1–21, default 1).", "文字与背景的最小 WCAG 对比度（minimum-contrast，1–21，默认 1）。"),
				"", 1, 21, 0.5,
				func(gs domain.GhosttySettings) float32 { return gs.MinimumContrast },
				func(gs *domain.GhosttySettings, v float32) { gs.MinimumContrast = v })
		},
	)

	renderGroup(trLoc(loc, "Selection", "选区"), nil,
		func() {
			renderGSHexColorRow(app, loc,
				"Selection text", "选区文字",
				trLoc(loc, "Text color inside a selection (selection-foreground). Empty keeps own colors.", "选中区域文字颜色（selection-foreground），留空保持原文字颜色。"),
				"Selection text hex value", "Reset Selection text",
				func(gs domain.GhosttySettings) string { return gs.SelectionText },
				func(gs *domain.GhosttySettings, v string) { gs.SelectionText = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).selText },
			)
		},
		func() {
			renderGSHexColorRow(app, loc,
				"Selection background", "选区背景",
				trLoc(loc, "Highlight fill for selected text (selection-background). Supports #rrggbbaa alpha.", "选中文本的高亮底色（selection-background），支持 #rrggbbaa 透明度。"),
				"Selection background hex value", "Reset Selection background",
				func(gs domain.GhosttySettings) string { return gs.SelectionBackground },
				func(gs *domain.GhosttySettings, v string) { gs.SelectionBackground = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).selBg },
			)
		},
	)

	ansiNamesEN := [16]string{"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White", "Bright Black", "Bright Red", "Bright Green", "Bright Yellow", "Bright Blue", "Bright Magenta", "Bright Cyan", "Bright White"}
	ansiNamesZH := [16]string{"黑色", "红色", "绿色", "黄色", "蓝色", "品红", "青色", "白色", "亮黑", "亮红", "亮绿", "亮黄", "亮蓝", "亮品红", "亮青", "亮白"}

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "Palette", "色板"), func() {
			theme.SmallButton(tLoc(app, loc, i18n.KeySettingsActionResetAll), theme.ButtonGhost, func() {
				if err := updateGhostty(app, func(gs *domain.GhosttySettings) { gs.Palette = [16]string{} }); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			}).Label("Reset all palette colors")
		})
		theme.Card(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
					ui.Row().Style(rowCenterGapStyle, s.Justify(s.SpaceBetween)).Children(func() {
						ui.Text(trLoc(loc, "16 ANSI colors", "16 个 ANSI 颜色")).Style(theme.FBodyStrong)
						theme.SmallButton(func() string {
							if paletteOpen.Get() {
								return trLoc(loc, "Done", "完成")
							}
							return trLoc(loc, "Edit", "编辑")
						}, theme.ButtonSecondary, func() {
							paletteOpen.Set(!paletteOpen.Peek())
						}).Label("Toggle palette editor")
					})
					ui.Row().Label("Palette color strip").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(3)).Children(func() {
						for i := 0; i < 16; i++ {
							idx := i
							ui.Box().Label(fmt.Sprintf("PaletteStripSwatch%d", idx)).Style(
								s.Grow(1),
								s.Height(22),
								s.Radius(4),
								s.BorderWidth(0.5),
								s.BorderColor(theme.CFill8),
								s.Background(func() s.Color {
									gs := parseGhosttyTracked(app)
									pal := resolvePreviewTheme(ui.Current().Theme(), gs).pal
									return pal[idx]
								}),
							)
						}
					})
				})
				ui.Show(paletteOpen, func() {
					theme.Hairline(false)
					theme.DividedStack(buildPaletteRows(app, loc, ansiNamesEN, ansiNamesZH)...)
				})
			})
		}, groupCardAttrs...)
	})
}

func buildPaletteRows(app *state.AppState, loc i18n.Locale, namesEN, namesZH [16]string) []func() {
	rows := make([]func(), 0, 16)
	for i := 0; i < 16; i++ {
		idx := i
		rows = append(rows, func() {
			titleEN := fmt.Sprintf("Color %d (%s)", idx, namesEN[idx])
			titleZH := fmt.Sprintf("颜色 %d（%s）", idx, namesZH[idx])
			renderGSHexColorRow(app, loc,
				titleEN, titleZH,
				trLoc(loc, "Empty uses theme palette entry (palette).", "留空使用主题色板对应项（palette）。"),
				fmt.Sprintf("Palette %d hex value", idx),
				fmt.Sprintf("Reset Palette %d", idx),
				func(gs domain.GhosttySettings) string { return gs.Palette[idx] },
				func(gs *domain.GhosttySettings, v string) { gs.Palette[idx] = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).pal[idx] },
			)
		})
	}
	return rows
}

func renderCursorCategory(app *state.AppState, loc i18n.Locale) {
	renderGroup(trLoc(loc, "Shape", "形状"), nil,
		func() {
			renderGSSegmentedRow[domain.TerminalCursorStyle](app, loc,
				"Cursor shape", "光标形状",
				newSessionDesc(app, loc, "Cursor style for terminal views (cursor-style).", "终端视图的光标样式（cursor-style）。"),
				[]theme.Option[domain.TerminalCursorStyle]{
					{Value: domain.TerminalCursorBlock, Label: trLoc(loc, "Block", "方块")},
					{Value: domain.TerminalCursorBar, Label: trLoc(loc, "Bar", "竖线")},
					{Value: domain.TerminalCursorUnderline, Label: trLoc(loc, "Underline", "下划线")},
				},
				func(gs domain.GhosttySettings) domain.TerminalCursorStyle { return gs.CursorStyle },
				func(gs *domain.GhosttySettings, v domain.TerminalCursorStyle) { gs.CursorStyle = v },
			)
		},
		func() {
			renderGSSwitchRow(app, loc,
				"Cursor blink", "光标闪烁",
				newSessionDesc(app, loc, "Blink the cursor when unfocused by programs (cursor-style-blink, default on).", "未由程序指定时闪烁光标（cursor-style-blink，默认开启）。"),
				func(gs domain.GhosttySettings) bool { return gs.CursorBlink },
				func(gs *domain.GhosttySettings, v bool) { gs.CursorBlink = v })
		},
	)
	renderGroup(trLoc(loc, "Color", "光标颜色"), nil,
		func() {
			renderGSHexColorRow(app, loc,
				"Cursor fill", "光标填充色",
				newSessionDesc(app, loc, "Hex color #rrggbb or #rrggbbaa (cursor-color). Default follows theme.", "十六进制颜色 #rrggbb 或 #rrggbbaa（cursor-color），默认跟随主题。"),
				"Cursor color hex value", "Reset Cursor color",
				func(gs domain.GhosttySettings) string { return gs.CursorColor },
				func(gs *domain.GhosttySettings, v string) { gs.CursorColor = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).cursor },
			)
		},
		func() {
			renderGSHexColorRow(app, loc,
				"Text under the cursor", "光标下文字",
				newSessionDesc(app, loc, "Text color beneath a block cursor (cursor-text). Default follows theme.", "块状光标下方文字的颜色（cursor-text），默认跟随主题。"),
				"Cursor text hex value", "Reset Cursor text",
				func(gs domain.GhosttySettings) string { return gs.CursorText },
				func(gs *domain.GhosttySettings, v string) { gs.CursorText = v },
				func(th *ui.Theme, gs domain.GhosttySettings) s.Color { return resolvePreviewTheme(th, gs).cursorText },
			)
		},
	)
}

func renderWindowCategory(app *state.AppState, loc i18n.Locale) {
	renderGroup(trLoc(loc, "Transparency", "透明度"), nil,
		func() {
			renderGSFloatStepperRow(app, loc,
				"Background opacity", "背景不透明度",
				newSessionDesc(app, loc, "Opacity of the terminal background (background-opacity, 0.1–1.0, default 1).", "终端背景不透明度（background-opacity，0.1–1.0，默认 1）。"),
				"", 0.1, 1.0, 0.05,
				func(gs domain.GhosttySettings) float32 { return gs.BackgroundOpacity },
				func(gs *domain.GhosttySettings, v float32) { gs.BackgroundOpacity = v })
		},
	)
	renderGroup(trLoc(loc, "Padding", "内边距"), nil,
		func() {
			renderGSFloatStepperRow(app, loc,
				"Padding X", "水平内边距",
				newSessionDesc(app, loc, "Horizontal window padding in DIPs (window-padding-x; 0 keeps default 6).", "水平窗口内边距（window-padding-x，单位 DIP；0 保持默认 6）。"),
				" pt", 0, 32, 1,
				func(gs domain.GhosttySettings) float32 { return gs.WindowPaddingX },
				func(gs *domain.GhosttySettings, v float32) { gs.WindowPaddingX = v })
		},
		func() {
			renderGSFloatStepperRow(app, loc,
				"Padding Y", "垂直内边距",
				newSessionDesc(app, loc, "Vertical window padding in DIPs (window-padding-y; 0 keeps default 4).", "垂直窗口内边距（window-padding-y，单位 DIP；0 保持默认 4）。"),
				" pt", 0, 32, 1,
				func(gs domain.GhosttySettings) float32 { return gs.WindowPaddingY },
				func(gs *domain.GhosttySettings, v float32) { gs.WindowPaddingY = v })
		},
		func() {
			renderGSSegmentedRow[string](app, loc,
				"Padding color", "内边距颜色",
				newSessionDesc(app, loc, "What window padding shows (window-padding-color).", "窗口内边距显示的颜色（window-padding-color）。"),
				[]theme.Option[string]{
					{Value: "background", Label: trLoc(loc, "Background", "背景色")},
					{Value: "extend", Label: trLoc(loc, "Extend", "延伸边缘")},
					{Value: "extend-always", Label: trLoc(loc, "Always extend", "始终延伸")},
				},
				func(gs domain.GhosttySettings) string { return gs.WindowPaddingColor },
				func(gs *domain.GhosttySettings, v string) { gs.WindowPaddingColor = v },
			)
		},
	)
}

func renderInputCategory(app *state.AppState, loc i18n.Locale) {
	renderGroup(trLoc(loc, "Copy and Paste", "复制与粘贴"), nil,
		func() {
			renderGSSwitchRow(app, loc,
				"Copy on select", "选中即复制",
				trLoc(loc, "Copy selected terminal text to the clipboard when selection ends (copy-on-select). Default off.", "选中结束即自动复制终端文本到剪贴板（copy-on-select）。默认关闭。"),
				func(gs domain.GhosttySettings) bool { return gs.CopyOnSelect },
				func(gs *domain.GhosttySettings, v bool) { gs.CopyOnSelect = v })
		},
	)
	renderGroup(trLoc(loc, "Programs", "终端程序"), nil,
		func() {
			renderGSSwitchRow(app, loc,
				"Allow OSC 52 clipboard writes", "允许程序写入剪贴板 (OSC 52)",
				trLoc(loc, "Allow terminal programs to set clipboard via OSC 52 (clipboard-write). Default deny; reads stay refused.", "允许终端程序通过 OSC 52 写入剪贴板（clipboard-write）。默认拒绝（deny），读取始终拒绝。"),
				func(gs domain.GhosttySettings) bool { return gs.AllowClipboardWrite },
				func(gs *domain.GhosttySettings, v bool) { gs.AllowClipboardWrite = v })
		},
	)
	renderGroup(trLoc(loc, "Mouse", "鼠标"), nil,
		func() {
			renderGSSegmentedRow[string](app, loc,
				"Right-click action", "右键操作",
				trLoc(loc, "Action for a secondary click (right-click-action, default context-menu).", "鼠标右键点击动作（right-click-action，默认 context-menu）。"),
				[]theme.Option[string]{
					{Value: "context-menu", Label: trLoc(loc, "Menu", "菜单")},
					{Value: "paste", Label: trLoc(loc, "Paste", "粘贴")},
					{Value: "copy", Label: trLoc(loc, "Copy", "复制")},
					{Value: "copy-or-paste", Label: trLoc(loc, "Copy or paste", "复制或粘贴")},
					{Value: "ignore", Label: trLoc(loc, "Ignore", "忽略")},
				},
				func(gs domain.GhosttySettings) string { return gs.RightClickAction },
				func(gs *domain.GhosttySettings, v string) { gs.RightClickAction = v },
			)
		},
		func() {
			renderGSSwitchRow(app, loc,
				"Middle-click paste", "中键粘贴",
				newSessionDesc(app, loc, "Paste clipboard on middle-button press (middle-click-paste, default off).", "中键点击时粘贴剪贴板（middle-click-paste，默认关闭）。"),
				func(gs domain.GhosttySettings) bool { return gs.MiddleClickPaste },
				func(gs *domain.GhosttySettings, v bool) { gs.MiddleClickPaste = v })
		},
		func() {
			renderGSFloatStepperRow(app, loc,
				"Scroll multiplier", "滚动倍率",
				trLoc(loc, "Scales wheel and touchpad scroll distance (mouse-scroll-multiplier, must be > 0, default 1).", "缩放滚轮与触控板滚动距离（mouse-scroll-multiplier，须 > 0，默认 1）。"),
				"×", 0.25, 4.0, 0.25,
				func(gs domain.GhosttySettings) float32 { return gs.MouseScrollMultiplier },
				func(gs *domain.GhosttySettings, v float32) { gs.MouseScrollMultiplier = v })
		},
	)
}

func renderKeyboardCategory(app *state.AppState, loc i18n.Locale) {
	type actionGroup struct {
		action pluginterm.Action
		binds  []pluginterm.Keybind
	}
	var groups []actionGroup
	for _, kb := range pluginterm.DefaultKeybinds() {
		idx := slices.IndexFunc(groups, func(g actionGroup) bool { return g.action == kb.Action })
		if idx < 0 {
			groups = append(groups, actionGroup{action: kb.Action, binds: []pluginterm.Keybind{kb}})
		} else {
			groups[idx].binds = append(groups[idx].binds, kb)
		}
	}

	shortcutRows := []func(){
		func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
				ui.Text(tLoc(app, loc, i18n.KeySettingsKeyboardShortcutsDesc)).Style(theme.FHelp, s.Width(s.Fill))
			})
		},
	}
	for _, g := range groups {
		grp := g
		shortcutRows = append(shortcutRows, func() {
			desc := ""
			perf := false
			for _, kb := range grp.binds {
				if kb.Performable {
					perf = true
					break
				}
			}
			if perf {
				desc = trLoc(loc, "Passes key to the program when the action cannot run.", "当动作无法执行时，按键会透传给终端程序。")
			}
			theme.FormRow(shortcutActionLabel(app, loc, grp.action), desc, func() {
				ui.Row().Style(s.Direction(s.Horizontal), s.Wrap(true), s.Gap(theme.S2), s.Align(s.Center), s.Justify(s.End)).Children(func() {
					for _, kb := range grp.binds {
						theme.KeyHint(formatKeybind(kb))
					}
				})
			})
		})
	}
	renderGroup(tLoc(app, loc, i18n.KeySettingsKeyboardShortcutsReadonly), func() {
		theme.Tag(tLoc(app, loc, i18n.KeySettingsBadgeReadOnly), "", theme.TagNeutral)
	}, shortcutRows...)

	renderGroup(trLoc(loc, "Modifier Keys", "修饰键"), nil,
		func() {
			renderGSSwitchRow(app, loc,
				"Option key as Alt / Meta", "Option 键作为 Alt / Meta",
				newSessionDesc(app, loc, "Use macOS Option as Alt/Meta in programs (macos-option-as-alt, default false).", "在程序中将 macOS Option 键作为 Alt/Meta（macos-option-as-alt，默认关闭）。"),
				func(gs domain.GhosttySettings) bool { return gs.OptionAsAlt },
				func(gs *domain.GhosttySettings, v bool) { gs.OptionAsAlt = v })
		},
	)
}

func renderAdvancedCategory(app *state.AppState, loc i18n.Locale) {
	const mb = 1024 * 1024
	renderGroup(trLoc(loc, "Memory", "内存"), nil,
		func() {
			renderGSFloatStepperRow(app, loc,
				"Scrollback limit", "回滚缓冲上限",
				newSessionDesc(app, loc, "Scrollback memory cap in MB (scrollback-limit, default 10 MB; minimum 1 MB).", "回滚缓冲内存上限（MB，scrollback-limit，默认 10 MB，最小 1 MB）。"),
				" MB", 1, 1024, 1,
				func(gs domain.GhosttySettings) float32 { return float32(gs.ScrollbackLimit) / float32(mb) },
				func(gs *domain.GhosttySettings, v float32) {
					n := int(math.Round(float64(v)))
					if n < 1 {
						n = 1
					}
					gs.ScrollbackLimit = n * mb
				})
		},
		func() {
			modeGet := func(gs domain.GhosttySettings) string {
				if gs.ImageStorageLimit > 0 {
					return "custom"
				}
				return "default"
			}
			renderGSSegmentedRow[string](app, loc,
				"Image storage", "图像缓存",
				newSessionDesc(app, loc, "Kitty graphics image storage (image-storage-limit): 0 uses MyGo's 320 MB default; a positive value sets a byte cap.", "Kitty 图形协议图像缓存（image-storage-limit）：0 使用 MyGo 默认 320 MB，正数设置字节上限。"),
				[]theme.Option[string]{
					{Value: "default", Label: trLoc(loc, "Default 320 MB", "默认 320 MB")},
					{Value: "custom", Label: trLoc(loc, "Custom cap", "自定义上限")},
				},
				modeGet,
				func(gs *domain.GhosttySettings, mode string) {
					if mode == "custom" {
						if gs.ImageStorageLimit <= 0 {
							gs.ImageStorageLimit = 64 * mb
						}
					} else {
						gs.ImageStorageLimit = 0
					}
				},
			)
		},
		func() {
			ui.Show(func() bool {
				return parseGhosttyTracked(app).ImageStorageLimit > 0
			}, func() {
				renderGSFloatStepperRow(app, loc,
					"Image byte cap", "图像字节上限",
					trLoc(loc, "Maximum bytes stored for terminal graphics in MB (image-storage-limit).", "终端图形可占用的最大字节数（MB，image-storage-limit）。"),
					" MB", 16, 2048, 16,
					func(gs domain.GhosttySettings) float32 {
						if gs.ImageStorageLimit < 16*mb {
							return 16
						}
						return float32(math.Round(float64(gs.ImageStorageLimit)/float64(mb)))
					},
					func(gs *domain.GhosttySettings, v float32) {
						n := int(math.Round(float64(v)))
						if n < 16 {
							n = 16
						}
						gs.ImageStorageLimit = int64(n) * mb
					})
			})
		},
	)
}

func shortcutActionLabel(app *state.AppState, loc i18n.Locale, a pluginterm.Action) string {
	var key i18n.Key
	switch a {
	case pluginterm.ActionCopy:
		key = i18n.KeySettingsShortcutCopy
	case pluginterm.ActionPaste:
		key = i18n.KeySettingsShortcutPaste
	case pluginterm.ActionSelectAll:
		key = i18n.KeySettingsShortcutSelectAll
	case pluginterm.ActionClearScreen:
		key = i18n.KeySettingsShortcutClear
	case pluginterm.ActionIncreaseFontSize:
		key = i18n.KeySettingsShortcutZoomIn
	case pluginterm.ActionDecreaseFontSize:
		key = i18n.KeySettingsShortcutZoomOut
	case pluginterm.ActionResetFontSize:
		key = i18n.KeySettingsShortcutZoomReset
	case pluginterm.ActionScrollPageUp:
		key = i18n.KeySettingsShortcutScrollPageUp
	case pluginterm.ActionScrollPageDown:
		key = i18n.KeySettingsShortcutScrollPageDown
	case pluginterm.ActionScrollToTop:
		key = i18n.KeySettingsShortcutScrollTop
	case pluginterm.ActionScrollToBottom:
		key = i18n.KeySettingsShortcutScrollBottom
	default:
		return fmt.Sprintf("Action %d", int(a))
	}
	return tLoc(app, loc, key)
}

func formatKeybind(kb pluginterm.Keybind) string {
	keyPart := keyDisplayName(kb.Key)
	if runtime.GOOS != "darwin" {
		var parts []string
		if kb.Mods&ui.Ctrl != 0 {
			parts = append(parts, "Ctrl")
		}
		if kb.Mods&ui.Alt != 0 {
			parts = append(parts, "Alt")
		}
		if kb.Mods&ui.Shift != 0 {
			parts = append(parts, "Shift")
		}
		if kb.Mods&ui.Super != 0 {
			parts = append(parts, "Super")
		}
		parts = append(parts, keyPart)
		return strings.Join(parts, "+")
	}
	var sb strings.Builder
	if kb.Mods&ui.Ctrl != 0 {
		sb.WriteString("⌃")
	}
	if kb.Mods&ui.Alt != 0 {
		sb.WriteString("⌥")
	}
	if kb.Mods&ui.Shift != 0 {
		sb.WriteString("⇧")
	}
	if kb.Mods&ui.Super != 0 {
		sb.WriteString("⌘")
	}
	sb.WriteString(keyPart)
	return sb.String()
}

func keyDisplayName(k ui.Key) string {
	switch k {
	case ui.KeyEqual:
		return "="
	case ui.KeyMinus:
		return "-"
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeySpace:
		return "Space"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyEscape:
		return "Esc"
	case ui.KeyBackspace:
		return "⌫"
	case ui.KeyDelete:
		return "⌦"
	case ui.KeyInsert:
		return "Ins"
	case ui.KeyPageUp:
		return "PgUp"
	case ui.KeyPageDown:
		return "PgDn"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyLeft:
		return "←"
	case ui.KeyRight:
		return "→"
	case ui.KeyUp:
		return "↑"
	case ui.KeyDown:
		return "↓"
	case ui.Key0:
		return "0"
	}
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	return fmt.Sprintf("Key %d", int(k))
}
