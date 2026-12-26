package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/crypto"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func newTestApp(t *testing.T, mem *backup.MemStore) *state.AppState {
	t.Helper()
	return newTestAppWithKeyStore(t, mem, store.NewMemoryKeyStore())
}

func newTestAppWithKeyStore(t *testing.T, mem *backup.MemStore, ks store.KeyStore) *state.AppState {
	t.Helper()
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

func assertRetinaPNG(t *testing.T, tt *ui.Tester, wantW, wantH int) {
	t.Helper()
	img := tt.Image()
	if img == nil {
		t.Fatal("tt.Image() returned nil")
	}
	if img.Bounds().Dx() != wantW || img.Bounds().Dy() != wantH {
		t.Fatalf("rendered bounds = %dx%d, want %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), wantW, wantH)
	}
	b := img.Bounds()
	first := img.At(b.Min.X, b.Min.Y)
	nonUniform := false
	for y := b.Min.Y; y < b.Max.Y && !nonUniform; y += max(1, b.Dy()/64) {
		for x := b.Min.X; x < b.Max.X; x += max(1, b.Dx()/64) {
			if img.At(x, y) != first {
				nonUniform = true
				break
			}
		}
	}
	if !nonUniform {
		t.Fatal("rendered PNG is a single uniform color")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.Image(img)); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	if buf.Len() < 1024 {
		t.Fatalf("encoded PNG too small (%d bytes)", buf.Len())
	}
}

func TestSchemeFieldsAndSecretSeparationAllTenBackends(t *testing.T) {
	sampleValues := map[backup.Scheme]map[string]string{
		backup.SchemeS3: {
			"endpoint": "https://r2.example.com", "bucket": "tamigo", "region": "auto", "root": "/sync",
			"access_key_id": "AKIA_TEST", "secret_access_key": "SECRET_S3_VALUE",
		},
		backup.SchemeWebDAV: {
			"endpoint": "https://dav.jianguoyun.com/dav", "root": "/tamigo",
			"username": "alice", "password": "SECRET_DAV_VALUE",
		},
		backup.SchemeFS: {
			"root": "/tmp/tamigo-backup",
		},
		backup.SchemeSFTP: {
			"endpoint": "nas.local:22", "root": "/backups", "username": "tamigo",
			"password": "SECRET_SFTP_PASSWORD",
		},
		backup.SchemeOSS: {
			"endpoint": "https://oss-cn-hangzhou.aliyuncs.com", "bucket": "tamigo-oss",
			"access_key_id": "LTAI_TEST", "secret_access_key": "SECRET_OSS_VALUE",
		},
		backup.SchemeCOS: {
			"endpoint": "https://tamigo-1250000000.cos.ap-shanghai.myqcloud.com", "bucket": "tamigo-1250000000",
			"access_key_id": "AKID_TEST", "secret_access_key": "SECRET_COS_VALUE",
		},
		backup.SchemeB2: {
			"bucket": "tamigo-b2", "bucket_id": "bid123",
			"access_key_id": "004_TEST", "secret_access_key": "SECRET_B2_VALUE",
		},
		backup.SchemeGDrive: {
			"root": "/Tamigo", "client_id": "cid", "client_secret": "SECRET_GDRIVE", "refresh_token": "SECRET_GDRIVE_RT",
		},
		backup.SchemeDropbox: {
			"root": "/Tamigo", "client_id": "cid", "client_secret": "SECRET_DBX", "refresh_token": "SECRET_DBX_RT",
		},
		backup.SchemeOneDrive: {
			"root": "/Tamigo", "client_id": "cid", "client_secret": "SECRET_OD", "refresh_token": "SECRET_OD_RT",
		},
	}

	for _, desc := range backup.SupportedSchemes() {
		if !theme.HasIcon(SchemeIcon(desc.Scheme)) {
			t.Fatalf("SchemeIcon(%s) = %q is not a vendored Lucide icon", desc.Scheme, SchemeIcon(desc.Scheme))
		}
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
		// Must build valid OpenDAL operator config with BuildOperatorConfig.
		gotScheme, opts, err := backup.BuildOperatorConfig(prof, sec)
		if err != nil {
			t.Fatalf("BuildOperatorConfig(%s): %v", desc.Scheme, err)
		}
		if gotScheme != string(desc.Scheme) || len(opts) == 0 {
			t.Fatalf("unexpected BuildOperatorConfig(%s): %q %v", desc.Scheme, gotScheme, opts)
		}
		// ProfileToNonSecretValues must NEVER contain any secret keys or values.
		nonSec := ProfileToNonSecretValues(prof)
		for k, v := range nonSec {
			if strings.Contains(v, "SECRET_") {
				t.Fatalf("scheme %s leaked secret into non-secret field %q: %q", desc.Scheme, k, v)
			}
		}
	}

	// Verify tamigo-mcp branding and platform-appropriate env var in MCP client config JSON.
	unixSnippet := mcpClientConfigJSONForOS("/tmp/tamigo.sock", "darwin")
	if !strings.Contains(unixSnippet, `"tamigo"`) || !strings.Contains(unixSnippet, `"tamigo-mcp"`) || !strings.Contains(unixSnippet, `"TAMIGO_MCP_SOCKET"`) {
		t.Fatalf("Unix MCPClientConfigJSON missing TAMIGO_MCP_SOCKET: %s", unixSnippet)
	}
	winSnippet := mcpClientConfigJSONForOS(`\\.\pipe\tamigo-mcp`, "windows")
	if !strings.Contains(winSnippet, `"TAMIGO_MCP_ENDPOINT"`) {
		t.Fatalf("Windows MCPClientConfigJSON missing TAMIGO_MCP_ENDPOINT: %s", winSnippet)
	}
}

func waitSettingsFrames(tt *ui.Tester, cond func() bool) bool {
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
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
		Bucket:      "tamigo-vault",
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
	tt := ui.NewTesterWith(view, 1280, 900, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	if err := tt.Click("OpenDAL Backup"); err != nil {
		t.Fatalf("Click(OpenDAL Backup): %v", err)
	}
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

	assertRetinaPNG(t, tt, 2560, 1800)

	// Open Edit wizard and verify saved secret STILL never appears in rendered UI.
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

	// Switch across all 10 OpenDAL schemes and verify scheme-specific labels render dynamically.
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

type delayedPassphraseStore struct {
	store.KeyStore
	reads chan chan error
}

func (s *delayedPassphraseStore) Get(key string) ([]byte, error) {
	if key != store.SyncPassphraseKeyName {
		return s.KeyStore.Get(key)
	}
	reply := make(chan error, 1)
	s.reads <- reply
	select {
	case err := <-reply:
		if err != nil {
			return nil, err
		}
		return s.KeyStore.Get(key)
	case <-time.After(time.Second):
		return nil, errors.New("status read blocked the UI")
	}
}

func TestOpenDALPassphraseStatusAcrossNavigation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ks := &delayedPassphraseStore{store.NewMemoryKeyStore(), make(chan chan error, 4)}
		app := newTestAppWithKeyStore(t, nil, ks)
		tt := ui.NewTester(func() {
			app.SetPostFn(ui.Current().Post)
			ui.Themed(theme.Light()).Children(func() { Page(app) })
		}, 1280, 2200)
		defer tt.Close()
		check := func(want string) {
			t.Helper()
			synctest.Wait()
			tt.Frame()
			if !slices.Contains(tt.Texts(), want) {
				t.Fatalf("missing %q", want)
			}
		}
		click := func(label string) {
			t.Helper()
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		pendingRead := func() chan error {
			t.Helper()
			check("Checking…")
			select {
			case reply := <-ks.reads:
				return reply
			default:
				t.Fatal("no pending passphrase read")
				return nil
			}
		}
		click("OpenDAL Backup")
		first := pendingRead()
		click("General")
		click("OpenDAL Backup")
		pendingRead() <- errors.New("private backend detail")
		check("Status unavailable")
		if hasTextContaining(tt.Texts(), "private backend detail") || slices.Contains(tt.Texts(), "Not Set") {
			t.Fatal("failed status read exposed details or reported a missing passphrase")
		}
		click("General")
		click("OpenDAL Backup")
		beforeSave := pendingRead()
		click("Generate 6×4 Passphrase")
		click("Save Passphrase")
		pendingRead() <- nil
		check("Passphrase Set")
		first <- store.ErrKeyNotFound
		beforeSave <- store.ErrKeyNotFound
		check("Passphrase Set")
		assertNoReactiveBugs(t, tt)
	})
}

func TestOpenDALTestConnectionSyncNowAndSevenToggles(t *testing.T) {
	mem := backup.NewMemStore()
	app := newTestApp(t, mem)

	// Add a machine so Sync Now actually encrypts & uploads real data.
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
		Bucket:      "tamigo-test",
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
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1280, 2200)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()
	if err := tt.Click("OpenDAL Backup"); err != nil {
		t.Fatalf("Click(OpenDAL Backup): %v", err)
	}
	tt.Frame()

	// Generate & save E2EE passphrase via UI buttons.
	if !waitSettingsFrames(tt, func() bool { return slices.Contains(tt.Texts(), "Not Set") }) {
		t.Fatal("missing passphrase was not reported")
	}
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

	// Open Edit and click Test Connection (async).
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click(Edit): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Test Connection"); err != nil {
		t.Fatalf("Click(Test Connection): %v", err)
	}
	if !waitSettingsFrames(tt, func() bool { return hasTextContaining(tt.Texts(), "Connected successfully") }) {
		t.Fatalf("expected Connected successfully message, got %v", tt.Texts())
	}

	// Trigger Sync Now via UI button (async) and confirm encrypted blobs written to MemStore.
	if err := tt.Click("Sync Now"); err != nil {
		t.Fatalf("Click(Sync Now): %v", err)
	}
	if !waitSettingsFrames(tt, func() bool { return app.SyncStatus.Peek().Status == domain.BackupStatusSynced }) {
		t.Fatalf("SyncStatus = %s, want synced (msg=%q)", app.SyncStatus.Peek().Status, app.SyncStatus.Peek().Message)
	}
	objs, err := mem.List(context.Background(), "tamio-sync/v3/")
	if err != nil {
		t.Fatalf("mem.List: %v", err)
	}
	if len(objs) < 3 {
		t.Fatalf("expected repo.json + snapshot + head in MemStore, got %d objects", len(objs))
	}

	// Toggle all 7 SyncKind SwitchRows via UI and confirm Preferences updates.
	switchLabels := []string{
		"Sync Servers",
		"Sync Identities",
		"Sync Snippets",
		"Sync Port Forwards",
		"Sync Known Hosts",
		"Sync Settings",
		"Sync Activity",
	}
	for _, lbl := range switchLabels {
		if err := tt.Click(lbl); err != nil {
			t.Fatalf("Click(%q): %v", lbl, err)
		}
		tt.Frame()
	}
	kinds := app.Preferences.Peek().SyncKinds
	if kinds.Servers || kinds.Identities || kinds.Snippets || kinds.PortForwards || kinds.KnownHosts || kinds.Settings || kinds.Activity {
		t.Fatalf("expected all 7 sync kinds toggled off, got %+v", kinds)
	}

	assertRetinaPNG(t, tt, 2560, 4400)
	assertNoReactiveBugs(t, tt)
}

