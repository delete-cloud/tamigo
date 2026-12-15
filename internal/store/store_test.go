package store_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/delete-cloud/tamio-mygo/internal/crypto"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/store"
)

func TestKeyStoreLimitsAndSemantics(t *testing.T) {
	ks := store.NewMemoryKeyStore()

	if _, err := ks.Get("missing"); !errors.Is(err, store.ErrKeyNotFound) {
		t.Fatalf("Get(missing) = %v, want ErrKeyNotFound", err)
	}

	// Exactly MaxSecretBytes (2560) succeeds; 2561 fails with ErrSecretTooLarge.
	exact := bytes.Repeat([]byte("a"), store.MaxSecretBytes)
	if err := ks.Set("exact", exact); err != nil {
		t.Fatalf("Set(2560B): %v", err)
	}
	got, err := ks.Get("exact")
	if err != nil || !bytes.Equal(got, exact) {
		t.Fatalf("Get(exact) mismatch: err=%v len=%d", err, len(got))
	}
	// Mutating returned slice must not mutate store.
	got[0] = 'Z'
	got2, _ := ks.Get("exact")
	if got2[0] != 'a' {
		t.Fatal("MemoryKeyStore did not defensively copy on Get")
	}

	tooBig := bytes.Repeat([]byte("b"), store.MaxSecretBytes+1)
	if err := ks.Set("big", tooBig); !errors.Is(err, store.ErrSecretTooLarge) {
		t.Fatalf("Set(2561B) = %v, want ErrSecretTooLarge", err)
	}

	if err := ks.Delete("exact"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := ks.Get("exact"); !errors.Is(err, store.ErrKeyNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrKeyNotFound", err)
	}
}

func TestVaultStoreCRUDPersistenceAndEncryptionAtRest(t *testing.T) {
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()

	vs, err := store.OpenVault(dir, ks, store.WithDebounce(25*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	if vs.IsReadOnly() || !vs.SavesChanges() {
		t.Fatalf("fresh vault should be writable, readOnly=%v reason=%v", vs.IsReadOnly(), vs.ReadOnlyReason())
	}
	deviceID := vs.DeviceID()
	if deviceID == "" {
		t.Fatal("expected non-empty DeviceID")
	}

	// Verify ONLY the 32-byte master key is in KeyStore.
	mk, err := ks.Get(store.MasterKeyName)
	if err != nil || len(mk) != crypto.MasterKeySize {
		t.Fatalf("master key in keystore: len=%d err=%v", len(mk), err)
	}

	// Insert all entity types.
	identID := uuid.New()
	privIdentID := uuid.New()
	ident := domain.Identity{
		ID:         identID,
		Password:   "super-secret-ssh-pass-999",
		PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nTOPSECRETKEYMATERIAL\n-----END OPENSSH PRIVATE KEY-----",
		PublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest",
		Group:      "Ops",
	}
	ident.SetName("Deploy Key")
	if err := vs.UpsertIdentity(ident); err != nil {
		t.Fatalf("UpsertIdentity: %v", err)
	}

	privIdent := domain.Identity{
		ID:       privIdentID,
		Password: "inline-server-password",
	}
	privIdent.SetPrivate(true)
	if err := vs.UpsertIdentity(privIdent); err != nil {
		t.Fatalf("UpsertIdentity(private): %v", err)
	}
	if shared := vs.SharedIdentities(); len(shared) != 1 || shared[0].ID != identID {
		t.Fatalf("SharedIdentities = %+v, want only non-private identity", shared)
	}

	identIDStr := identID.String()
	mid := uuid.New()
	mach := domain.Machine{
		ID:                 mid,
		RemoteAddress:      "prod-secret-host.internal",
		RemotePort:         "2222",
		Name:               "JP Tokyo 01",
		Group:              "Production",
		AssociatedIdentity: &identIDStr,
	}
	mach.SetUsername("deploy")
	mach.SetTags([]string{"prod", "jp"})
	if err := vs.UpsertMachine(mach); err != nil {
		t.Fatalf("UpsertMachine: %v", err)
	}

	snip := domain.Snippet{ID: uuid.New(), Name: "Disk Check", Group: "Ops", Code: "df -h"}
	if err := vs.UpsertSnippet(snip); err != nil {
		t.Fatalf("UpsertSnippet: %v", err)
	}

	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           5432,
		TargetHost:         "127.0.0.1",
		TargetPort:         5432,
		UsingMachine:       &mid,
	}
	if err := vs.UpsertPortForward(pf); err != nil {
		t.Fatalf("UpsertPortForward: %v", err)
	}

	kh := domain.NewKnownHost("[prod-secret-host.internal]:2222", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestHostKey")
	if err := vs.UpsertKnownHost(kh); err != nil {
		t.Fatalf("UpsertKnownHost: %v", err)
	}

	prefs := domain.DefaultPreferences()
	prefs.Appearance = domain.AppearanceDark
	prefs.TerminalFontSize = 15
	if err := vs.SetPreferences(prefs); err != nil {
		t.Fatalf("SetPreferences: %v", err)
	}

	vBool := true
	pi := domain.NewPreferenceItem("sb.moe.tamio.liveStatus", domain.PreferenceValue{Kind: domain.PrefKindBool, Bool: &vBool})
	if err := vs.UpsertPreferenceItem(pi); err != nil {
		t.Fatalf("UpsertPreferenceItem: %v", err)
	}

	act := domain.AgentActivity{
		ID:        uuid.New(),
		Date:      time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		Device:    "M4-Mac",
		Client:    "claude-code",
		Tool:      "run_command",
		Hosts:     []string{mid.String()},
		HostNames: []string{mach.Name},
		Summary:   "Check disk",
		Detail:    "df -h",
		Outcome:   "ok",
	}
	if err := vs.RecordActivity(act); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}

	profID := uuid.New()
	prof := domain.BackupProfile{
		ID:       profID,
		Name:     "Cloudflare R2",
		Scheme:   "s3",
		Endpoint: "https://acct.r2.cloudflarestorage.com",
		Bucket:   "tamio-vault",
		Region:   "auto",
	}
	if err := vs.UpsertBackupProfile(prof); err != nil {
		t.Fatalf("UpsertBackupProfile: %v", err)
	}
	sec := domain.BackupSecret{
		ProfileID:       profID,
		SecretAccessKey: "ULTRA-SECRET-R2-KEY-987654321",
		SyncPassphrase:  "abcd-efgh-jkm2-3456-789a-bcde",
	}
	if err := vs.SetBackupSecret(sec); err != nil {
		t.Fatalf("SetBackupSecret: %v", err)
	}

	if err := vs.AllowMCPClientAlways("claude-code"); err != nil {
		t.Fatalf("AllowMCPClientAlways: %v", err)
	}
	if err := vs.SetSyncPassphrase("abcd-efgh-jkm2-3456-789a-bcde"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	// Validation fail-fast: secret in BackupProfile.Options must be rejected.
	badProf := prof
	badProf.ID = uuid.New()
	badProf.Options = map[string]string{"secret_access_key": "leaked"}
	if err := vs.UpsertBackupProfile(badProf); !errors.Is(err, domain.ErrSecretInConfig) {
		t.Fatalf("UpsertBackupProfile(secret in options) = %v, want ErrSecretInConfig", err)
	}

	if err := vs.Flush(); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := vs.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Inspect raw vault.enc on disk: 0600 permissions, TMV1 header, ZERO plaintext secrets.
	vaultPath := filepath.Join(dir, store.VaultFileName)
	info, err := os.Stat(vaultPath)
	if err != nil {
		t.Fatalf("stat vault.enc: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("vault.enc perm = %o, want 0600", perm)
	}
	raw, err := os.ReadFile(vaultPath)
	if err != nil {
		t.Fatalf("read vault.enc: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(crypto.VaultMagic)) {
		t.Fatalf("vault.enc missing %q magic", crypto.VaultMagic)
	}
	for _, secret := range []string{
		"super-secret-ssh-pass-999",
		"TOPSECRETKEYMATERIAL",
		"ULTRA-SECRET-R2-KEY-987654321",
		"prod-secret-host.internal",
	} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("vault.enc leaked plaintext %q", secret)
		}
	}

	// Re-open vault and verify complete persistence.
	vs2, err := store.OpenVault(dir, ks)
	if err != nil {
		t.Fatalf("re-open vault: %v", err)
	}
	defer vs2.Close()

	if vs2.DeviceID() != deviceID {
		t.Fatalf("DeviceID changed across reload: %q vs %q", vs2.DeviceID(), deviceID)
	}
	gotMach, err := vs2.Machine(mid)
	if err != nil || gotMach.Name != "JP Tokyo 01" || gotMach.Username() != "deploy" {
		t.Fatalf("reloaded machine = (%+v, %v)", gotMach, err)
	}
	gotIdent, err := vs2.Identity(identID)
	if err != nil || gotIdent.Password != "super-secret-ssh-pass-999" {
		t.Fatalf("reloaded identity mismatch: err=%v", err)
	}
	if len(vs2.Snippets()) != 1 || len(vs2.PortForwards()) != 1 || len(vs2.KnownHosts()) != 1 || len(vs2.Activity()) != 1 {
		t.Fatalf("reloaded entity counts wrong: sn=%d pf=%d kh=%d act=%d",
			len(vs2.Snippets()), len(vs2.PortForwards()), len(vs2.KnownHosts()), len(vs2.Activity()))
	}
	if vs2.Preferences().Appearance != domain.AppearanceDark || vs2.Preferences().TerminalFontSize != 15 {
		t.Fatalf("reloaded preferences mismatch: %+v", vs2.Preferences())
	}
	gotSec, err := vs2.BackupSecret(profID)
	if err != nil || gotSec.SecretAccessKey != sec.SecretAccessKey {
		t.Fatalf("reloaded backup secret mismatch: err=%v", err)
	}
	gotPass, err := vs2.SyncPassphrase()
	if err != nil || gotPass != "abcd-efgh-jkm2-3456-789a-bcde" {
		t.Fatalf("SyncPassphrase = (%q, %v)", gotPass, err)
	}
	if allowed := vs2.MCPAlwaysAllowed(); len(allowed) != 1 || allowed[0] != "claude-code" {
		t.Fatalf("MCPAlwaysAllowed = %v", allowed)
	}
}

func TestVaultStoreDebouncedPersistence(t *testing.T) {
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()

	vs, err := store.OpenVault(dir, ks, store.WithDebounce(40*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vs.Close()

	m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.9", RemotePort: "22", Name: "Debounced"}
	if err := vs.UpsertMachine(m); err != nil {
		t.Fatalf("UpsertMachine: %v", err)
	}

	// Wait for debounce timer to flush automatically without calling Flush().
	deadline := time.Now().Add(500 * time.Millisecond)
	vaultPath := filepath.Join(dir, store.VaultFileName)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(vaultPath); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := os.Stat(vaultPath); err != nil {
		t.Fatalf("debounced write never flushed vault.enc: %v", err)
	}
}

func TestVaultStoreCorruptRecoveryPreservesOriginalOnce(t *testing.T) {
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()

	// Seed a valid master key first.
	mk, _ := crypto.GenerateMasterKey()
	if err := ks.Set(store.MasterKeyName, mk); err != nil {
		t.Fatalf("seed master key: %v", err)
	}

	vaultPath := filepath.Join(dir, store.VaultFileName)
	firstCorruptBytes := []byte("NOT-A-VALID-VAULT-BLOB-ORIGINAL")
	if err := os.WriteFile(vaultPath, firstCorruptBytes, 0o600); err != nil {
		t.Fatalf("write corrupt vault: %v", err)
	}

	vs, err := store.OpenVault(dir, ks)
	if err != nil {
		t.Fatalf("OpenVault on corrupt file: %v", err)
	}
	if !vs.RecoveredFromCorruption() {
		t.Fatal("expected RecoveredFromCorruption() == true")
	}
	backupPath := vs.CorruptBackupPath()
	if backupPath != vaultPath+store.CorruptSuffix {
		t.Fatalf("CorruptBackupPath = %q, want %q", backupPath, vaultPath+store.CorruptSuffix)
	}
	gotBackup, err := os.ReadFile(backupPath)
	if err != nil || !bytes.Equal(gotBackup, firstCorruptBytes) {
		t.Fatalf("corrupt backup bytes = %q (err=%v), want %q", gotBackup, err, firstCorruptBytes)
	}
	_ = vs.Close()

	// Write a second corrupt file (valid TMV1 header, invalid JSON inside).
	vc, _ := crypto.NewVaultCipher(mk)
	secondCorrupt, _ := vc.Seal([]byte("{invalid-json"))
	if err := os.WriteFile(vaultPath, secondCorrupt, 0o600); err != nil {
		t.Fatalf("write second corrupt vault: %v", err)
	}

	vs2, err := store.OpenVault(dir, ks)
	if err != nil {
		t.Fatalf("OpenVault second corrupt: %v", err)
	}
	defer vs2.Close()
	if !vs2.RecoveredFromCorruption() {
		t.Fatal("expected RecoveredFromCorruption() == true on invalid JSON")
	}
	// Original .corrupt backup must remain untouched!
	gotBackupAfter, err := os.ReadFile(backupPath)
	if err != nil || !bytes.Equal(gotBackupAfter, firstCorruptBytes) {
		t.Fatalf("second corruption overwrote original .corrupt backup: got %q", gotBackupAfter)
	}
}

func TestVaultStoreReadOnlySafetyMode(t *testing.T) {
	t.Run("keystore read error keeps existing vault untouched", func(t *testing.T) {
		dir := t.TempDir()
		ks := store.NewMemoryKeyStore()

		vs, err := store.OpenVault(dir, ks)
		if err != nil {
			t.Fatalf("OpenVault: %v", err)
		}
		m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "KeepMe"}
		_ = vs.UpsertMachine(m)
		if err := vs.Flush(); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		_ = vs.Close()

		beforeBytes, _ := os.ReadFile(filepath.Join(dir, store.VaultFileName))

		// Simulate locked/denied OS keychain.
		ks.GetErr = errors.ErrUnsupported
		ro, err := store.OpenVault(dir, ks)
		if err != nil {
			t.Fatalf("OpenVault(read-only): %v", err)
		}
		defer ro.Close()

		if !ro.IsReadOnly() || ro.SavesChanges() || ro.ReadOnlyReason() == nil {
			t.Fatalf("expected read-only mode, got readOnly=%v reason=%v", ro.IsReadOnly(), ro.ReadOnlyReason())
		}
		if err := ro.UpsertMachine(m); !errors.Is(err, store.ErrReadOnly) {
			t.Fatalf("UpsertMachine in read-only = %v, want ErrReadOnly", err)
		}
		if err := ro.Flush(); !errors.Is(err, store.ErrReadOnly) {
			t.Fatalf("Flush in read-only = %v, want ErrReadOnly", err)
		}

		afterBytes, _ := os.ReadFile(filepath.Join(dir, store.VaultFileName))
		if !bytes.Equal(beforeBytes, afterBytes) {
			t.Fatal("read-only safety mode modified existing vault.enc on disk!")
		}
	})

	t.Run("vault exists on disk without master key enters read-only and backs up", func(t *testing.T) {
		dir := t.TempDir()
		vaultPath := filepath.Join(dir, store.VaultFileName)
		orig := []byte("TMV1-orphan-encrypted-vault-bytes")
		if err := os.WriteFile(vaultPath, orig, 0o600); err != nil {
			t.Fatalf("write orphan vault: %v", err)
		}

		emptyKS := store.NewMemoryKeyStore()
		ro, err := store.OpenVault(dir, emptyKS)
		if err != nil {
			t.Fatalf("OpenVault(orphan): %v", err)
		}
		defer ro.Close()

		if !ro.IsReadOnly() {
			t.Fatal("expected read-only mode when vault exists without master key")
		}
		if ro.CorruptBackupPath() == "" {
			t.Fatal("expected orphan vault to be backed up to .corrupt")
		}
		// Keystore must NOT have been populated with a replacement master key.
		if _, err := emptyKS.Get(store.MasterKeyName); !errors.Is(err, store.ErrKeyNotFound) {
			t.Fatalf("expected empty keystore, got err=%v", err)
		}
	})

	t.Run("keystore set failure enters read-only mode", func(t *testing.T) {
		dir := t.TempDir()
		ks := store.NewMemoryKeyStore()
		ks.SetErr = errors.New("keychain write denied")

		ro, err := store.OpenVault(dir, ks)
		if err != nil {
			t.Fatalf("OpenVault(set fail): %v", err)
		}
		defer ro.Close()

		if !ro.IsReadOnly() {
			t.Fatal("expected read-only mode when master key cannot be persisted")
		}
	})
}

func TestVaultStoreApplySyncBatchAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()
	vs, err := store.OpenVault(dir, ks, store.WithDebounce(20*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vs.Close()

	m1 := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "M1"}
	m2 := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.2", RemotePort: "22", Name: "M2"}
	_ = vs.UpsertMachine(m1)

	now := time.Now().UTC()
	nextState := domain.NewSyncState()
	d := "abc"
	nextState.Machines[m2.ID.String()] = domain.SyncStamp{Digest: &d, Modified: now}

	err = vs.ApplySyncBatch(store.SyncApplyBatch{
		Machines: []domain.SyncChange[domain.Machine]{
			{Kind: domain.SyncChangeRemove, ID: m1.ID},
			{Kind: domain.SyncChangePut, ID: m2.ID, Value: &m2},
		},
		NextSyncState: nextState,
	})
	if err != nil {
		t.Fatalf("ApplySyncBatch: %v", err)
	}
	if _, err := vs.Machine(m1.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected m1 removed, got %v", err)
	}
	if got, err := vs.Machine(m2.ID); err != nil || got.Name != "M2" {
		t.Fatalf("expected m2 added, got (%+v, %v)", got, err)
	}

	// Concurrent readers, writers, and flushes under -race.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			for range 10 {
				m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.10", RemotePort: "22", Name: "Concurrent"}
				if err := vs.UpsertMachine(m); err != nil {
					t.Errorf("worker %d UpsertMachine: %v", idx, err)
				}
				if idx%2 == 0 {
					_ = vs.Flush()
				}
			}
		}(g)
		go func() {
			defer wg.Done()
			for range 15 {
				_ = vs.Machines()
				_ = vs.SyncState()
				_ = vs.Preferences()
			}
		}()
	}
	wg.Wait()
	if err := vs.Flush(); err != nil {
		t.Fatalf("final Flush: %v", err)
	}
}

func TestVaultStoreApplySyncBatchCASAndGenerationMismatch(t *testing.T) {
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()
	vs, err := store.OpenVault(dir, ks, store.WithDebounce(20*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vs.Close()

	m1 := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "Initial"}
	if err := vs.UpsertMachine(m1); err != nil {
		t.Fatalf("UpsertMachine: %v", err)
	}
	genBefore := vs.Generation()

	// Concurrent local edit bumps generation.
	mLocal := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.2", RemotePort: "22", Name: "LocalConcurrent"}
	if err := vs.UpsertMachine(mLocal); err != nil {
		t.Fatalf("UpsertMachine concurrent: %v", err)
	}
	genAfter := vs.Generation()
	if genAfter <= genBefore {
		t.Fatalf("expected generation to advance: before=%d after=%d", genBefore, genAfter)
	}

	// CAS with stale generation must fail without invoking fn.
	called := false
	err = vs.ApplySyncBatchCAS(genBefore, func(d *store.VaultData) {
		called = true
	})
	if !errors.Is(err, store.ErrVaultGenerationMismatch) {
		t.Fatalf("ApplySyncBatchCAS(stale) = %v, want ErrVaultGenerationMismatch", err)
	}
	if called {
		t.Fatal("ApplySyncBatchCAS invoked fn on generation mismatch")
	}

	// CAS with current generation succeeds and commits batch atomically.
	mRemote := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.3", RemotePort: "22", Name: "RemoteMerged"}
	err = vs.ApplySyncBatchCAS(genAfter, func(d *store.VaultData) {
		store.ApplyBatchToVaultData(d, store.SyncApplyBatch{
			Machines: []domain.SyncChange[domain.Machine]{
				{Kind: domain.SyncChangePut, ID: mRemote.ID, Value: &mRemote},
			},
			NextSyncState: d.SyncState,
		})
	})
	if err != nil {
		t.Fatalf("ApplySyncBatchCAS(current): %v", err)
	}
	if _, err := vs.Machine(mLocal.ID); err != nil {
		t.Fatalf("local concurrent edit lost: %v", err)
	}
	if _, err := vs.Machine(mRemote.ID); err != nil {
		t.Fatalf("remote merged machine missing: %v", err)
	}
}

func TestVaultStoreCloseNeverDropsCommittedMutations(t *testing.T) {
	for iter := range 20 {
		dir := t.TempDir()
		ks := store.NewMemoryKeyStore()
		vs, err := store.OpenVault(dir, ks, store.WithDebounce(5*time.Millisecond))
		if err != nil {
			t.Fatalf("iter %d OpenVault: %v", iter, err)
		}

		// Seed initial dirty state so Close() actually performs disk I/O during Flush.
		seed := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "Seed"}
		if err := vs.UpsertMachine(seed); err != nil {
			t.Fatalf("iter %d seed: %v", iter, err)
		}

		var (
			mu        sync.Mutex
			committed []uuid.UUID
			wg        sync.WaitGroup
		)
		committed = append(committed, seed.ID)

		for w := range 4 {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for j := range 25 {
					id := uuid.New()
					m := domain.Machine{ID: id, RemoteAddress: "10.0.0.2", RemotePort: "22", Name: "Race"}
					if err := vs.UpsertMachine(m); err == nil {
						mu.Lock()
						committed = append(committed, id)
						mu.Unlock()
					}
					_ = worker
					_ = j
				}
			}(w)
		}

		time.Sleep(1 * time.Millisecond)
		if err := vs.Close(); err != nil {
			t.Fatalf("iter %d Close: %v", iter, err)
		}
		wg.Wait()

		vs2, err := store.OpenVault(dir, ks)
		if err != nil {
			t.Fatalf("iter %d reopen: %v", iter, err)
		}
		for _, id := range committed {
			if _, err := vs2.Machine(id); err != nil {
				_ = vs2.Close()
				t.Fatalf("iter %d Close() silently dropped committed machine %s (total committed=%d)", iter, id, len(committed))
			}
		}
		_ = vs2.Close()
	}
}

