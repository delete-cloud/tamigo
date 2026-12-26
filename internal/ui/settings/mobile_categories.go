package settings

import (
	"fmt"
	"slices"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Split the long Appearance page on phones. Phone destinations keep their
// established labels and touch groupings, separate from the desktop tree.
var mobileCategories = []settingsCategory{
	{id: tabAppearance, icon: theme.IconSettings, labelEN: "Appearance", labelZH: "外观与语言", keywords: "appearance theme light dark system frosted glass liquid glass language english chinese 主题 深色 浅色 外观 语言 液态玻璃 毛玻璃"},
	{id: tabTerminal, icon: theme.IconSquareTerminal, labelEN: "Terminal & Files", labelZH: "终端与文件", keywords: "font size ghostty cursor contrast minimum osc52 clipboard copy select option alt auto open confirm hidden 字号 光标 复制 剪贴板 隐藏 终端"},
	{id: tabSecurity, icon: theme.IconShieldCheck, labelEN: "Monitor & Security", labelZH: "监控与安全", keywords: "monitor security interval biometric app lock fingerprint touch id face id 指纹 应用锁 生物识别 锁定 刷新 监控 安全"},
	{id: tabSSH, icon: theme.IconNetwork, labelEN: "SSH & Known Hosts", labelZH: "SSH 与已知主机", keywords: "ssh connection timeout tofu known hosts fingerprint host key forget 连接 主机 密钥"},
	{id: tabBackup, icon: theme.IconCloud, labelEN: "OpenDAL Backup", labelZH: "OpenDAL 加密备份", keywords: "backup sync opendal s3 r2 webdav sftp fs icloud oss cos b2 gdrive dropbox onedrive passphrase encrypt legacy v2 备份 同步"},
	{id: tabMCP, icon: theme.IconSparkles, labelEN: "MCP & Approvals", labelZH: "MCP 与审批", keywords: "mcp tamigo-mcp agent claude code codex toml cursor skill install approvals revoke activity log 审批 授权"},
	{id: tabAbout, icon: theme.IconInfo, labelEN: "About", labelZH: "关于", keywords: "about app log diagnostic version update license attributions tamigo 关于 日志 诊断 更新 版本"},
}

func renderMobileCategories(app *state.AppState, loc i18n.Locale, query string, selectCategory func(string)) {
	matched := matchingCategories(mobileCategories, query)
	if len(matched) == 0 {
		emptySettingsSearch(loc)
		return
	}
	group := func(en, zh string, ids ...string) {
		var rows []func()
		for _, c := range matched {
			if !slices.Contains(ids, c.id) {
				continue
			}
			rows = append(rows, func() {
				theme.MobileNavRow(theme.MobileRow{
					Icon:     c.icon,
					Title:    func() string { return trLoc(loc, c.labelEN, c.labelZH) },
					Subtitle: func() string { return mobileSummary(app, loc, c.id) },
					OnClick:  func() { selectCategory(c.id) },
				})
			})
		}
		if len(rows) > 0 {
			theme.MobileGroup(trLoc(loc, en, zh), "", rows...)
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(640), s.Gap(theme.S4)).Children(func() {
			group("Preferences", "偏好设置", tabAppearance, tabTerminal, tabSecurity)
			group("Connections & data", "连接与数据", tabSSH, tabBackup)
			group("Application", "应用", tabMCP, tabAbout)
		})
	})
}

func mobileSummary(app *state.AppState, loc i18n.Locale, id string) string {
	switch id {
	case tabAppearance:
		mode := trLoc(loc, "System", "跟随系统")
		switch app.Preferences.Get().Appearance {
		case domain.AppearanceLight:
			mode = trLoc(loc, "Light", "浅色")
		case domain.AppearanceDark:
			mode = trLoc(loc, "Dark", "深色")
		}
		return mode + " · " + trLoc(loc, "English", "简体中文")
	case tabTerminal:
		return fmt.Sprintf(trLoc(loc, "Font size · %d pt", "终端字号 · %d pt"), app.Preferences.Get().TerminalFontSize)
	case tabSecurity:
		if app.BiometricLock.Get() {
			return trLoc(loc, "App lock on", "应用锁已开启")
		}
		return trLoc(loc, "App lock off", "应用锁未开启")
	case tabSSH:
		return fmt.Sprintf(trLoc(loc, "Saved host keys · %d", "已保存的主机密钥 · %d"), len(app.KnownHosts.Get()))
	case tabBackup:
		n := len(app.BackupProfiles.Get())
		if n == 0 {
			return trLoc(loc, "Not configured", "尚未配置")
		}
		return fmt.Sprintf(trLoc(loc, "Backup profiles · %d", "备份配置 · %d"), n)
	case tabMCP:
		return trLoc(loc, "Approvals and activity", "授权记录与活动日志")
	case tabAbout:
		return "Tamigo v" + displayedVersion(app)
	}
	return ""
}

// Page rebuilds these rows when switching between phone and desktop layouts.
func compactSettings() bool { return theme.IsCompactSize(ui.Current().Size().Peek()) }

// Keep wide controls on a dedicated line regardless of translated label width.
func preferenceRow(title, description string, control func()) {
	if !compactSettings() {
		theme.FormRow(title, description, control)
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			ui.Text(title).Style(theme.FBody)
			if description != "" {
				ui.Text(description).Style(theme.FHelp)
			}
		})
		control()
	})
}
