package settings

import (
	"fmt"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/opendalnative"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func renderAppearanceSection(app *state.AppState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "Appearance & Language", "外观与语言") },
			func() string { return tr(app, "Theme, visual glass effects, typography, and live UI language.", "主题配色、毛玻璃效果、终端字号与实时界面语言。") },
			nil,
		)

		// Appearance Mode
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string { return tr(app, "Theme Mode", "主题模式") }).Style(theme.BodyStyle)
			ui.Row().Style(rowCenterGapStyle).Children(func() {
				modes := []struct {
					mode domain.AppearanceMode
					en   string
					zh   string
				}{
					{domain.AppearanceSystem, "System", "跟随系统"},
					{domain.AppearanceLight, "Light", "浅色"},
					{domain.AppearanceDark, "Dark", "深色"},
				}
				for _, item := range modes {
					it := item
					ui.Button(func() string { return tr(app, it.en, it.zh) }).Style(
						s.PaddingX(theme.SpaceMD),
						s.PaddingY(theme.SpaceXS),
						s.Radius(theme.RadiusMD),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if app.Preferences.Get().Appearance == it.mode {
								return s.Palette.Accent
							}
							return s.Palette.Border
						}),
						s.Background(func() s.Color {
							if app.Preferences.Get().Appearance == it.mode {
								return s.Palette.Selection
							}
							return s.Palette.Background
						}),
						s.TextColor(s.Palette.Text),
					).OnClick(func() {
						if err := app.UpdatePreferences(func(p *domain.Preferences) {
							p.Appearance = it.mode
						}); err != nil {
							app.ShowToast(err.Error(), theme.ToneDanger)
						}
					})
				}
			})
		})

		// Language switcher
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string { return tr(app, "Language", "界面语言") }).Style(theme.BodyStyle)
			ui.Row().Style(rowCenterGapStyle).Children(func() {
				for _, loc := range []struct {
					val   i18n.Locale
					label string
				}{
					{i18n.LocaleEN, "English"},
					{i18n.LocaleZHCN, "简体中文"},
				} {
					l := loc
					ui.Button(l.label).Style(
						s.PaddingX(theme.SpaceMD),
						s.PaddingY(theme.SpaceXS),
						s.Radius(theme.RadiusMD),
						s.BorderWidth(1),
						s.BorderColor(func() s.Color {
							if app.Locale.Get() == l.val {
								return s.Palette.Accent
							}
							return s.Palette.Border
						}),
						s.Background(func() s.Color {
							if app.Locale.Get() == l.val {
								return s.Palette.Selection
							}
							return s.Palette.Background
						}),
						s.TextColor(s.Palette.Text),
					).OnClick(func() {
						if err := app.SetLocale(l.val); err != nil {
							app.ShowToast(err.Error(), theme.ToneDanger)
						}
					})
				}
			})
		})

		ui.Box().Style(theme.DividerStyle)

		renderPrefBoolRow(app, "Frosted Glass Effect", "毛玻璃窗口效果",
			func(p domain.Preferences) bool { return p.FrostedGlass },
			func(p *domain.Preferences, v bool) { p.FrostedGlass = v })

		renderPrefBoolRow(app, "Show Hidden Files in SFTP", "SFTP 显示隐藏文件",
			func(p domain.Preferences) bool { return p.ShowHiddenFiles },
			func(p *domain.Preferences, v bool) { p.ShowHiddenFiles = v })

		renderPrefBoolRow(app, "Live Server Monitor", "开启实时服务器监控",
			func(p domain.Preferences) bool { return p.LiveMonitorEnabled },
			func(p *domain.Preferences, v bool) { p.LiveMonitorEnabled = v })

		// Terminal font size stepper
		renderPrefIntStepperRow(app, "Terminal Font Size", "终端字号", "pt", 8, 48, 1,
			func(p domain.Preferences) int { return p.TerminalFontSize },
			func(p *domain.Preferences, v int) { p.TerminalFontSize = v })

		// Monitor interval stepper
		renderPrefIntStepperRow(app, "Monitor Poll Interval", "监控采样间隔", "s", 1, 60, 1,
			func(p domain.Preferences) int { return p.MonitorIntervalSeconds },
			func(p *domain.Preferences, v int) { p.MonitorIntervalSeconds = v })

		// App / Biometric Lock row
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text(func() string { return tr(app, "App & Biometric Lock", "应用与生物识别锁定") }).Style(theme.BodyStyle)
				ui.Text(func() string {
					return tr(app, "Require FaceID / TouchID / BiometricPrompt to unlock vault.", "需要 FaceID / TouchID / 生物识别解锁保险库。")
				}).Style(theme.MutedStyle)
			})
			theme.Button(func() string {
				if app.Locked.Get() {
					return tr(app, "Unlock App", "解锁应用")
				}
				return tr(app, "Lock Now", "立即锁定")
			}, theme.ButtonSecondary, func() {
				app.SetLocked(!app.Locked.Peek())
			})
		})
	})
}

