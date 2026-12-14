package syncengine_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/opendalnative"
	"github.com/delete-cloud/tamio-mygo/internal/ssh"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/syncengine"
)

// Compile-time cross-package interface compatibility guards.
var (
	_ syncengine.SyncCodec = (*crypto.SyncCodec)(nil)
	_ backup.ObjectStore   = (*backup.MemStore)(nil)
	_ backup.ObjectStore   = (*backup.LocalFSStore)(nil)
)

func TestCrossPackageE2EEv3BackupRestoreOverLocalFS(t *testing.T) {
	remoteDir := t.TempDir()
	objStore, err := backup.NewLocalFSStore(remoteDir)
	if err != nil {
		t.Fatalf("NewLocalFSStore: %v", err)
	}
	defer objStore.Close()

	runE2EEBackupRestoreSuite(t, objStore, remoteDir)
}

func TestCrossPackageE2EEv3BackupRestoreOverOpenDALNative(t *testing.T) {
	if !opendalnative.Available() {
		t.Skip("libtamio_opendal not staged; run ./scripts/build-opendal.sh or set TAMIO_OPENDAL_LIB")
	}
	remoteDir := t.TempDir()
	objStore, err := opendalnative.Open(string(backup.SchemeFS), map[string]string{
		"root": remoteDir,
	})
	if err != nil {
		t.Fatalf("opendalnative.Open(fs): %v", err)
	}
	defer objStore.Close()

	runE2EEBackupRestoreSuite(t, objStore, remoteDir)
}

