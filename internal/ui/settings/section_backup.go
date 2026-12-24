package settings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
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
	wizardOpen      *ui.Signal[bool]
	editingID       *ui.Signal[uuid.UUID]
	wizardScheme    *ui.Signal[backup.Scheme]
	wizardName      *ui.Signal[string]
	wizardAutoSync  *ui.Signal[bool]
	wizardRetention *ui.Signal[string]
	fieldSignals    map[string]*ui.Signal[string]
	wizardRedacted  *ui.Signal[domain.RedactedBackupSecret]
	testStatusText  *ui.Signal[string]
	testStatusTone  *ui.Signal[theme.Tone]
	testBusy        *ui.Signal[bool]
	wizardErrorText *ui.Signal[string]
	syncBusy        *ui.Signal[bool]
	lastSyncSummary *ui.Signal[string]

	// Legacy Tamio iCloud v2 importer
	legacyJSON       *ui.Signal[string]
	legacyPassphrase *ui.Signal[string]
	legacyBusy       *ui.Signal[bool]
	legacyStatusText *ui.Signal[string]
	legacyStatusTone *ui.Signal[theme.Tone]

	// Phones: the page below Backup, and a pending confirmation.
	mobilePage *ui.Signal[string]
	confirm    *ui.Signal[*theme.Confirm]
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
		testBusy:         ui.NewSignal(false),
		wizardErrorText:  ui.NewSignal(""),
		syncBusy:         ui.NewSignal(false),
		lastSyncSummary:  ui.NewSignal(""),
		legacyJSON:       ui.NewSignal(""),
		legacyPassphrase: ui.NewSignal(""),
		legacyBusy:       ui.NewSignal(false),
		legacyStatusText: ui.NewSignal(""),
		legacyStatusTone: ui.NewSignal(theme.ToneNeutral),
		mobilePage:       ui.NewSignal(backupPageOverview),
		confirm:          ui.NewSignal[*theme.Confirm](nil),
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
	name := vm.wizardName.Peek()
	if strings.TrimSpace(name) == "" {
		// A name only tells several storages apart; don't fail setup over it.
		name = strings.ToUpper(string(vm.wizardScheme.Peek()))
	}
	profile, secret, err := BuildProfileAndSecret(
		existingID,
		vm.wizardScheme.Peek(),
		name,
		vm.wizardAutoSync.Peek(),
		vm.wizardRetention.Peek(),
		vm.collectValues(),
	)
	if err != nil {
		return domain.BackupProfile{}, domain.BackupSecret{}, err
	}
	// When editing an existing profile, blank secret fields keep existing stored credentials
	// ONLY if the target identity (scheme, endpoint, bucket, username, access key, client ID)
	// has not changed — preventing stored credentials from being sent to a redirected endpoint.
	if existingID != uuid.Nil {
		prevProfile, prev, pErr := app.BackupProfileWithSecret(existingID)
		sameTarget := pErr == nil &&
			prevProfile.Scheme == profile.Scheme &&
			prevProfile.Endpoint == profile.Endpoint &&
			prevProfile.Bucket == profile.Bucket &&
			prevProfile.Username == profile.Username &&
			prevProfile.AccessKeyID == profile.AccessKeyID &&
			prevProfile.ClientID == profile.ClientID
		if sameTarget {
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

func renderBackupSection(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	renderSyncOverviewGroup(app, vm, loc)
	renderProfilesGroup(app, vm, loc)
	renderPassphraseGroup(app, vm, loc)
	renderLegacyImportGroup(app, vm, loc)
}

func (vm *backupSectionState) syncNow(app *state.AppState) {
	if vm.syncBusy.Peek() {
		return
	}
	uiCtx := ui.Current()
	vm.syncBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		res, err := app.TriggerSync(ctx)
		uiCtx.Post(func() {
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
	}()
}

func syncNowButton(app *state.AppState, vm *backupSectionState) ui.Element {
	return theme.ButtonWith(func() string {
		if vm.syncBusy.Get() {
			return app.T(i18n.KeyBackupStatusSyncing)
		}
		return app.T(i18n.KeyBackupSyncNow)
	}, theme.IconRefreshCW, theme.ButtonPrimary, theme.ButtonRegular, func() { vm.syncNow(app) })
}

func lastSyncedText(app *state.AppState) string {
	st := app.SyncStatus.Get()
	if st.LastSyncedAt != nil {
		return tr(app, "Last synced ", "上次同步 ") + st.LastSyncedAt.Local().Format("15:04:05")
	}
	return tr(app, "Not synced yet", "尚未同步")
}

// syncDetailText is the line below the status: a failure, the last result,
// or the latest snapshot; empty when there is nothing to report.
func syncDetailText(app *state.AppState, vm *backupSectionState) string {
	st := app.SyncStatus.Get()
	if st.Message != "" {
		return st.Message
	}
	if msg := vm.lastSyncSummary.Get(); msg != "" {
		return msg
	}
	if st.SnapshotID == "" {
		return ""
	}
	return tr(app, "Latest snapshot: ", "最新快照：") + st.SnapshotID
}

func renderSyncOverviewGroup(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	rows := []func(){
		// Status row
		func() {
			theme.FormRow(
				trLoc(loc, "Sync Status", "同步状态"),
				trLoc(loc,
					"End-to-end encrypted v3 snapshots synced across S3, WebDAV, SFTP, Local/iCloud Drive, OSS, COS, B2, and OAuth2 drives.",
					"通过 Apache OpenDAL 将端到端加密 v3 快照同步至 S3、WebDAV、SFTP、本地/iCloud、OSS、COS、B2 及云盘。",
				),
				func() {
					ui.Column().Style(s.Align(s.End), s.Gap(2)).Children(func() {
						ui.Row().Style(rowCenterGapStyle).Children(func() {
							theme.DynamicStatusDot(func() theme.Tone {
								return syncStatusTone(app.SyncStatus.Get().Status)
							}, 8)
							ui.Text(func() string {
								return syncStatusLabel(app, app.SyncStatus.Get().Status)
							}).Style(theme.FBodyStrong)
						})
						ui.Text(func() string { return lastSyncedText(app) }).Style(theme.FHelp, theme.FTabular)
					})
				},
			)
			ui.Show(func() bool { return syncDetailText(app, vm) != "" }, func() {
				ui.Box().Style(s.Width(s.Fill), s.PaddingBottom(theme.S3)).Children(func() {
					ui.Text(func() string { return syncDetailText(app, vm) }).Style(theme.FHelp, s.Font("monospace"))
				})
			})
		},
	}
	renderGroup(
		trLoc(loc, "Apache OpenDAL Encrypted Sync", "Apache OpenDAL 端到端加密同步"),
		func() { syncNowButton(app, vm) },
		append(rows, syncKindRows(app, loc)...)...,
	)
}

// syncKindRows returns the 7 SyncKind switch rows (Tamio CloudSyncSettings fidelity).
func syncKindRows(app *state.AppState, loc i18n.Locale) []func() {
	return []func(){
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Servers", "服务器",
				"Addresses, names, groups and comments.", "服务器地址、名称、分组与备注。",
				func(k domain.SyncKindToggles) bool { return k.Servers },
				func(k *domain.SyncKindToggles, v bool) { k.Servers = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Identities", "身份凭证",
				"User names, passwords and private keys.", "用户名、密码与私钥（端到端加密）。",
				func(k domain.SyncKindToggles) bool { return k.Identities },
				func(k *domain.SyncKindToggles, v bool) { k.Identities = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Snippets", "代码片段",
				"Saved commands and their groups.", "保存的命令片段及其分组。",
				func(k domain.SyncKindToggles) bool { return k.Snippets },
				func(k *domain.SyncKindToggles, v bool) { k.Snippets = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Port Forwards", "端口转发",
				"Local and remote forwards, and the server each uses.", "本地与远程转发规则及关联服务器。",
				func(k domain.SyncKindToggles) bool { return k.PortForwards },
				func(k *domain.SyncKindToggles, v bool) { k.PortForwards = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Known Hosts", "已知主机",
				"Trusted SSH host keys synced across devices.", "跨设备同步已信任的 SSH 主机密钥。",
				func(k domain.SyncKindToggles) bool { return k.KnownHosts },
				func(k *domain.SyncKindToggles, v bool) { k.KnownHosts = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Settings", "应用设置",
				"Appearance, terminal preferences, SSH timeout and monitor.", "外观、终端配置、SSH 超时与监控设置。",
				func(k domain.SyncKindToggles) bool { return k.Settings },
				func(k *domain.SyncKindToggles, v bool) { k.Settings = v })
		},
		func() {
			renderSyncKindSwitchRow(app, loc,
				"Activity", "智能体活动",
				"What MCP agents ran on each server across devices.", "跨设备同步 MCP 智能体操作审计记录。",
				func(k domain.SyncKindToggles) bool { return k.Activity },
				func(k *domain.SyncKindToggles, v bool) { k.Activity = v })
		},
	}
}

func renderSyncKindSwitchRow(
	app *state.AppState,
	loc i18n.Locale,
	titleEN, titleZH, descEN, descZH string,
	get func(domain.SyncKindToggles) bool,
	set func(*domain.SyncKindToggles, bool),
) {
	sig := ui.NewSignal(get(app.Preferences.Peek().SyncKinds))
	ui.Watch(func() bool {
		return get(app.Preferences.Get().SyncKinds)
	}, func(want, _ bool) {
		if sig.Peek() != want {
			sig.Set(want)
		}
	})
	title := trLoc(loc, titleEN, titleZH)
	theme.FormRow(title, trLoc(loc, descEN, descZH), func() {
		sw := ui.Switch(sig, "").Label("Sync " + titleEN)
		sw.Style(theme.TouchSwitch)
		sw.OnChange(func() {
			next := sig.Peek()
			if err := app.UpdatePreferences(func(p *domain.Preferences) {
				set(&p.SyncKinds, next)
			}); err != nil {
				sig.Set(!next)
				app.ShowToast(err.Error(), theme.ToneDanger)
			}
		})
	})
}

func renderProfilesGroup(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
		theme.SectionTitle(trLoc(loc, "Storage Profiles", "存储后端配置"), func() {
			theme.ButtonWith(trLoc(loc, "Add Backend", "添加后端"), theme.IconPlus, theme.ButtonSecondary, theme.ButtonSmall, func() {
				vm.openNewWizard(backup.SchemeS3)
			})
		})

		ui.Show(func() bool { return len(app.BackupProfiles.Get()) == 0 }, func() {
			theme.EmptyStateIcon(
				theme.IconCloud,
				trLoc(loc, "No backup backends configured", "尚未配置任何备份后端"),
				trLoc(loc,
					"Add an S3, WebDAV, iCloud Drive folder, SFTP, OSS, COS, B2, or OAuth2 drive target to enable encrypted multi-device sync.",
					"添加 S3、WebDAV、iCloud Drive 目录、SFTP、OSS、COS、B2 或云盘后端即可开启多设备加密同步。",
				),
				trLoc(loc, "Configure First Backend", "配置首个后端"),
				func() { vm.openNewWizard(backup.SchemeS3) },
			)
		}, func() {
			theme.Card(func() {
				ui.Column().Style(s.Width(s.Fill)).Children(func() {
					ui.For(app.BackupProfiles.Get, func(p domain.BackupProfile) uuid.UUID { return p.ID }, func(p domain.BackupProfile) {
						prof := p
						renderProfileRow(app, vm, prof, loc)
					})
				})
			}, groupCardAttrs...)
		})

		// Profile wizard card (all 10 OpenDAL schemes with Lucide provider icons).
		ui.Show(vm.wizardOpen.Get, func() {
			theme.Card(func() {
				renderProfileWizard(app, vm, loc, false)
			})
		})
	})
}

func useProfile(app *state.AppState, id uuid.UUID) {
	if err := app.SetActiveBackupProfile(id); err != nil {
		app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	app.ShowToast(trNow(app, "Active backend updated", "已切换当前备份后端"), theme.ToneOK)
}

func deleteProfile(app *state.AppState, vm *backupSectionState, id uuid.UUID) {
	if err := app.DeleteBackupProfile(id); err != nil {
		app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	if vm.editingID.Peek() == id {
		vm.wizardOpen.Set(false)
	}
	app.ShowToast(trNow(app, "Backup profile deleted", "已删除备份配置"), theme.ToneNeutral)
}

func renderProfileRow(app *state.AppState, vm *backupSectionState, prof domain.BackupProfile, loc i18n.Locale) {
	scheme := backup.Scheme(prof.Scheme)
	desc, _ := scheme.Descriptor()
	redacted, hasSec := app.BackupSecretStatus(prof.ID)
	isActive := func() bool {
		activeID := app.SyncStatus.Get().ActiveProfileID
		return activeID != nil && *activeID == prof.ID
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
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
			theme.SymbolTile(SchemeIcon(scheme), 28, true)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(rowWrapStyle).Children(func() {
					ui.Text(prof.Name).Style(theme.FBodyStrong)
					theme.Tag(strings.ToUpper(prof.Scheme), "", theme.TagAccent)
					if desc.Tier == 2 {
						theme.Tag("OAuth2", "", theme.TagWarning)
					}
					if hasSec && HasAnyConfiguredSecret(redacted) {
						theme.Tag(trLoc(loc, "Credentials Configured", "凭据已配置"), theme.IconLock, theme.TagSuccess)
					}
					ui.Show(isActive, func() {
						theme.Tag(trLoc(loc, "Active", "当前使用"), theme.IconCheck, theme.TagSuccess)
					})
				})
				ui.Text(profileTargetSummary(prof)).Style(
					s.FontSize(theme.FontCaption),
					s.Font("monospace"),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
		})

		ui.Row().Style(rowCenterGapStyle, s.Shrink(0)).Children(func() {
			ui.Show(func() bool { return !isActive() }, func() {
				theme.SmallButton(trLoc(loc, "Use Active", "设为当前"), theme.ButtonSecondary, func() { useProfile(app, prof.ID) })
			})
			theme.IconButton(theme.IconPencil, trLoc(loc, "Edit", "编辑"), theme.ButtonGhost, theme.ButtonRegular, func() {
				vm.openEditWizard(app, prof)
			})
			theme.IconButton(theme.IconTrash, tLoc(app, loc, i18n.KeyCommonDelete), theme.ButtonGhost, theme.ButtonRegular, func() {
				deleteProfile(app, vm, prof.ID)
			})
		})
	})
}

// renderSchemeChips renders all 10 OpenDAL schemes with Lucide provider icons.
func renderSchemeChips(vm *backupSectionState, loc i18n.Locale) {
	ui.Row().Style(rowWrapStyle).Children(func() {
		for _, desc := range backup.SupportedSchemes() {
			d := desc
			label := strings.ToUpper(string(d.Scheme))
			if d.Tier == 2 {
				label += " (OAuth2)"
			}
			isSel := func() bool { return vm.wizardScheme.Get() == d.Scheme }
			ui.ButtonBase().Style(
				s.Height(26),
				s.PaddingX(10),
				s.Radius(theme.RadiusPill),
				s.Direction(s.Horizontal),
				s.Align(s.Center),
				s.Gap(5),
				s.Cursor(s.CursorPointer),
				s.Background(func() s.Color {
					if isSel() {
						return theme.CAccentSolid
					}
					return theme.CFill7
				}),
				s.TextColor(func() s.Color {
					if isSel() {
						return theme.COnAccent
					}
					return s.Palette.Text
				}),
			).OnClick(func() { vm.wizardScheme.Set(d.Scheme) }).Children(func() {
				theme.Icon(SchemeIcon(d.Scheme), 12, s.Color{})
				ui.Text(label).Style(s.FontSize(theme.FontCaption), s.FontWeight(s.Medium), s.SingleLine(true))
			})
		}
	})

	ui.Text(func() string {
		d, ok := vm.wizardScheme.Get().Descriptor()
		if !ok {
			return ""
		}
		if d.Tier == 2 {
			return d.DisplayName + " — " + trLoc(loc, "OAuth2 token-backed backend", "OAuth2 令牌驱动后端")
		}
		return d.DisplayName
	}).Style(theme.FHelp)
}

// renderSchemePicker is the phone's choice of backend: one menu by full
// product name instead of three lines of small chips.
func renderSchemePicker(vm *backupSectionState, loc i18n.Locale) {
	opts := make([]theme.Option[backup.Scheme], 0, 10)
	for _, d := range backup.SupportedSchemes() {
		opts = append(opts, theme.Option[backup.Scheme]{Value: d.Scheme, Label: d.DisplayName, Icon: SchemeIcon(d.Scheme)})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Text(trLoc(loc, "Storage Type", "存储类型")).Style(theme.FHelp)
		theme.Picker(vm.wizardScheme, opts).Style(s.Width(s.Fill)).Label(trLoc(loc, "Storage Type", "存储类型"))
	})
}

// renderProfileWizard renders the backend form. On phones it is a page of its
// own, whose header already names it and leads back.
func renderProfileWizard(app *state.AppState, vm *backupSectionState, loc i18n.Locale, page bool) {
	ui.Watch(vm.wizardScheme.Get, func(backup.Scheme, backup.Scheme) {
		vm.testStatusText.Set("")
		vm.wizardErrorText.Set("")
	})
	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S4)).Children(func() {
		if page {
			renderSchemePicker(vm, loc)
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Text(func() string {
					if vm.editingID.Get() == uuid.Nil {
						return trLoc(loc, "New OpenDAL Backup Profile", "新建 OpenDAL 备份配置")
					}
					return trLoc(loc, "Edit OpenDAL Backup Profile", "编辑 OpenDAL 备份配置")
				}).Style(theme.FSheetTitle)
				theme.IconButton(theme.IconX, tLoc(app, loc, i18n.KeyCommonCancel), theme.ButtonGhost, theme.ButtonSmall, vm.closeWizard)
			})
			renderSchemeChips(vm, loc)
		}

		// Profile name
		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(trLoc(loc, "Profile Name (optional)", "配置名称（可选）")).Style(theme.FHelp)
			theme.TextField(vm.wizardName, trLoc(loc, "e.g. Cloudflare R2 Primary", "例如：坚果云 / R2 主备份"), false)
		})

		// Dynamic scheme-specific fields
		ui.DynamicOn(vm.wizardScheme.Get, func(sc backup.Scheme) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
				for _, spec := range SchemeFields(sc) {
					sp := spec
					sig := vm.fieldSignals[sp.Key]
					if sig == nil {
						continue
					}
					renderSchemeField(app, vm, sc, sp, sig, loc)
				}
			})
		})

		// Retention & Auto-Sync
		theme.DividedStack(
			func() {
				theme.FormRow(
					trLoc(loc, "Retention Snapshots", "保留快照数量"),
					trLoc(loc, "Number of encrypted v3 snapshots kept before pruning (1–500).", "自动清理前保留的加密快照数量（1–500）。"),
					func() {
						ui.Box().Style(s.Width(100)).Children(func() {
							theme.TextField(vm.wizardRetention, "10", true).Keyboard(ui.KeyboardNumber)
						})
					},
				)
			},
			func() {
				theme.SwitchRow(
					trLoc(loc, "Auto-Sync on Changes", "变更时自动同步"),
					trLoc(loc, "Automatically push encrypted snapshots after vault edits.", "保险库变更后自动推送加密快照。"),
					vm.wizardAutoSync,
				)
			},
		)

		ui.Show(func() bool { return vm.testStatusText.Get() != "" }, func() {
			ui.Text(vm.testStatusText.Get).Style(s.FontSize(theme.FontCode), s.TextColor(func() s.Color {
				return theme.ToneColor(vm.testStatusTone.Get())
			}))
		})

		ui.Show(func() bool { return vm.wizardErrorText.Get() != "" }, func() {
			theme.HelpText(vm.wizardErrorText.Get, true)
		})

		// On phones Save sits in the page header, in reach whatever part of
		// this long form shows above the keyboard.
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
			theme.ButtonWith(func() string {
				if vm.testBusy.Get() {
					return trLoc(loc, "Testing…", "测试中…")
				}
				return trLoc(loc, "Test Connection", "测试连接")
			}, theme.IconPlug, theme.ButtonSecondary, theme.ButtonRegular, func() {
				if vm.testBusy.Peek() {
					return
				}
				vm.wizardErrorText.Set("")
				profile, secret, err := vm.buildWithPreservedSecrets(app)
				if err != nil {
					vm.testStatusTone.Set(theme.ToneDanger)
					vm.testStatusText.Set(err.Error())
					return
				}
				uiCtx := ui.Current()
				vm.testBusy.Set(true)
				vm.testStatusTone.Set(theme.ToneNeutral)
				vm.testStatusText.Set(trNow(app, "Testing connection…", "正在测试连接…"))
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					start := time.Now()
					testErr := app.TestBackupProfile(ctx, profile, secret)
					elapsed := time.Since(start).Milliseconds()
					uiCtx.Post(func() {
						vm.testBusy.Set(false)
						if testErr != nil {
							vm.testStatusTone.Set(theme.ToneDanger)
							vm.testStatusText.Set(trNow(app, "Connection failed: ", "连接失败：") + backup.ScrubString(testErr.Error(), secret))
							return
						}
						vm.testStatusTone.Set(theme.ToneOK)
						vm.testStatusText.Set(fmt.Sprintf("%s (%dms)",
							trNow(app, "Connected successfully", "连接测试成功"),
							elapsed,
						))
					})
				}()
			}).Style(s.When(theme.Compact, s.Width(s.Fill)))
			if !page {
				theme.Button(tLoc(app, loc, i18n.KeyCommonCancel), theme.ButtonGhost, vm.closeWizard)
				theme.Button(tLoc(app, loc, i18n.KeyCommonSave), theme.ButtonPrimary, func() { vm.saveWizard(app) })
			}
		})
	})
}

