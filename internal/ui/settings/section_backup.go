package settings

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// backupSectionState holds transient UI signals for the OpenDAL Backup & Sync
// workspace. Saved credentials are NEVER populated into these signals.
type backupSectionState struct {
	// Passphrase editor
	passInput      *ui.Signal[string]
	generatedPass  *ui.Signal[string]
	passSavedTick  *ui.Signal[int]
	passStatusText *ui.Signal[string]

	// Profile wizard
	wizardOpen       *ui.Signal[bool]
	editingID        *ui.Signal[uuid.UUID]
	wizardScheme     *ui.Signal[backup.Scheme]
	wizardName       *ui.Signal[string]
	wizardAutoSync   *ui.Signal[bool]
	wizardRetention  *ui.Signal[string]
	fieldSignals     map[string]*ui.Signal[string]
	wizardRedacted   *ui.Signal[domain.RedactedBackupSecret]
	testStatusText   *ui.Signal[string]
	testStatusTone   *ui.Signal[theme.Tone]
	wizardErrorText  *ui.Signal[string]
	syncBusy         *ui.Signal[bool]
	lastSyncSummary  *ui.Signal[string]

	// Legacy Tamio iCloud v2 importer
	legacyJSON       *ui.Signal[string]
	legacyPassphrase *ui.Signal[string]
	legacyStatusText *ui.Signal[string]
	legacyStatusTone *ui.Signal[theme.Tone]
}

func newBackupSectionState(app *state.AppState) *backupSectionState {
	allKeys := []string{
		"endpoint", "bucket", "bucket_id", "region", "root",
		"username", "access_key_id", "client_id",
		"secret_access_key", "password", "private_key", "refresh_token", "client_secret",
	}
	fieldSigs := make(map[string]*ui.Signal[string], len(allKeys))
	for _, k := range allKeys {
		fieldSigs[k] = ui.NewSignal("")
	}
	return &backupSectionState{
		passInput:        ui.NewSignal(""),
		generatedPass:    ui.NewSignal(""),
		passSavedTick:    ui.NewSignal(0),
		passStatusText:   ui.NewSignal(""),
		wizardOpen:       ui.NewSignal(false),
		editingID:        ui.NewSignal(uuid.Nil),
		wizardScheme:     ui.NewSignal(backup.SchemeS3),
		wizardName:       ui.NewSignal(""),
		wizardAutoSync:   ui.NewSignal(true),
		wizardRetention:  ui.NewSignal("10"),
		fieldSignals:     fieldSigs,
		wizardRedacted:   ui.NewSignal(domain.RedactedBackupSecret{}),
		testStatusText:   ui.NewSignal(""),
		testStatusTone:   ui.NewSignal(theme.ToneNeutral),
		wizardErrorText:  ui.NewSignal(""),
		syncBusy:         ui.NewSignal(false),
		lastSyncSummary:  ui.NewSignal(""),
		legacyJSON:       ui.NewSignal(""),
		legacyPassphrase: ui.NewSignal(""),
		legacyStatusText: ui.NewSignal(""),
		legacyStatusTone: ui.NewSignal(theme.ToneNeutral),
	}
}

func (vm *backupSectionState) clearFieldSignals() {
	for _, sig := range vm.fieldSignals {
		sig.Set("")
	}
}

func (vm *backupSectionState) openNewWizard(scheme backup.Scheme) {
	vm.clearFieldSignals()
	vm.editingID.Set(uuid.Nil)
	vm.wizardScheme.Set(scheme)
	vm.wizardName.Set("")
	vm.wizardAutoSync.Set(true)
	vm.wizardRetention.Set("10")
	vm.wizardRedacted.Set(domain.RedactedBackupSecret{})
	vm.testStatusText.Set("")
	vm.wizardErrorText.Set("")
	vm.wizardOpen.Set(true)
}

