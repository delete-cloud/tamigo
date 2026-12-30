package settings

import (
	"fmt"
	"strings"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Pages below Backup on phones. Each does one thing, so that setting up,
// restoring and importing an old file can't be mixed up on one long form.
const (
	backupPageOverview   = ""
	backupPageStorage    = "storage"
	backupPageWizard     = "wizard"
	backupPagePassphrase = "passphrase"
	backupPageKinds      = "kinds"
	backupPageLegacy     = "legacy"
)

// currentPage is the page showing on phones. An open backend form covers
// whichever page opened it.
func (vm *backupSectionState) currentPage() string {
	if vm.wizardOpen.Get() {
		return backupPageWizard
	}
	return vm.mobilePage.Get()
}

func (vm *backupSectionState) closeWizard() {
	vm.clearFieldSignals()
	vm.wizardOpen.Set(false)
}

func backupPageTitle(vm *backupSectionState, page string, loc i18n.Locale) string {
	switch page {
	case backupPageStorage:
		return trLoc(loc, "Storage", "存储位置")
	case backupPageWizard:
		if vm.editingID.Peek() == uuid.Nil {
			return trLoc(loc, "New Storage", "添加存储")
		}
		return trLoc(loc, "Edit Storage", "编辑存储")
	case backupPagePassphrase:
		return trLoc(loc, "Encryption Passphrase", "加密口令")
	case backupPageKinds:
		return trLoc(loc, "What to Sync", "同步内容")
	case backupPageLegacy:
		return trLoc(loc, "Import from Tamio v2", "从 Tamio v2 导入")
	}
	return trLoc(loc, "Backup & Restore", "备份与恢复")
}

// backupToolbar is the header of a page below Backup: its only way back is
// to the page it was opened from.
func backupToolbar(app *state.AppState, vm *backupSectionState, page string, loc i18n.Locale) theme.ToolbarSpec {
	parent := backupPageOverview
	back := func() { vm.mobilePage.Set(backupPageOverview) }
	if page == backupPageWizard {
		parent = vm.mobilePage.Peek()
		back = vm.closeWizard
	}
	tb := theme.ToolbarSpec{Compact: &theme.CompactBar{
		Title: func() string { return backupPageTitle(vm, page, loc) },
		Back:  &theme.BackNav{Label: func() string { return backupPageTitle(vm, parent, loc) }, Go: back},
	}}
	if page == backupPageWizard {
		tb.Primary = &theme.ToolbarAction{
			Title:   tLoc(app, loc, i18n.KeyCommonSave),
			Primary: true,
			OnClick: func() {
				// The message in the form may be scrolled out of sight.
				if err := vm.saveWizard(app); err != nil {
					app.ShowToast(err.Error(), theme.ToneDanger)
				}
			},
		}
	}
	if page == backupPageStorage {
		tb.Primary = &theme.ToolbarAction{
			Title:   trLoc(loc, "Add Backend", "添加后端"),
			Icon:    theme.IconPlus,
			Primary: true,
			OnClick: func() { vm.openNewWizard(backup.SchemeS3) },
		}
	}
	return tb
}

func renderMobileBackupPage(app *state.AppState, vm *backupSectionState, page string, loc i18n.Locale) {
	switch page {
	case backupPageStorage:
		renderMobileStorage(app, vm, loc)
	case backupPageWizard:
		theme.Card(func() { renderProfileWizard(app, vm, loc, true) })
	case backupPagePassphrase:
		renderMobilePassphrase(app, vm, loc)
	case backupPageKinds:
		theme.HelpText(trLoc(loc,
			"Only what is switched on leaves this device, always encrypted.",
			"仅同步已开启的内容，离开本设备前都会加密。",
		), false)
		theme.Card(func() { theme.DividedStack(syncKindRows(app, loc)...) }, groupCardAttrs...)
	case backupPageLegacy:
		theme.HelpText(trLoc(loc,
			"Only for a JSON file exported by the old Tamio v2. To restore a Tamigo backup, set up storage and the passphrase instead.",
			"仅用于旧版 Tamio v2 导出的 JSON 文件。恢复 Tamigo 备份请改为设置存储位置和加密口令。",
		), false)
		theme.Card(func() {
			ui.Row().Style(s.PaddingTop(theme.S3)).Children(func() { legacyLoadButton(app, vm, loc) })
			renderLegacyImportBody(app, vm, loc)
		}, groupCardAttrs...)
	default:
		renderMobileBackupOverview(app, vm, loc)
	}
}

func activeProfile(app *state.AppState) (domain.BackupProfile, bool) {
	id := app.SyncStatus.Get().ActiveProfileID
	if id == nil {
		return domain.BackupProfile{}, false
	}
	for _, p := range app.BackupProfiles.Get() {
		if p.ID == *id {
			return p, true
		}
	}
	return domain.BackupProfile{}, false
}

func renderMobileBackupOverview(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	hasStorage := func() bool { _, ok := activeProfile(app); return ok }
	// One key store read drives both the next action and the step indicator.
	saved := passphraseStatus(app)
	openPassphrase := func() { vm.mobilePage.Set(backupPagePassphrase) }
	openStorage := func() {
		if len(app.BackupProfiles.Peek()) == 0 {
			// Nothing to choose from yet: go straight to the form, and back here.
			vm.openNewWizard(backup.SchemeS3)
			return
		}
		vm.mobilePage.Set(backupPageStorage)
	}

	theme.Card(func() {
		ui.Show(hasStorage, func() {
			ui.Errored(func(error, func()) {
				theme.HelpText(trLoc(loc, "Can't check the passphrase. Reopen this page to try again.", "无法检查口令状态，请重新打开此页重试。"), true)
			}, func() {
				ui.Loading(func() {
					theme.HelpText(trLoc(loc, "Checking…", "检查中…"), false)
				}, func() {
					ui.DynamicOn(saved.Get, func(set bool) {
						if !set {
							theme.HelpText(trLoc(loc, "To restore a backup, use the passphrase from your other device.", "要恢复已有备份，请输入另一台设备使用的口令。"), false)
							theme.Button(trLoc(loc, "Set Passphrase", "设置加密口令"), theme.ButtonPrimary, openPassphrase).Style(s.Width(s.Fill))
							return
						}
						renderMobileSyncStatus(app, vm)
					})
				})
			})
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S2)).Children(func() {
				theme.SymbolTile(theme.IconCloud, 40, true)
				ui.Text(trLoc(loc, "Back up, or restore from another device", "备份，或从其他设备恢复")).
					Style(s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text(trLoc(loc,
					"Both work the same way: point Tamigo at your storage, enter the passphrase, then sync.",
					"两者步骤相同：选择存储位置，输入加密口令，然后同步。",
				)).Style(theme.FHelp)
			})
			theme.Button(trLoc(loc, "Choose Storage", "选择存储位置"), theme.ButtonPrimary, openStorage).Style(s.Width(s.Fill))
		})
	}, s.Gap(theme.S3))

	theme.MobileGroup(trLoc(loc, "Setup", "设置步骤"), trLoc(loc,
		"Restoring? Use the same storage and passphrase as your other device, then tap Sync Now. The backup is merged with what is already here.",
		"恢复数据时，请使用与其他设备相同的存储位置和口令，再点“立即同步”。备份会与本机现有内容合并。",
	),
		func() {
			theme.MobileNavRow(theme.MobileRow{
				Step:  "1",
				Title: func() string { return backupPageTitle(vm, backupPageStorage, loc) },
				Subtitle: func() string {
					if p, ok := activeProfile(app); ok {
						return p.Name
					}
					return trLoc(loc, "Where the encrypted backup is kept", "加密备份保存在哪里")
				},
				Trailing: func() {
					ui.Show(hasStorage, func() {
						theme.Icon(theme.IconCheck, 18, theme.CSuccess)
					}, func() {
						theme.Tag(trLoc(loc, "Not Set", "未设置"), "", theme.TagWarning)
					})
				},
				OnClick: openStorage,
			})
		},
		func() {
			theme.MobileNavRow(theme.MobileRow{
				Step:     "2",
				Title:    func() string { return backupPageTitle(vm, backupPagePassphrase, loc) },
				Subtitle: func() string { return trLoc(loc, "The same on every device", "所有设备使用同一口令") },
				Trailing: func() { renderPassphraseBadge(saved, loc) },
				OnClick:  openPassphrase,
			})
		},
		func() {
			theme.MobileNavRow(theme.MobileRow{
				Step:  "3",
				Title: func() string { return backupPageTitle(vm, backupPageKinds, loc) },
				Subtitle: func() string {
					on := 0
					k := app.Preferences.Get().SyncKinds
					for _, v := range []bool{k.Servers, k.Identities, k.Snippets, k.PortForwards, k.KnownHosts, k.Settings, k.Activity} {
						if v {
							on++
						}
					}
					return fmt.Sprintf(trLoc(loc, "%d of 7 switched on", "已开启 %d / 7 项"), on)
				},
				OnClick: func() { vm.mobilePage.Set(backupPageKinds) },
			})
		},
	)

	theme.MobileGroup(trLoc(loc, "Legacy backups", "旧版备份"), "", func() {
		theme.MobileNavRow(theme.MobileRow{
			Icon:  theme.IconImport,
			Title: func() string { return backupPageTitle(vm, backupPageLegacy, loc) },
			Subtitle: func() string {
				return trLoc(loc, "One-time import of an old JSON file", "一次性导入旧版 JSON 文件")
			},
			OnClick: func() { vm.mobilePage.Set(backupPageLegacy) },
		})
	})
}