func (vm *backupSectionState) saveWizard(app *state.AppState) error {
	vm.wizardErrorText.Set("")
	profile, secret, err := vm.buildWithPreservedSecrets(app)
	if err != nil {
		vm.wizardErrorText.Set(err.Error())
		return err
	}
	if err := app.SaveBackupProfile(profile, secret); err != nil {
		err = errors.New(backup.ScrubString(err.Error(), secret))
		vm.wizardErrorText.Set(err.Error())
		return err
	}
	// Clear write-only secret inputs immediately after saving.
	vm.closeWizard()
	app.ShowToast(trNow(app, "Backup profile saved", "备份配置已保存"), theme.ToneOK)
	return nil
}

func renderSchemeField(
	app *state.AppState,
	vm *backupSectionState,
	sc backup.Scheme,
	sp FieldSpec,
	sig *ui.Signal[string],
	loc i18n.Locale,
) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2)).Children(func() {
			lbl := sp.Label(loc)
			if sp.Required {
				lbl += " *"
			}
			ui.Text(lbl).Style(theme.FHelp)

			ui.Row().Style(rowCenterGapStyle).Children(func() {
				if sp.Secret {
					ui.Show(func() bool {
						return SecretFieldConfigured(vm.wizardRedacted.Get(), sp.Key)
					}, func() {
						theme.Tag(trLoc(loc, "Configured (leave blank to keep)", "已配置（留空保持不变）"), theme.IconLock, theme.TagSuccess)
					})
				}
				if sc == backup.SchemeFS && sp.Key == "root" && runtime.GOOS != "android" {
					theme.ButtonWith(trLoc(loc, "Choose Folder...", "选择目录..."), theme.IconFolderOpen, theme.ButtonGhost, theme.ButtonSmall, func() {
						c := ui.Current()
						go func() {
							paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
								Title:             "Choose Backup Folder",
								Directory:         true,
								CreateDirectories: true,
							})
							if err != nil {
								errMsg := err.Error()
								c.Post(func() {
									vm.wizardErrorText.Set(trNow(app, "Folder picker failed: ", "选择目录失败：") + errMsg)
								})
								return
							}
							if len(paths) > 0 {
								chosen := paths[0]
								c.Post(func() { sig.Set(chosen) })
							}
						}()
					})
				}
			})
		})

		if sp.Multiline {
			ui.TextArea(sig).Placeholder(sp.Placeholder).Lines(3, 6).Style(textAreaStyle)
		} else {
			inp := theme.TextField(sig, sp.Placeholder, sp.Key == "endpoint" || sp.Key == "root" || sp.Key == "access_key_id" || sp.Key == "bucket_id")
			// Everything here is an address, a name or a key as the backend
			// spells it; a phone keyboard must not correct it.
			inp.Capitalize(ui.CapitalizeNone).Autocorrect(false).Label(sp.Label(loc))
			if sp.Key == "endpoint" {
				inp.Keyboard(ui.KeyboardURL)
			}
			if sp.Secret {
				inp.Password(true)
			}
		}

		if sc == backup.SchemeFS && sp.Key == "root" && runtime.GOOS == "android" {
			theme.HelpText(trLoc(loc,
				"Android restricts arbitrary local folder sync. Use a remote OpenDAL backend (S3, WebDAV, SFTP, OSS, COS, B2, or OAuth2) instead.",
				"Android 受限于沙盒权限不支持任意本地目录同步，建议使用 S3、WebDAV、SFTP、OSS、COS、B2 或云盘等远程 OpenDAL 后端。",
			), true)
		} else if help := sp.Help(loc); help != "" {
			theme.HelpText(help, false)
		}
	})
}

