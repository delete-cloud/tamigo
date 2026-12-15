package backup

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

var (
	// ErrNotFound indicates the requested object path does not exist in the backend.
	ErrNotFound = errors.New("backup: object not found")
	// ErrConflict indicates an optimistic concurrency or duplicate-write conflict.
	ErrConflict = errors.New("backup: object conflict")
	// ErrUnsupportedScheme indicates a Scheme is unrecognized or not enabled in this build.
	ErrUnsupportedScheme = errors.New("backup: unsupported storage scheme")
	// ErrInvalidConfig indicates invalid or incomplete backend configuration.
	ErrInvalidConfig = errors.New("backup: invalid configuration")
	// ErrInvalidPath indicates an unsafe or malformed object path.
	ErrInvalidPath = errors.New("backup: invalid object path")
	// ErrAuthFailed indicates backend authentication or authorization failed.
	ErrAuthFailed = errors.New("backup: authentication failed")
	// ErrClosed indicates an operation was attempted on a closed ObjectStore.
	ErrClosed = errors.New("backup: store closed")
)

// Scheme identifies an Apache OpenDAL storage backend supported by Tamio.
type Scheme string

const (
	// Tier 1 (Phase 1 — direct credentials / local path):
	SchemeS3     Scheme = "s3"
	SchemeWebDAV Scheme = "webdav"
	SchemeFS     Scheme = "fs"
	SchemeSFTP   Scheme = "sftp"
	SchemeOSS    Scheme = "oss"
	SchemeCOS    Scheme = "cos"
	SchemeB2     Scheme = "b2"

	// Tier 2 (Phase 2 — OAuth2 PKCE):
	SchemeGDrive   Scheme = "gdrive"
	SchemeDropbox  Scheme = "dropbox"
	SchemeOneDrive Scheme = "onedrive"
)

// SchemeDescriptor describes metadata and capability phasing for a Scheme.
type SchemeDescriptor struct {
	Scheme      Scheme
	DisplayName string
	Tier        int // 1 = Phase 1 direct credentials, 2 = Phase 2 OAuth2
	SupportsCAS bool
}

var schemeRegistry = []SchemeDescriptor{
	{Scheme: SchemeS3, DisplayName: "S3 / S3-Compatible (R2, MinIO, B2)", Tier: 1},
	{Scheme: SchemeWebDAV, DisplayName: "WebDAV (Nextcloud, Jianguoyun, Synology)", Tier: 1},
	{Scheme: SchemeFS, DisplayName: "Local Folder / iCloud Drive / NAS", Tier: 1},
	{Scheme: SchemeSFTP, DisplayName: "SFTP (SSH)", Tier: 1},
	{Scheme: SchemeOSS, DisplayName: "Aliyun OSS", Tier: 1},
	{Scheme: SchemeCOS, DisplayName: "Tencent COS", Tier: 1},
	{Scheme: SchemeB2, DisplayName: "Backblaze B2", Tier: 1},
	{Scheme: SchemeGDrive, DisplayName: "Google Drive", Tier: 2},
	{Scheme: SchemeDropbox, DisplayName: "Dropbox", Tier: 2},
	{Scheme: SchemeOneDrive, DisplayName: "OneDrive", Tier: 2},
}

// SupportedSchemes returns descriptors for all defined OpenDAL backup schemes.
func SupportedSchemes() []SchemeDescriptor {
	out := make([]SchemeDescriptor, len(schemeRegistry))
	copy(out, schemeRegistry)
	return out
}

// ParseScheme parses and validates a scheme name fail-fast.
func ParseScheme(raw string) (Scheme, error) {
	s := Scheme(strings.ToLower(strings.TrimSpace(raw)))
	if !s.Valid() {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedScheme, raw)
	}
	return s, nil
}

// Valid reports whether s is a recognized Tamio OpenDAL backend scheme.
func (s Scheme) Valid() bool {
	for _, d := range schemeRegistry {
		if d.Scheme == s {
			return true
		}
	}
	return false
}

// Descriptor returns the SchemeDescriptor for s and whether s is valid.
func (s Scheme) Descriptor() (SchemeDescriptor, bool) {
	for _, d := range schemeRegistry {
		if d.Scheme == s {
			return d, true
		}
	}
	return SchemeDescriptor{}, false
}

// ObjectMeta describes metadata of an object stored in an ObjectStore.
type ObjectMeta struct {
	Path         string    `json:"path"`
	Size         int64     `json:"size"`
	ETag         string    `json:"etag,omitempty"`
	LastModified time.Time `json:"lastModified,omitempty"`
	IsDir        bool      `json:"isDir,omitempty"`
}

// ObjectStore is the minimal backend-agnostic storage interface implemented by
// the OpenDAL native module, local-FS/in-memory stores, and test doubles.
// All paths are relative forward-slash object keys (e.g. "tamio-sync/v3/repo.json").
type ObjectStore interface {
	Check(ctx context.Context) error
	Read(ctx context.Context, objectPath string) ([]byte, error)
	Write(ctx context.Context, objectPath string, data []byte) error
	// WriteIfNotExists atomically creates objectPath with data ONLY if it does not
	// already exist. Returns ErrConflict if the object already exists, or
	// errors.ErrUnsupported if the underlying backend does not support atomic
	// create-if-absent semantics.
	WriteIfNotExists(ctx context.Context, objectPath string, data []byte) error
	Delete(ctx context.Context, objectPath string) error
	List(ctx context.Context, prefix string) ([]ObjectMeta, error)
	Stat(ctx context.Context, objectPath string) (ObjectMeta, error)
	Close() error
}

// StoreFactory constructs an ObjectStore from a validated BackupProfile and BackupSecret.
type StoreFactory func(ctx context.Context, profile domain.BackupProfile, secret domain.BackupSecret) (ObjectStore, error)

// NormalizeObjectPath validates and normalizes a relative object key fail-fast.
// Rejects empty paths, absolute paths, path traversal (".."), backslashes, and NUL bytes.
func NormalizeObjectPath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if strings.ContainsRune(raw, 0) || strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: illegal character in %q", ErrInvalidPath, raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: absolute path %q is not allowed", ErrInvalidPath, raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: path traversal in %q", ErrInvalidPath, raw)
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: invalid normalized path %q from %q", ErrInvalidPath, cleaned, raw)
	}
	return cleaned, nil
}