func (vm *backupSectionState) openEditWizard(app *state.AppState, p domain.BackupProfile) {
	vm.clearFieldSignals()
	vm.editingID.Set(p.ID)
	parsed, err := backup.ParseScheme(p.Scheme)
	if err != nil {
		parsed = backup.SchemeS3
	}
	vm.wizardScheme.Set(parsed)
	vm.wizardName.Set(p.Name)
	vm.wizardAutoSync.Set(p.AutoSync)
	ret := p.RetentionCount
	if ret <= 0 {
		ret = 10
	}
	vm.wizardRetention.Set(strconv.Itoa(ret))

	// Populate ONLY non-secret fields; secrets stay blank (write-only).
	for k, v := range ProfileToNonSecretValues(p) {
		if sig, ok := vm.fieldSignals[k]; ok {
			sig.Set(v)
		}
	}
	redacted, _ := app.BackupSecretStatus(p.ID)
	vm.wizardRedacted.Set(redacted)
	vm.testStatusText.Set("")
	vm.wizardErrorText.Set("")
	vm.wizardOpen.Set(true)
}

func (vm *backupSectionState) collectValues() map[string]string {
	out := make(map[string]string, len(vm.fieldSignals))
	for k, sig := range vm.fieldSignals {
		out[k] = sig.Peek()
	}
	return out
}

func (vm *backupSectionState) buildWithPreservedSecrets(app *state.AppState) (domain.BackupProfile, domain.BackupSecret, error) {
	existingID := vm.editingID.Peek()
	profile, secret, err := BuildProfileAndSecret(
		existingID,
		vm.wizardScheme.Peek(),
		vm.wizardName.Peek(),
		vm.wizardAutoSync.Peek(),
		vm.wizardRetention.Peek(),
		vm.collectValues(),
	)
	if err != nil {
		return domain.BackupProfile{}, domain.BackupSecret{}, err
	}
	// When editing an existing profile, blank secret fields keep existing stored credentials
	// inside VaultStore without ever exposing them back to UI signals.
	if existingID != uuid.Nil {
		if prev, err := app.Vault().BackupSecret(existingID); err == nil {
			if secret.SecretAccessKey == "" {
				secret.SecretAccessKey = prev.SecretAccessKey
			}
			if secret.Password == "" {
				secret.Password = prev.Password
			}
			if secret.PrivateKey == "" {
				secret.PrivateKey = prev.PrivateKey
			}
			if secret.RefreshToken == "" {
				secret.RefreshToken = prev.RefreshToken
			}
			if secret.ClientSecret == "" {
				secret.ClientSecret = prev.ClientSecret
			}
			if secret.Passphrase == "" {
				secret.Passphrase = prev.Passphrase
			}
		}
	}
	return profile, secret, nil
}

func syncStatusTone(st domain.BackupSyncStatus) theme.Tone {
	switch st {
	case domain.BackupStatusSynced:
		return theme.ToneOK
	case domain.BackupStatusSyncing:
		return theme.ToneAccent
	case domain.BackupStatusLocked:
		return theme.ToneWarn
	case domain.BackupStatusFailed, domain.BackupStatusUnreadable:
		return theme.ToneDanger
	default:
		return theme.ToneNeutral
	}
}

func syncStatusLabel(app *state.AppState, st domain.BackupSyncStatus) string {
	switch st {
	case domain.BackupStatusOff:
		return app.T(i18n.KeyBackupStatusOff)
	case domain.BackupStatusIdle:
		return app.T(i18n.KeyBackupStatusIdle)
	case domain.BackupStatusSyncing:
		return app.T(i18n.KeyBackupStatusSyncing)
	case domain.BackupStatusSynced:
		return app.T(i18n.KeyBackupStatusSynced)
	case domain.BackupStatusLocked:
		return app.T(i18n.KeyBackupStatusLocked)
	case domain.BackupStatusUnreadable:
		return tr(app, "Unreadable", "数据无法解密")
	case domain.BackupStatusFailed:
		return app.T(i18n.KeyBackupStatusFailed)
	default:
		return string(st)
	}
}

func renderBackupSection(app *state.AppState, vm *backupSectionState) {
	renderSyncOverviewCard(app, vm)
	renderPassphraseCard(app, vm)
	renderProfilesCard(app, vm)
	renderLegacyImportCard(app, vm)
}

