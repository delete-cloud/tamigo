// Package settings implements Tamigo's Settings workspace: Tamio's grouped
// category tree (App, Terminal, and About) with Tamigo's OpenDAL backup and MCP
// approvals categories preserved, plus deterministic live terminal previews.
package settings

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	tabGeneral    = "general"
	tabConnection = "connection"
	tabBackup     = "backup"
	tabMCP        = "mcp"
	tabText       = "text"
	tabColors     = "colors"
	tabCursor     = "cursor"
	tabWindow     = "window"
	tabInput      = "input"
	tabKeyboard   = "keyboard"
	tabAdvanced   = "advanced"
	tabAbout      = "about"

	// Legacy / compact-only destinations kept for deep links and phone grouping.
	tabAppearance = "appearance"
	tabTerminal   = "terminal"
	tabSecurity   = "security"
	tabSSH        = "ssh"
)

const (
	sectionApp      = "app"
	sectionTerminal = "terminal"
)

// normalizeSettingsTab maps legacy OpenSettingsTab IDs onto canonical tree
// categories. Default (empty or unknown) is general.
func normalizeSettingsTab(tab string) string {
	switch strings.TrimSpace(tab) {
	case tabGeneral:
		return tabGeneral
	case tabConnection:
		return tabConnection
	case tabBackup:
		return tabBackup
	case tabMCP:
		return tabMCP
	case tabText, tabTerminal:
		return tabText
	case tabColors:
		return tabColors
	case tabCursor:
		return tabCursor
	case tabWindow:
		return tabWindow
	case tabInput:
		return tabInput
	case tabKeyboard:
		return tabKeyboard
	case tabAdvanced:
		return tabAdvanced
	case tabAbout:
		return tabAbout
	case tabAppearance:
		return tabGeneral
	case tabSecurity, tabSSH:
		return tabConnection
	default:
		return tabGeneral
	}
}

func categoryPreviews(tab string) bool {
	switch tab {
	case tabText, tabColors, tabCursor, tabWindow:
		return true
	}
	return false
}

type settingsCategory struct {
	id       string
	section  string
	icon     theme.IconName
	titleKey i18n.Key
	labelEN  string
	labelZH  string
	keywords string
	previews bool
}

