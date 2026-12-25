// Package settings implements Tamigo's Tamio-faithful Settings workspace:
// a 216pt category column (or grouped category list on compact mobile) beside
// divided card groups covering the Apache OpenDAL multi-backend encrypted
// backup & sync hero section, Appearance & Language, SSH & Known Hosts (TOFU),
// MCP Server & Approvals (tamigo-mcp), and About Tamigo.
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
	tabBackup     = "backup"
	tabAppearance = "appearance"
	tabTerminal   = "terminal"
	tabSecurity   = "security"
	tabSSH        = "ssh"
	tabMCP        = "mcp"
	tabAbout      = "about"
)

type settingsCategory struct {
	id       string
	section  string
	icon     theme.IconName
	labelEN  string
	labelZH  string
	keywords string
}

var settingsCategories = []settingsCategory{
	{
		id:       tabBackup,
		section:  "Tamigo",
		icon:     theme.IconCloud,
		labelEN:  "OpenDAL Backup",
		labelZH:  "OpenDAL 加密备份",
		keywords: "backup sync opendal s3 r2 webdav sftp fs icloud oss cos b2 gdrive dropbox onedrive passphrase encrypt legacy v2",
	},
	{
		id:       tabAppearance,
		section:  "Tamigo",
		icon:     theme.IconSettings,
		labelEN:  "Appearance",
		labelZH:  "外观与语言",
		keywords: "appearance theme light dark system frosted glass language english chinese font size terminal ghostty cursor contrast minimum osc52 clipboard copy select option alt auto open confirm monitor interval hidden files biometric lock",
	},
	{
		id:       tabSSH,
		section:  "Tamigo",
		icon:     theme.IconGlobe,
		labelEN:  "SSH & Known Hosts",
		labelZH:  "SSH 与已知主机",
		keywords: "ssh connection timeout tofu known hosts fingerprint host key forget",
	},
	{
		id:       tabMCP,
		section:  "Tamigo",
		icon:     theme.IconSparkles,
		labelEN:  "MCP & Approvals",
		labelZH:  "MCP 与审批",
		keywords: "mcp tamigo-mcp agent claude code codex toml cursor skill install approvals revoke activity log",
	},
	{
		id:       tabAbout,
		section:  "",
		icon:     theme.IconInfo,
		labelEN:  "About",
		labelZH:  "关于",
		keywords: "about app log diagnostic 日志 诊断 tamigo version update release check license mitnc mit opendal ghostty lucide attributions",
	},
}

var (
	settingsRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.MinWidth(0),
		s.MinHeight(0),
		s.Background(s.Palette.Background), s.When(theme.MobileGlass, s.Background(s.Transparent)),
	)
	categoryColStyle = s.Of(
		s.Width(theme.SettingsColumn),
		s.Height(s.Fill),
		s.Shrink(0),
		s.PaddingX(theme.S2),
		s.PaddingTop(theme.S3),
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

// Page renders Tamigo's Tamio-crafted Settings workspace.
func Page(app *state.AppState) ui.Element {
	activeTab := ui.NewSignal(tabBackup)
	searchQuery := ui.NewSignal("")
	mobileDetailOpen := ui.NewSignal(false)
	openedDirectly := ui.NewSignal(false) // by the shell rather than from the list
	backupVM := newBackupSectionState(app)
	mcpRefreshTick := ui.NewSignal(0)

	isCompact := ui.NewMemo(theme.Compact)
	// Desktop combines these phone pages under Appearance.
	ui.Watch(isCompact.Get, func(compact, _ bool) {
		if !compact && (activeTab.Peek() == tabTerminal || activeTab.Peek() == tabSecurity) {
			activeTab.Set(tabAppearance)
		}
	})

	selectCategory := func(id string) {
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
			switch req {
			case tabBackup, tabAppearance, tabSSH, tabMCP, tabAbout:
				searchQuery.Set("")
				selectCategory(req)
				openedDirectly.Set(true)
				app.SettingsTabRequest.Set("")
			}
		}
		if initialReq := app.SettingsTabRequest.Peek(); initialReq != "" {
			applyRequestedTab(initialReq)
		}
		ui.Watch(app.SettingsTabRequest.Get, func(req, _ string) {
			if req != "" {
				applyRequestedTab(req)
			}
		})
	}

	categoryTitle := func(id string, loc i18n.Locale) string {
		categories := settingsCategories
		if id == tabTerminal || id == tabSecurity {
			categories = mobileCategories
		}
		for _, c := range categories {
			if c.id == id {
				return trLoc(loc, c.labelEN, c.labelZH)
			}
		}
		return app.T(i18n.KeyNavSettings)
	}

	categoryCount := func(id string) string {
		switch id {
		case tabBackup:
			if n := len(app.BackupProfiles.Get()); n > 0 {
				return fmt.Sprintf("%d", n)
			}
		case tabSSH:
			if n := len(app.KnownHosts.Get()); n > 0 {
				return fmt.Sprintf("%d", n)
			}
		}
		return ""
	}

	renderCategoryBody := func(tab string, loc i18n.Locale) {
		ui.Column().Style(groupStackStyle).Children(func() {
			switch tab {
			case tabBackup:
				renderBackupSection(app, backupVM, loc)
			case tabAppearance:
				renderAppearanceSection(app, loc)
				if !isCompact.Peek() {
					renderTerminalSection(app, loc)
					renderSecuritySection(app, loc)
				}
			case tabTerminal:
				renderTerminalSection(app, loc)
			case tabSecurity:
				renderSecuritySection(app, loc)
			case tabSSH:
				renderSSHSection(app, loc)
			case tabMCP:
				renderMCPSection(app, mcpRefreshTick, loc)
			case tabAbout:
				renderAboutSection(app, loc)
			}
		})
	}

	return ui.Box().Style(settingsRootStyle).Children(func() {
		ui.DynamicOn(isCompact.Get, func(compact bool) {
			if compact {
				renderCompactSettings(app, activeTab, mobileDetailOpen, openedDirectly, backupVM, searchQuery, selectCategory, categoryTitle, renderCategoryBody)
				return
			}
			renderDesktopSettings(app, activeTab, searchQuery, selectCategory, categoryTitle, categoryCount, renderCategoryBody)
		})
	})
}