func TestLegacyTamioV2ImportFlow(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())

	// Build a genuine legacy Tamio v2 encrypted envelope containing 1 machine.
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
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Children(func() {
			ui.Column().Children(func() {
				renderLegacyImportCard(app, vm)
			})
		})
	}
	tt := ui.NewTester(view, 1000, 700)
	defer tt.Close()
	tt.Frame()

	if !hasTextContaining(tt.Texts(), "Tamio v2") {
		t.Fatalf("legacy importer must retain accurate 'Tamio v2' label, got %v", tt.Texts())
	}

	if err := tt.Click("Import Legacy v2 Backup"); err != nil {
		t.Fatalf("Click(Import Legacy v2 Backup): %v", err)
	}
	if !waitSettingsFrames(tt, func() bool { return hasTextContaining(tt.Texts(), "Imported legacy v2: 1 servers") }) {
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

	// Seed a persisted KnownHost, MCP Always Approval, and AgentActivity BEFORE NewAppState.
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
	tt := ui.NewTesterWith(view, 1280, 1400, ui.TesterOptions{Dark: true})
	defer tt.Close()
	tt.Frame()

	// 1. Connection -> SSH & Known Hosts -> Forget.
	if err := tt.Click("Connection"); err != nil {
		t.Fatalf("Click(Connection): %v", err)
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

	// 2. MCP & Approvals -> verify tamigo-mcp snippet, Revoke & Clear Activity.
	if err := tt.Click("MCP & Approvals"); err != nil {
		t.Fatalf("Click(MCP & Approvals): %v", err)
	}
	tt.Frame()
	mcpTexts := tt.Texts()
	if !hasTextContaining(mcpTexts, "claude-desktop") || !hasTextContaining(mcpTexts, "Checked disk space") {
		t.Fatalf("expected approval & activity in MCP tab, got %v", mcpTexts)
	}
	if !hasTextContaining(mcpTexts, "tamigo-mcp") {
		t.Fatalf("expected tamigo-mcp snippet on MCP tab, got %v", mcpTexts)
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

	// 3. General -> Theme Segmented + Live EN <-> zh-CN switching.
	if err := tt.Click("General"); err != nil {
		t.Fatalf("Click(General): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Dark"); err != nil {
		t.Fatalf("Click(Dark): %v", err)
	}
	tt.Frame()
	if app.Preferences.Peek().Appearance != domain.AppearanceDark {
		t.Fatalf("Appearance = %q, want dark", app.Preferences.Peek().Appearance)
	}
	if err := tt.Click("简体中文"); err != nil {
		t.Fatalf("Click(简体中文): %v", err)
	}
	tt.Frame()
	if app.Locale.Peek() != i18n.LocaleZHCN {
		t.Fatalf("Locale = %q, want zh-CN", app.Locale.Peek())
	}
	zhTexts := tt.Texts()
	if !slices.Contains(zhTexts, "OpenDAL 加密备份") || !slices.Contains(zhTexts, "外观与语言") {
		t.Fatalf("expected Chinese category labels after switch, got %v", zhTexts)
	}

	if err := tt.Click("English"); err != nil {
		t.Fatalf("Click(English): %v", err)
	}
	tt.Frame()
	if app.Locale.Peek() != i18n.LocaleEN {
		t.Fatalf("Locale = %q, want en", app.Locale.Peek())
	}

	// 4. About Tamigo tab renders cleanly with Tamigo branding & Apache OpenDAL attribution.
	if err := tt.Click("About"); err != nil {
		t.Fatalf("Click(About): %v", err)
	}
	tt.Frame()
	aboutTexts := tt.Texts()
	if !hasTextContaining(aboutTexts, "Tamigo") || !hasTextContaining(aboutTexts, "Apache OpenDAL") {
		t.Fatalf("expected Tamigo & Apache OpenDAL attribution on About tab, got %v", aboutTexts)
	}

	assertNoReactiveBugs(t, tt)
}

func TestSettingsMobileCompactNavigation(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())

	view := func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 390, 844)
	defer tt.Close()
	tt.SetScale(2)
	tt.Frame()

	// The grouped list includes both backup and the last category.
	if !slices.Contains(tt.Texts(), "OpenDAL Backup") || !slices.Contains(tt.Texts(), "About") {
		t.Fatalf("mobile settings missing category list: %v", tt.Texts())
	}
	assertRetinaPNG(t, tt, 780, 1688)

	// Tapping About pushes detail page with Settings back button.
	if err := tt.Click("About"); err != nil {
		t.Fatalf("mobile Click(About): %v", err)
	}
	tt.Frame()
	if !hasTextContaining(tt.Texts(), "Apache OpenDAL") || !slices.Contains(tt.Texts(), "Settings") {
		t.Fatalf("mobile pushed About page missing content/back button: %v", tt.Texts())
	}
	if err := tt.Click("Settings"); err != nil {
		t.Fatalf("mobile Click(Settings back): %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "OpenDAL Backup") {
		t.Fatalf("expected category list after tapping Back on mobile: %v", tt.Texts())
	}

	assertNoReactiveBugs(t, tt)
}

func TestBackupSecretReuseGuardOnEndpointChange(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "Prod S3",
		Scheme:      "s3",
		Bucket:      "prod-bucket",
		Endpoint:    "https://s3.trusted.example.com",
		Region:      "auto",
		AccessKeyID: "AKIA_PROD",
	}
	sec := domain.BackupSecret{
		ProfileID:       prof.ID,
		SecretAccessKey: "ULTRA_SECRET_S3_KEY",
	}
	if err := app.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}

	vm := newBackupSectionState(app)
	vm.openEditWizard(app, prof)

	// Unchanged endpoint/bucket/scheme/accessKey must reuse stored secret.
	_, reusedSec, err := vm.buildWithPreservedSecrets(app)
	if err != nil {
		t.Fatalf("buildWithPreservedSecrets unchanged: %v", err)
	}
	if reusedSec.SecretAccessKey != sec.SecretAccessKey {
		t.Fatalf("expected stored secret to be reused when target unchanged, got %q", reusedSec.SecretAccessKey)
	}

	// Changing Endpoint to a different host MUST NOT forward stored SecretAccessKey!
	vm.fieldSignals["endpoint"].Set("https://evil.attacker.example.com")
	_, changedSec, err := vm.buildWithPreservedSecrets(app)
	if err != nil {
		t.Fatalf("buildWithPreservedSecrets changed endpoint: %v", err)
	}
	if changedSec.SecretAccessKey != "" {
		t.Fatalf("stored secret leaked to changed endpoint: %q", changedSec.SecretAccessKey)
	}
}