var settingsCategories = []settingsCategory{
	{
		id:       tabGeneral,
		section:  sectionApp,
		icon:     theme.IconSettings,
		titleKey: i18n.KeySettingsCategoryGeneral,
		labelEN:  "General",
		labelZH:  "通用",
		keywords: "general appearance theme light dark system frosted glass liquid glass language english chinese sessions auto open confirm hidden files backup 通用 外观 主题 语言 会话 自动打开 确认 隐藏文件",
	},
	{
		id:       tabConnection,
		section:  sectionApp,
		icon:     theme.IconNetwork,
		titleKey: i18n.KeySettingsCategoryConnection,
		labelEN:  "Connection",
		labelZH:  "连接",
		keywords: "connection ssh timeout tofu known hosts fingerprint host key forget monitor live status refresh interval security lock 连接 超时 主机 密钥 指纹 监控 安全 锁定",
	},
	{
		id:       tabBackup,
		section:  sectionApp,
		icon:     theme.IconCloud,
		titleKey: i18n.KeySettingsCategoryBackup,
		labelEN:  "OpenDAL Backup",
		labelZH:  "OpenDAL 加密备份",
		keywords: "backup sync opendal s3 r2 webdav sftp fs icloud oss cos b2 gdrive dropbox onedrive passphrase encrypt legacy v2 备份 同步 加密",
	},
	{
		id:       tabMCP,
		section:  sectionApp,
		icon:     theme.IconSparkles,
		labelEN:  "MCP & Approvals",
		labelZH:  "MCP 与审批",
		keywords: "mcp tamigo-mcp agent claude code codex toml cursor skill install approvals revoke activity log server 审批 授权 活动 服务",
	},
	{
		id:       tabText,
		section:  sectionTerminal,
		icon:     theme.IconType,
		titleKey: i18n.KeySettingsCategoryText,
		labelEN:  "Text",
		labelZH:  "文本",
		keywords: "text font family typeface size pt opentype feature ligature calt liga cell width height metrics 字体 字号 字宽 行高 连字",
		previews: true,
	},
	{
		id:       tabColors,
		section:  sectionTerminal,
		icon:     theme.IconPalette,
		titleKey: i18n.KeySettingsCategoryColors,
		labelEN:  "Colors",
		labelZH:  "颜色",
		keywords: "colors colour theme palette foreground background selection contrast minimum hex 颜色 主题 色板 前景 背景 对比度 选中",
		previews: true,
	},
	{
		id:       tabCursor,
		section:  sectionTerminal,
		icon:     theme.IconTextCursor,
		titleKey: i18n.KeySettingsCategoryCursor,
		labelEN:  "Cursor",
		labelZH:  "光标",
		keywords: "cursor style block bar underline blink color text 光标 闪烁 块 竖线 下划线",
		previews: true,
	},
	{
		id:       tabWindow,
		section:  sectionTerminal,
		icon:     theme.IconAppWindow,
		titleKey: i18n.KeySettingsCategoryWindow,
		labelEN:  "Window",
		labelZH:  "窗口",
		keywords: "window opacity transparency transparent background padding horizontal vertical extend 窗口 透明度 内边距",
		previews: true,
	},
	{
		id:       tabInput,
		section:  sectionTerminal,
		icon:     theme.IconMousePointer,
		titleKey: i18n.KeySettingsCategoryInput,
		labelEN:  "Mouse & Clipboard",
		labelZH:  "鼠标与剪贴板",
		keywords: "mouse clipboard copy paste select osc52 clipboard-write right click middle click scroll multiplier programs 鼠标 剪贴板 复制 粘贴 右键 中键 滚轮",
	},
	{
		id:       tabKeyboard,
		section:  sectionTerminal,
		icon:     theme.IconKeyboard,
		titleKey: i18n.KeySettingsCategoryKeyboard,
		labelEN:  "Keyboard",
		labelZH:  "键盘",
		keywords: "keyboard shortcuts keybind hotkey option alt meta modifier 键盘 快捷键 修饰键",
	},
	{
		id:       tabAdvanced,
		section:  sectionTerminal,
		icon:     theme.IconSlidersHoriz,
		titleKey: i18n.KeySettingsCategoryAdvanced,
		labelEN:  "Advanced",
		labelZH:  "高级",
		keywords: "advanced memory scrollback history buffer image storage limit graphics 高级 内存 回滚 图像 缓存",
	},
	{
		id:       tabAbout,
		section:  "",
		icon:     theme.IconInfo,
		titleKey: i18n.KeySettingsCategoryAbout,
		labelEN:  "About",
		labelZH:  "关于",
		keywords: "about app log diagnostic 日志 诊断 tamigo version update release check license mit opendal ghostty lucide attributions 更新 版本 关于",
	},
}

func categoryLabel(app *state.AppState, loc i18n.Locale, c settingsCategory) string {
	if c.titleKey != "" {
		return tLoc(app, loc, c.titleKey)
	}
	return trLoc(loc, c.labelEN, c.labelZH)
}

var (
	settingsRootStyle = s.Of(theme.SurfaceMotion,
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Background(s.Palette.Background), s.When(theme.MobileGlass, s.Background(s.Transparent)),
	)
	categoryColStyle = s.Of(
		s.Width(theme.SettingsColumn),
		s.Shrink(0),
		s.PaddingX(theme.S2),
		s.PaddingTop(theme.S2),
		s.PaddingBottom(theme.S6),
		s.Gap(2),
	)
	categorySectionLabelStyle = s.Of(
		s.FontSize(theme.FontCaption),
		s.FontWeight(s.Medium),
		s.TextColor(s.Palette.TextMuted),
		s.PaddingX(theme.S3),
		s.PaddingTop(theme.S4),
		s.PaddingBottom(theme.S1),
	)
	categoryRowHover = s.Hover(s.Background(theme.CFill6))
	groupStackStyle  = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.S6),
	)
	groupCardAttrs = []s.Attr{
		s.PaddingX(theme.S4),
		s.PaddingY(0),
		s.Gap(0),
	}
	textAreaStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(88),
		s.Padding(theme.S2),
		s.Radius(theme.RadiusLG),
		s.Background(theme.CFill6),
		s.BorderWidth(0.5),
		s.BorderColor(theme.CFill8),
		s.FontSize(theme.FontCode),
		s.Font("monospace"),
		s.TextColor(s.Palette.Text),
		s.PlaceholderColor(s.Palette.TextMuted),
	)
	sunkenCodeBoxStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.S3),
		s.Radius(theme.RadiusBox),
		s.Background(theme.CSurfaceSunken),
	)
	rowWrapStyle = s.Of(
		s.Width(s.Fill),
		s.Wrap(true),
		s.Gap(theme.S2),
		s.Align(s.Center),
	)
	rowCenterGapStyle = s.Of(
		s.Align(s.Center),
		s.Gap(theme.S2),
	)
)

