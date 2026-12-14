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
	if err := store.Write(ctx, "tamio-sync/v3/repo.json", payload); err != nil {
		t.Fatalf("Write repo.json: %v", err)
	}
	// Mutating caller slice must not corrupt stored bytes.
	payload[0] = 'X'

	got, err := store.Read(ctx, "tamio-sync/v3/repo.json")
	if err != nil {
		t.Fatalf("Read repo.json: %v", err)
	}
	if string(got) != `{"schemaVersion":3}` {
		t.Fatalf("Read repo.json = %q, want original payload", got)
	}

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
