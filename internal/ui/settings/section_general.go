package settings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/opendalnative"
	uiapp "github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/delete-cloud/tamigo/internal/updater"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// errBiometricsUnavailable indicates native biometric/passcode lock is not available
// on this device (e.g. Android API 26/27 or no enrolled screen lock).
var errBiometricsUnavailable = errors.New("biometric or screen-lock authentication is unavailable on this device")

// enableBiometricLockWithVerification verifies that native biometrics are available
// AND completes one live authentication before persisting BiometricLock = true.
func enableBiometricLockWithVerification(
	ctx context.Context,
	app *state.AppState,
	availFn uiapp.LockAvailableFunc,
	authFn uiapp.LockAuthFunc,
) error {
	if availFn == nil {
		return errBiometricsUnavailable
	}
	available, err := availFn(ctx)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return errBiometricsUnavailable
		}
		return err
	}
	if !available {
		return errBiometricsUnavailable
	}
	if authFn == nil {
		return errBiometricsUnavailable
	}
	if err := authFn(ctx, trNow(app, "Verify biometrics to enable Tamigo App Lock", "验证生物识别以开启 Tamigo 应用锁定")); err != nil {
		return err
	}
	return app.SetBiometricLockEnabled(true)
}

func renderAppearanceSection(app *state.AppState, loc i18n.Locale) {
	// Sync appearance & language signals with AppState for Tamio's Segmented controls.
	appearanceSig := ui.NewSignal(app.Preferences.Peek().Appearance)
	ui.Watch(func() domain.AppearanceMode {
		return app.Preferences.Get().Appearance
	}, func(want, _ domain.AppearanceMode) {
		if appearanceSig.Peek() != want {
			appearanceSig.Set(want)
		}
	})
	ui.Watch(appearanceSig.Get, func(sel, _ domain.AppearanceMode) {
		if sel != app.Preferences.Peek().Appearance {
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				p.Appearance = sel
			}); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})

	localeSig := ui.NewSignal(app.Locale.Peek())
	ui.Watch(app.Locale.Get, func(want, _ i18n.Locale) {
		if localeSig.Peek() != want {
			localeSig.Set(want)
		}
	})
	ui.Watch(localeSig.Get, func(sel, _ i18n.Locale) {
		if sel != app.Locale.Peek() {
			if err := app.SetLocale(sel); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})

	// Group 1: Appearance & Language
	renderGroup(
		trLoc(loc, "Appearance & Language", "外观与语言"),
		nil,
		func() {
			theme.FormRow(
				trLoc(loc, "Light or dark", "主题模式"),
				trLoc(loc, "Follows system appearance unless Light or Dark is chosen.", "默认跟随系统外观，也可手动指定浅色或深色。"),
				func() {
					theme.Segmented(appearanceSig, []theme.Option[domain.AppearanceMode]{
						{Value: domain.AppearanceSystem, Label: trLoc(loc, "System", "跟随系统")},
						{Value: domain.AppearanceLight, Label: trLoc(loc, "Light", "浅色")},
						{Value: domain.AppearanceDark, Label: trLoc(loc, "Dark", "深色")},
					}, false)
				},
			)
		},
		func() {
			renderPrefSwitchRow(app, loc,
				"Frosted glass", "毛玻璃窗口效果",
				"Your desktop shows through the window and cards, blurred.", "窗口背景与卡片呈现通透的毛玻璃模糊效果。",
				func(p domain.Preferences) bool { return p.FrostedGlass },
				func(p *domain.Preferences, v bool) { p.FrostedGlass = v })
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Language", "界面语言"),
				trLoc(loc, "Switch UI language immediately without restarting.", "立即切换应用界面语言，无需重启。"),
				func() {
					theme.Segmented(localeSig, []theme.Option[i18n.Locale]{
						{Value: i18n.LocaleEN, Label: "English"},
						{Value: i18n.LocaleZHCN, Label: "简体中文"},
					}, false)
				},
			)
		},
	)

	// Group 2: Terminal & Files
	termThemeSig := ui.NewSignal(domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).Theme)
	ui.Watch(func() string {
		return domain.ParseGhosttySettings(app.Preferences.Get().GhosttyConfig).Theme
	}, func(want, _ string) {
		if termThemeSig.Peek() != want {
			termThemeSig.Set(want)
		}
	})
	ui.Watch(termThemeSig.Get, func(sel, _ string) {
		cur := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).Theme
		if sel != cur {
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
					gs.Theme = sel
				})
			}); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})

	cursorSig := ui.NewSignal(domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).CursorStyle)
	ui.Watch(func() domain.TerminalCursorStyle {
		return domain.ParseGhosttySettings(app.Preferences.Get().GhosttyConfig).CursorStyle
	}, func(want, _ domain.TerminalCursorStyle) {
		if cursorSig.Peek() != want {
			cursorSig.Set(want)
		}
	})
	ui.Watch(cursorSig.Get, func(sel, _ domain.TerminalCursorStyle) {
		cur := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).CursorStyle
		if sel != cur {
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
					gs.CursorStyle = sel
				})
			}); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})

	minContrastSig := ui.NewSignal(domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).MinimumContrast)
	ui.Watch(func() float32 {
		return domain.ParseGhosttySettings(app.Preferences.Get().GhosttyConfig).MinimumContrast
	}, func(want, _ float32) {
		if minContrastSig.Peek() != want {
			minContrastSig.Set(want)
		}
	})
	ui.Watch(minContrastSig.Get, func(sel, _ float32) {
		cur := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig).MinimumContrast
		if sel != cur {
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
					gs.MinimumContrast = sel
				})
			}); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		}
	})

	terminalRows := []func(){
		func() {
			renderPrefStepperRow(app, loc,
				"Terminal font size", "终端字号",
				"Base font size used in SSH terminal sessions (8–48 pt).", "SSH 终端会话的基础字号（8–48 pt）。",
				"pt", 8, 48, 1,
				func(p domain.Preferences) int { return p.TerminalFontSize },
				func(p *domain.Preferences, v int) { p.TerminalFontSize = v })
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Terminal theme", "终端配色主题"),
				trLoc(loc, "Color scheme applied to Ghostty terminal views (updates open tabs immediately).", "Ghostty 终端使用的配色方案（立即应用到已打开标签页）。"),
				func() {
					theme.Picker(termThemeSig, []theme.Option[string]{
						{Value: "tamigo", Label: trLoc(loc, "Tamigo Default", "Tamigo 默认")},
						{Value: "auto", Label: trLoc(loc, "Auto (System)", "跟随窗口外观")},
						{Value: "dark", Label: trLoc(loc, "Built-in Dark", "内置深色")},
						{Value: "light", Label: trLoc(loc, "Built-in Light", "内置浅色")},
						{Value: "Catppuccin Mocha", Label: "Catppuccin Mocha"},
						{Value: "Catppuccin Latte", Label: "Catppuccin Latte"},
						{Value: "Dracula", Label: "Dracula"},
						{Value: "TokyoNight", Label: "TokyoNight"},
						{Value: "TokyoNight Day", Label: "TokyoNight Day"},
						{Value: "Nord", Label: "Nord"},
						{Value: "Gruvbox Dark", Label: "Gruvbox Dark"},
						{Value: "Rose Pine", Label: "Rose Pine"},
						{Value: "One Half Dark", Label: "One Half Dark"},
					})
				},
			)
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Minimum contrast", "终端最小对比度"),
				trLoc(loc, "Raise readability of low-contrast ANSI text against its background (updates open tabs immediately).", "自动提升低对比度 ANSI 文本相对背景的可读性（立即应用到已打开标签页）。"),
				func() {
					theme.Segmented(minContrastSig, []theme.Option[float32]{
						{Value: 1, Label: trLoc(loc, "Off", "关闭")},
						{Value: 1.5, Label: "1.5"},
						{Value: 3, Label: "3.0"},
						{Value: 4.5, Label: "4.5"},
					}, false)
				},
			)
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Cursor style", "终端光标样式"),
				trLoc(loc, "Cursor shape for new terminal sessions (Block, Bar, or Underline).", "新建终端会话的光标形状（方块、竖线或下划线）。"),
				func() {
					theme.Segmented(cursorSig, []theme.Option[domain.TerminalCursorStyle]{
						{Value: domain.TerminalCursorBlock, Label: trLoc(loc, "Block", "方块")},
						{Value: domain.TerminalCursorBar, Label: trLoc(loc, "Bar", "竖线")},
						{Value: domain.TerminalCursorUnderline, Label: trLoc(loc, "Underline", "下划线")},
					}, false)
				},
			)
		},
		func() {
			renderPrefSwitchRow(app, loc,
				"Copy on select", "选中即复制",
				"Automatically copy selected terminal text to the clipboard.", "在终端内拖动选中文本时自动复制到剪贴板。",
				func(p domain.Preferences) bool { return domain.ParseGhosttySettings(p.GhosttyConfig).CopyOnSelect },
				func(p *domain.Preferences, v bool) {
					p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
						gs.CopyOnSelect = v
					})
				})
		},
		func() {
			renderPrefSwitchRow(app, loc,
				"Allow OSC 52 clipboard writes", "允许远程程序写入剪贴板 (OSC 52)",
				"Applies to new terminal sessions. Let remote apps (vim, tmux) copy to clipboard via OSC 52; clipboard reads remain denied.", "对新建终端会话生效。允许远端程序（如 vim、tmux）通过 OSC 52 写入剪贴板；静默读取始终拒绝。",
				func(p domain.Preferences) bool {
					return domain.ParseGhosttySettings(p.GhosttyConfig).AllowClipboardWrite
				},
				func(p *domain.Preferences, v bool) {
					p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
						gs.AllowClipboardWrite = v
					})
				})
		},
	}
	if runtime.GOOS == "darwin" {
		terminalRows = append(terminalRows, func() {
			renderPrefSwitchRow(app, loc,
				"Option key as Alt / Meta", "Option 键作为 Alt / Meta",
				"Treat macOS Option key as Meta in new terminal sessions instead of accented input.", "在新建终端会话中将 macOS Option 键作为 Meta 键使用。",
				func(p domain.Preferences) bool { return domain.ParseGhosttySettings(p.GhosttyConfig).OptionAsAlt },
				func(p *domain.Preferences, v bool) {
					p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
						gs.OptionAsAlt = v
					})
				})
		})
	}
	terminalRows = append(terminalRows,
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
		func() {
			renderPrefSwitchRow(app, loc,
				"Show hidden files", "SFTP 显示隐藏文件",
				"Show files whose names start with a dot in SFTP panes.", "在 SFTP 文件浏览器中显示以点号开头的隐藏文件。",
				func(p domain.Preferences) bool { return p.ShowHiddenFiles },
				func(p *domain.Preferences, v bool) { p.ShowHiddenFiles = v })
		},
	)
	renderGroup(
		trLoc(loc, "Terminal & Files", "终端与文件"),
		nil,
		terminalRows...,
	)

	// Group 3: Monitor & Security
	renderGroup(
		trLoc(loc, "Monitor & Security", "监控与安全"),
		nil,
		func() {
			renderPrefSwitchRow(app, loc,
				"Live server status", "开启实时服务器监控",
				"Show live CPU, memory, disk and traffic rings on Home cards.", "在首页服务器卡片上实时展示 CPU、内存、磁盘与流量。",
				func(p domain.Preferences) bool { return p.LiveMonitorEnabled },
				func(p *domain.Preferences, v bool) { p.LiveMonitorEnabled = v })
		},
		func() {
			renderPrefStepperRow(app, loc,
				"Monitor refresh interval", "监控采样间隔",
				"How often servers and open monitors are read (1–60 s).", "首页与监控页面的遥测刷新频率（1–60 秒）。",
				"s", 1, 60, 1,
				func(p domain.Preferences) int { return p.MonitorIntervalSeconds },
				func(p *domain.Preferences, v int) { p.MonitorIntervalSeconds = v })
		},
		func() {
			if runtime.GOOS == "ios" || runtime.GOOS == "android" {
				bioSig := ui.NewSignal(app.BiometricLock.Peek())
				bioVerifying := ui.NewSignal(false)
				ui.Watch(app.BiometricLock.Get, func(want, _ bool) {
					if bioSig.Peek() != want {
						bioSig.Set(want)
					}
				})
				theme.FormRow(
					trLoc(loc, "App & Biometric Lock", "应用与生物识别锁定"),
					trLoc(loc, "Require Face ID / Touch ID / BiometricPrompt on launch and when returning to the app.", "启动和切回前台时要求 Face ID / Touch ID / 生物识别验证。"),
					func() {
						ui.Row().Style(rowCenterGapStyle).Children(func() {
							ui.Switch(bioSig, "").Label("Biometric Lock").OnChange(func() {
								next := bioSig.Peek()
								if !next {
									if err := app.SetBiometricLockEnabled(false); err != nil {
										bioSig.Set(true)
										app.ShowToast(err.Error(), theme.ToneDanger)
									}
									return
								}
								if bioVerifying.Peek() {
									bioSig.Set(app.BiometricLock.Peek())
									return
								}
								uiCtx := ui.Current()
								bioVerifying.Set(true)
								// Keep switch reverted until live availability + biometric auth succeed.
								bioSig.Set(false)
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
									defer cancel()
									err := enableBiometricLockWithVerification(ctx, app, uiapp.BiometricsAvailable, uiapp.AuthenticateLock)
									uiCtx.Post(func() {
										bioVerifying.Set(false)
										if err != nil {
											bioSig.Set(false)
											if errors.Is(err, errBiometricsUnavailable) || errors.Is(err, errors.ErrUnsupported) {
												app.ShowToast(trNow(app,
													"Biometric lock is unavailable on this device (requires iOS Face ID/Touch ID or Android 9+ with screen lock).",
													"当前设备不支持或未设置生物识别/锁屏密码（需 iOS Face ID/Touch ID 或 Android 9+）。",
												), theme.ToneDanger)
												return
											}
											app.ShowToast(trNow(app, "Biometric verification failed: ", "生物识别验证失败：")+err.Error(), theme.ToneDanger)
											return
										}
										bioSig.Set(true)
										app.ShowToast(trNow(app, "Biometric lock enabled", "已开启生物识别应用锁定"), theme.ToneOK)
									})
								}()
							})
							ui.Show(app.BiometricLock.Get, func() {
								theme.SmallButton(trLoc(loc, "Lock Now", "立即锁定"), theme.ButtonSecondary, func() {
									app.SetLocked(true)
								})
							})
						})
					},
				)
				return
			}
			theme.FormRow(
				trLoc(loc, "App & Biometric Lock", "应用与生物识别锁定"),
				trLoc(loc, "Biometric app lock is available on iOS and Android devices.", "生物识别应用锁定仅在 iOS 和 Android 移动设备上可用。"),
				func() {
					theme.Tag(trLoc(loc, "Mobile Only", "仅移动端可用"), theme.IconSmartphone, theme.TagNeutral)
				},
			)
		},
	)
}

func renderPrefSwitchRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, descEN, descZH string,
	get func(domain.Preferences) bool,
	set func(*domain.Preferences, bool),
) {
	sig := ui.NewSignal(get(app.Preferences.Peek()))
	ui.Watch(func() bool {
		return get(app.Preferences.Get())
	}, func(want, _ bool) {
		if sig.Peek() != want {
			sig.Set(want)
		}
	})
	theme.FormRow(trLoc(loc, titleEN, titleZH), trLoc(loc, descEN, descZH), func() {
		ui.Switch(sig, "").Label(titleEN).OnChange(func() {
			next := sig.Peek()
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				set(p, next)
			}); err != nil {
				sig.Set(!next)
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		})
	})
}

func renderPrefStepperRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, descEN, descZH, unit string,
	minVal, maxVal, step int,
	get func(domain.Preferences) int,
	set func(*domain.Preferences, int),
) {
	theme.FormRow(trLoc(loc, titleEN, titleZH), trLoc(loc, descEN, descZH), func() {
		ui.Row().Style(rowCenterGapStyle).Children(func() {
			theme.SmallButton("-", theme.ButtonSecondary, func() {
				cur := get(app.Preferences.Peek())
				if cur-step < minVal {
					return
				}
				_ = app.UpdatePreferences(func(p *domain.Preferences) { set(p, cur-step) })
			})
			ui.Text(func() string {
				return fmt.Sprintf("%d %s", get(app.Preferences.Get()), unit)
			}).Style(theme.FCode, theme.FTabular, s.MinWidth(46), s.TextAlign(s.Center))
			theme.SmallButton("+", theme.ButtonSecondary, func() {
				cur := get(app.Preferences.Peek())
				if cur+step > maxVal {
					return
				}
				_ = app.UpdatePreferences(func(p *domain.Preferences) { set(p, cur+step) })
			})
		})
	})
}