// Page renders Tamigo's Settings workspace.
func Page(app *state.AppState) ui.Element {
	activeTab := ui.NewSignal(tabGeneral)
	searchQuery := ui.NewSignal("")
	mobileDetailOpen := ui.NewSignal(false)
	openedDirectly := ui.NewSignal(false) // by the shell rather than from the list
	backupVM := newBackupSectionState(app)
	mcpRefreshTick := ui.NewSignal(0)

	isCompact := ui.NewMemo(theme.Compact)
	// Compact-only phone destinations land on their canonical desktop category
	// when the window widens.
	ui.Watch(isCompact.Get, func(compact, _ bool) {
		if !compact {
			switch activeTab.Peek() {
			case tabAppearance, tabSecurity:
				activeTab.Set(tabGeneral)
			case tabTerminal:
				activeTab.Set(tabText)
			case tabSSH:
				activeTab.Set(tabConnection)
			}
		}
	})

	selectCategory := func(id string) {
		searchQuery.Set("")
		activeTab.Set(id)
		openedDirectly.Set(false)
		backupVM.mobilePage.Set(backupPageOverview)
		if id == tabMCP {
			mcpRefreshTick.Set(mcpRefreshTick.Peek() + 1)
		}
		if isCompact.Peek() {
			mobileDetailOpen.Set(true)
		}
	}

	if app != nil {
		applyRequestedTab := func(req string) {
			req = strings.TrimSpace(req)
			if req == "" {
				return
			}
			norm := normalizeSettingsTab(req)
			searchQuery.Set("")
			activeTab.Set(norm)
			openedDirectly.Set(true)
			backupVM.mobilePage.Set(backupPageOverview)
			if norm == tabMCP {
				mcpRefreshTick.Set(mcpRefreshTick.Peek() + 1)
			}
			if isCompact.Peek() {
				mobileDetailOpen.Set(true)
			}
			app.SettingsTabRequest.Set("")
		}
		if initialReq := app.SettingsTabRequest.Peek(); initialReq != "" {
			applyRequestedTab(initialReq)
		}
		ui.Watch(app.SettingsTabRequest.Get, func(req, _ string) {
			if strings.TrimSpace(req) != "" {
				applyRequestedTab(req)
			}
		})
		// Leaving the Settings route clears search (Tamio pageDidBecomeInactive).
		ui.Watch(app.ActiveRoute.Get, func(route, _ state.Route) {
			if route != state.RouteSettings {
				searchQuery.Set("")
			}
		})
	}

	categoryTitle := func(id string, loc i18n.Locale) string {
		lookup := func(list []settingsCategory) (string, bool) {
			for _, c := range list {
				if c.id == id {
					return categoryLabel(app, loc, c), true
				}
			}
			return "", false
		}
		if isCompact.Peek() {
			if t, ok := lookup(mobileCategories); ok {
				return t
			}
			if t, ok := lookup(settingsCategories); ok {
				return t
			}
		} else {
			if t, ok := lookup(settingsCategories); ok {
				return t
			}
			if t, ok := lookup(mobileCategories); ok {
				return t
			}
		}
		return tLoc(app, loc, i18n.KeyNavSettings)
	}

	categoryCount := func(id string) string {
		switch id {
		case tabBackup:
			if n := len(app.BackupProfiles.Get()); n > 0 {
				return fmt.Sprintf("%d", n)
			}
		case tabConnection, tabSSH:
			if n := len(app.KnownHosts.Get()); n > 0 {
				return fmt.Sprintf("%d", n)
			}
		}
		return ""
	}

	openBackup := func() {
		searchQuery.Set("")
		selectCategory(tabBackup)
	}

	renderCategoryBody := func(tab string, loc i18n.Locale) {
		ui.Column().Style(groupStackStyle).Children(func() {
			switch tab {
			case tabGeneral:
				renderGeneralCategory(app, loc, openBackup)
			case tabConnection:
				renderSSHSection(app, loc)
				renderSecuritySection(app, loc)
			case tabBackup:
				renderBackupSection(app, backupVM, loc)
			case tabMCP:
				renderMCPSection(app, mcpRefreshTick, loc)
			case tabText:
				renderTextCategory(app, loc)
			case tabColors:
				renderColorsCategory(app, loc)
			case tabCursor:
				renderCursorCategory(app, loc)
			case tabWindow:
				renderWindowCategory(app, loc)
			case tabInput:
				renderInputCategory(app, loc)
			case tabKeyboard:
				renderKeyboardCategory(app, loc)
			case tabAdvanced:
				renderAdvancedCategory(app, loc)
			case tabAbout:
				renderAboutSection(app, loc)
			case tabAppearance:
				renderAppearanceSection(app, loc)
			case tabTerminal:
				renderTerminalSection(app, loc)
			case tabSecurity:
				renderSecuritySection(app, loc)
			case tabSSH:
				renderSSHSection(app, loc)
			default:
				renderGeneralCategory(app, loc, openBackup)
			}
		})
	}

	rootEl := ui.Box().Style(settingsRootStyle, theme.DetailMotion(func() int {
		if !isCompact.Get() {
			return -1
		}
		if !mobileDetailOpen.Get() {
			return 0
		}
		if activeTab.Get() == tabBackup {
			switch backupVM.currentPage() {
			case backupPageWizard:
				return 3
			case backupPageOverview:
			default:
				return 2
			}
		}
		return 1
	}))
	rootSize := rootEl.Size()
	rootEl.Children(func() {
		ui.DynamicOn(isCompact.Get, func(compact bool) {
			if compact {
				renderCompactSettings(app, activeTab, mobileDetailOpen, openedDirectly, backupVM, searchQuery, selectCategory, categoryTitle, renderCategoryBody)
				return
			}
			renderDesktopSettings(app, rootSize, activeTab, searchQuery, selectCategory, categoryTitle, categoryCount, renderCategoryBody)
		})
	})
	return rootEl
}

