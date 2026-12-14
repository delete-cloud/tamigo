package settings

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func newTestApp(t *testing.T, mem *backup.MemStore) *state.AppState {
	t.Helper()
	ks := store.NewMemoryKeyStore()
	vault, err := store.OpenVault(t.TempDir(), ks, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	opts := state.Options{
		Vault:   vault,
		Catalog: cat,
	}
	if mem != nil {
		opts.OpenStore = func(p domain.BackupProfile, s domain.BackupSecret) (backup.ObjectStore, error) {
			if _, _, err := backup.BuildOperatorConfig(p, s); err != nil {
				return nil, err
			}
			return &nonClosingStore{MemStore: mem}, nil
		}
	}
	app, err := state.NewAppState(opts)
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

// nonClosingStore keeps the shared MemStore open across TestBackupProfile / TriggerSync calls.
type nonClosingStore struct {
	*backup.MemStore
}

func (n *nonClosingStore) Close() error { return nil }

func hasTextContaining(texts []string, substr string) bool {
	for _, s := range texts {
		if strings.Contains(s, substr) {
			return true
		}
	}
	return false
}

func assertNoReactiveBugs(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func TestSchemeFieldsAndSecretSeparationAllTenBackends(t *testing.T) {
	sampleValues := map[backup.Scheme]map[string]string{
		backup.SchemeS3: {
			"endpoint": "https://r2.example.com", "bucket": "tamio", "region": "auto", "root": "/sync",
			"access_key_id": "AKIA_TEST", "secret_access_key": "SECRET_S3_VALUE",
		},
		backup.SchemeWebDAV: {
			"endpoint": "https://dav.jianguoyun.com/dav", "root": "/tamio",
			"username": "alice", "password": "SECRET_DAV_VALUE",
		},
		backup.SchemeFS: {
			"root": "/tmp/tamio-backup",
		},
		backup.SchemeSFTP: {
			"endpoint": "nas.local:22", "root": "/backups", "username": "tamio",
			"password": "SECRET_SFTP_PASSWORD",
		},
		backup.SchemeOSS: {
			"endpoint": "https://oss-cn-hangzhou.aliyuncs.com", "bucket": "tamio-oss",
			"access_key_id": "LTAI_TEST", "secret_access_key": "SECRET_OSS_VALUE",
		},
		backup.SchemeCOS: {
			"endpoint": "https://tamio-1250000000.cos.ap-shanghai.myqcloud.com", "bucket": "tamio-1250000000",
			"access_key_id": "AKID_TEST", "secret_access_key": "SECRET_COS_VALUE",
		},
		backup.SchemeB2: {
			"bucket": "tamio-b2", "bucket_id": "bid123",
			"access_key_id": "004_TEST", "secret_access_key": "SECRET_B2_VALUE",
		},
		backup.SchemeGDrive: {
			"root": "/Tamio", "client_id": "cid", "client_secret": "SECRET_GDRIVE", "refresh_token": "SECRET_GDRIVE_RT",
		},
		backup.SchemeDropbox: {
			"root": "/Tamio", "client_id": "cid", "client_secret": "SECRET_DBX", "refresh_token": "SECRET_DBX_RT",
		},
		backup.SchemeOneDrive: {
			"root": "/Tamio", "client_id": "cid", "client_secret": "SECRET_OD", "refresh_token": "SECRET_OD_RT",
		},
	}

	for _, desc := range backup.SupportedSchemes() {
		fields := SchemeFields(desc.Scheme)
		if len(fields) == 0 {
			t.Fatalf("SchemeFields(%s) returned empty slice", desc.Scheme)
		}
		vals := sampleValues[desc.Scheme]
		prof, sec, err := BuildProfileAndSecret(uuid.Nil, desc.Scheme, "Test "+string(desc.Scheme), true, "12", vals)
		if err != nil {
			t.Fatalf("BuildProfileAndSecret(%s): %v", desc.Scheme, err)
		}
		if prof.RetentionCount != 12 {
			t.Fatalf("scheme %s retention = %d, want 12", desc.Scheme, prof.RetentionCount)
		}
		// Must build valid OpenDAL operator config with BuildOperatorConfig
		gotScheme, opts, err := backup.BuildOperatorConfig(prof, sec)
		if err != nil {
			t.Fatalf("BuildOperatorConfig(%s): %v", desc.Scheme, err)
		}
		if gotScheme != string(desc.Scheme) || len(opts) == 0 {
			t.Fatalf("unexpected BuildOperatorConfig(%s): %q %v", desc.Scheme, gotScheme, opts)
		}
		// ProfileToNonSecretValues must NEVER contain any secret keys or values
		nonSec := ProfileToNonSecretValues(prof)
		for k, v := range nonSec {
			if strings.Contains(v, "SECRET_") {
				t.Fatalf("scheme %s leaked secret into non-secret field %q: %q", desc.Scheme, k, v)
			}
		}
	}
}

func TestOpenDALWizardSecretMaskingAndSchemeSwitching(t *testing.T) {
	mem := backup.NewMemStore()
	app := newTestApp(t, mem)

	const secretValue = "ULTRA_SECRET_ACCESS_KEY_987654"
	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "Cloudflare R2 Primary",
		Scheme:      string(backup.SchemeS3),
		Endpoint:    "https://acct.r2.cloudflarestorage.com",
		Bucket:      "tamio-vault",
		Region:      "auto",
		AccessKeyID: "R2_ACCESS_ID",
		AutoSync:    true,
	}
	if err := app.SaveBackupProfile(prof, domain.BackupSecret{
		ProfileID:       prof.ID,
		SecretAccessKey: secretValue,
	}); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}

	view := func() {
		ui.Themed(theme.Dark()).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1100, 900)
	tt.Frame()

	texts := tt.Texts()
	if !hasTextContaining(texts, "Cloudflare R2 Primary") {
		t.Fatalf("expected profile name in UI, got %v", texts)
	}
	if !hasTextContaining(texts, "Credentials Configured") {
		t.Fatalf("expected Credentials Configured badge in UI, got %v", texts)
	}
	if hasTextContaining(texts, secretValue) {
		t.Fatalf("SECURITY VIOLATION: secret value appeared in rendered UI tree!")
	}

	// Open Edit wizard and verify saved secret STILL never appears in rendered UI
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click(Edit): %v", err)
	}
	tt.Frame()

	editTexts := tt.Texts()
	if !hasTextContaining(editTexts, "Configured (leave blank to keep)") {
		t.Fatalf("expected configured secret badge in edit wizard, got %v", editTexts)
	}
	if hasTextContaining(editTexts, secretValue) {
		t.Fatalf("SECURITY VIOLATION: secret value leaked into edit wizard UI tree!")
	}

	// Switch across schemes and verify scheme-specific labels render dynamically
	schemeChecks := []struct {
		btn  string
		want string
	}{
		{"WEBDAV", "WebDAV Endpoint URL *"},
		{"FS", "Local / iCloud Drive Folder *"},
		{"SFTP", "SSH Private Key (PEM)"},
		{"OSS", "OSS Endpoint *"},
		{"COS", "COS Endpoint *"},
		{"B2", "Bucket ID *"},
		{"GDRIVE (OAuth2)", "OAuth2 Refresh Token *"},
		{"DROPBOX (OAuth2)", "App Key (Client ID) *"},
		{"ONEDRIVE (OAuth2)", "OneDrive Folder Path"},
		{"S3", "Secret Access Key *"},
	}
	for _, sc := range schemeChecks {
		if err := tt.Click(sc.btn); err != nil {
			t.Fatalf("Click(%q): %v", sc.btn, err)
		}
		tt.Frame()
		if !hasTextContaining(tt.Texts(), sc.want) {
			t.Fatalf("after clicking %q, expected field label %q in %v", sc.btn, sc.want, tt.Texts())
		}
	}

	assertNoReactiveBugs(t, tt)
}