func renderPrefBoolRow(
	app *state.AppState,
	labelEN, labelZH string,
	get func(domain.Preferences) bool,
	set func(*domain.Preferences, bool),
) {
	ui.Row().Style(rowBetweenStyle).Children(func() {
		ui.Text(func() string { return tr(app, labelEN, labelZH) }).Style(theme.BodyStyle)
		theme.Button(func() string {
			if get(app.Preferences.Get()) {
				return tr(app, "Enabled", "已开启")
			}
			return tr(app, "Disabled", "已关闭")
		}, theme.ButtonSecondary, func() {
			next := !get(app.Preferences.Peek())
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				set(p, next)
			}); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		})
	})
}

func renderPrefIntStepperRow(
	app *state.AppState,
	labelEN, labelZH, unit string,
	minVal, maxVal, step int,
	get func(domain.Preferences) int,
	set func(*domain.Preferences, int),
) {
	ui.Row().Style(rowBetweenStyle).Children(func() {
		ui.Text(func() string { return tr(app, labelEN, labelZH) }).Style(theme.BodyStyle)
		ui.Row().Style(rowCenterGapStyle).Children(func() {
			theme.Button("-", theme.ButtonSecondary, func() {
				cur := get(app.Preferences.Peek())
				if cur-step < minVal {
					return
				}
				_ = app.UpdatePreferences(func(p *domain.Preferences) { set(p, cur-step) })
			})
			ui.Text(func() string {
				return fmt.Sprintf("%d %s", get(app.Preferences.Get()), unit)
			}).Style(theme.MonoStyle)
			theme.Button("+", theme.ButtonSecondary, func() {
				cur := get(app.Preferences.Peek())
				if cur+step > maxVal {
					return
				}
				_ = app.UpdatePreferences(func(p *domain.Preferences) { set(p, cur+step) })
			})
		})
	})
}

func renderSSHSection(app *state.AppState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "SSH Connection Defaults", "SSH 连接默认设置") },
			func() string { return tr(app, "Strict TOFU host-key verification is always enforced.", "始终强制启用严格 TOFU 主机密钥校验。") },
			nil,
		)
		renderPrefIntStepperRow(app, "SSH Connect Timeout", "SSH 连接超时", "s", 1, 300, 5,
			func(p domain.Preferences) int { return p.SSHTimeoutSeconds },
			func(p *domain.Preferences, v int) { p.SSHTimeoutSeconds = v })
	})

	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "Known Hosts (TOFU)", "已知主机 (TOFU)") },
			func() string {
				return tr(app,
					"Verified SSH host keys. Changed keys are refused until explicitly forgotten here.",
					"已验证的 SSH 主机密钥。若远程密钥发生变化将拒绝连接，需在此手动移除后重新信任。",
				)
			},
			nil,
		)

		ui.Show(func() bool { return len(app.KnownHosts.Get()) == 0 }, func() {
			theme.EmptyState(
				func() string { return tr(app, "No known hosts yet", "暂无已知主机") },
				func() string { return tr(app, "Trusted SSH host keys appear here after connecting to a server.", "连接服务器并信任其指纹后将显示在此处。") },
				nil,
			)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.For(app.KnownHosts.Get, func(kh domain.KnownHost) uuid.UUID { return kh.ID }, func(kh domain.KnownHost) {
					host := kh
					renderKnownHostRow(app, host)
				})
			})
		})
	})
}