func renderDesktopSettings(
	app *state.AppState,
	activeTab *ui.Signal[string],
	searchQuery *ui.Signal[string],
	selectCategory func(string),
	categoryTitle func(string, i18n.Locale) string,
	categoryCount func(string) string,
	renderCategoryBody func(string, i18n.Locale),
) {
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		// Left 216pt category column on plain window background (no card chrome).
		ui.Column().Style(categoryColStyle).Children(func() {
			lastSection := ""
			for i, cat := range settingsCategories {
				c := cat
				if c.section != "" && c.section != lastSection {
					ui.Text(c.section).Style(categorySectionLabelStyle)
					lastSection = c.section
				} else if c.section == "" && i > 0 && lastSection != "" {
					ui.Box().Style(s.Height(theme.S3))
					lastSection = ""
				}
				renderCategoryRow(app, c, activeTab, categoryCount, selectCategory)
			}
		})

		// Right content area via PageScaffold with toolbar SearchField and 26pt dynamic category title.
		ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			theme.PageScaffold(
				"",
				theme.ToolbarSpec{
					Search:       searchQuery,
					SearchPrompt: "Search settings",
				},
				true,
				func() {
					ui.Text(func() string {
						q := strings.TrimSpace(searchQuery.Get())
						if q != "" {
							return tr(app, "Search Results", "搜索结果")
						}
						return categoryTitle(activeTab.Get(), app.Locale.Get())
					}).Style(theme.FPageTitle)
				},
				func() {
					ui.DynamicOn(func() struct {
						tab string
						loc i18n.Locale
						q   string
					} {
						return struct {
							tab string
							loc i18n.Locale
							q   string
						}{
							tab: activeTab.Get(),
							loc: app.Locale.Get(),
							q:   strings.TrimSpace(searchQuery.Get()),
						}
					}, func(cur struct {
						tab string
						loc i18n.Locale
						q   string
					}) {
						if cur.q != "" {
							renderSearchResults(app, cur.q, cur.loc, func(id string) {
								searchQuery.Set("")
								selectCategory(id)
							})
							return
						}
						renderCategoryBody(cur.tab, cur.loc)
					})
				},
			)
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
		s.Background(func() s.Color {
			if isSel() {
				return theme.CCategorySelect
			}
			return s.Transparent
		}),
		s.When(func() bool { return !isSel() }, categoryRowHover),
	).OnClick(func() {
		selectCategory(id)
	}).Children(func() {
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
			return tr(app, cat.labelEN, cat.labelZH)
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
		ui.Text(func() string {
			return categoryCount(id)
		}).Style(
			s.FontSize(theme.FontCaption),
			s.FontWeight(s.Medium),
			theme.FTabular,
			s.TextColor(theme.CAccent),
			s.Shrink(0),
		)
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
		// Each page has one header with one way back: a page below Backup to
		// Backup, a category to this list, and a category opened from
		// elsewhere in the app to where it was opened.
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
		// Grouped category list (Tamio iOS style).
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			tb := theme.ToolbarSpec{
				Search:       searchQuery,
				SearchPrompt: trLoc(loc, "Search settings", "搜索设置"),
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
		trLoc(loc, "Try searching for backup, S3, appearance, SSH, or MCP.", "请尝试搜索备份、S3、外观、SSH 或 MCP。"),
		"",
		nil,
	)
}

func renderSearchResults(app *state.AppState, query string, loc i18n.Locale, onPick func(string)) {
	matched := matchingCategories(settingsCategories, query)
	if len(matched) == 0 {
		emptySettingsSearch(loc)
		return
	}
	theme.Card(func() {
		rows := make([]func(), 0, len(matched))
		for _, c := range matched {
			cat := c
			rows = append(rows, func() {
				theme.FormRow(trLoc(loc, cat.labelEN, cat.labelZH), cat.keywords, func() {
					theme.SmallButton(trLoc(loc, "Open", "打开"), theme.ButtonSecondary, func() {
						onPick(cat.id)
					})
				})
			})
		}
		theme.DividedStack(rows...)
	}, groupCardAttrs...)
}

func renderGroup(title string, trailing func(), rows ...func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(title, trailing)
		theme.Card(func() {
			theme.DividedStack(rows...)
		}, groupCardAttrs...)
	})
}