func TestVaultStoreDebouncedFlushRetriesAfterTransientFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod read-only dir test skipped as root")
	}
	dir := t.TempDir()
	ks := store.NewMemoryKeyStore()
	vs, err := store.OpenVault(dir, ks, store.WithDebounce(20*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer vs.Close()

	// Make dir non-writable so the first debounced Flush fails transiently.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod 0500: %v", err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()

	m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.8", RemotePort: "22", Name: "RetryMe"}
	if err := vs.UpsertMachine(m); err != nil {
		t.Fatalf("UpsertMachine: %v", err)
	}

	// Wait for first debounced Flush failure to be recorded.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if vs.LastAsyncFlushError() != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if vs.LastAsyncFlushError() == nil {
		t.Fatal("expected transient flush failure to be recorded in LastAsyncFlushError")
	}

	// Restore writable directory WITHOUT issuing another mutation — backoff retry must flush vault.enc!
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod 0700: %v", err)
	}
	vaultPath := filepath.Join(dir, store.VaultFileName)
	retryDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(retryDeadline) {
		if _, err := os.Stat(vaultPath); err == nil && vs.LastAsyncFlushError() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := os.Stat(vaultPath); err != nil {
		t.Fatalf("backoff retry did not flush vault.enc after dir became writable: %v (lastErr=%v)", err, vs.LastAsyncFlushError())
	}
}

func TestVaultStoreRejectsSymlinkVaultFile(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "target.enc")
	if err := os.WriteFile(outside, []byte("not-a-vault"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	vaultLink := filepath.Join(dir, store.VaultFileName)
	if err := os.Symlink(outside, vaultLink); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	ks := store.NewMemoryKeyStore()
	if _, err := store.OpenVault(dir, ks); err == nil {
		t.Fatal("OpenVault followed symlink vault.enc; expected error")
	}
}