func TestOpenDALTestConnectionSyncNowAndSevenToggles(t *testing.T) {
	mem := backup.NewMemStore()
	app := newTestApp(t, mem)

	// Add a machine so Sync Now actually encrypts & uploads real data
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "tokyo-prod-01",
		RemoteAddress: "203.0.113.10",
		RemotePort:    "22",
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "MemStore S3",
		Scheme:      string(backup.SchemeS3),
		Bucket:      "tamio-test",
		Region:      "us-east-1",
		AccessKeyID: "AKIA_MEM",
		AutoSync:    true,
	}
	if err := app.SaveBackupProfile(prof, domain.BackupSecret{
		ProfileID:       prof.ID,
		SecretAccessKey: "SECRET_MEM",
	}); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}

	view := func() {
		ui.Themed(theme.Light()).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1100, 2200)
	tt.Frame()

	// Generate & save E2EE passphrase via UI buttons
	if err := tt.Click("Generate 6×4 Passphrase"); err != nil {
		t.Fatalf("Click(Generate): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Save Passphrase"); err != nil {
		t.Fatalf("Click(Save Passphrase): %v", err)
	}
	tt.Frame()
	if !app.HasSyncPassphrase() {
		t.Fatal("expected sync passphrase to be saved")
	}

	// Open Edit and click Test Connection
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click(Edit): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Test Connection"); err != nil {
		t.Fatalf("Click(Test Connection): %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), "Connected successfully") {
		t.Fatalf("expected Connected successfully message, got %v", tt.Texts())
	}

	// Trigger Sync Now via UI button and confirm encrypted blobs written to MemStore
	if err := tt.Click("Sync Now"); err != nil {
		t.Fatalf("Click(Sync Now): %v", err)
	}
	tt.Frame()
	if app.SyncStatus.Peek().Status != domain.BackupStatusSynced {
		t.Fatalf("SyncStatus = %s, want synced (msg=%q)", app.SyncStatus.Peek().Status, app.SyncStatus.Peek().Message)
	}
	objs, err := mem.List(context.Background(), "tamio-sync/v3/")
	if err != nil {
		t.Fatalf("mem.List: %v", err)
	}
	if len(objs) < 3 {
		t.Fatalf("expected repo.json + snapshot + head in MemStore, got %d objects", len(objs))
	}

	// Toggle all 7 SyncKind toggles via UI and confirm Preferences updates
	toggleLabels := []string{
		"[x] Servers",
		"[x] Identities",
		"[x] Snippets",
		"[x] Port Forwards",
		"[x] Known Hosts",
		"[x] Settings",
		"[x] Activity",
	}
	for _, lbl := range toggleLabels {
		if err := tt.Click(lbl); err != nil {
			t.Fatalf("Click(%q): %v", lbl, err)
		}
		tt.Frame()
	}
	kinds := app.Preferences.Peek().SyncKinds
	if kinds.Servers || kinds.Identities || kinds.Snippets || kinds.PortForwards || kinds.KnownHosts || kinds.Settings || kinds.Activity {
		t.Fatalf("expected all 7 sync kinds toggled off, got %+v", kinds)
	}

	assertNoReactiveBugs(t, tt)
}