func renderDesktopSettings(
	app *state.AppState,
	rootSize ui.Reader[ui.Size],
	activeTab *ui.Signal[string],
	searchQuery *ui.Signal[string],
	selectCategory func(string),
	categoryTitle func(string, i18n.Locale) string,
	categoryCount func(string) string,
	renderCategoryBody func(string, i18n.Locale),
) {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		// Left 216pt category tree beside the detail toolbar; the top band matches
		// the 52pt toolbar height and stays window-draggable.
		ui.Column().Style(s.Width(theme.SettingsColumn), s.Height(s.Fill), s.Shrink(0)).Children(func() {
			ui.Row().DragWindow().Style(
				s.Width(s.Fill),
				s.Height(theme.ToolbarBand),
				s.Shrink(0),
				s.PaddingX(theme.S4),
				s.Align(s.Center),
			).Children(func() {
				ui.Text(func() string { return app.T(i18n.KeyNavSettings) }).Style(
					s.FontSize(theme.FontBody),
					s.FontWeight(s.Medium),
					s.TextColor(s.Palette.TextMuted),
				)
			})
			ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(categoryColStyle).Children(func() {
					lastSection := ""
					for i, cat := range settingsCategories {
						c := cat
						if c.section != "" && c.section != lastSection {
							headerKey := i18n.KeySettingsSectionApp
							if c.section == sectionTerminal {
								headerKey = i18n.KeySettingsSectionTerminal
							}
							ui.Text(func() string { return tLoc(app, app.Locale.Get(), headerKey) }).Style(categorySectionLabelStyle)
							lastSection = c.section
						} else if c.section == "" && i > 0 {
							ui.Box().Style(s.Height(theme.S3))
							lastSection = ""
						}
						renderCategoryRow(app, c, activeTab, categoryCount, func(id string) {
							selectCategory(id)
						})
					}
				})
			})
		})

		// Right detail area: toolbar with SearchField over a non-scrolling row of
		// detail ScrollView + sibling fixed 320pt preview (Tamio previewContainer).
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
				theme.PageScaffold(
					"",
					theme.ToolbarSpec{
						Search:       searchQuery,
						SearchPrompt: tLoc(app, loc, i18n.KeySettingsSearchPrompt),
					},
					false,
					nil,
					func() {
						ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
							theme.DesktopPageTitle(func() string {
								q := strings.TrimSpace(searchQuery.Get())
								l := app.Locale.Get()
								if q != "" {
									return tLoc(app, l, i18n.KeySettingsSearchResults)
								}
								return categoryTitle(activeTab.Get(), l)
							})
							ui.Row().Style(
								s.Width(s.Fill),
								s.Grow(1),
								s.MinHeight(0),
								s.Gap(theme.S5),
								s.PaddingTop(theme.S4),
							).Children(func() {
								// Categories share the viewport, but not its scroll position.
								detail := ui.ScrollView()
								ui.Watch(activeTab.Get, func(_, _ string) { detail.ScrollTo(0, 0) })

								// Put the overlay scrollbar and its hit area in the existing
								// gap beside the preview or the page's trailing inset.
								detail.Style(
									s.Grow(1), s.MinWidth(0), s.Height(s.Fill),
									s.MarginRight(-theme.S4), s.PaddingRight(theme.S4),
									theme.RevealMotion(activeTab.Get),
								).Children(func() {
									type bodyKey struct {
										tab string
										loc i18n.Locale
										q   string
									}
									ui.DynamicOn(func() bodyKey {
										return bodyKey{
											tab: activeTab.Get(),
											loc: app.Locale.Get(),
											q:   strings.TrimSpace(searchQuery.Get()),
										}
									}, func(cur bodyKey) {
										if cur.q != "" {
											renderDesktopSearchState(app, searchQuery, cur.q, cur.loc, cur.tab, func(id string) {
												selectCategory(id)
											}, renderCategoryBody)
											return
										}
										renderCategoryBody(cur.tab, cur.loc)
									})
								})
								ui.Show(func() bool {
									// Tamio AppKit updatePreviewVisibility checks view.bounds.width
									// (the settings root beside the host shell sidebar, >= 980).
									return categoryPreviews(activeTab.Get()) &&
										strings.TrimSpace(searchQuery.Get()) == "" &&
										rootSize.Get().Width >= 980 &&
										!theme.Compact()
								}, func() {
									renderTerminalPreview(app)
								})
							})
						})
					},
				)
			})
		})
	})
}