func renderMobileSyncStatus(app *state.AppState, vm *backupSectionState) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S3)).Children(func() {
		theme.StatusDotHalo(func() theme.Tone { return theme.SyncStatusTone(app.SyncStatus.Get().Status) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(func() string { return syncStatusLabel(app, app.SyncStatus.Get().Status) }).
				Style(s.FontSize(18), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
			ui.Text(func() string { return lastSyncedText(app) }).Style(theme.FHelp, theme.FTabular)
		})
	})
	ui.Show(func() bool { return syncDetailText(app, vm) != "" }, func() {
		ui.Text(func() string { return syncDetailText(app, vm) }).Style(theme.FHelp, s.MaxLines(4))
	})
	syncNowButton(app, vm).Style(s.Width(s.Fill))
}

func renderMobileStorage(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	ui.Show(func() bool { return len(app.BackupProfiles.Get()) == 0 }, func() {
		theme.EmptyStateIcon(
			theme.IconCloud,
			trLoc(loc, "No backup backends configured", "尚未配置任何备份后端"),
			trLoc(loc, "Add the place your encrypted backup should live.", "添加用于保存加密备份的位置。"),
			trLoc(loc, "Configure First Backend", "配置首个后端"),
			func() { vm.openNewWizard(backup.SchemeS3) },
		)
	}, func() {
		theme.CardChrome(func() {
			ui.For(app.BackupProfiles.Get, func(p domain.BackupProfile) uuid.UUID { return p.ID }, func(p domain.BackupProfile) {
				renderMobileProfileRow(app, vm, p, loc)
			})
		})
	})
	theme.ConfirmDialog(vm.confirm)
}