func TestLegacyTamioV2ImportFlow(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())

	// Build a genuine legacy Tamio v2 encrypted envelope containing 1 machine
	const legacyPass = "abcd-efgh-jkmn-pqrs-tuvw-2345"
	machineID := uuid.New()
	appleEpoch := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	nowApple := time.Now().UTC().Sub(appleEpoch).Seconds()
	rawDoc, err := json.Marshal(map[string]any{
		"machines": map[string]any{
			machineID.String(): map[string]any{
				"modified": nowApple,
				"value": map[string]any{
					"id":            machineID.String(),
					"remoteAddress": "198.51.100.42",
					"remotePort":    "2222",
					"name":          "Legacy iCloud Host",
					"group":         "Migrated",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal legacy doc: %v", err)
	}
	salt := []byte("0123456789abcdef")
	envJSON, err := crypto.SealV2RawJSONForTest(legacyPass, salt, 100_000, rawDoc)
	if err != nil {
		t.Fatalf("SealV2RawJSONForTest: %v", err)
	}

	vm := newBackupSectionState(app)
	vm.legacyJSON.Set(string(envJSON))
	vm.legacyPassphrase.Set(legacyPass)

	view := func() {
		ui.Themed(theme.Dark()).Children(func() {
			ui.Column().Children(func() {
				renderLegacyImportCard(app, vm)
			})
		})
	}
	tt := ui.NewTester(view, 1000, 700)
	tt.Frame()

	if err := tt.Click("Import Legacy v2 Backup"); err != nil {
		t.Fatalf("Click(Import Legacy v2 Backup): %v", err)
	}
	tt.Frame()

	if !hasTextContaining(tt.Texts(), "Imported legacy v2: 1 servers") {
		t.Fatalf("expected import summary in UI, got %v", tt.Texts())
	}
	got, ok := app.MachineByID(machineID)
	if !ok || got.Name != "Legacy iCloud Host" || got.RemoteAddress != "198.51.100.42" {
		t.Fatalf("imported machine missing or invalid: ok=%t machine=%+v", ok, got)
	}
	if vm.legacyPassphrase.Peek() != "" {
		t.Fatal("expected legacy passphrase input to be cleared after import")
	}

	assertNoReactiveBugs(t, tt)
}

func TestKnownHostsForgetMCPApprovalRevokeAndLiveI18N(t *testing.T) {
	ks := store.NewMemoryKeyStore()
	vault, err := store.OpenVault(t.TempDir(), ks, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	// Seed a persisted KnownHost, MCP Always Approval, and AgentActivity BEFORE NewAppState
	hk := domain.HostKey{
		Type: "ssh-ed25519",
		Key:  []byte("test-ed25519-key-material"),
	}
	kh := domain.NewKnownHost(domain.KnownHostName("bastion.example.com", 22), hk.Line())
	if err := vault.UpsertKnownHost(kh); err != nil {
		t.Fatalf("UpsertKnownHost: %v", err)
	}
	if err := vault.AllowMCPClientAlways("claude-desktop"); err != nil {
		t.Fatalf("AllowMCPClientAlways: %v", err)
	}
	act := domain.AgentActivity{
		ID:      uuid.New(),
		Date:    time.Now().UTC(),
		Tool:    "run_command",
		Summary: "Checked disk space",
		Detail:  "/dev/sda1 42%",
		Outcome: "ok",
	}
	if err := vault.RecordActivity(act); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}

	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	app, err := state.NewAppState(state.Options{
		Vault:   vault,
		Catalog: cat,
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	view := func() {
		ui.Themed(theme.Dark()).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1100, 1400)
	tt.Frame()

	// 1. SSH & Known Hosts -> Forget
	if err := tt.Click("SSH & Known Hosts"); err != nil {
		t.Fatalf("Click(SSH & Known Hosts): %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), "[bastion.example.com]:22") {
		t.Fatalf("expected known host in UI, got %v", tt.Texts())
	}
	if err := tt.Click("Forget"); err != nil {
		t.Fatalf("Click(Forget): %v", err)
	}
	tt.Frame()
	if len(app.KnownHosts.Peek()) != 0 {
		t.Fatalf("expected known host removed, still have %d", len(app.KnownHosts.Peek()))
	}

	// 2. MCP & Approvals -> Revoke & Clear Activity
	if err := tt.Click("MCP & Approvals"); err != nil {
		t.Fatalf("Click(MCP & Approvals): %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), "claude-desktop") || !hasTextContaining(tt.Texts(), "Checked disk space") {
		t.Fatalf("expected approval & activity in MCP tab, got %v", tt.Texts())
	}
	if err := tt.Click("Revoke"); err != nil {
		t.Fatalf("Click(Revoke): %v", err)
	}
	tt.Frame()
	if len(app.MCPApprovals()) != 0 {
		t.Fatalf("expected approval revoked, still have %d", len(app.MCPApprovals()))
	}
	if err := tt.Click("Clear Activity"); err != nil {
		t.Fatalf("Click(Clear Activity): %v", err)
	}
	tt.Frame()
	if len(app.Activities.Peek()) != 0 {
		t.Fatalf("expected activities cleared, still have %d", len(app.Activities.Peek()))
	}

	// 3. Appearance -> Live EN <-> zh-CN switching
	if err := tt.Click("Appearance"); err != nil {
		t.Fatalf("Click(Appearance): %v", err)
	}
	tt.Frame()
	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("Click(简体中文): %v", err)
	}
	tt.Frame()
	if app.Locale.Peek() != i18n.LocaleZHCN {
		t.Fatalf("Locale = %q, want zh-CN", app.Locale.Peek())
	}
	zhTexts := tt.Texts()
	if !slices.Contains(zhTexts, "OpenDAL 加密备份") || !slices.Contains(zhTexts, "外观与语言") {
		t.Fatalf("expected Chinese tab labels after switch, got %v", zhTexts)
	}

	if err := tt.Click("English"); err != nil {
		t.Fatalf("Click(English): %v", err)
	}
	tt.Frame()
	if app.Locale.Peek() != i18n.LocaleEN {
		t.Fatalf("Locale = %q, want en", app.Locale.Peek())
	}

	// 4. About tab renders cleanly
	if err := tt.Click("About"); err != nil {
		t.Fatalf("Click(About): %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), "Apache OpenDAL") {
		t.Fatalf("expected Apache OpenDAL attribution on About tab, got %v", tt.Texts())
	}

	assertNoReactiveBugs(t, tt)
}