func renderCategoryRow(
	app *state.AppState,
	cat settingsCategory,
	activeTab *ui.Signal[string],
	categoryCount func(string) string,
	selectCategory func(string),
) {
	id := cat.id
	isSel := func() bool { return activeTab.Get() == id }

	ui.ButtonBase().Style(
		s.Width(s.Fill),
		s.Height(30),
		s.PaddingX(theme.S3),
		s.Radius(theme.RadiusPill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Gap(theme.S2),
		s.Cursor(s.CursorPointer),
		theme.SelectionMotion,
		s.Background(s.Transparent),
		s.When(func() bool { return !isSel() }, categoryRowHover),
	).OnClick(func() {
		selectCategory(id)
	}).Children(func() {
		theme.Indicator(activeTab, isSel, theme.CCategorySelect, theme.RadiusPill)
		ui.Box().Style(s.Width(18), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.DynamicOn(isSel, func(sel bool) {
				col := s.Palette.TextMuted
				if sel {
					col = theme.CAccent
				}
				theme.Icon(cat.icon, 13, col)
			})
		})
		ui.Text(func() string {
			return categoryLabel(app, app.Locale.Get(), cat)
		}).Style(
			s.FontSize(theme.FontBody),
			s.FontWeight(func() s.Weight {
				if isSel() {
					return s.Medium
				}
				return s.Regular
			}),
			s.TextColor(s.Palette.Text),
			s.Grow(1),
			s.MinWidth(0),
			s.SingleLine(true),
		)
		if id == tabBackup || id == tabConnection || id == tabSSH {
			ui.Text(func() string {
				return categoryCount(id)
			}).Style(
				s.FontSize(theme.FontCaption),
				s.FontWeight(s.Medium),
				theme.FTabular,
				s.TextColor(theme.CAccent),
				s.Shrink(0),
			)
		}
	})
}