func renderKnownHostRow(app *state.AppState, host domain.KnownHost) {
	hk, hkErr := host.ParseHostKey()
	ui.Row().Style(
		s.Width(s.Fill),
		s.Padding(theme.SpaceMD),
		s.Radius(theme.RadiusMD),
		s.Background(s.Palette.Background),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.SpaceMD),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(theme.SpaceXS)).Children(func() {
			ui.Row().Style(rowWrapStyle).Children(func() {
				ui.Text(host.Name).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				if hkErr == nil && hk.Type != "" {
					theme.Badge(hk.Type, theme.ToneNeutral)
				}
			})
			if hkErr == nil {
				if fp := hk.Fingerprint(); fp != "" {
					ui.Text(fp).Style(theme.MonoStyle)
				}
			}
		})

		theme.Button(func() string { return tr(app, "Forget", "移除信任") }, theme.ButtonDanger, func() {
			if err := app.ForgetKnownHostByID(host.ID); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
				return
			}
			app.ShowToast(trNow(app, "Known host removed", "已移除主机信任"), theme.ToneNeutral)
		})
	})
}

func renderMCPSection(app *state.AppState, refreshTick *ui.Signal[int]) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return app.T(i18n.KeyMCPTitle) },
			func() string {
				return tr(app,
					"Expose 23 write-only-secret SSH fleet tools to Claude Desktop, Cursor, or any MCP client over local IPC.",
					"通过本地安全 IPC 向 Claude Desktop、Cursor 等 MCP 客户端暴露 23 个密钥只写隔离的运维工具。",
				)
			},
			func() {
				theme.Badge(func() string {
					_ = refreshTick.Get()
					st := app.MCPStatus()
					if !st.Supported {
						return tr(app, "Desktop Only", "仅桌面端支持")
					}
					if st.Running {
						return tr(app, "Running", "运行中")
					}
					return tr(app, "Stopped", "已停止")
				}, theme.ToneAccent)
			},
		)

		ui.DynamicOn(refreshTick.Get, func(_ int) {
			st := app.MCPStatus()
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				if !st.Supported {
					ui.Text(func() string {
						return tr(app,
							"Local MCP server is disabled on mobile (iOS/Android). Use Tamio on macOS, Linux, or Windows to serve MCP clients.",
							"移动端（iOS/Android）不启用本地 MCP 服务，请在 macOS / Linux / Windows 桌面端使用。",
						)
					}).Style(theme.MutedStyle)
					return
				}

				ep := st.Endpoint
				if ep == "" {
					ep = "(not started)"
				}
				theme.KeyValueRow(func() string { return tr(app, "Endpoint", "本地端点") }, ep)

				if st.Error != "" {
					ui.Text(st.Error).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
				}

				ui.Row().Style(rowWrapStyle).Children(func() {
					if st.Running {
						theme.Button(func() string { return tr(app, "Stop MCP Server", "停止 MCP 服务") }, theme.ButtonDanger, func() {
							_ = app.StopMCPServer()
							refreshTick.Set(refreshTick.Peek() + 1)
						})
					} else {
						theme.Button(func() string { return tr(app, "Start MCP Server", "启动 MCP 服务") }, theme.ButtonPrimary, func() {
							if err := app.StartMCPServer(); err != nil {
								app.ShowToast(err.Error(), theme.ToneDanger)
							}
							refreshTick.Set(refreshTick.Peek() + 1)
						})
					}
					cfgJSON := MCPClientConfigJSON(st.Endpoint)
					theme.Button(func() string { return tr(app, "Copy Client Config JSON", "复制客户端配置 JSON") }, theme.ButtonSecondary, func() {
						mygo.Clipboard.WriteText(cfgJSON)
						app.ShowToast(trNow(app, "MCP config copied", "MCP 配置已复制"), theme.ToneOK)
					})
				})

				ui.Box().Style(codeBlockStyle).Children(func() {
					ui.Text(MCPClientConfigJSON(st.Endpoint)).Style(theme.MonoStyle)
				})
			})
		})
	})

	// Persisted MCP Approvals
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "Agent Approvals", "智能体审批规则") },
			func() string { return tr(app, "Active always-allow or temporary tool approvals granted to MCP clients.", "已授予 MCP 客户端的长期或临时工具执行权限。") },
			nil,
		)

		ui.DynamicOn(refreshTick.Get, func(_ int) {
			approvals := app.MCPApprovals()
			if len(approvals) == 0 {
				theme.EmptyState(
					func() string { return tr(app, "No active approvals", "暂无已授权规则") },
					func() string { return tr(app, "Tool requests prompt for interactive approval (Once, 1 Hour, or Always).", "工具调用将弹出交互审批（单次 / 1 小时 / 始终允许）。") },
					nil,
				)
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				for _, ap := range approvals {
					approval := ap
					ui.Row().Style(rowBetweenStyle).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Row().Style(rowWrapStyle).Children(func() {
								ui.Text(approval.Client).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
								theme.Badge(string(approval.Scope), theme.ToneAccent)
							})
							grantedStr := approval.GrantedAt.Local().Format(time.RFC3339)
							ui.Text(func() string { return tr(app, "Granted: ", "授权时间：") + grantedStr }).Style(theme.MutedStyle)
						})
						theme.Button(func() string { return tr(app, "Revoke", "撤销") }, theme.ButtonDanger, func() {
							revokeKey := approval.ID.String()
							if approval.ID == uuid.Nil {
								revokeKey = approval.Client
							}
							if err := app.RevokeMCPApproval(revokeKey); err != nil {
								app.ShowToast(err.Error(), theme.ToneDanger)
								return
							}
							refreshTick.Set(refreshTick.Peek() + 1)
							app.ShowToast(trNow(app, "Approval revoked", "已撤销审批规则"), theme.ToneNeutral)
						})
					})
				}
			})
		})
	})

	// Recent Agent Activity
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "Recent Agent Activity", "近期智能体活动") },
			func() string { return tr(app, "Cross-device audit trail of MCP tool invocations (secrets redacted).", "跨设备同步的 MCP 工具调用审计日志（已脱敏）。") },
			func() {
				theme.Button(func() string { return tr(app, "Clear Activity", "清空日志") }, theme.ButtonGhost, func() {
					if err := app.ClearActivity(); err != nil {
						app.ShowToast(err.Error(), theme.ToneDanger)
						return
					}
					app.ShowToast(trNow(app, "Activity cleared", "活动日志已清空"), theme.ToneNeutral)
				})
			},
		)

		ui.Show(func() bool { return len(app.Activities.Get()) == 0 }, func() {
			ui.Text(func() string { return tr(app, "No recorded agent activity.", "暂无智能体活动记录。") }).Style(theme.MutedStyle)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.For(app.Activities.Get, func(a domain.AgentActivity) uuid.UUID { return a.ID }, func(a domain.AgentActivity) {
					act := a
					ui.Row().Style(rowBetweenStyle).Children(func() {
						ui.Column().Style(s.Grow(1), s.Gap(2)).Children(func() {
							ui.Text(act.Summary).Style(theme.BodyStyle, s.FontWeight(s.Medium))
							if strings.TrimSpace(act.Detail) != "" {
								ui.Text(act.Detail).Style(theme.MutedStyle)
							}
						})
						theme.Badge(act.Outcome, theme.ToneNeutral)
					})
				})
			})
		})
	})
}