func renderSSHSection(app *state.AppState, loc i18n.Locale) {
	// Group 1: SSH Defaults
	renderGroup(
		trLoc(loc, "SSH Connection Defaults", "SSH 连接默认设置"),
		nil,
		func() {
			renderPrefStepperRow(app, loc,
				"Connection timeout", "SSH 连接超时",
				"How long to wait for a server before giving up (1–300 s).", "连接服务器超时前等待的最长时间（1–300 秒）。",
				"s", 1, 300, 5,
				func(p domain.Preferences) int { return p.SSHTimeoutSeconds },
				func(p *domain.Preferences, v int) { p.SSHTimeoutSeconds = v })
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Host key verification", "主机密钥校验"),
				trLoc(loc, "Strict TOFU (Trust On First Use) is always enforced; changed keys are refused.", "始终强制严格 TOFU 校验，远程密钥变化将立即拒绝连接。"),
				func() {
					theme.Tag("TOFU Strict", theme.IconShieldCheck, theme.TagSuccess)
				},
			)
		},
	)

	// Group 2: Known Hosts (TOFU)
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "Known Hosts (TOFU)", "已知主机 (TOFU)"), func() {
			ui.Text(func() string {
				return app.Tf(i18n.KeyCommonSavedCount, len(app.KnownHosts.Get()))
			}).Style(theme.FHelp, theme.FTabular)
		})

		ui.Show(func() bool { return len(app.KnownHosts.Get()) == 0 }, func() {
			theme.EmptyStateIcon(
				theme.IconFingerprint,
				trLoc(loc, "No known hosts yet", "暂无已知主机"),
				trLoc(loc, "Trusted SSH host keys appear here after connecting to a server.", "连接服务器并信任其指纹后将显示在此处。"),
				"",
				nil,
			)
		}, func() {
			theme.Card(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.For(app.KnownHosts.Get, func(kh domain.KnownHost) uuid.UUID { return kh.ID }, func(kh domain.KnownHost) {
						host := kh
						renderKnownHostRow(app, host, loc)
					})
				})
			}, groupCardAttrs...)
		})
	})
}