// A synchronous KeyStore read can pump a native frame in the middle of a
// DynamicOn rebuild. Scope the async read to this page and save generation
// so a late reply cannot replace a newer status.
func passphraseStatus(app *state.AppState) *ui.Async[bool] {
	return ui.NewAsync(nil, func(context.Context, int) (bool, error) {
		return app.SyncPassphraseStatus()
	})
}

func renderPassphraseStatus(app *state.AppState, loc i18n.Locale) {
	renderPassphraseBadge(passphraseStatus(app), loc)
}

func renderPassphraseBadge(saved *ui.Async[bool], loc i18n.Locale) {
	ui.Errored(func(error, func()) {
		theme.Tag(trLoc(loc, "Status unavailable", "状态不可用"), theme.IconLock, theme.TagDanger)
	}, func() {
		ui.Loading(func() {
			theme.Tag(trLoc(loc, "Checking…", "检查中…"), theme.IconClock, theme.TagNeutral)
		}, func() {
			ui.DynamicOn(saved.Get, func(set bool) {
				if set {
					theme.Tag(trLoc(loc, "Passphrase Set", "已设置口令"), theme.IconShieldCheck, theme.TagSuccess)
					return
				}
				theme.Tag(trLoc(loc, "Not Set", "未设置"), theme.IconLock, theme.TagWarning)
			})
		})
	})
}