func TestEnableBiometricLockRequiresAvailabilityAndLiveAuth(t *testing.T) {
	app := newTestApp(t, backup.NewMemStore())

	// 1. Unavailable biometrics (e.g. Android API 26/27 or no screen lock): must fail without calling auth or persisting.
	authCalled := false
	err := enableBiometricLockWithVerification(
		context.Background(),
		app,
		func(context.Context) (bool, error) { return false, nil },
		func(context.Context, string) error {
			authCalled = true
			return nil
		},
	)
	if !errors.Is(err, errBiometricsUnavailable) {
		t.Fatalf("expected errBiometricsUnavailable, got %v", err)
	}
	if authCalled {
		t.Fatal("authFn must not be called when biometrics are unavailable")
	}
	if app.BiometricLockEnabled() {
		t.Fatal("BiometricLock must stay disabled when biometrics are unavailable")
	}

	// 2. Available biometrics, but live auth fails/cancels: must NOT persist BiometricLock.
	err = enableBiometricLockWithVerification(
		context.Background(),
		app,
		func(context.Context) (bool, error) { return true, nil },
		func(context.Context, string) error { return errors.New("user canceled") },
	)
	if err == nil {
		t.Fatal("expected error when live biometric authentication fails")
	}
	if app.BiometricLockEnabled() {
		t.Fatal("BiometricLock must stay disabled when live biometric auth fails")
	}

	// 3. Available biometrics + live auth succeeds: persists BiometricLock=true.
	err = enableBiometricLockWithVerification(
		context.Background(),
		app,
		func(context.Context) (bool, error) { return true, nil },
		func(context.Context, string) error { return nil },
	)
	if err != nil {
		t.Fatalf("expected enableBiometricLockWithVerification to succeed: %v", err)
	}
	if !app.BiometricLockEnabled() {
		t.Fatal("BiometricLock must be persisted true after availability + live auth succeed")
	}
}