func renderSyncOverviewCard(app *state.AppState, vm *backupSectionState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return app.T(i18n.KeyBackupTitle) },
			func() string {
				return tr(app,
					"End-to-end encrypted v3 snapshots synced via Apache OpenDAL across S3, WebDAV, SFTP, Local/iCloud Drive, OSS, COS, B2, and OAuth drives.",
					"通过 Apache OpenDAL 将端到端加密 v3 快照同步至 S3、WebDAV、SFTP、本地/iCloud 目录、OSS、COS、B2 及云盘。",
				)
			},
			func() {
				theme.Button(func() string {
					if vm.syncBusy.Get() {
						return app.T(i18n.KeyBackupStatusSyncing)
					}
					return app.T(i18n.KeyBackupSyncNow)
				}, theme.ButtonPrimary, func() {
					if vm.syncBusy.Peek() {
						return
					}
					vm.syncBusy.Set(true)
					res, err := app.TriggerSync(context.Background())
					vm.syncBusy.Set(false)
					if err != nil {
						vm.lastSyncSummary.Set(err.Error())
						app.ShowToast(err.Error(), theme.ToneDanger)
						return
					}
					summary := fmt.Sprintf("Snapshot %s (%d remote heads merged, %d pruned)",
						res.SnapshotID, res.RemoteHeads, res.PrunedCount)
					vm.lastSyncSummary.Set(summary)
					app.ShowToast(trNow(app, "Backup synced", "备份同步完成"), theme.ToneOK)
				})
			},
		)

		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone {
				return syncStatusTone(app.SyncStatus.Get().Status)
			}, 10)
			ui.Text(func() string {
				return syncStatusLabel(app, app.SyncStatus.Get().Status)
			}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
			ui.Text(func() string {
				st := app.SyncStatus.Get()
				if st.LastSyncedAt != nil {
					return tr(app, "Last synced: ", "上次同步：") + st.LastSyncedAt.Local().Format(time.RFC3339)
				}
				return tr(app, "Not synced yet", "尚未同步")
			}).Style(theme.MutedStyle)
		})

		ui.Show(func() bool {
			st := app.SyncStatus.Get()
			return st.SnapshotID != "" || st.Message != "" || vm.lastSyncSummary.Get() != ""
		}, func() {
			ui.Text(func() string {
				st := app.SyncStatus.Get()
				if st.Message != "" {
					return st.Message
				}
				if msg := vm.lastSyncSummary.Get(); msg != "" {
					return msg
				}
				return tr(app, "Latest snapshot: ", "最新快照：") + st.SnapshotID
			}).Style(theme.MutedStyle)
		})

		ui.Box().Style(theme.DividerStyle)

		ui.Text(func() string {
			return tr(app, "Synced Data Categories (7)", "同步数据类型（7 项）")
		}).Style(theme.BodyStyle, s.FontWeight(s.Semibold))

		ui.Row().Style(rowWrapStyle).Children(func() {
			renderSyncKindToggle(app, "Servers", "服务器",
				func(k domain.SyncKindToggles) bool { return k.Servers },
				func(k *domain.SyncKindToggles, v bool) { k.Servers = v })
			renderSyncKindToggle(app, "Identities", "身份凭证",
				func(k domain.SyncKindToggles) bool { return k.Identities },
				func(k *domain.SyncKindToggles, v bool) { k.Identities = v })
			renderSyncKindToggle(app, "Snippets", "代码片段",
				func(k domain.SyncKindToggles) bool { return k.Snippets },
				func(k *domain.SyncKindToggles, v bool) { k.Snippets = v })
			renderSyncKindToggle(app, "Port Forwards", "端口转发",
				func(k domain.SyncKindToggles) bool { return k.PortForwards },
				func(k *domain.SyncKindToggles, v bool) { k.PortForwards = v })
			renderSyncKindToggle(app, "Known Hosts", "已知主机",
				func(k domain.SyncKindToggles) bool { return k.KnownHosts },
				func(k *domain.SyncKindToggles, v bool) { k.KnownHosts = v })
			renderSyncKindToggle(app, "Settings", "应用设置",
				func(k domain.SyncKindToggles) bool { return k.Settings },
				func(k *domain.SyncKindToggles, v bool) { k.Settings = v })
			renderSyncKindToggle(app, "Activity", "智能体活动",
				func(k domain.SyncKindToggles) bool { return k.Activity },
				func(k *domain.SyncKindToggles, v bool) { k.Activity = v })
		})
	})
}

