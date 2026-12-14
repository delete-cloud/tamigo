// Package settings implements Tamio's cross-platform Settings workspace,
// featuring the Apache OpenDAL multi-backend encrypted backup & sync wizard,
// legacy Tamio v2 iCloud import, appearance & i18n controls, SSH TOFU Known
// Hosts management, MCP server & approvals, and About/License info.
package settings

import (
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	tabBackup     = "backup"
	tabAppearance = "appearance"
	tabSSH        = "ssh"
	tabMCP        = "mcp"
	tabAbout      = "about"
)

var (
	settingsRootStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Gap(theme.SpaceLG),
		s.Padding(theme.SpaceXL),
		s.Background(s.Palette.Background),
	)
	scrollContentStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.SpaceLG),
		s.PaddingBottom(theme.Space2XL),
	)
	fieldColStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(theme.SpaceXS),
	)
	inputStyle = s.Of(
		s.Width(s.Fill),
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceSM),
		s.Radius(theme.RadiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.FontSize(theme.FontBase),
		s.TextColor(s.Palette.Text),
	)
	textAreaStyle = s.Of(
		s.Width(s.Fill),
		s.MinHeight(96),
		s.Padding(theme.SpaceSM),
		s.Radius(theme.RadiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.FontSize(theme.FontSM),
		s.TextColor(s.Palette.Text),
	)
	rowWrapStyle = s.Of(
		s.Width(s.Fill),
		s.Wrap(true),
		s.Gap(theme.SpaceSM),
		s.Align(s.Center),
	)
	rowBetweenStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.SpaceMD),
	)
	rowCenterGapStyle = s.Of(
		s.Align(s.Center),
		s.Gap(theme.SpaceSM),
	)
	codeBlockStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Radius(theme.RadiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.FontSize(theme.FontSM),
		s.TextColor(s.Palette.Text),
	)
)

// Page renders Tamio's multi-section Settings workspace.
func Page(app *state.AppState) ui.Element {
	activeTab := ui.NewSignal(tabBackup)
	backupVM := newBackupSectionState(app)
	mcpRefreshTick := ui.NewSignal(0)

	tabs := []theme.TabItem{
		{ID: tabBackup, LabelFn: func() string { return tr(app, "OpenDAL Backup", "OpenDAL 加密备份") }},
		{ID: tabAppearance, LabelFn: func() string { return tr(app, "Appearance", "外观与语言") }},
		{ID: tabSSH, LabelFn: func() string { return tr(app, "SSH & Known Hosts", "SSH 与已知主机") }},
		{ID: tabMCP, LabelFn: func() string { return tr(app, "MCP & Approvals", "MCP 与审批") }},
		{ID: tabAbout, LabelFn: func() string { return tr(app, "About", "关于") }},
	}

	return ui.Column().Style(settingsRootStyle).Children(func() {
		theme.SectionHeader(
			func() string { return app.T(i18n.KeyNavSettings) },
			func() string {
				return tr(app,
					"Encrypted multi-backend backups, appearance, SSH trust, and MCP agent security.",
					"多后端加密备份、外观语言、SSH 信任管理与 MCP 智能体安全。",
				)
			},
			nil,
		)

		theme.TabStrip(tabs, activeTab, func(id string) {
			if id == tabMCP {
				mcpRefreshTick.Set(mcpRefreshTick.Peek() + 1)
			}
		})

		ui.ScrollView().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
			ui.Column().Style(scrollContentStyle).Children(func() {
				ui.DynamicOn(activeTab.Get, func(tab string) {
					switch tab {
					case tabBackup:
						renderBackupSection(app, backupVM)
					case tabAppearance:
						renderAppearanceSection(app)
					case tabSSH:
						renderSSHSection(app)
					case tabMCP:
						renderMCPSection(app, mcpRefreshTick)
					case tabAbout:
						renderAboutSection(app)
					}
				})
			})
		})
	})
}