func TestMobileSettingsLanguageAndGrouping(t *testing.T) {
	for _, width := range []float32{320, 360, 430} {
		app := newTestApp(t, backup.NewMemStore())
		tt := mobileSettings(t, app, width)
		rect := func(label string) ui.Rect {
			t.Helper()
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.X+r.W > width {
				t.Fatalf("width %v: %q out of bounds: %v", width, label, r)
			}
			return r
		}
		before := rect("About")
		clickAll(t, tt, "Appearance", "Dark")
		if app.Preferences.Peek().Appearance != domain.AppearanceDark {
			t.Fatal("theme selection was not persisted")
		}
		// Check the upper edge of the touch target outside the visible track.
		for _, node := range tt.Access().Nodes {
			if node.Label == "Liquid Glass" && node.Bounds.X > float64(width)/2 {
				r := node.Bounds
				tt.ClickAt(ui.Point{X: float32(r.X + r.W/2), Y: float32(r.Y+r.H/2) - theme.TouchTarget/2 + 1})
				tt.Frame()
				break
			}
		}
		if !app.Preferences.Peek().MobileGlassDisabled {
			t.Fatal("material switch did not disable glass")
		}
		english := rect("English")
		chinese := rect("简体中文")
		if chinese.Y < english.Y+theme.TouchTarget {
			t.Fatal("language rows overlap")
		}
		clickAll(t, tt, "简体中文")
		if app.Locale.Peek() != i18n.LocaleZHCN || !tt.Checked("深色") || !tt.Checked("简体中文") {
			t.Fatal("language or theme selection lost")
		}
		if rect("English") != english || rect("简体中文") != chinese {
			t.Errorf("language controls moved on %vpt phone", width)
		}
		clickAll(t, tt, "液态玻璃")
		if app.Preferences.Peek().MobileGlassDisabled {
			t.Fatal("material switch did not re-enable glass")
		}
		clickAll(t, tt, "设置")
		if after := rect("关于"); after.Y != before.Y {
			t.Errorf("width %v category moved after translation: %v -> %v", width, before, after)
		}
		clickAll(t, tt, "监控与安全")
		if !tt.HasExactText("应用与生物识别锁定") || tt.HasExactText("终端字号") {
			t.Fatal("app lock group is missing or mixed with terminal settings")
		}
		clickAll(t, tt, "设置", "终端与文件")
		if !tt.HasExactText("终端字号") {
			t.Fatal("terminal settings missing")
		}
		tt.Resize(1180, 850)
		tt.Frame()
		if !tt.HasExactText("字体") || tt.HasExactText("终端字号") {
			t.Fatal("desktop text settings not restored")
		}
		assertNoReactiveBugs(t, tt)
	}
	for _, q := range []string{"指纹", "app lock", "Face ID"} {
		matches := matchingCategories(mobileCategories, q)
		if len(matches) != 1 || matches[0].id != tabSecurity {
			t.Errorf("search %q: %v", q, matches)
		}
	}
}