func (vm *backupSectionState) generatePassphrase(app *state.AppState) {
	pass, err := app.GenerateSyncPassphrase()
	if err != nil {
		vm.passStatusText.Set(err.Error())
		app.ShowToast(err.Error(), theme.ToneDanger)
		return
	}
	vm.passInput.Set(pass)
	vm.generatedPass.Set(pass)
	vm.passStatusText.Set(trNow(app, "Generated new passphrase — save it in your password manager, then click Save Passphrase.", "已生成新口令，请妥善保存后点击“保存口令”。"))
}

func (vm *backupSectionState) savePassphrase(app *state.AppState) bool {
	if err := app.SetSyncPassphrase(vm.passInput.Peek()); err != nil {
		vm.passStatusText.Set(err.Error())
		app.ShowToast(err.Error(), theme.ToneDanger)
		return false
	}
	vm.passInput.Set("")
	vm.passSavedTick.Set(vm.passSavedTick.Peek() + 1)
	vm.passStatusText.Set(trNow(app, "Sync passphrase saved securely.", "同步口令已安全保存。"))
	app.ShowToast(trNow(app, "Sync passphrase saved", "同步口令已保存"), theme.ToneOK)
	return true
}

// renderGeneratedPassphrase shows a generated passphrase until it is copied.
func renderGeneratedPassphrase(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	ui.Show(func() bool { return vm.generatedPass.Get() != "" }, func() {
		ui.Row().Style(sunkenCodeBoxStyle, s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2), s.When(theme.Compact, s.Wrap(true))).Children(func() {
			ui.Text(vm.generatedPass.Get).Style(theme.FCode)
			theme.ButtonWith(trLoc(loc, "Copy & Hide", "复制并隐藏"), theme.IconCopy, theme.ButtonGhost, theme.ButtonSmall, func() {
				pass := vm.generatedPass.Peek()
				if uiCtx := ui.Current(); uiCtx != nil {
					uiCtx.WriteClipboardThen(pass, func(err error) {
						if err != nil {
							app.ShowToast(trNow(app, "Clipboard copy failed — passphrase kept visible: ", "复制失败，已保留口令显示：")+err.Error(), theme.ToneDanger)
							return
						}
						vm.generatedPass.Set("")
						app.ShowToast(trNow(app, "Passphrase copied to clipboard", "口令已复制到剪贴板"), theme.ToneOK)
					})
				}
			})
		})
	})
}