func renderMobileProfileRow(app *state.AppState, vm *backupSectionState, prof domain.BackupProfile, loc i18n.Locale) {
	isActive := func() bool {
		id := app.SyncStatus.Get().ActiveProfileID
		return id != nil && *id == prof.ID
	}
	ui.Row().Style(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.PaddingRight(theme.S1),
		s.BorderWidth(0, 0, 0.5, 0),
		s.BorderColor(s.Palette.Border),
	).Children(func() {
		ui.ButtonBase().Style(
			s.Grow(1),
			s.MinWidth(0),
			s.MinHeight(68),
			s.PaddingLeft(theme.S4),
			s.PaddingY(10),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(theme.S3),
			s.Background(s.Transparent),
			s.BorderWidth(0),
			theme.PressMotion, s.Pressed(s.Background(theme.CFill7)),
		).OnClick(func() { vm.openEditWizard(app, prof) }).Children(func() {
			theme.SymbolTile(SchemeIcon(backup.Scheme(prof.Scheme)), 32, true)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4), s.Align(s.Start)).Children(func() {
				ui.Text(prof.Name).Style(theme.FBodyStrong, s.SingleLine(true), s.MaxWidth(s.Fill))
				ui.Text(profileTargetSummary(prof)).Style(theme.FHelp, s.Font("monospace"), s.SingleLine(true), s.MaxWidth(s.Fill))
				ui.Row().Style(rowWrapStyle).Children(func() {
					theme.Tag(strings.ToUpper(prof.Scheme), "", theme.TagNeutral)
					ui.Show(isActive, func() {
						theme.Tag(trLoc(loc, "Active", "当前使用"), theme.IconCheck, theme.TagSuccess)
					})
				})
			})
		})
		theme.MoreButton(trLoc(loc, "More actions for ", "更多操作：")+prof.Name, func(m *ui.Menu) {
			if id := app.SyncStatus.Peek().ActiveProfileID; id == nil || *id != prof.ID {
				m.Item(trLoc(loc, "Use Active", "设为当前")).Icon(theme.MenuIcon(theme.IconCheck)).OnClick(func() { useProfile(app, prof.ID) })
			}
			m.Item(trLoc(loc, "Edit", "编辑")).Icon(theme.MenuIcon(theme.IconPencil)).OnClick(func() { vm.openEditWizard(app, prof) })
			m.Separator()
			m.Item(tLoc(app, loc, i18n.KeyCommonDelete)).Danger().Icon(theme.MenuIcon(theme.IconTrash)).OnClick(func() {
				vm.confirm.Set(&theme.Confirm{
					Title: fmt.Sprintf(trLoc(loc, "Delete “%s”?", "删除“%s”？"), prof.Name),
					Message: trLoc(loc,
						"This device forgets the storage and its credentials. Backups already stored there are kept.",
						"本设备将移除该存储及其凭据，已保存在其中的备份不会删除。",
					),
					Cancel:    tLoc(app, loc, i18n.KeyCommonCancel),
					Action:    trLoc(loc, "Delete Storage", "删除存储"),
					OnConfirm: func() { deleteProfile(app, vm, prof.ID) },
				})
			})
		})
	})
}

