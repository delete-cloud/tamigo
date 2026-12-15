package backup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func testObjectStoreContract(t *testing.T, store ObjectStore) {
	t.Helper()
	ctx := context.Background()

	if err := store.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}

	// Missing read/stat returns ErrNotFound.
	if _, err := store.Read(ctx, "tamio-sync/v3/repo.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Read missing = %v, want ErrNotFound", err)
	}
	if _, err := store.Stat(ctx, "tamio-sync/v3/repo.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat missing = %v, want ErrNotFound", err)
	}

	// Write & Read round-trip.
	payload := []byte(`{"schemaVersion":3}`)
	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", payload); err != nil {
		t.Fatalf("WriteIfNotExists repo.json (initial): %v", err)
	}
	// Mutating caller slice must not corrupt stored bytes.
	payload[0] = 'X'

	// Second WriteIfNotExists on existing path must fail with ErrConflict without overwriting.
	if err := store.WriteIfNotExists(ctx, "tamio-sync/v3/repo.json", []byte(`{"schemaVersion":999}`)); !errors.Is(err, ErrConflict) {
		t.Fatalf("WriteIfNotExists duplicate = %v, want ErrConflict", err)
	}

	got, err := store.Read(ctx, "tamio-sync/v3/repo.json")
	if err != nil {
		t.Fatalf("Read repo.json: %v", err)
	}
	if string(got) != `{"schemaVersion":3}` {
		t.Fatalf("Read repo.json = %q, want original payload (WriteIfNotExists must not overwrite)", got)
	}

	// Concurrent WriteIfNotExists race: exactly one writer wins, all others get ErrConflict.
	const racers = 12
	var (
		raceWG   sync.WaitGroup
		raceMu   sync.Mutex
		wins     int
		conflict int
		otherErr error
		winner   []byte
	)
	for i := range racers {
		raceWG.Add(1)
		go func(idx int) {
			defer raceWG.Done()
			data := []byte{byte('A' + idx)}
			werr := store.WriteIfNotExists(ctx, "tamio-sync/v3/race.json", data)
			raceMu.Lock()
			defer raceMu.Unlock()
			switch {
			case werr == nil:
				wins++
				winner = data
			case errors.Is(werr, ErrConflict):
				conflict++
			default:
				otherErr = werr
			}
		}(i)
	}
	raceWG.Wait()
	if otherErr != nil {
		t.Fatalf("WriteIfNotExists race unexpected error: %v", otherErr)
	}
	if wins != 1 || conflict != racers-1 {
		t.Fatalf("WriteIfNotExists race: wins=%d conflicts=%d, want wins=1 conflicts=%d", wins, conflict, racers-1)
	}
	gotRace, err := store.Read(ctx, "tamio-sync/v3/race.json")
	if err != nil || !bytes.Equal(gotRace, winner) {
		t.Fatalf("Read race.json = (%q, %v), want winner %q", gotRace, err, winner)
	}
	_ = store.Delete(ctx, "tamio-sync/v3/race.json")

	meta, err := store.Stat(ctx, "tamio-sync/v3/repo.json")
	if err != nil {
		t.Fatalf("Stat repo.json: %v", err)
	}
	if meta.Path != "tamio-sync/v3/repo.json" || meta.Size != int64(len(got)) || meta.ETag == "" {
		t.Fatalf("unexpected Stat meta: %+v", meta)
	}

	// Write multiple objects and verify sorted prefix List.
	if err := store.Write(ctx, "tamio-sync/v3/heads/b.json", []byte("b")); err != nil {
		t.Fatalf("Write b.json: %v", err)
	}
	if err := store.Write(ctx, "tamio-sync/v3/heads/a.json", []byte("a")); err != nil {
		t.Fatalf("Write a.json: %v", err)
	}
	if err := store.Write(ctx, "tamio-sync/v3/snapshots/s1.tbk", []byte("snap")); err != nil {
		t.Fatalf("Write s1.tbk: %v", err)
	}

	heads, err := store.List(ctx, "tamio-sync/v3/heads/")
	if err != nil {
		t.Fatalf("List heads/: %v", err)
	}
	if len(heads) != 2 || heads[0].Path != "tamio-sync/v3/heads/a.json" || heads[1].Path != "tamio-sync/v3/heads/b.json" {
		t.Fatalf("unexpected heads list: %+v", heads)
	}

	all, err := store.List(ctx, "")
	if err != nil {
		t.Fatalf("List root: %v", err)
	}
	if len(all) != 4 {
		t.Fatalf("List root count = %d, want 4", len(all))
	}

	// Path traversal rejected fail-fast.
	if err := store.Write(ctx, "../escape.txt", []byte("no")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Write traversal = %v, want ErrInvalidPath", err)
	}
	if _, err := store.List(ctx, "../"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("List traversal = %v, want ErrInvalidPath", err)
	}

	// Delete is idempotent.
	if err := store.Delete(ctx, "tamio-sync/v3/heads/a.json"); err != nil {
		t.Fatalf("Delete a.json: %v", err)
	}
	if err := store.Delete(ctx, "tamio-sync/v3/heads/a.json"); err != nil {
		t.Fatalf("second Delete a.json (idempotent): %v", err)
	}
	if _, err := store.Read(ctx, "tamio-sync/v3/heads/a.json"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Read deleted = %v, want ErrNotFound", err)
	}

	// Close fails subsequent operations with ErrClosed.
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := store.Check(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("Check after Close = %v, want ErrClosed", err)
	}
	if err := store.Write(ctx, "a.txt", []byte("1")); !errors.Is(err, ErrClosed) {
		t.Fatalf("Write after Close = %v, want ErrClosed", err)
	}
	if err := store.WriteIfNotExists(ctx, "a.txt", []byte("1")); !errors.Is(err, ErrClosed) {
		t.Fatalf("WriteIfNotExists after Close = %v, want ErrClosed", err)
	}
}