func renderPassphraseGroup(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	renderGroup(
		trLoc(loc, "End-to-End Encryption (E2EE v3)", "端到端加密口令 (E2EE v3)"),
		func() {
			ui.DynamicOn(vm.passSavedTick.Get, func(_ int) {
				renderPassphraseStatus(app, loc)
			})
		},
		func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S3)).Children(func() {
				theme.HelpText(trLoc(loc,
					"Derived with Argon2id + HKDF-SHA256 + AES-256-GCM. Stored strictly in OS secure credential storage.",
					"使用 Argon2id + HKDF-SHA256 + AES-256-GCM 派生密钥，仅存于系统安全凭据库。",
				), false)

				inp := theme.TextField(vm.passInput, trLoc(loc, "Enter passphrase (min 8 chars) or generate 6×4 key", "输入口令（至少 8 位）或点击生成 6×4 密钥"), true)
				inp.Password(true)

				ui.Row().Style(rowWrapStyle).Children(func() {
					theme.ButtonWith(trLoc(loc, "Generate 6×4 Passphrase", "生成 6×4 随机口令"), theme.IconKeyRound, theme.ButtonSecondary, theme.ButtonRegular, func() {
						vm.generatePassphrase(app)
					})
					theme.Button(trLoc(loc, "Save Passphrase", "保存口令"), theme.ButtonPrimary, func() { vm.savePassphrase(app) })
				})

				renderGeneratedPassphrase(app, vm, loc)

				ui.Show(func() bool { return vm.passStatusText.Get() != "" }, func() {
					theme.HelpText(vm.passStatusText.Get, false)
				})
			})
		},
	)
}