func renderKnownHostRow(app *state.AppState, host domain.KnownHost, loc i18n.Locale) {
	hk, hkErr := host.ParseHostKey()
	ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(theme.FormRowMinHeight),
		s.PaddingY(10),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(theme.S3),
		s.BorderWidth(0, 0, 0.5, 0),
		s.BorderColor(s.Palette.Border),
	).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
			theme.SymbolTile(theme.IconFingerprint, 28, false)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(rowWrapStyle).Children(func() {
					ui.Text(host.Name).Style(theme.FBodyStrong)
					if hkErr == nil && hk.Type != "" {
						theme.Tag(hk.Type, "", theme.TagNeutral)
					}
				})
				if hkErr == nil {
					if fp := hk.Fingerprint(); fp != "" {
						ui.Text(fp).Style(s.FontSize(theme.FontCaption), s.Font("monospace"), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					}
				}
			})
		})
		theme.SmallButton(trLoc(loc, "Forget", "移除信任"), theme.ButtonDanger, func() {
			if err := app.ForgetKnownHostByID(host.ID); err != nil {
				app.ShowToast(err.Error(), theme.ToneDanger)
				return
			}
			app.ShowToast(trNow(app, "Known host removed", "已移除主机信任"), theme.ToneNeutral)
		})
	})
}