func TestMemStoreContractAndFaultInjection(t *testing.T) {
	ms := NewMemStore()
	fixed := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	ms.SetClock(func() time.Time { return fixed })

	injected := errors.New("simulated network outage")
	ms.FaultHook = func(_ context.Context, op, objectPath string) error {
		if op == "write" && objectPath == "fail.bin" {
			return injected
		}
		return nil
	}
	if err := ms.Write(context.Background(), "fail.bin", []byte("x")); !errors.Is(err, injected) {
		t.Fatalf("FaultHook write = %v, want %v", err, injected)
	}
	ms.FaultHook = nil

	// Concurrent safety under -race.
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := "concurrent/" + string(rune('a'+idx))
			_ = ms.Write(context.Background(), p, []byte("val"))
			_, _ = ms.Read(context.Background(), p)
			_, _ = ms.List(context.Background(), "concurrent/")
		}(i)
	}
	wg.Wait()

	testObjectStoreContract(t, NewMemStore())
}

func TestLocalFSStoreContractAndSymlinkJail(t *testing.T) {
	dir := t.TempDir()
	store, err := NewLocalFSStore(dir)
	if err != nil {
		t.Fatalf("NewLocalFSStore: %v", err)
	}

	// Symlink pointing outside root must be rejected on Read/Write.
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	linkPath := filepath.Join(dir, "escape-link")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	if _, err := store.Read(context.Background(), "escape-link/secret.txt"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Read via symlink escape = %v, want ErrInvalidPath", err)
	}
	if err := store.Write(context.Background(), "escape-link/new.txt", []byte("bad")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("Write via symlink escape = %v, want ErrInvalidPath", err)
	}
	_ = os.Remove(linkPath)

	// Verify atomic overwrite leaves no temp files behind.
	ctx := context.Background()
	if err := store.Write(ctx, "atomic.dat", []byte("v1")); err != nil {
		t.Fatalf("Write v1: %v", err)
	}
	if err := store.Write(ctx, "atomic.dat", []byte("v2-updated")); err != nil {
		t.Fatalf("Write v2: %v", err)
	}
	got, err := store.Read(ctx, "atomic.dat")
	if err != nil || !bytes.Equal(got, []byte("v2-updated")) {
		t.Fatalf("Read atomic.dat = (%q, %v), want v2-updated", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempFilePrefix) {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}

	// Fresh dir for full ObjectStore contract test.
	store2, err := NewLocalFSStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFSStore(2): %v", err)
	}
	testObjectStoreContract(t, store2)
}