func renderSyncKindToggle(
	app *state.AppState,
	labelEN, labelZH string,
	get func(domain.SyncKindToggles) bool,
	set func(*domain.SyncKindToggles, bool),
) {
	ui.Button(func() string {
		on := get(app.Preferences.Get().SyncKinds)
		prefix := "[ ] "
		if on {
			prefix = "[x] "
		}
		return prefix + tr(app, labelEN, labelZH)
	}).Style(
		s.PaddingX(theme.SpaceMD),
		s.PaddingY(theme.SpaceXS),
		s.Radius(theme.RadiusPill),
		s.BorderWidth(1),
		s.FontSize(theme.FontSM),
		s.BorderColor(func() s.Color {
			if get(app.Preferences.Get().SyncKinds) {
				return s.Palette.Accent
			}
			return s.Palette.Border
		}),
		s.Background(func() s.Color {
			if get(app.Preferences.Get().SyncKinds) {
				return s.Palette.Selection
			}
			return s.Palette.Background
		}),
		s.TextColor(func() s.Color {
			if get(app.Preferences.Get().SyncKinds) {
				return s.Palette.Text
			}
			return s.Palette.TextMuted
		}),
	).OnClick(func() {
		next := !get(app.Preferences.Peek().SyncKinds)
		if err := app.UpdatePreferences(func(p *domain.Preferences) {
			set(&p.SyncKinds, next)
		}); err != nil {
			app.ShowToast(err.Error(), theme.ToneDanger)
		}
	})
}

func renderPassphraseCard(app *state.AppState, vm *backupSectionState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "End-to-End Encryption Passphrase", "端到端加密口令") },
			func() string {
				return tr(app,
					"Derived with Argon2id + HKDF-SHA256 + AES-256-GCM. Stored strictly in OS secure credential storage.",
					"使用 Argon2id + HKDF-SHA256 + AES-256-GCM 派生密钥，仅存于系统安全凭据库。",
				)
			},
			func() {
				theme.Badge(func() string {
					_ = vm.passSavedTick.Get()
					if app.HasSyncPassphrase() {
						return tr(app, "Passphrase Set", "已设置口令")
					}
					return tr(app, "Not Set", "未设置")
				}, theme.ToneAccent)
			},
		)

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(func() string { return tr(app, "New / Update Sync Passphrase (min 8 chars)", "设置或更新同步口令（至少 8 位）") }).Style(theme.MutedStyle)
			ui.TextInput(vm.passInput).
				Password(true).
				Placeholder(func() string { return tr(app, "Enter passphrase or generate 6×4 key", "输入口令或点击生成 6×4 密钥") }).
				Style(inputStyle)
		})

		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.Button(func() string { return tr(app, "Generate 6×4 Passphrase", "生成 6×4 随机口令") }, theme.ButtonSecondary, func() {
				pass, err := app.GenerateSyncPassphrase()
				if err != nil {
					vm.passStatusText.Set(err.Error())
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				vm.passInput.Set(pass)
				vm.generatedPass.Set(pass)
				vm.passStatusText.Set(trNow(app, "Generated new passphrase — save it in your password manager, then click Save Passphrase.", "已生成新口令，请妥善保存后点击“保存口令”。"))
			})
			theme.Button(func() string { return tr(app, "Save Passphrase", "保存口令") }, theme.ButtonPrimary, func() {
				pass := vm.passInput.Peek()
				if err := app.SetSyncPassphrase(pass); err != nil {
					vm.passStatusText.Set(err.Error())
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				vm.passInput.Set("")
				vm.passSavedTick.Set(vm.passSavedTick.Peek() + 1)
				vm.passStatusText.Set(trNow(app, "Sync passphrase saved securely.", "同步口令已安全保存。"))
				app.ShowToast(trNow(app, "Sync passphrase saved", "同步口令已保存"), theme.ToneOK)
			})
		})

		ui.Show(func() bool { return vm.generatedPass.Get() != "" }, func() {
			ui.Row().Style(codeBlockStyle, s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(vm.generatedPass.Get).Style(theme.MonoStyle)
				theme.Button(func() string { return tr(app, "Copy & Hide", "复制并隐藏") }, theme.ButtonGhost, func() {
					mygo.Clipboard.WriteText(vm.generatedPass.Peek())
					vm.generatedPass.Set("")
					app.ShowToast(trNow(app, "Passphrase copied to clipboard", "口令已复制到剪贴板"), theme.ToneOK)
				})
			})
		})

		ui.Show(func() bool { return vm.passStatusText.Get() != "" }, func() {
			ui.Text(vm.passStatusText.Get).Style(theme.MutedStyle)
		})
	})
}