func renderMCPSection(app *state.AppState, refreshTick *ui.Signal[int], loc i18n.Locale) {
	// Group 1: Local MCP Server (tamigo-mcp)
	mcpKey := ui.NewMemo(func() string {
		return fmt.Sprintf("%t:%d", app.MCPRunning.Get(), refreshTick.Get())
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(tLoc(app, loc, i18n.KeyMCPTitle), func() {
			ui.DynamicOn(mcpKey.Get, func(_ string) {
				st := app.MCPStatus()
				if !st.Supported {
					theme.Tag(trLoc(loc, "Desktop Only", "仅桌面端支持"), theme.IconSmartphone, theme.TagNeutral)
					return
				}
				if st.Running {
					theme.Tag(trLoc(loc, "Running", "运行中"), theme.IconCircleCheck, theme.TagSuccess)
					return
				}
				theme.Tag(trLoc(loc, "Stopped", "已停止"), theme.IconCircleDot, theme.TagNeutral)
			})
		})

		theme.Card(func() {
			ui.DynamicOn(mcpKey.Get, func(_ string) {
				st := app.MCPStatus()
				if !st.Supported {
					theme.FormRow(
						trLoc(loc, "Local MCP Server", "本地 MCP 服务"),
						trLoc(loc,
							"Local MCP server is disabled on mobile (iOS/Android). Use Tamigo on macOS, Linux, or Windows to serve MCP clients.",
							"移动端（iOS/Android）不启用本地 MCP 服务，请在 macOS / Linux / Windows 桌面端使用 Tamigo。",
						),
						nil,
					)
					return
				}
				ep := st.Endpoint
				if ep == "" {
					ep = trLoc(loc, "(not started)", "（未启动）")
				}
				cfgJSON := MCPClientConfigJSON(st.Endpoint)

				theme.DividedStack(
					func() {
						theme.FormRow(
							trLoc(loc, "MCP Server Control", "MCP 服务控制"),
							trLoc(loc,
								"Expose 23 write-only-secret SSH fleet tools to Claude Desktop, Cursor, or any MCP client via tamigo-mcp.",
								"通过本地安全 IPC 与 tamigo-mcp 向 Claude Desktop、Cursor 等客户端提供 23 个密钥只写隔离的运维工具。",
							),
							func() {
								ui.Row().Style(rowCenterGapStyle).Children(func() {
									if st.Running {
										theme.ButtonWith(trLoc(loc, "Stop MCP Server", "停止 MCP 服务"), theme.IconCircleStop, theme.ButtonDanger, theme.ButtonRegular, func() {
											_ = app.SetMCPEnabled(false)
											if err := app.StopMCPServer(); err != nil {
												app.ShowToast(err.Error(), theme.ToneDanger)
											}
											refreshTick.Set(refreshTick.Peek() + 1)
										})
									} else {
										theme.ButtonWith(trLoc(loc, "Start MCP Server", "启动 MCP 服务"), theme.IconPlay, theme.ButtonPrimary, theme.ButtonRegular, func() {
											_ = app.SetMCPEnabled(true)
											if err := app.StartMCPServer(); err != nil {
												app.ShowToast(err.Error(), theme.ToneDanger)
											}
											refreshTick.Set(refreshTick.Peek() + 1)
										})
									}
								})
							},
						)
					},
					func() {
						theme.FormRow(
							trLoc(loc, "Local IPC Endpoint", "本地 IPC 端点"),
							ep,
							func() {
								theme.ButtonWith(trLoc(loc, "Copy Client Config JSON", "复制客户端配置 JSON"), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
									if uiCtx := ui.Current(); uiCtx != nil {
										uiCtx.WriteClipboardThen(cfgJSON, func(err error) {
											if err != nil {
												app.ShowToast(trNow(app, "Copy failed: ", "复制失败：")+err.Error(), theme.ToneDanger)
												return
											}
											app.ShowToast(trNow(app, "MCP config copied", "MCP 配置已复制"), theme.ToneOK)
										})
									}
								})
							},
						)
					},
					func() {
						mcpCmd := ResolveTamigoMCPCommand()
						claudeCmd := MCPClaudeCodeCommand(mcpCmd, st.Endpoint, runtime.GOOS)
						codexTOML := MCPCodexConfigTOML(mcpCmd, st.Endpoint, runtime.GOOS)
						copyWithToast := func(text, okEN, okZH string) {
							if uiCtx := ui.Current(); uiCtx != nil {
								uiCtx.WriteClipboardThen(text, func(err error) {
									if err != nil {
										app.ShowToast(trNow(app, "Copy failed: ", "复制失败：")+err.Error(), theme.ToneDanger)
										return
									}
									app.ShowToast(trNow(app, okEN, okZH), theme.ToneOK)
								})
							}
						}
						theme.FormRow(
							trLoc(loc, "Quick Agent Setup", "快捷接入 AI 客户端"),
							trLoc(loc, "Copy ready-to-paste client snippets or install the Tamigo agent skill to ~/.agents/skills/tamigo/SKILL.md.", "一键复制客户端配置或安装 Tamigo Skill 到 ~/.agents/skills/tamigo/SKILL.md。"),
							func() {
								ui.Row().Style(rowWrapStyle).Children(func() {
									claudeBtnLabelEN := "Copy Claude Code"
									claudeBtnLabelZH := "复制 Claude Code 命令"
									if runtime.GOOS == "windows" {
										claudeBtnLabelEN = "Copy Claude Code (PowerShell)"
										claudeBtnLabelZH = "复制 Claude Code (PowerShell)"
									}
									theme.ButtonWith(trLoc(loc, claudeBtnLabelEN, claudeBtnLabelZH), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
										copyWithToast(claudeCmd, "Claude Code command copied", "Claude Code 命令已复制")
									})
									theme.ButtonWith(trLoc(loc, "Copy Codex TOML", "复制 Codex 配置"), theme.IconCopy, theme.ButtonSecondary, theme.ButtonSmall, func() {
										copyWithToast(codexTOML, "Codex config copied", "Codex 配置已复制")
									})
									theme.ButtonWith(trLoc(loc, "Install Skill", "安装 Agent Skill"), theme.IconDownload, theme.ButtonPrimary, theme.ButtonSmall, func() {
										homeDir, err := os.UserHomeDir()
										if err != nil {
											app.ShowToast(trNow(app, "Resolve home dir failed: ", "获取用户目录失败：")+err.Error(), theme.ToneDanger)
											return
										}
										dst, err := InstallAgentSkill(homeDir)
										if err != nil {
											app.ShowToast(trNow(app, "Skill install failed: ", "Skill 安装失败：")+err.Error(), theme.ToneDanger)
											return
										}
										app.ShowToast(trNow(app, "Installed skill: ", "已安装 Skill：")+dst, theme.ToneOK)
									})
								})
							},
						)
					},
					func() {
						ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
							if st.Error != "" {
								theme.HelpText(st.Error, true)
							}
							theme.CapsLabel("Claude Desktop / Cursor (tamigo-mcp)", s.Palette.TextMuted)
							ui.Box().Style(sunkenCodeBoxStyle).Children(func() {
								ui.Text(cfgJSON).Style(theme.FCode)
							})
						})
					},
				)
			})
		}, groupCardAttrs...)
	})

	// Group 2: Agent Approvals
	approvalsKey := ui.NewMemo(func() string {
		var b strings.Builder
		b.WriteString(fmt.Sprintf("%d|", refreshTick.Get()))
		for _, a := range app.MCPApprovalsSig.Get() {
			b.WriteString(a.ID.String())
			b.WriteByte(':')
			b.WriteString(a.Client)
			b.WriteByte(':')
			b.WriteString(string(a.Scope))
			b.WriteByte(';')
		}
		return b.String()
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "Agent Approvals", "智能体审批规则"), nil)
		ui.DynamicOn(approvalsKey.Get, func(_ string) {
			approvals := app.MCPApprovals()
			if len(approvals) == 0 {
				theme.EmptyStateIcon(
					theme.IconShield,
					trLoc(loc, "No active approvals", "暂无已授权规则"),
					trLoc(loc, "Tool requests prompt for interactive approval (Once, 1 Hour, or Always).", "工具调用将弹出交互审批（单次 / 1 小时 / 始终允许）。"),
					"",
					nil,
				)
				return
			}
			theme.Card(func() {
				rows := make([]func(), 0, len(approvals))
				for _, ap := range approvals {
					approval := ap
					rows = append(rows, func() {
						grantedStr := approval.GrantedAt.Local().Format(time.RFC3339)
						theme.FormRow(
							approval.Client,
							trLoc(loc, "Granted: ", "授权时间：")+grantedStr,
							func() {
								ui.Row().Style(rowCenterGapStyle).Children(func() {
									theme.Tag(string(approval.Scope), "", theme.TagAccent)
									theme.SmallButton(trLoc(loc, "Revoke", "撤销"), theme.ButtonDanger, func() {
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
							},
						)
					})
				}
				theme.DividedStack(rows...)
			}, groupCardAttrs...)
		})
	})

	// Group 3: Recent Agent Activity
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "Recent Agent Activity", "近期智能体活动"), func() {
			theme.ButtonWith(trLoc(loc, "Clear Activity", "清空日志"), theme.IconTrash, theme.ButtonGhost, theme.ButtonSmall, func() {
				if err := app.ClearActivity(); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				app.ShowToast(trNow(app, "Activity cleared", "活动日志已清空"), theme.ToneNeutral)
			})
		})

		ui.Show(func() bool { return len(app.Activities.Get()) == 0 }, func() {
			theme.EmptyStateIcon(
				theme.IconHistory,
				trLoc(loc, "No recorded agent activity.", "暂无智能体活动记录。"),
				trLoc(loc, "Cross-device audit trail of MCP tool invocations (secrets redacted).", "跨设备同步的 MCP 工具调用审计日志（已脱敏）。"),
				"",
				nil,
			)
		}, func() {
			theme.Card(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.For(app.Activities.Get, func(a domain.AgentActivity) uuid.UUID { return a.ID }, func(a domain.AgentActivity) {
						act := a
						tagStyle := theme.TagNeutral
						low := strings.ToLower(act.Outcome)
						if low == "ok" || low == "approved" {
							tagStyle = theme.TagSuccess
						} else if strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "declined") {
							tagStyle = theme.TagDanger
						}
						ui.Row().Style(
							s.Width(s.Fill),
							s.MinHeight(theme.FormRowMinHeight),
							s.PaddingY(10),
							s.Align(s.Center),
							s.Justify(s.SpaceBetween),
							s.Gap(theme.S3),
							s.BorderWidth(0, 0, 0.5, 0),
							s.BorderColor(s.Palette.Border),
						).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(act.Summary).Style(theme.FBodyStrong)
								if strings.TrimSpace(act.Detail) != "" {
									ui.Text(act.Detail).Style(theme.FHelp, s.Font("monospace"))
								}
							})
							theme.Tag(act.Outcome, "", tagStyle)
						})
					})
				})
			}, groupCardAttrs...)
		})
	})
}