func TestBuildOperatorConfigAllSchemesAndScrubbing(t *testing.T) {
	pid := uuid.New()

	cases := []struct {
		name      string
		profile   domain.BackupProfile
		secret    domain.BackupSecret
		wantKey   string
		wantValue string
	}{
		{
			name: "s3",
			profile: domain.BackupProfile{
				ID: pid, Name: "R2", Scheme: "s3", Bucket: "my-bucket",
				Endpoint: "https://acct.r2.cloudflarestorage.com", Region: "auto",
				Root: "tamio", AccessKeyID: "AKIA123",
			},
			secret:    domain.BackupSecret{ProfileID: pid, SecretAccessKey: "s3-secret-xyz"},
			wantKey:   "secret_access_key",
			wantValue: "s3-secret-xyz",
		},
		{
			name: "webdav",
			profile: domain.BackupProfile{
				ID: pid, Name: "Nextcloud", Scheme: "webdav",
				Endpoint: "https://cloud.example.com/remote.php/dav/files/alice/",
				Username: "alice", Root: "backups",
			},
			secret:    domain.BackupSecret{ProfileID: pid, Password: "dav-pass-456"},
			wantKey:   "password",
			wantValue: "dav-pass-456",
		},
		{
			name: "fs",
			profile: domain.BackupProfile{
				ID: pid, Name: "iCloud Drive", Scheme: "fs",
				Root: "/tmp/tamio-icloud",
			},
			secret:    domain.BackupSecret{ProfileID: pid},
			wantKey:   "root",
			wantValue: "/tmp/tamio-icloud",
		},
		{
			name: "sftp",
			profile: domain.BackupProfile{
				ID: pid, Name: "NAS SFTP", Scheme: "sftp",
				Host: "nas.local", Port: 2222, Username: "backup", Root: "/srv/tamio",
			},
			secret:    domain.BackupSecret{ProfileID: pid, PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----"},
			wantKey:   "endpoint",
			wantValue: "nas.local:2222",
		},
		{
			name: "oss",
			profile: domain.BackupProfile{
				ID: pid, Name: "Aliyun", Scheme: "oss",
				Bucket: "tamio-oss", Endpoint: "https://oss-cn-hangzhou.aliyuncs.com",
				AccessKeyID: "LTAI123",
			},
			secret:    domain.BackupSecret{ProfileID: pid, SecretAccessKey: "oss-secret-789"},
			wantKey:   "access_key_secret",
			wantValue: "oss-secret-789",
		},
		{
			name: "cos",
			profile: domain.BackupProfile{
				ID: pid, Name: "Tencent COS", Scheme: "cos",
				Bucket: "tamio-1250000000", Endpoint: "https://cos.ap-shanghai.myqcloud.com",
				AccessKeyID: "AKID123",
			},
			secret:    domain.BackupSecret{ProfileID: pid, SecretAccessKey: "cos-secret-abc"},
			wantKey:   "secret_key",
			wantValue: "cos-secret-abc",
		},
		{
			name: "b2",
			profile: domain.BackupProfile{
				ID: pid, Name: "Backblaze", Scheme: "b2",
				Bucket: "tamio-b2", AccessKeyID: "004keyid",
				Options: map[string]string{"bucket_id": "b2-bucket-id-123"},
			},
			secret:    domain.BackupSecret{ProfileID: pid, SecretAccessKey: "K004appkey"},
			wantKey:   "application_key",
			wantValue: "K004appkey",
		},
		{
			name: "gdrive",
			profile: domain.BackupProfile{
				ID: pid, Name: "Drive", Scheme: "gdrive", ClientID: "cid",
			},
			secret:    domain.BackupSecret{ProfileID: pid, RefreshToken: "gd-refresh", ClientSecret: "gd-csec"},
			wantKey:   "refresh_token",
			wantValue: "gd-refresh",
		},
		{
			name: "dropbox",
			profile: domain.BackupProfile{
				ID: pid, Name: "Dropbox", Scheme: "dropbox", ClientID: "dbx-id",
			},
			secret:    domain.BackupSecret{ProfileID: pid, RefreshToken: "dbx-refresh", ClientSecret: "dbx-sec"},
			wantKey:   "client_secret",
			wantValue: "dbx-sec",
		},
		{
			name: "onedrive",
			profile: domain.BackupProfile{
				ID: pid, Name: "OneDrive", Scheme: "onedrive", ClientID: "od-id",
			},
			secret:    domain.BackupSecret{ProfileID: pid, RefreshToken: "od-refresh"},
			wantKey:   "refresh_token",
			wantValue: "od-refresh",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scheme, opts, err := BuildOperatorConfig(tc.profile, tc.secret)
			if err != nil {
				t.Fatalf("BuildOperatorConfig(%s): %v", tc.name, err)
			}
			if scheme != tc.profile.Scheme {
				t.Fatalf("scheme = %q, want %q", scheme, tc.profile.Scheme)
			}
			if opts[tc.wantKey] != tc.wantValue {
				t.Fatalf("opts[%q] = %q, want %q", tc.wantKey, opts[tc.wantKey], tc.wantValue)
			}

			// ScrubOptions must redact every secret key while preserving non-secret keys.
			scrubbed := ScrubOptions(opts)
			for _, secretVal := range []string{tc.secret.SecretAccessKey, tc.secret.Password, tc.secret.PrivateKey, tc.secret.RefreshToken, tc.secret.ClientSecret} {
				if secretVal == "" {
					continue
				}
				for k, v := range scrubbed {
					if strings.Contains(v, secretVal) {
						t.Fatalf("ScrubOptions leaked secret in key %q: %q", k, v)
					}
				}
			}
		})
	}

	// Fail-fast on missing S3 secret or mismatched ProfileID.
	_, _, err := BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "R2", Scheme: "s3", Bucket: "b", AccessKeyID: "AK"},
		domain.BackupSecret{ProfileID: pid},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("missing S3 secret = %v, want ErrInvalidConfig", err)
	}
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "FS", Scheme: "fs", Root: "/tmp/x"},
		domain.BackupSecret{ProfileID: uuid.New()},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("mismatched profileId = %v, want ErrInvalidConfig", err)
	}

	// ScrubString redacts inline credentials in error messages.
	sec := domain.BackupSecret{SecretAccessKey: "TOPSECRET99", SyncPassphrase: "aaaa-bbbb-cccc-dddd"}
	cleaned := ScrubString("auth failed for TOPSECRET99 with aaaa-bbbb-cccc-dddd", sec)
	if cleaned != "auth failed for [REDACTED] with [REDACTED]" {
		t.Fatalf("ScrubString = %q", cleaned)
	}
}