func renderProfilesCard(app *state.AppState, vm *backupSectionState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "OpenDAL Storage Backends", "OpenDAL 存储后端") },
			func() string {
				return tr(app,
					"Tier 1 direct backends (S3, WebDAV, FS/iCloud, SFTP, OSS, COS, B2) and Tier 2 OAuth2 drives (Google Drive, Dropbox, OneDrive).",
					"Tier 1 直连后端（S3、WebDAV、本地/iCloud、SFTP、OSS、COS、B2）及 Tier 2 OAuth2 云盘（Google Drive、Dropbox、OneDrive）。",
				)
			},
			func() {
				theme.Button(func() string { return tr(app, "Add Backend", "添加后端") }, theme.ButtonPrimary, func() {
					vm.openNewWizard(backup.SchemeS3)
				})
			},
		)

		ui.Show(func() bool { return len(app.BackupProfiles.Get()) == 0 }, func() {
			theme.EmptyState(
				func() string { return tr(app, "No backup backends configured", "尚未配置任何备份后端") },
				func() string {
					return tr(app,
						"Add an S3, WebDAV, iCloud Drive folder, SFTP, OSS, COS, or B2 target to enable encrypted multi-device sync.",
						"添加 S3、WebDAV、iCloud Drive 目录、SFTP、OSS、COS 或 B2 后端即可开启多设备加密同步。",
					)
				},
				func() {
					theme.Button(func() string { return tr(app, "Configure First Backend", "配置首个后端") }, theme.ButtonSecondary, func() {
						vm.openNewWizard(backup.SchemeS3)
					})
				},
			)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceSM)).Children(func() {
				ui.For(app.BackupProfiles.Get, func(p domain.BackupProfile) uuid.UUID { return p.ID }, func(p domain.BackupProfile) {
					prof := p
					renderProfileRow(app, vm, prof)
				})
			})
		})

		ui.Show(vm.wizardOpen.Get, func() {
			ui.Box().Style(theme.DividerStyle)
			renderProfileWizard(app, vm)
		})
	})
}

func renderProfileRow(app *state.AppState, vm *backupSectionState, prof domain.BackupProfile) {
	desc, _ := backup.Scheme(prof.Scheme).Descriptor()
	redacted, hasSec := app.BackupSecretStatus(prof.ID)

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
				ui.Text(prof.Name).Style(theme.BodyStyle, s.FontWeight(s.Semibold))
				theme.Badge(strings.ToUpper(prof.Scheme), theme.ToneAccent)
				if desc.Tier == 2 {
					theme.Badge("OAuth2", theme.ToneWarn)
				}
				if hasSec && HasAnyConfiguredSecret(redacted) {
					theme.Badge(func() string { return tr(app, "Credentials Configured", "凭据已配置") }, theme.ToneOK)
				}
				ui.Show(func() bool {
					activeID := app.SyncStatus.Get().ActiveProfileID
					return activeID != nil && *activeID == prof.ID
				}, func() {
					theme.Badge(func() string { return tr(app, "Active", "当前使用") }, theme.ToneOK)
				})
			})
			ui.Text(profileTargetSummary(prof)).Style(theme.MutedStyle)
		})

		ui.Row().Style(rowCenterGapStyle).Children(func() {
			theme.Button(func() string { return tr(app, "Use Active", "设为当前") }, theme.ButtonSecondary, func() {
				if err := app.SetActiveBackupProfile(prof.ID); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				app.ShowToast(trNow(app, "Active backend updated", "已切换当前备份后端"), theme.ToneOK)
			})
			theme.Button(func() string { return tr(app, "Edit", "编辑") }, theme.ButtonGhost, func() {
				vm.openEditWizard(app, prof)
			})
			theme.Button(func() string { return app.T(i18n.KeyCommonDelete) }, theme.ButtonDanger, func() {
				if err := app.DeleteBackupProfile(prof.ID); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				if vm.editingID.Peek() == prof.ID {
					vm.wizardOpen.Set(false)
				}
				app.ShowToast(trNow(app, "Backup profile deleted", "已删除备份配置"), theme.ToneNeutral)
			})
		})
	})
}

