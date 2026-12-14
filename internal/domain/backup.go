package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// forbiddenProfileOptionKeys lists keys that must never appear in plaintext BackupProfile.Options.
var forbiddenProfileOptionKeys = map[string]struct{}{
	"secret_access_key": {},
	"access_key_secret": {}, // Aliyun OSS
	"secret_key":        {}, // Tencent COS
	"application_key":   {}, // Backblaze B2
	"session_token":     {}, // STS / S3
	"security_token":    {}, // STS / OSS / COS
	"key":               {}, // SFTP private key
	"secret":            {},
	"password":          {},
	"private_key":       {},
	"passphrase":        {},
	"refresh_token":     {},
	"access_token":      {},
	"client_secret":     {},
	"token":             {},
	"sync_passphrase":   {},
}

// BackupProfile holds ONLY non-secret backend configuration for an OpenDAL backup target.
// All credentials MUST live in BackupSecret inside OS secure storage / encrypted vault.
type BackupProfile struct {
	ID             uuid.UUID         `json:"id"`
	Name           string            `json:"name"`
	Scheme         string            `json:"scheme"` // matches backup.Scheme (s3, webdav, fs, sftp, oss, cos, b2, gdrive, dropbox, onedrive)
	Endpoint       string            `json:"endpoint,omitempty"`
	Bucket         string            `json:"bucket,omitempty"`
	Region         string            `json:"region,omitempty"`
	Root           string            `json:"root,omitempty"`
	Username       string            `json:"username,omitempty"`
	AccessKeyID    string            `json:"accessKeyId,omitempty"`
	Host           string            `json:"host,omitempty"`
	Port           int               `json:"port,omitempty"`
	ClientID       string            `json:"clientId,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
	AutoSync       bool              `json:"autoSync"`
	RetentionCount int               `json:"retentionCount,omitempty"` // snapshots kept per device (default 10)
	Options        map[string]string `json:"options,omitempty"`        // strictly non-secret extra OpenDAL options
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

// Validate enforces required fields and verifies no secrets were placed in Options.
func (p BackupProfile) Validate() error {
	if p.ID == uuid.Nil {
		return fmt.Errorf("%w: backupProfile id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("%w: backupProfile %s name must not be empty", ErrValidation, p.ID)
	}
	scheme := strings.ToLower(strings.TrimSpace(p.Scheme))
	switch scheme {
	case "s3", "oss", "cos", "b2":
		if strings.TrimSpace(p.Bucket) == "" {
			return fmt.Errorf("%w: backupProfile %s (%s) requires bucket", ErrValidation, p.ID, scheme)
		}
	case "webdav":
		if strings.TrimSpace(p.Endpoint) == "" {
			return fmt.Errorf("%w: backupProfile %s (webdav) requires endpoint", ErrValidation, p.ID)
		}
	case "fs":
		if strings.TrimSpace(p.Root) == "" {
			return fmt.Errorf("%w: backupProfile %s (fs) requires root directory", ErrValidation, p.ID)
		}
	case "sftp":
		if strings.TrimSpace(p.Endpoint) == "" && strings.TrimSpace(p.Host) == "" {
			return fmt.Errorf("%w: backupProfile %s (sftp) requires host or endpoint", ErrValidation, p.ID)
		}
		if p.Port < 0 || p.Port > 65535 {
			return fmt.Errorf("%w: backupProfile %s (sftp) port %d out of range [0, 65535]", ErrValidation, p.ID, p.Port)
		}
	case "gdrive", "dropbox", "onedrive":
		// OAuth2 Tier 2 backends validate token presence via BackupSecret.
	default:
		return fmt.Errorf("%w: backupProfile %s unsupported scheme %q", ErrValidation, p.ID, p.Scheme)
	}
	if p.TimeoutSeconds < 0 || p.TimeoutSeconds > 600 {
		return fmt.Errorf("%w: backupProfile %s timeoutSeconds %d out of range [0, 600]", ErrValidation, p.ID, p.TimeoutSeconds)
	}
	if p.RetentionCount < 0 {
		return fmt.Errorf("%w: backupProfile %s retentionCount %d must not be negative", ErrValidation, p.ID, p.RetentionCount)
	}
	for k := range p.Options {
		norm := strings.ToLower(strings.TrimSpace(k))
		if _, forbidden := forbiddenProfileOptionKeys[norm]; forbidden {
			return fmt.Errorf("%w: option %q on backupProfile %s", ErrSecretInConfig, k, p.ID)
		}
	}
	return nil
}

// BackupSecret holds sensitive credentials for one BackupProfile.
// Stored strictly inside the encrypted local vault / OS secure credential store.
type BackupSecret struct {
	ProfileID       uuid.UUID `json:"profileId"`
	SecretAccessKey string    `json:"secretAccessKey,omitempty"`
	Password        string    `json:"password,omitempty"`
	PrivateKey      string    `json:"privateKey,omitempty"`
	Passphrase      string    `json:"passphrase,omitempty"`
	RefreshToken    string    `json:"refreshToken,omitempty"`
	ClientSecret    string    `json:"clientSecret,omitempty"`
	SyncPassphrase  string    `json:"syncPassphrase,omitempty"`
}

// RedactedBackupSecret is the safe, secret-free status projection of BackupSecret.
type RedactedBackupSecret struct {
	ProfileID          uuid.UUID `json:"profileId"`
	HasSecretAccessKey bool      `json:"hasSecretAccessKey"`
	HasPassword        bool      `json:"hasPassword"`
	HasPrivateKey      bool      `json:"hasPrivateKey"`
	HasPassphrase      bool      `json:"hasPassphrase"`
	HasRefreshToken    bool      `json:"hasRefreshToken"`
	HasClientSecret    bool      `json:"hasClientSecret"`
	HasSyncPassphrase  bool      `json:"hasSyncPassphrase"`
}

// Redacted returns a secret-free projection of BackupSecret.
func (s BackupSecret) Redacted() RedactedBackupSecret {
	return RedactedBackupSecret{
		ProfileID:          s.ProfileID,
		HasSecretAccessKey: s.SecretAccessKey != "",
		HasPassword:        s.Password != "",
		HasPrivateKey:      s.PrivateKey != "",
		HasPassphrase:      s.Passphrase != "",
		HasRefreshToken:    s.RefreshToken != "",
		HasClientSecret:    s.ClientSecret != "",
		HasSyncPassphrase:  s.SyncPassphrase != "",
	}
}

// String implements fmt.Stringer with all credential fields redacted.
func (s BackupSecret) String() string {
	r := s.Redacted()
	return fmt.Sprintf("BackupSecret{profileId=%s hasSecretKey=%t hasPassword=%t hasPrivateKey=%t hasRefreshToken=%t hasSyncPassphrase=%t}",
		r.ProfileID, r.HasSecretAccessKey, r.HasPassword, r.HasPrivateKey, r.HasRefreshToken, r.HasSyncPassphrase)
}

// GoString implements fmt.GoStringer so %#v never leaks credentials.
func (s BackupSecret) GoString() string {
	return s.String()
}

// Validate checks BackupSecret invariants fail-fast.
func (s BackupSecret) Validate() error {
	if s.ProfileID == uuid.Nil {
		return fmt.Errorf("%w: backupSecret profileId must not be nil", ErrValidation)
	}
	return nil
}

// BackupSyncStatus summarizes the current sync state for UI display.
type BackupSyncStatus string

const (
	BackupStatusOff        BackupSyncStatus = "off"
	BackupStatusIdle       BackupSyncStatus = "idle"
	BackupStatusSyncing    BackupSyncStatus = "syncing"
	BackupStatusSynced     BackupSyncStatus = "synced"
	BackupStatusLocked     BackupSyncStatus = "locked"
	BackupStatusUnreadable BackupSyncStatus = "unreadable"
	BackupStatusFailed     BackupSyncStatus = "failed"
)

// SnapshotMeta describes one stored encrypted backup snapshot.
type SnapshotMeta struct {
	SnapshotID string    `json:"snapshotId"`
	DeviceID   string    `json:"deviceId"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	CreatedAt  time.Time `json:"createdAt"`
}