func renderAboutSection(app *state.AppState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "About Tamio Go", "关于 Tamio Go") },
			func() string { return tr(app, "Cross-platform SSH & AI-Agent Fleet Workspace with Apache OpenDAL E2EE Backup.", "跨平台 SSH 与 AI 智能体集群运维工作台，内置 Apache OpenDAL 端到端加密备份。") },
			func() {
				theme.Badge("v0.1.0", theme.ToneAccent)
			},
		)

		theme.KeyValueRow(func() string { return tr(app, "License", "开源协议") }, "MIT License")
		theme.KeyValueRow(func() string { return tr(app, "OpenDAL Native Runtime", "OpenDAL 原生运行时") }, func() string {
			if opendalnative.Available() {
				return tr(app, "Available (libtamio_opendal)", "可用 (libtamio_opendal)")
			}
			return tr(app, "Local FS fallback (build libtamio_opendal for remote backends)", "本地目录回退（编译 libtamio_opendal 可启用全部远程后端）")
		})
		theme.KeyValueRow(func() string { return tr(app, "Repository", "代码仓库") }, "https://github.com/delete-cloud/tamio-mygo")

		ui.Box().Style(theme.DividerStyle)
		ui.Text(func() string { return tr(app, "Third-Party Attributions", "第三方开源致谢") }).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
		ui.Text("• Tamio / Rayon / catussh — MIT License").Style(theme.MutedStyle)
		ui.Text("• MyGo (github.com/egoist/mygo) — MIT License").Style(theme.MutedStyle)
		ui.Text("• Apache OpenDAL — Apache License 2.0").Style(theme.MutedStyle)
		ui.Text("• Ghostty (libghostty-vt) — MIT License").Style(theme.MutedStyle)
	})
}