func legacyLoadButton(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	theme.ButtonWith(trLoc(loc, "Load v2 JSON File...", "选择 v2 JSON 文件..."), theme.IconImport, theme.ButtonSecondary, theme.ButtonSmall, func() {
		c := ui.Current()
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Title: "Select Legacy Tamio v2 JSON",
			})
			if err != nil {
				errMsg := err.Error()
				c.Post(func() {
					vm.legacyStatusTone.Set(theme.ToneDanger)
					vm.legacyStatusText.Set(trNow(app, "File picker failed: ", "选择文件失败：") + errMsg)
				})
				return
			}
			if len(paths) == 0 {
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
}

func renderLegacyImportGroup(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	renderGroup(
		trLoc(loc, "Restore & Migrate", "恢复与迁移"),
		func() { legacyLoadButton(app, vm, loc) },
		func() {
			renderLegacyImportBody(app, vm, loc)
		},
	)
}

// renderLegacyImportCard is kept as a package-internal helper for targeted tests.
func renderLegacyImportCard(app *state.AppState, vm *backupSectionState) {
	theme.Card(func() {
		renderLegacyImportBody(app, vm, app.Locale.Peek())
	})
}

func renderLegacyImportBody(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S3)).Children(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(trLoc(loc, "Import Tamio v2 backup…", "导入旧版 Tamio v2 iCloud 备份…")).Style(theme.FBodyStrong)
			theme.HelpText(trLoc(loc,
				"Decrypt a legacy Tamio v0.2.21 iCloud SyncEnvelope v2 JSON blob (PBKDF2-SHA256 + raw DEFLATE + AES-256-GCM) and merge via LWW.",
				"解密旧版 Tamio v0.2.21 SyncEnvelope v2 JSON 数据并按 LWW 规则安全合并到本地保险库。",
			), false)
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(trLoc(loc, "Legacy SyncEnvelope v2 JSON", "旧版 SyncEnvelope v2 JSON")).Style(theme.FHelp)
			ui.TextArea(vm.legacyJSON).
				Placeholder(`{"version":2,"salt":"...","rounds":600000,"sealed":"..."}`).
				Lines(3, 6).
				Style(textAreaStyle)
		})

		ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Text(trLoc(loc, "Legacy Tamio v2 Passphrase", "旧版 Tamio v2 同步口令")).Style(theme.FHelp)
			inp := theme.TextField(vm.legacyPassphrase, trLoc(loc, "xxxx-xxxx-xxxx-xxxx-xxxx-xxxx", "输入旧版同步口令"), true)
			inp.Password(true)
		})

		ui.Row().Style(rowWrapStyle).Children(func() {
			theme.ButtonWith(func() string {
				if vm.legacyBusy.Get() {
					return trLoc(loc, "Importing…", "导入中…")
				}
				return trLoc(loc, "Import Legacy v2 Backup", "导入旧版 v2 备份")
			}, theme.IconDownload, theme.ButtonPrimary, theme.ButtonRegular, func() {
				if vm.legacyBusy.Peek() {
					return
				}
				raw := strings.TrimSpace(vm.legacyJSON.Peek())
				pass := vm.legacyPassphrase.Peek()
				if raw == "" || pass == "" {
					vm.legacyStatusTone.Set(theme.ToneDanger)
					vm.legacyStatusText.Set(trNow(app, "Both legacy v2 JSON and passphrase are required.", "请同时提供旧版 v2 JSON 和同步口令。"))
					return
				}
				uiCtx := ui.Current()
				vm.legacyBusy.Set(true)
				vm.legacyStatusTone.Set(theme.ToneNeutral)
				vm.legacyStatusText.Set(trNow(app, "Decrypting and importing legacy v2 backup…", "正在解密并导入旧版 v2 备份…"))
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					res, err := app.ImportLegacyV2(ctx, pass, []byte(raw))
					uiCtx.Post(func() {
						vm.legacyBusy.Set(false)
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
				}()
			})
		})

		ui.Show(func() bool { return vm.legacyStatusText.Get() != "" }, func() {
			ui.Text(vm.legacyStatusText.Get).Style(s.FontSize(theme.FontCode), s.TextColor(func() s.Color {
				return theme.ToneColor(vm.legacyStatusTone.Get())
			}))
		})
	})
}
