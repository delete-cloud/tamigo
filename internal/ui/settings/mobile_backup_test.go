package settings

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func mobileSettings(t *testing.T, app *state.AppState, width float32) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Children(func() { Page(app) })
	}, width, 844)
	t.Cleanup(tt.Close)
	tt.SetSystemMenus(true)
	tt.Frame()
	return tt
}

func clickAll(t *testing.T, tt *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v; on screen: %v", err, tt.Texts())
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
}

// A first-time setup is three separate steps; no step shows another's fields.
func TestMobileBackupGuidedSetup(t *testing.T) {
	for _, width := range []float32{360, 430} {
		app := newTestApp(t, backup.NewMemStore())
		tt := mobileSettings(t, app, width)
		clickAll(t, tt, "OpenDAL Backup")
		for _, other := range []string{"Save Passphrase", "Import Legacy v2 Backup", "Test Connection", "Sync Now"} {
			if tt.HasExactText(other) {
				t.Errorf("%v: overview already shows %q", width, other)
			}
		}

		// 1. Storage.
		clickAll(t, tt, "Choose Storage")
		if tt.HasText("Save Passphrase") || tt.HasText("Import Legacy v2 Backup") {
			t.Errorf("%v: storage form is mixed with other steps: %v", width, tt.Texts())
		}
		for label, value := range map[string]string{
			"Bucket": "tamigo-test", "Access Key ID": "AKIA_TEST", "Secret Access Key": "SECRET_TEST",
		} {
			if err := tt.Focus(label); err != nil {
				t.Fatalf("%v; on screen: %v", err, tt.Texts())
			}
			tt.Type(value)
			tt.Frame()
		}
		clickAll(t, tt, "Save")
		if len(app.BackupProfiles.Peek()) != 1 {
			t.Fatalf("%v: storage was not saved: %v", width, tt.Texts())
		}

		// 2. Passphrase: a generated one stays until it was copied.
		if !waitSettingsFrames(tt, func() bool { return tt.HasExactText("Set Passphrase") }) || tt.HasExactText("Sync Now") {
			t.Fatalf("%v: missing passphrase should be the next step: %v", width, tt.Texts())
		}
		clickAll(t, tt, "Set Passphrase", "Generate 6×4 Passphrase", "Save Passphrase")
		if !app.HasSyncPassphrase() || !tt.HasText("Copy & Hide") {
			t.Fatalf("%v: passphrase not saved or already hidden: %v", width, tt.Texts())
		}
		clickAll(t, tt, "Copy & Hide", "Backup & Restore")

		// 3. Sync.
		if !waitSettingsFrames(tt, func() bool { return tt.HasExactText("Sync Now") }) {
			t.Fatalf("%v: sync not offered after setup", width)
		}
		clickAll(t, tt, "Sync Now")
		if !waitSettingsFrames(tt, func() bool { return app.SyncStatus.Peek().Status == domain.BackupStatusSynced }) {
			t.Fatalf("%v: sync status %v", width, app.SyncStatus.Peek())
		}

		// Kinds and the old import are pages of their own, one step back.
		clickAll(t, tt, "What to Sync", "Sync Servers")
		if app.Preferences.Peek().SyncKinds.Servers {
			t.Errorf("%v: switch did not turn off", width)
		}
		clickAll(t, tt, "Backup & Restore", "Import from Tamio v2")
		if !tt.HasText("Import Legacy v2 Backup") {
			t.Errorf("%v: no import form: %v", width, tt.Texts())
		}
		clickAll(t, tt, "Backup & Restore", "Settings")
		if !slices.Contains(tt.Texts(), "OpenDAL Backup") {
			t.Errorf("%v: back does not lead to the list: %v", width, tt.Texts())
		}
		assertNoReactiveBugs(t, tt)
	}
}

func TestMobileBackupPassphraseStatusUnavailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ks := &delayedPassphraseStore{store.NewMemoryKeyStore(), make(chan chan error, 4)}
		app := newTestAppWithKeyStore(t, nil, ks)
		prof := domain.BackupProfile{ID: uuid.New(), Name: "Test", Scheme: "s3", Bucket: "b", Region: "auto", AccessKeyID: "AKIA"}
		if err := app.SaveBackupProfile(prof, domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "FAKE"}); err != nil {
			t.Fatal(err)
		}
		tt := mobileSettings(t, app, 360)
		clickAll(t, tt, "OpenDAL Backup")
		synctest.Wait()
		tt.Frame()
		if len(ks.reads) != 1 || !tt.HasExactText("Checking…") || tt.HasExactText("Sync Now") {
			t.Fatal("expected one pending status check and no sync action")
		}
		reply := <-ks.reads
		reply <- errors.New("private backend detail")
		synctest.Wait()
		tt.Frame()
		if !tt.HasExactText("Status unavailable") || hasTextContaining(tt.Texts(), "private backend detail") ||
			tt.HasExactText("Not Set") || tt.HasExactText("Set Passphrase") || tt.HasExactText("Sync Now") {
			t.Fatal("a key store error must not expose details or suggest replacing a passphrase")
		}
	})
}

func TestMobileBackupDeleteNeedsConfirmation(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())
	prof := domain.BackupProfile{ID: uuid.New(), Name: "Home NAS", Scheme: "s3", Bucket: "b", Region: "auto", AccessKeyID: "AKIA"}
	if err := app.SaveBackupProfile(prof, domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "SECRET_NEVER_SHOWN"}); err != nil {
		t.Fatal(err)
	}
	tt := mobileSettings(t, app, 390)
	clickAll(t, tt, "OpenDAL Backup", "Storage")
	askDelete := func() {
		clickAll(t, tt, "More actions for Home NAS")
		if err := tt.ChooseMenuItem("Delete"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
	askDelete()
	clickAll(t, tt, "Cancel")
	if len(app.BackupProfiles.Peek()) != 1 {
		t.Fatal("deleted without confirmation")
	}
	askDelete()
	clickAll(t, tt, "Delete Storage")
	if len(app.BackupProfiles.Peek()) != 0 {
		t.Fatal("confirmed deletion did nothing")
	}
	if hasTextContaining(tt.Texts(), "SECRET_NEVER_SHOWN") {
		t.Fatal("secret on screen")
	}
	assertNoReactiveBugs(t, tt)
}

// Every settings page on a phone has exactly one back control.
func TestMobileSettingsSingleBack(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())
	tt := mobileSettings(t, app, 360)
	for _, c := range settingsCategories {
		clickAll(t, tt, c.labelEN)
		n := 0
		for _, text := range tt.Texts() {
			if text == "Settings" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s: %d controls lead back to Settings: %v", c.id, n, tt.Texts())
		}
		clickAll(t, tt, "Settings")
	}
	assertNoReactiveBugs(t, tt)
}