func renderCompactSettings(
	app *state.AppState,
	activeTab *ui.Signal[string],
	mobileDetailOpen, openedDirectly *ui.Signal[bool],
	backupVM *backupSectionState,
	searchQuery *ui.Signal[string],
	selectCategory func(string),
	categoryTitle func(string, i18n.Locale) string,
	renderCategoryBody func(string, i18n.Locale),
) {
	type detail struct {
		tab, sub string
		loc      i18n.Locale
		direct   bool
	}
	title := func() string { return app.T(i18n.KeyNavSettings) }

	ui.Show(mobileDetailOpen, func() {
		ui.DynamicOn(func() detail {
			d := detail{tab: activeTab.Get(), loc: app.Locale.Get(), direct: openedDirectly.Get()}
			if d.tab == tabBackup {
				d.sub = backupVM.currentPage()
			}
			return d
		}, func(cur detail) {
			body := func() { renderCategoryBody(cur.tab, cur.loc) }
			tb := theme.ToolbarSpec{Compact: &theme.CompactBar{
				Title: func() string { return categoryTitle(cur.tab, cur.loc) },
			}}
			if !cur.direct {
				tb.Compact.Back = &theme.BackNav{Label: title, Go: func() { mobileDetailOpen.Set(false) }}
			}
			if cur.tab == tabBackup {
				body = func() {
					ui.Column().Style(groupStackStyle, s.Gap(theme.S5)).Children(func() {
						renderMobileBackupPage(app, backupVM, cur.sub, cur.loc)
					})
				}
				if cur.sub != backupPageOverview {
					tb = backupToolbar(app, backupVM, cur.sub, cur.loc)
				}
			}
			theme.PageScaffold("", tb, true, nil, body)
		})
	}, func() {
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Search:       searchQuery,
				SearchPrompt: tLoc(app, loc, i18n.KeySettingsSearchPrompt),
				Compact:      &theme.CompactBar{Title: title},
			}
			theme.PageScaffold("", tb, true, nil, func() {
				ui.DynamicOn(func() string { return strings.TrimSpace(searchQuery.Get()) }, func(q string) {
					renderMobileCategories(app, loc, q, selectCategory)
				})
			})
		})
	})
}

func matchingCategories(categories []settingsCategory, query string) []settingsCategory {
	lower := strings.ToLower(query)
	var matched []settingsCategory
	for _, c := range categories {
		if strings.Contains(strings.ToLower(c.labelEN+" "+c.labelZH+" "+c.keywords), lower) {
			matched = append(matched, c)
		}
	}
	return matched
}

func emptySettingsSearch(loc i18n.Locale) {
	theme.EmptyStateIcon(
		theme.IconSearch,
		trLoc(loc, "No matching settings", "未找到匹配的设置项"),
		trLoc(loc, "Try searching for backup, SSH, font, color, cursor, or MCP.", "请尝试搜索备份、SSH、字体、颜色、光标或 MCP。"),
		"",
		nil,
	)
}

// renderDesktopSearchState filters categories while keeping the current
// category body and Software Updates card visible (v0.1.16 search regression).
func renderDesktopSearchState(
	app *state.AppState,
	searchQuery *ui.Signal[string],
	query string,
	loc i18n.Locale,
	curTab string,
	onOpenCategory func(string),
	renderCategoryBody func(string, i18n.Locale),
) {
	matched := matchingCategories(settingsCategories, query)
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S5)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
			theme.SectionTitle(trLoc(loc, "Matching categories", "匹配的分类"), func() {
				theme.SmallButton(tLoc(app, loc, i18n.KeySettingsActionClearSearch), theme.ButtonGhost, func() {
					searchQuery.Set("")
				})
			})
			if len(matched) == 0 {
				theme.Card(func() {
					theme.FormRow(
						tLoc(app, loc, i18n.KeySettingsSearchEmptyTitle),
						tLoc(app, loc, i18n.KeySettingsSearchEmptyHint),
						nil,
					)
				}, groupCardAttrs...)
			} else {
				theme.Card(func() {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.S2), s.Padding(theme.S3)).Children(func() {
						for _, m := range matched {
							cat := m
							theme.SmallButton(categoryLabel(app, loc, cat), theme.ButtonSecondary, func() {
								onOpenCategory(cat.id)
							})
						}
					})
				}, groupCardAttrs...)
			}
		})
		if curTab == tabAbout {
			renderCategoryBody(tabAbout, loc)
			return
		}
		renderSoftwareUpdatesGroup(app, loc)
		renderCategoryBody(curTab, loc)
	})
}

func renderGroup(title string, trailing func(), rows ...func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(title, trailing)
		theme.Card(func() {
			theme.DividedStack(rows...)
		}, groupCardAttrs...)
	})
}