func renderProfileWizard(app *state.AppState, vm *backupSectionState) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceMD)).Children(func() {
		ui.Text(func() string {
			if vm.editingID.Get() == uuid.Nil {
				return tr(app, "New OpenDAL Backup Profile", "新建 OpenDAL 备份配置")
			}
			return tr(app, "Edit OpenDAL Backup Profile", "编辑 OpenDAL 备份配置")
		}).Style(theme.SectionTitleStyle)

		// Scheme selector across all 10 OpenDAL schemes (Tier 1 + Tier 2)
		ui.Row().Style(rowWrapStyle).Children(func() {
			for _, desc := range backup.SupportedSchemes() {
				d := desc
				label := strings.ToUpper(string(d.Scheme))
				if d.Tier == 2 {
					label += " (OAuth2)"
				}
				ui.Button(label).Style(
					s.PaddingX(theme.SpaceMD),
					s.PaddingY(theme.SpaceXS),
					s.Radius(theme.RadiusPill),
					s.BorderWidth(1),
					s.FontSize(theme.FontSM),
					s.BorderColor(func() s.Color {
						if vm.wizardScheme.Get() == d.Scheme {
							return s.Palette.Accent
						}
						return s.Palette.Border
					}),
					s.Background(func() s.Color {
						if vm.wizardScheme.Get() == d.Scheme {
							return s.Palette.Selection
						}
						return s.Palette.Background
					}),
					s.TextColor(func() s.Color {
						if vm.wizardScheme.Get() == d.Scheme {
							return s.Palette.Text
						}
						return s.Palette.TextMuted
					}),
				).OnClick(func() {
					vm.wizardScheme.Set(d.Scheme)
					vm.testStatusText.Set("")
					vm.wizardErrorText.Set("")
				})
			}
		})

		ui.Text(func() string {
			d, ok := vm.wizardScheme.Get().Descriptor()
			if !ok {
				return ""
			}
			if d.Tier == 2 {
				return d.DisplayName + " — " + tr(app, "OAuth2 token-backed backend", "OAuth2 令牌驱动后端")
			}
			return d.DisplayName
		}).Style(theme.MutedStyle)

		// Common profile fields
		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(func() string { return tr(app, "Profile Name", "配置名称") }).Style(theme.MutedStyle)
			ui.TextInput(vm.wizardName).
				Placeholder(func() string { return tr(app, "e.g. Cloudflare R2 Primary", "例如：坚果云 / R2 主备份") }).
				Style(inputStyle)
		})

		// Dynamic scheme-specific fields
		ui.DynamicOn(vm.wizardScheme.Get, func(sc backup.Scheme) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.SpaceMD)).Children(func() {
				for _, spec := range SchemeFields(sc) {
					sp := spec
					sig := vm.fieldSignals[sp.Key]
					if sig == nil {
						continue
					}
					renderSchemeField(app, vm, sc, sp, sig)
				}
			})
		})

		// Retention & Auto-Sync row
		ui.Row().Style(rowWrapStyle).Children(func() {
			ui.Column().Style(s.Width(180), s.Gap(theme.SpaceXS)).Children(func() {
				ui.Text(func() string { return tr(app, "Retention Snapshots", "保留快照数量") }).Style(theme.MutedStyle)
				ui.TextInput(vm.wizardRetention).Placeholder("10").Style(inputStyle)
			})
			ui.Button(func() string {
				if vm.wizardAutoSync.Get() {
					return "[x] " + tr(app, "Auto-Sync on Changes", "变更时自动同步")
				}
				return "[ ] " + tr(app, "Auto-Sync on Changes", "变更时自动同步")
			}).Style(
				s.PaddingX(theme.SpaceMD),
				s.PaddingY(theme.SpaceSM),
				s.Radius(theme.RadiusMD),
				s.BorderWidth(1),
				s.BorderColor(s.Palette.Border),
				s.Background(s.Palette.Background),
				s.TextColor(s.Palette.Text),
			).OnClick(func() {
				vm.wizardAutoSync.Set(!vm.wizardAutoSync.Peek())
			})
		})

		ui.Show(func() bool { return vm.testStatusText.Get() != "" }, func() {
			ui.Text(vm.testStatusText.Get).Style(s.FontSize(theme.FontSM), s.TextColor(func() s.Color {
				return theme.ToneColor(vm.testStatusTone.Get())
			}))
		})

		ui.Show(func() bool { return vm.wizardErrorText.Get() != "" }, func() {
			ui.Text(vm.wizardErrorText.Get).Style(s.FontSize(theme.FontSM), s.TextColor(s.Palette.Danger))
		})

		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.Button(func() string { return tr(app, "Test Connection", "测试连接") }, theme.ButtonSecondary, func() {
				vm.wizardErrorText.Set("")
				profile, secret, err := vm.buildWithPreservedSecrets(app)
				if err != nil {
					vm.testStatusTone.Set(theme.ToneDanger)
					vm.testStatusText.Set(err.Error())
					return
				}
				start := time.Now()
				if err := app.TestBackupProfile(context.Background(), profile, secret); err != nil {
					vm.testStatusTone.Set(theme.ToneDanger)
					vm.testStatusText.Set(trNow(app, "Connection failed: ", "连接失败：") + err.Error())
					return
				}
				vm.testStatusTone.Set(theme.ToneOK)
				vm.testStatusText.Set(fmt.Sprintf("%s (%dms)",
					trNow(app, "Connected successfully", "连接测试成功"),
					time.Since(start).Milliseconds(),
				))
			})
			theme.Button(func() string { return app.T(i18n.KeyCommonSave) }, theme.ButtonPrimary, func() {
				vm.wizardErrorText.Set("")
				profile, secret, err := vm.buildWithPreservedSecrets(app)
				if err != nil {
					vm.wizardErrorText.Set(err.Error())
					return
				}
				if err := app.SaveBackupProfile(profile, secret); err != nil {
					vm.wizardErrorText.Set(err.Error())
					return
				}
				// Clear write-only secret inputs immediately after saving.
				vm.clearFieldSignals()
				vm.wizardOpen.Set(false)
				app.ShowToast(trNow(app, "Backup profile saved", "备份配置已保存"), theme.ToneOK)
			})
			theme.Button(func() string { return app.T(i18n.KeyCommonCancel) }, theme.ButtonGhost, func() {
				vm.clearFieldSignals()
				vm.wizardOpen.Set(false)
			})
		})
	})
}