func TestBuildOperatorConfigStrictBackendRulesAndSFTPTempKeyFile(t *testing.T) {
	pid := uuid.New()
	pemKey := "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
		"b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW\n" +
		"QyNTUxOQAAACBTestSecretKeyPayloadLine1234567890abcdef\n" +
		"-----END OPENSSH PRIVATE KEY-----\n"

	// 1. SFTP must reject simultaneous PrivateKey + Password.
	_, _, err := BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "NAS", Scheme: "sftp", Host: "nas.local", Username: "ops"},
		domain.BackupSecret{ProfileID: pid, PrivateKey: pemKey, Password: "also-password"},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("sftp both privateKey+password = %v, want ErrInvalidConfig", err)
	}

	// 2. SFTP must NOT place raw inline PEM directly in opts["key"].
	_, opts, err := BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "NAS", Scheme: "sftp", Host: "nas.local", Username: "ops"},
		domain.BackupSecret{ProfileID: pid, PrivateKey: pemKey},
	)
	if err != nil {
		t.Fatalf("sftp inline PEM BuildOperatorConfig: %v", err)
	}
	if strings.Contains(opts["key"], "BEGIN OPENSSH PRIVATE KEY") || strings.Contains(opts["key"], "TestSecretKeyPayload") {
		t.Fatalf("sftp leaked raw PEM directly into opts[key]: %q", opts["key"])
	}

	// 3. MaterializeTempKeyFile creates a 0600 file and cleanup removes it securely.
	keyPath, cleanup, err := MaterializeTempKeyFile(pemKey)
	if err != nil {
		t.Fatalf("MaterializeTempKeyFile: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat materialized key file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("temp key file perm = %o, want 0600", perm)
	}
	gotKeyBytes, err := os.ReadFile(keyPath)
	if err != nil || string(gotKeyBytes) != pemKey {
		t.Fatalf("materialized key content mismatch: err=%v", err)
	}
	cleanup()
	cleanup() // idempotent
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("cleanup did not remove temp key file: %v", err)
	}

	// 4. WrapStoreCleanup invokes cleanup on Close().
	cleanedUp := false
	wrapped := WrapStoreCleanup(NewMemStore(), func() { cleanedUp = true })
	if err := wrapped.Close(); err != nil {
		t.Fatalf("wrapped.Close: %v", err)
	}
	if !cleanedUp {
		t.Fatal("WrapStoreCleanup did not invoke cleanup on Close()")
	}

	// 5. ScrubString / ScrubError must scrub PEM blocks AND individual PEM lines.
	errMsg := "open failed: " + pemKey + " tail=QyNTUxOQAAACBTestSecretKeyPayloadLine1234567890abcdef"
	scrubbed := ScrubString(errMsg, domain.BackupSecret{ProfileID: pid, PrivateKey: pemKey})
	if strings.Contains(scrubbed, "BEGIN OPENSSH") || strings.Contains(scrubbed, "TestSecretKeyPayload") {
		t.Fatalf("ScrubString leaked PEM material: %q", scrubbed)
	}

	// 6. B2 requires bucket_id option.
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "B2", Scheme: "b2", Bucket: "bkt", AccessKeyID: "kid"},
		domain.BackupSecret{ProfileID: pid, SecretAccessKey: "ksec"},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("b2 without bucket_id = %v, want ErrInvalidConfig", err)
	}

	// 7. GDrive requires client_id + client_secret + refresh_token.
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "GD", Scheme: "gdrive"},
		domain.BackupSecret{ProfileID: pid, RefreshToken: "rt"},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("gdrive missing client_id/client_secret = %v, want ErrInvalidConfig", err)
	}

	// 8. OneDrive requires client_id + refresh_token.
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "OD", Scheme: "onedrive"},
		domain.BackupSecret{ProfileID: pid, RefreshToken: "rt"},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("onedrive missing client_id = %v, want ErrInvalidConfig", err)
	}

	// 9. Custom S3 endpoint defaults region to "auto" when unset.
	_, s3Opts, err := BuildOperatorConfig(
		domain.BackupProfile{
			ID: pid, Name: "MinIO", Scheme: "s3", Bucket: "bkt",
			Endpoint: "https://minio.local:9000", AccessKeyID: "ak",
		},
		domain.BackupSecret{ProfileID: pid, SecretAccessKey: "sk"},
	)
	if err != nil {
		t.Fatalf("s3 custom endpoint without region: %v", err)
	}
	if s3Opts["region"] != "auto" {
		t.Fatalf("s3 custom endpoint default region = %q, want auto", s3Opts["region"])
	}

	// 10. Unbound secret (ProfileID == uuid.Nil) carrying credentials must fail-fast.
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "S3", Scheme: "s3", Bucket: "bkt", AccessKeyID: "ak"},
		domain.BackupSecret{SecretAccessKey: "sk"},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("unbound secret with credentials = %v, want ErrInvalidConfig", err)
	}

	// 11. ScrubOptions redacts unified forbidden keys (e.g. server_side_encryption_customer_key, sync_passphrase).
	redacted := ScrubOptions(map[string]string{
		"bucket":                              "bkt",
		"server_side_encryption_customer_key": "raw-aes-key",
		"sync_passphrase":                     "secret-pass",
		"bearer_token":                        "tok-123",
	})
	if redacted["bucket"] != "bkt" ||
		redacted["server_side_encryption_customer_key"] != "[REDACTED]" ||
		redacted["sync_passphrase"] != "[REDACTED]" ||
		redacted["bearer_token"] != "[REDACTED]" {
		t.Fatalf("ScrubOptions failed unified redaction: %+v", redacted)
	}

	// 12. Mismatched non-zero CredentialVersion between profile and secret must fail-fast.
	_, _, err = BuildOperatorConfig(
		domain.BackupProfile{ID: pid, Name: "S3", Scheme: "s3", Bucket: "bkt", AccessKeyID: "ak", CredentialVersion: 2},
		domain.BackupSecret{ProfileID: pid, SecretAccessKey: "sk", CredentialVersion: 1},
	)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("mismatched CredentialVersion = %v, want ErrInvalidConfig", err)
	}
}