func runE2EEBackupRestoreSuite(t *testing.T, objStore backup.ObjectStore, remoteDir string) {
	t.Helper()
	ctx := context.Background()

	passphrase, err := crypto.GeneratePassphrase()
	if err != nil {
		t.Fatalf("GeneratePassphrase: %v", err)
	}
	codec := crypto.NewSyncCodec()

	// Device A: create encrypted VaultStore, generate real Ed25519 key, store entities.
	dirA := t.TempDir()
	ksA := store.NewMemoryKeyStore()
	vaultA, err := store.OpenVault(dirA, ksA)
	if err != nil {
		t.Fatalf("OpenVault A: %v", err)
	}
	defer vaultA.Close()

	privPEM, pubAuth, err := ssh.GenerateEd25519Key("ops@tamio-e2e")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	secretPassword := "super-secret-e2e-pass-98765"
	ident := domain.Identity{
		ID:         uuid.New(),
		Username:   "deploy",
		Password:   secretPassword,
		PrivateKey: privPEM,
		PublicKey:  pubAuth,
		Group:      "Production",
	}
	ident.SetName("Prod Ed25519")
	if err := vaultA.UpsertIdentity(ident); err != nil {
		t.Fatalf("UpsertIdentity: %v", err)
	}

	identIDStr := ident.ID.String()
	mach := domain.Machine{
		ID:                 uuid.New(),
		RemoteAddress:      "198.51.100.42",
		RemotePort:         "2222",
		Name:               "tokyo-prod-01",
		Group:              "Production",
		Comment:            "primary cluster node",
		AssociatedIdentity: &identIDStr,
	}
	mach.SetUsername("deploy")
	mach.SetTags([]string{"prod", "tokyo"})
	if err := vaultA.UpsertMachine(mach); err != nil {
		t.Fatalf("UpsertMachine: %v", err)
	}

	snip := domain.Snippet{
		ID:    uuid.New(),
		Name:  "Check Disk",
		Group: "Ops",
		Code:  "df -h && free -m",
	}
	if err := vaultA.UpsertSnippet(snip); err != nil {
		t.Fatalf("UpsertSnippet: %v", err)
	}
	if err := vaultA.Flush(); err != nil {
		t.Fatalf("Flush A: %v", err)
	}

	// Sync Device A -> ObjectStore.
	now := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	engA, err := syncengine.NewEngine(syncengine.Config{
		DeviceID: "mac-arm64-a",
		Store:    objStore,
		Codec:    codec,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewEngine A: %v", err)
	}
	toggles := domain.DefaultSyncKindToggles()
	resA, err := engA.SyncOnce(ctx, passphrase, snapshotFromVault(vaultA), vaultA.SyncState(), toggles)
	if err != nil {
		t.Fatalf("SyncOnce A: %v", err)
	}
	if !resA.Published || resA.SnapshotID == "" {
		t.Fatalf("expected Device A to publish initial snapshot, got %+v", resA)
	}
	if err := vaultA.ApplySyncBatch(toApplyBatch(resA)); err != nil {
		t.Fatalf("ApplySyncBatch A: %v", err)
	}
	if err := vaultA.Flush(); err != nil {
		t.Fatalf("Flush A after sync: %v", err)
	}

	// Verify ZERO plaintext secrets on disk in BOTH vault.enc and OpenDAL remote storage.
	forbiddenPlaintext := [][]byte{
		[]byte(secretPassword),
		[]byte("BEGIN OPENSSH PRIVATE KEY"),
		[]byte("198.51.100.42"),
		[]byte(passphrase),
	}
	assertNoPlaintextOnDisk(t, filepath.Join(dirA, store.VaultFileName), forbiddenPlaintext)
	assertNoPlaintextInTree(t, remoteDir, forbiddenPlaintext)

	// Device B: fresh empty VaultStore; wrong passphrase must fail fast.
	dirB := t.TempDir()
	ksB := store.NewMemoryKeyStore()
	vaultB, err := store.OpenVault(dirB, ksB)
	if err != nil {
		t.Fatalf("OpenVault B: %v", err)
	}
	defer vaultB.Close()

	engB, err := syncengine.NewEngine(syncengine.Config{
		DeviceID: "ios-arm64-b",
		Store:    objStore,
		Codec:    codec,
		Now:      func() time.Time { return now.Add(time.Minute) },
	})
	if err != nil {
		t.Fatalf("NewEngine B: %v", err)
	}

	if _, err := engB.SyncOnce(ctx, "wrong-passphrase-1234", snapshotFromVault(vaultB), vaultB.SyncState(), toggles); !errors.Is(err, syncengine.ErrWrongPassphrase) {
		t.Fatalf("SyncOnce B with wrong passphrase = %v, want ErrWrongPassphrase", err)
	}

	// Device B syncs with real passphrase -> restores all entities cleanly.
	resB, err := engB.SyncOnce(ctx, passphrase, snapshotFromVault(vaultB), vaultB.SyncState(), toggles)
	if err != nil {
		t.Fatalf("SyncOnce B: %v", err)
	}
	if err := vaultB.ApplySyncBatch(toApplyBatch(resB)); err != nil {
		t.Fatalf("ApplySyncBatch B: %v", err)
	}
	if err := vaultB.Flush(); err != nil {
		t.Fatalf("Flush B: %v", err)
	}
	if err := vaultB.Close(); err != nil {
		t.Fatalf("Close B: %v", err)
	}

	// Re-open Vault B from disk and verify exact round-trip of all entities & secrets.
	vaultBReopened, err := store.OpenVault(dirB, ksB)
	if err != nil {
		t.Fatalf("re-open Vault B: %v", err)
	}
	defer vaultBReopened.Close()

	gotMach, err := vaultBReopened.Machine(mach.ID)
	if err != nil {
		t.Fatalf("Vault B missing restored machine: %v", err)
	}
	if gotMach.Name != mach.Name || gotMach.RemoteAddress != mach.RemoteAddress || gotMach.RemotePort != mach.RemotePort {
		t.Fatalf("restored machine mismatch: got %+v, want %+v", gotMach, mach)
	}

	gotIdent, err := vaultBReopened.Identity(ident.ID)
	if err != nil {
		t.Fatalf("Vault B missing restored identity: %v", err)
	}
	if gotIdent.Password != secretPassword || gotIdent.PrivateKey != privPEM || gotIdent.PublicKey != pubAuth {
		t.Fatalf("restored identity credentials mismatch")
	}

	gotSnips := vaultBReopened.Snippets()
	if len(gotSnips) != 1 || gotSnips[0].ID != snip.ID || gotSnips[0].Code != snip.Code {
		t.Fatalf("restored snippets = %+v, want [%+v]", gotSnips, snip)
	}

	// Legacy Tamio v2 import round-trip through real crypto.OpenV2 -> syncengine.ImportLegacyV2 -> VaultStore.
	legacyHostID := uuid.New()
	legacyPlain := []byte(`{
		"machines": {
			"` + legacyHostID.String() + `": {
				"modified": 818985600.0,
				"value": {
					"id": "` + legacyHostID.String() + `",
					"remoteAddress": "203.0.113.77",
					"remotePort": "22",
					"name": "legacy-icloud-box",
					"group": "Migrated",
					"lastConnection": 0,
					"lastBanner": "",
					"comment": "from macOS Tamio v0.2.21",
					"attachment": {"username": "root"}
				}
			}
		},
		"identities": {},
		"snippets": {},
		"portForwards": {},
		"knownHosts": {},
		"preferences": {},
		"activity": []
	}`)
	salt := []byte("0123456789abcdef")
	v2Env, err := crypto.SealV2RawJSONForTest("legacy-passphrase-42", salt, 100_000, legacyPlain)
	if err != nil {
		t.Fatalf("SealV2RawJSONForTest: %v", err)
	}
	v2Res, err := engB.ImportLegacyV2("legacy-passphrase-42", v2Env, snapshotFromVault(vaultBReopened), vaultBReopened.SyncState(), toggles)
	if err != nil {
		t.Fatalf("ImportLegacyV2: %v", err)
	}
	if err := vaultBReopened.ApplySyncBatch(toApplyBatch(v2Res)); err != nil {
		t.Fatalf("ApplySyncBatch v2: %v", err)
	}
	migrated, err := vaultBReopened.Machine(legacyHostID)
	if err != nil {
		t.Fatalf("missing migrated legacy v2 host: %v", err)
	}
	if migrated.Name != "legacy-icloud-box" || migrated.RemoteAddress != "203.0.113.77" {
		t.Fatalf("migrated legacy host mismatch: %+v", migrated)
	}
}

func snapshotFromVault(v *store.VaultStore) syncengine.LocalSnapshot {
	return syncengine.LocalSnapshot{
		Machines:     v.Machines(),
		Identities:   v.Identities(),
		Snippets:     v.Snippets(),
		PortForwards: v.PortForwards(),
		KnownHosts:   v.KnownHosts(),
		Preferences:  v.PreferenceItems(),
		Activity:     v.Activity(),
	}
}

func toApplyBatch(r syncengine.SyncResult) store.SyncApplyBatch {
	return store.SyncApplyBatch{
		Machines:        r.Changes.Machines,
		Identities:      r.Changes.Identities,
		Snippets:        r.Changes.Snippets,
		PortForwards:    r.Changes.PortForwards,
		KnownHosts:      r.Changes.KnownHosts,
		PreferenceItems: r.Changes.Preferences,
		Activity:        r.Changes.Activity,
		NextSyncState:   r.NextState,
	}
}

func assertNoPlaintextOnDisk(t *testing.T, filePath string, secrets [][]byte) {
	t.Helper()
	raw, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read %s: %v", filePath, err)
	}
	for _, sec := range secrets {
		if bytes.Contains(raw, sec) {
			t.Fatalf("file %s leaked plaintext secret %q", filePath, string(sec))
		}
	}
}

func assertNoPlaintextInTree(t *testing.T, root string, secrets [][]byte) {
	t.Helper()
	fileCount := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		fileCount++
		assertNoPlaintextOnDisk(t, p, secrets)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	if fileCount < 3 {
		t.Fatalf("expected >= 3 backup objects in %s (repo.json, head, snapshot), found %d", root, fileCount)
	}
}