func renderSchemeField(
	app *state.AppState,
	vm *backupSectionState,
	sc backup.Scheme,
	sp FieldSpec,
	sig *ui.Signal[string],
) {
	ui.Column().Style(fieldColStyle).Children(func() {
		ui.Row().Style(rowBetweenStyle).Children(func() {
			ui.Text(func() string {
				lbl := sp.Label(app.Locale.Get())
				if sp.Required {
					return lbl + " *"
				}
				return lbl
			}).Style(theme.MutedStyle)

			if sp.Secret {
				ui.Show(func() bool {
					return SecretFieldConfigured(vm.wizardRedacted.Get(), sp.Key)
				}, func() {
					theme.Badge(func() string {
						return tr(app, "Configured (leave blank to keep)", "已配置（留空保持不变）")
					}, theme.ToneOK)
				})
			}

			if sc == backup.SchemeFS && sp.Key == "root" {
				theme.Button(func() string { return tr(app, "Choose Folder...", "选择目录...") }, theme.ButtonGhost, func() {
					c := ui.Current()
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Title:             "Choose Backup Folder",
							Directory:         true,
							CreateDirectories: true,
						})
						if err == nil && len(paths) > 0 {
							chosen := paths[0]
							c.Post(func() { sig.Set(chosen) })
						}
					}()
				})
			}
		})

		if sp.Multiline {
			ui.TextArea(sig).Placeholder(sp.Placeholder).Lines(3, 6).Style(textAreaStyle)
		} else {
			inp := ui.TextInput(sig).Placeholder(sp.Placeholder)
			if sp.Secret {
				inp.Password(true)
			}
			inp.Style(inputStyle)
		}

		if sp.HelpEN != "" {
			ui.Text(func() string { return sp.Help(app.Locale.Get()) }).Style(theme.MutedStyle)
		}
	})
}