func renderAboutSection(app *state.AppState, loc i18n.Locale) {
	appVer := CurrentAppVersion
	if app != nil && strings.TrimSpace(app.AppVersion()) != "" {
		appVer = strings.TrimPrefix(strings.TrimSpace(app.AppVersion()), "v")
	}

	// Hero Tamigo identity card (64×64 squircle icon, Tamigo 18pt bold, version mono).
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S4)).Children(func() {
			ui.Box().Style(
				s.Size(64, 64),
				s.Shrink(0),
				s.Radius(16),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Background(theme.CAccentSolid),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: theme.CAccentSolid.Alpha(0.30)}),
			).Children(func() {
				theme.Icon(theme.IconSquareTerminal, 32, theme.COnAccent)
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				ui.Row().Style(rowCenterGapStyle).Children(func() {
					ui.Text("Tamigo").Style(theme.FSheetTitle)
					theme.Tag("v"+appVer, "", theme.TagAccent)
				})
				theme.HelpText(trLoc(loc,
					"Cross-platform SSH & AI-Agent Fleet Workspace with Apache OpenDAL E2EE Backup.",
					"跨平台 SSH 与 AI 智能体集群运维工作台，内置 Apache OpenDAL 端到端加密备份。",
				), false)
			})
		})
	})

	var initialUpdateInfo *updater.ReleaseInfo
	initialUpdateStatus := ""
	if app != nil {
		if existing := app.AvailableUpdate.Peek(); existing != nil && existing.UpdateAvailable {
			cp := *existing
			initialUpdateInfo = &cp
			initialUpdateStatus = trLoc(loc, "Update available: v", "发现新版本：v") + cp.LatestVersion
		}
	}

	updateChecking := ui.NewSignal(false)
	updateInstalling := ui.NewSignal(false)
	updateStatus := ui.NewSignal(initialUpdateStatus)
	updateInfo := ui.NewSignalFunc(initialUpdateInfo, nil)

	if app != nil {
		ui.Watch(app.AvailableUpdate.Get, func(next, _ *updater.ReleaseInfo) {
			if next != nil && next.UpdateAvailable && !updateInstalling.Peek() {
				cp := *next
				updateInfo.Set(&cp)
				updateStatus.Set(trNow(app, "Update available: v", "发现新版本：v") + cp.LatestVersion)
			}
		})
	}

	canInPlaceFor := func(info *updater.ReleaseInfo) bool {
		return info != nil &&
			info.UpdateAvailable &&
			updater.CanSelfUpdateInPlace() &&
			info.AssetURL != "" &&
			info.ChecksumsURL != ""
	}
	canInPlaceInstall := func() bool {
		return canInPlaceFor(updateInfo.Get())
	}

	// Group 1: Runtime & License
	renderGroup(
		trLoc(loc, "Runtime & License", "运行时与协议"),
		nil,
		func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
				theme.FormRow(
					trLoc(loc, "Software Updates", "软件更新"),
					trLoc(loc, "Check GitHub Releases, verify SHA-256 checksums, and update Tamigo in place on macOS.", "检查 GitHub Releases、校验 SHA-256 并在 macOS 上一键下载更新与重启。"),
					func() {
						ui.Row().Style(rowWrapStyle).Children(func() {
							ui.Show(func() bool { return updateStatus.Get() != "" }, func() {
								ui.Text(updateStatus.Get).Style(theme.FHelp, s.TextColor(func() s.Color {
									if info := updateInfo.Get(); info != nil && info.UpdateAvailable {
										return theme.CAccent
									}
									return s.Palette.TextMuted
								}))
							})

							ui.Show(canInPlaceInstall, func() {
								installBtn := theme.ButtonWith(func() string {
									if updateInstalling.Get() {
										return trLoc(loc, "Updating…", "正在更新…")
									}
									return trLoc(loc, "Update & Restart", "立即更新并重启")
								}, theme.IconDownload, theme.ButtonPrimary, theme.ButtonSmall, func() {
									if updateInstalling.Peek() || updateChecking.Peek() {
										return
									}
									info := updateInfo.Peek()
									if info == nil || !info.UpdateAvailable {
										return
									}
									uiCtx := ui.Current()
									if uiCtx == nil {
										return
									}
									infoCopy := *info
									updateInstalling.Set(true)
									updateStatus.Set(trNow(app, "Fetching SHA256SUMS.txt…", "正在获取校验文件…"))
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
										defer cancel()
										scheduled, err := updater.StageAndScheduleInstall(ctx, nil, infoCopy, func(stage updater.ProgressStage, dl, total int64) {
											var msg string
											switch stage {
											case updater.StageChecksums:
												msg = trNow(app, "Fetching SHA256SUMS.txt…", "正在获取 SHA256 校验文件…")
											case updater.StageDownloading:
												if total > 0 {
													msg = fmt.Sprintf("%s %.1f / %.1f MB…",
														trNow(app, "Downloading", "正在下载"),
														float64(dl)/(1024*1024),
														float64(total)/(1024*1024),
													)
												} else if dl > 0 {
													msg = fmt.Sprintf("%s %.1f MB…",
														trNow(app, "Downloading", "正在下载"),
														float64(dl)/(1024*1024),
													)
												} else {
													msg = trNow(app, "Downloading release…", "正在下载安装包…")
												}
											case updater.StageVerifying:
												msg = trNow(app, "Verifying SHA-256 & signature…", "正在校验 SHA-256 与签名…")
											case updater.StageInstalling:
												msg = trNow(app, "Installing & restarting…", "正在安装并准备重启…")
											}
											uiCtx.Post(func() {
												updateStatus.Set(msg)
											})
										})
										uiCtx.Post(func() {
											if err != nil {
												updateInstalling.Set(false)
												updateStatus.Set(trNow(app, "Update failed: ", "更新失败：") + err.Error())
												if app != nil {
													app.ShowToast(trNow(app, "Update failed: ", "更新失败：")+err.Error(), theme.ToneDanger)
												}
												return
											}
											if scheduled {
												updateStatus.Set(trNow(app, "Restarting into v", "正在重启到 v") + infoCopy.LatestVersion + "…")
												if app == nil || !app.RequestQuit() {
													updateInstalling.Set(false)
													updateStatus.Set(trNow(app, "Update staged — quit Tamigo to finish installing.", "更新已就绪，请退出 Tamigo 以完成替换并重启。"))
												}
											}
										})
									}()
								})
								installBtn.Disabled(func() bool { return updateInstalling.Get() || updateChecking.Get() })
							})

							ui.Show(func() bool {
								info := updateInfo.Get()
								return info != nil && info.UpdateAvailable && info.ReleaseURL != ""
							}, func() {
								variant := theme.ButtonPrimary
								if canInPlaceFor(updateInfo.Peek()) {
									variant = theme.ButtonSecondary
								}
								theme.ButtonWith(trLoc(loc, "Open Release", "打开下载页"), theme.IconExternalLink, variant, theme.ButtonSmall, func() {
									info := updateInfo.Peek()
									if info != nil && info.ReleaseURL != "" {
										if uiCtx := ui.Current(); uiCtx != nil {
											uiCtx.OpenURL(info.ReleaseURL)
										}
									}
								})
							})

							checkBtn := theme.ButtonWith(func() string {
								if updateChecking.Get() {
									return trLoc(loc, "Checking…", "检查中…")
								}
								return trLoc(loc, "Check for Updates", "检查更新")
							}, theme.IconRefreshCW, theme.ButtonSecondary, theme.ButtonSmall, func() {
								if updateChecking.Peek() || updateInstalling.Peek() {
									return
								}
								uiCtx := ui.Current()
								if uiCtx == nil {
									return
								}
								updateChecking.Set(true)
								updateStatus.Set("")
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
									defer cancel()
									res, err := CheckLatestRelease(ctx, nil, LatestReleaseAPIURL, appVer)
									uiCtx.Post(func() {
										updateChecking.Set(false)
										if err != nil {
											updateStatus.Set(trNow(app, "Check failed: ", "检查失败：") + err.Error())
											return
										}
										resCopy := res
										updateInfo.Set(&resCopy)
										if res.UpdateAvailable {
											if app != nil {
												app.SetAvailableUpdate(&resCopy)
											}
											updateStatus.Set(trNow(app, "Update available: v", "发现新版本：v") + res.LatestVersion)
										} else {
											if app != nil {
												app.SetAvailableUpdate(nil)
											}
											updateStatus.Set(trNow(app, "Up to date (v", "已是最新版本 (v") + res.CurrentVersion + ")")
										}
									})
								}()
							})
							checkBtn.Disabled(func() bool { return updateChecking.Get() || updateInstalling.Get() })
						})
					},
				)
				ui.Show(func() bool {
					info := updateInfo.Get()
					return info != nil && info.UpdateAvailable && strings.TrimSpace(info.ReleaseNotes) != ""
				}, func() {
					ui.Box().Style(sunkenCodeBoxStyle, s.MarginBottom(theme.S3)).Children(func() {
						ui.Text(func() string {
							if info := updateInfo.Get(); info != nil {
								return info.ReleaseNotes
							}
							return ""
						}).Style(theme.FHelp)
					})
				})
			})
		},
		func() {
			theme.FormRow(
				trLoc(loc, "License", "许可协议"),
				trLoc(loc, "Licensed under MITNC-1.0 (MIT + NO CLAUDE). Inspired by Tamio (MIT); see NOTICE for full attributions.", "采用 MITNC-1.0（MIT + NO CLAUDE）许可协议。受 Tamio（MIT）启发，完整致谢见 NOTICE。"),
				func() {
					theme.Tag("MITNC-1.0", theme.IconShieldCheck, theme.TagNeutral)
				},
			)
		},
		func() {
			nativeAvail := opendalnative.Available()
			statusText := trLoc(loc,
				"Local FS fallback (build libtamio_opendal for remote backends)",
				"本地目录回退（编译 libtamio_opendal 可启用全部远程后端）",
			)
			tagText := trLoc(loc, "Local FS Fallback", "本地回退")
			tagStyle := theme.TagWarning
			if nativeAvail {
				statusText = trLoc(loc, "Native Apache OpenDAL runtime loaded (libtamio_opendal).", "已加载原生 Apache OpenDAL 运行时 (libtamio_opendal)。")
				tagText = trLoc(loc, "Native OpenDAL", "原生 OpenDAL")
				tagStyle = theme.TagSuccess
			}
			theme.FormRow(
				trLoc(loc, "OpenDAL Native Runtime", "OpenDAL 原生运行时"),
				statusText,
				func() {
					theme.Tag(tagText, theme.IconCloud, tagStyle)
				},
			)
		},
		func() {
			theme.FormRow(
				trLoc(loc, "Repository", "代码仓库"),
				"https://github.com/delete-cloud/tamigo",
				nil,
			)
		},
	)

	// Group 2: Third-Party Attributions
	renderGroup(
		trLoc(loc, "Third-Party Attributions", "第三方开源致谢"),
		nil,
		func() {
			theme.FormRow("Tamio / Rayon / catussh", "MIT License — original macOS/iOS design and architecture inspiration.", nil)
		},
		func() {
			theme.FormRow("MyGo (github.com/egoist/mygo)", "MIT License — native cross-platform UI framework.", nil)
		},
		func() {
			theme.FormRow("Apache OpenDAL", "Apache License 2.0 — unified multi-backend cloud storage layer.", nil)
		},
		func() {
			theme.FormRow("Ghostty (libghostty-vt)", "MIT License — terminal emulation engine.", nil)
		},
		func() {
			theme.FormRow("Lucide & Simple Icons", "ISC License (Lucide icons) & CC0 (OS distribution marks).", nil)
		},
	)
}