func renderMobilePassphrase(app *state.AppState, vm *backupSectionState, loc i18n.Locale) {
	theme.Card(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
			ui.Text(trLoc(loc, "Your passphrase", "输入口令")).Style(theme.FSectionTitle)
			ui.DynamicOn(vm.passSavedTick.Get, func(int) { renderPassphraseStatus(app, loc) })
		})
		theme.HelpText(trLoc(loc,
			"Restoring or adding this device? Enter the passphrase you saved on the first one. Without it the backup can't be read by anyone.",
			"恢复数据或添加本设备时，请输入首台设备上保存的口令。没有口令，任何人都无法读取备份。",
		), false)
		theme.TextField(vm.passInput, trLoc(loc, "At least 8 characters", "至少 8 个字符"), true).
			Password(true).
			OnSubmit(func() { vm.savePassphrase(app) }).
			Label(trLoc(loc, "Encryption Passphrase", "加密口令"))
		theme.Button(trLoc(loc, "Save Passphrase", "保存口令"), theme.ButtonPrimary, func() {
			// A generated passphrase stays on screen until it has been copied.
			if vm.savePassphrase(app) && vm.generatedPass.Peek() == "" {
				vm.mobilePage.Set(backupPageOverview)
			}
		}).Style(s.Width(s.Fill))
		ui.Show(func() bool { return vm.passStatusText.Get() != "" }, func() {
			theme.HelpText(vm.passStatusText.Get, false)
		})
	}, s.Gap(theme.S3))

	theme.Card(func() {
		ui.Text(trLoc(loc, "First device?", "首次使用？")).Style(theme.FSectionTitle)
		theme.HelpText(trLoc(loc,
			"Generate a strong passphrase and keep it somewhere safe. Don't do this if a backup already exists: it needs its own passphrase.",
			"生成一个高强度口令并妥善保存。如果已有备份，请勿重新生成，应使用原来的口令。",
		), false)
		theme.ButtonWith(trLoc(loc, "Generate 6×4 Passphrase", "生成 6×4 随机口令"), theme.IconKeyRound, theme.ButtonSecondary, theme.ButtonRegular, func() {
			vm.generatePassphrase(app)
		}).Style(s.Width(s.Fill))
		renderGeneratedPassphrase(app, vm, loc)
	}, s.Gap(theme.S3))
}