func renderLegacyImportCard(app *state.AppState, vm *backupSectionState) {
	theme.Card(func() {
		theme.SectionHeader(
			func() string { return tr(app, "Migrate from Legacy Tamio iCloud Backup (v2)", "从旧版 Tamio iCloud 备份 (v2) 迁移") },
			func() string {
				return tr(app,
					"Decrypt a legacy Tamio v0.2.21 SyncEnvelope v2 JSON blob (PBKDF2-SHA256 + raw DEFLATE + AES-256-GCM) and merge via LWW.",
					"解密旧版 Tamio v0.2.21 SyncEnvelope v2 JSON 数据并按 LWW 规则安全合并到本地保险库。",
				)
			},
			func() {
				theme.Button(func() string { return tr(app, "Load v2 JSON File...", "选择 v2 JSON 文件...") }, theme.ButtonSecondary, func() {
					c := ui.Current()
					go func() {
						paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
							Title: "Select Legacy Tamio v2 JSON",
						})
						if err != nil || len(paths) == 0 {
							return
						}
						raw, err := os.ReadFile(paths[0])
						if err != nil {
							errMsg := err.Error()
							c.Post(func() {
								vm.legacyStatusTone.Set(theme.ToneDanger)
								vm.legacyStatusText.Set(errMsg)
							})
							return
						}
						content := string(raw)
						c.Post(func() { vm.legacyJSON.Set(content) })
					}()
				})
			},
		)

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(func() string { return tr(app, "Legacy SyncEnvelope v2 JSON", "旧版 SyncEnvelope v2 JSON") }).Style(theme.MutedStyle)
			ui.TextArea(vm.legacyJSON).
				Placeholder(`{"version":2,"salt":"...","rounds":600000,"sealed":"..."}`).
				Lines(3, 6).
				Style(textAreaStyle)
		})

		ui.Column().Style(fieldColStyle).Children(func() {
			ui.Text(func() string { return tr(app, "Legacy iCloud Sync Passphrase", "旧版 iCloud 同步口令") }).Style(theme.MutedStyle)
			ui.TextInput(vm.legacyPassphrase).
				Password(true).
				Placeholder(func() string { return tr(app, "xxxx-xxxx-xxxx-xxxx-xxxx-xxxx", "输入旧版同步口令") }).
				Style(inputStyle)
		})

		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.Button(func() string { return tr(app, "Import Legacy v2 Backup", "导入旧版 v2 备份") }, theme.ButtonPrimary, func() {
				raw := strings.TrimSpace(vm.legacyJSON.Peek())
				pass := vm.legacyPassphrase.Peek()
				if raw == "" || pass == "" {
					vm.legacyStatusTone.Set(theme.ToneDanger)
					vm.legacyStatusText.Set(trNow(app, "Both legacy v2 JSON and passphrase are required.", "请同时提供旧版 v2 JSON 和同步口令。"))
					return
				}
				res, err := app.ImportLegacyV2(context.Background(), pass, []byte(raw))
				if err != nil {
					vm.legacyStatusTone.Set(theme.ToneDanger)
					vm.legacyStatusText.Set(err.Error())
					app.ShowToast(err.Error(), theme.ToneDanger)
					return
				}
				vm.legacyPassphrase.Set("")
				summary := fmt.Sprintf(
					"Imported legacy v2: %d servers, %d identities, %d snippets, %d forwards, %d known hosts, %d activity entries",
					len(res.Changes.Machines),
					len(res.Changes.Identities),
					len(res.Changes.Snippets),
					len(res.Changes.PortForwards),
					len(res.Changes.KnownHosts),
					len(res.Changes.Activity),
				)
				vm.legacyStatusTone.Set(theme.ToneOK)
				vm.legacyStatusText.Set(summary)
				app.ShowToast(trNow(app, "Legacy v2 backup imported", "旧版 v2 备份已导入"), theme.ToneOK)
			})
		})

		ui.Show(func() bool { return vm.legacyStatusText.Get() != "" }, func() {
			ui.Text(vm.legacyStatusText.Get).Style(s.FontSize(theme.FontSM), s.TextColor(func() s.Color {
				return theme.ToneColor(vm.legacyStatusTone.Get())
			}))
		})
	})
}
