package backup

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"
	"sync"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

var (
	pemPrivateKeyBlockRe  = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	pemPrivateKeyHeaderRe = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
)

// ValidateProfile validates a BackupProfile and parses its OpenDAL Scheme fail-fast.
func ValidateProfile(profile domain.BackupProfile) (Scheme, error) {
	if err := profile.Validate(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	scheme, err := ParseScheme(profile.Scheme)
	if err != nil {
		return "", err
	}
	return scheme, nil
}

// IsInlinePrivateKey reports whether val looks like inline PEM private key material
// rather than a filesystem path.
func IsInlinePrivateKey(val string) bool {
	return strings.Contains(val, "-----BEGIN") || strings.ContainsAny(val, "\r\n")
}

// MaterializeTempKeyFile writes privateKeyPEM to a newly created 0600 (and owner-only
// NTFS DACL on Windows) temporary file and returns its path together with an idempotent
// cleanup function that zero-overwrites and deletes the file.
// Callers MUST invoke cleanup when the OpenDAL operator is closed or fails to open.
func MaterializeTempKeyFile(privateKeyPEM string) (string, func(), error) {
	if strings.TrimSpace(privateKeyPEM) == "" {
		return "", nil, fmt.Errorf("%w: private key material must not be empty", ErrInvalidConfig)
	}
	f, err := os.CreateTemp("", "tamigo-sftp-key-*")
	if err != nil {
		return "", nil, fmt.Errorf("backup: create temp key file: %w", err)
	}
	path := f.Name()
	wipeAndRemove := func() {
		if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			if wf, openErr := os.OpenFile(path, os.O_WRONLY, 0); openErr == nil {
				zeros := make([]byte, info.Size())
				_, _ = wf.WriteAt(zeros, 0)
				_ = wf.Sync()
				_ = wf.Close()
			}
		}
		_ = os.Remove(path)
	}

	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		wipeAndRemove()
		return "", nil, fmt.Errorf("backup: chmod temp key file: %w", err)
	}
	if err := restrictTempKeyFile(path); err != nil {
		_ = f.Close()
		wipeAndRemove()
		return "", nil, err
	}
	if _, err := f.WriteString(privateKeyPEM); err != nil {
		_ = f.Close()
		wipeAndRemove()
		return "", nil, fmt.Errorf("backup: write temp key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		wipeAndRemove()
		return "", nil, fmt.Errorf("backup: sync temp key file: %w", err)
	}
	if err := f.Close(); err != nil {
		wipeAndRemove()
		return "", nil, fmt.Errorf("backup: close temp key file: %w", err)
	}

	var once sync.Once
	cleanup := func() {
		once.Do(wipeAndRemove)
	}
	return path, cleanup, nil
}

type cleanupStore struct {
	ObjectStore
	cleanup func()
}

func (c *cleanupStore) Close() error {
	err := c.ObjectStore.Close()
	if c.cleanup != nil {
		c.cleanup()
	}
	return err
}

// WrapStoreCleanup wraps store so cleanup runs automatically when Close() is called.
func WrapStoreCleanup(store ObjectStore, cleanup func()) ObjectStore {
	if store == nil || cleanup == nil {
		return store
	}
	return &cleanupStore{ObjectStore: store, cleanup: cleanup}
}

func secretHasCredentials(s domain.BackupSecret) bool {
	return s.SecretAccessKey != "" ||
		s.Password != "" ||
		s.PrivateKey != "" ||
		s.Passphrase != "" ||
		s.RefreshToken != "" ||
		s.ClientSecret != ""
}

// BuildOperatorConfig constructs the OpenDAL scheme name and option map for all
// Tier 1 (s3, webdav, fs, sftp, oss, cos, b2) and Tier 2 (gdrive, dropbox, onedrive)
// backends from a validated non-secret BackupProfile and its BackupSecret.
// Fails fast if required backend configuration or credentials are missing.
//
// Security note for SFTP: OpenDAL's sftp "key" option expects a file path, never
// raw PEM text. When secret.PrivateKey is inline PEM, BuildOperatorConfig omits
// opts["key"] so raw PEM can never be passed as a filesystem path or leaked in OS
// errors; callers opening an SFTP operator must materialize it via
// MaterializeTempKeyFile and attach cleanup via WrapStoreCleanup.
func BuildOperatorConfig(profile domain.BackupProfile, secret domain.BackupSecret) (string, map[string]string, error) {
	scheme, err := ValidateProfile(profile)
	if err != nil {
		return "", nil, err
	}
	if secret.ProfileID != uuid.Nil && secret.ProfileID != profile.ID {
		return "", nil, fmt.Errorf("%w: secret profileId %s does not match profile id %s",
			ErrInvalidConfig, secret.ProfileID, profile.ID)
	}
	if secret.ProfileID == uuid.Nil && secretHasCredentials(secret) {
		return "", nil, fmt.Errorf("%w: backupSecret carrying credentials must bind profileId %s",
			ErrInvalidConfig, profile.ID)
	}
	if profile.CredentialVersion != 0 && secret.CredentialVersion != 0 && profile.CredentialVersion != secret.CredentialVersion {
		return "", nil, fmt.Errorf("%w: secret credentialVersion %d does not match profile credentialVersion %d",
			ErrInvalidConfig, secret.CredentialVersion, profile.CredentialVersion)
	}

	opts := make(map[string]string, len(profile.Options)+8)
	maps.Copy(opts, profile.Options)

	setIfNonEmpty := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			opts[k] = v
		}
	}

	setIfNonEmpty("root", profile.Root)

	switch scheme {
	case SchemeS3:
		opts["bucket"] = strings.TrimSpace(profile.Bucket)
		setIfNonEmpty("region", profile.Region)
		setIfNonEmpty("endpoint", profile.Endpoint)
		if strings.TrimSpace(opts["endpoint"]) != "" && strings.TrimSpace(opts["region"]) == "" {
			opts["region"] = "auto"
		}
		allowAnon := strings.EqualFold(strings.TrimSpace(opts["allow_anonymous"]), "true")
		if !allowAnon {
			if strings.TrimSpace(profile.AccessKeyID) == "" || secret.SecretAccessKey == "" {
				return "", nil, fmt.Errorf("%w: s3 requires accessKeyId and secretAccessKey (or allow_anonymous=true)", ErrInvalidConfig)
			}
			opts["access_key_id"] = strings.TrimSpace(profile.AccessKeyID)
			opts["secret_access_key"] = secret.SecretAccessKey
		}

	case SchemeWebDAV:
		opts["endpoint"] = strings.TrimSpace(profile.Endpoint)
		setIfNonEmpty("username", profile.Username)
		if secret.Password != "" {
			opts["password"] = secret.Password
		}

	case SchemeFS:
		opts["root"] = strings.TrimSpace(profile.Root)

	case SchemeSFTP:
		endpoint := strings.TrimSpace(profile.Endpoint)
		if endpoint == "" {
			host := strings.TrimSpace(profile.Host)
			port := profile.Port
			if port == 0 {
				port = domain.DefaultSSHPort
			}
			endpoint = fmt.Sprintf("%s:%d", host, port)
		}
		opts["endpoint"] = endpoint
		if strings.TrimSpace(profile.Username) == "" {
			return "", nil, fmt.Errorf("%w: sftp requires username", ErrInvalidConfig)
		}
		opts["user"] = strings.TrimSpace(profile.Username)
		if secret.PrivateKey == "" && secret.Password == "" {
			return "", nil, fmt.Errorf("%w: sftp requires privateKey or password", ErrInvalidConfig)
		}
		if secret.PrivateKey != "" && secret.Password != "" {
			return "", nil, fmt.Errorf("%w: sftp accepts either privateKey or password, not both simultaneously", ErrInvalidConfig)
		}
		if secret.Passphrase != "" {
			return "", nil, fmt.Errorf("%w: sftp does not support passphrase-encrypted private keys in OpenDAL", ErrInvalidConfig)
		}
		if secret.PrivateKey != "" && !IsInlinePrivateKey(secret.PrivateKey) {
			opts["key"] = strings.TrimSpace(secret.PrivateKey)
		}
		if secret.Password != "" {
			opts["password"] = secret.Password
		}

	case SchemeOSS:
		if strings.TrimSpace(profile.Endpoint) == "" {
			return "", nil, fmt.Errorf("%w: oss requires endpoint", ErrInvalidConfig)
		}
		if strings.TrimSpace(profile.AccessKeyID) == "" || secret.SecretAccessKey == "" {
			return "", nil, fmt.Errorf("%w: oss requires accessKeyId and secretAccessKey", ErrInvalidConfig)
		}
		opts["bucket"] = strings.TrimSpace(profile.Bucket)
		opts["endpoint"] = strings.TrimSpace(profile.Endpoint)
		opts["access_key_id"] = strings.TrimSpace(profile.AccessKeyID)
		opts["access_key_secret"] = secret.SecretAccessKey

	case SchemeCOS:
		if strings.TrimSpace(profile.Endpoint) == "" {
			return "", nil, fmt.Errorf("%w: cos requires endpoint", ErrInvalidConfig)
		}
		if strings.TrimSpace(profile.AccessKeyID) == "" || secret.SecretAccessKey == "" {
			return "", nil, fmt.Errorf("%w: cos requires accessKeyId (SecretId) and secretAccessKey (SecretKey)", ErrInvalidConfig)
		}
		opts["bucket"] = strings.TrimSpace(profile.Bucket)
		opts["endpoint"] = strings.TrimSpace(profile.Endpoint)
		opts["secret_id"] = strings.TrimSpace(profile.AccessKeyID)
		opts["secret_key"] = secret.SecretAccessKey

	case SchemeB2:
		if strings.TrimSpace(opts["bucket_id"]) == "" {
			return "", nil, fmt.Errorf("%w: b2 requires bucket_id option", ErrInvalidConfig)
		}
		if strings.TrimSpace(profile.AccessKeyID) == "" || secret.SecretAccessKey == "" {
			return "", nil, fmt.Errorf("%w: b2 requires accessKeyId (application_key_id) and secretAccessKey (application_key)", ErrInvalidConfig)
		}
		opts["bucket"] = strings.TrimSpace(profile.Bucket)
		opts["application_key_id"] = strings.TrimSpace(profile.AccessKeyID)
		opts["application_key"] = secret.SecretAccessKey

	case SchemeGDrive:
		if strings.TrimSpace(profile.ClientID) == "" || secret.ClientSecret == "" || secret.RefreshToken == "" {
			return "", nil, fmt.Errorf("%w: gdrive requires clientId, clientSecret, and refreshToken", ErrInvalidConfig)
		}
		opts["client_id"] = strings.TrimSpace(profile.ClientID)
		opts["client_secret"] = secret.ClientSecret
		opts["refresh_token"] = secret.RefreshToken

	case SchemeDropbox:
		if secret.RefreshToken == "" || strings.TrimSpace(profile.ClientID) == "" || secret.ClientSecret == "" {
			return "", nil, fmt.Errorf("%w: dropbox requires clientId, clientSecret, and refreshToken", ErrInvalidConfig)
		}
		opts["client_id"] = strings.TrimSpace(profile.ClientID)
		opts["client_secret"] = secret.ClientSecret
		opts["refresh_token"] = secret.RefreshToken

	case SchemeOneDrive:
		if strings.TrimSpace(profile.ClientID) == "" || secret.RefreshToken == "" {
			return "", nil, fmt.Errorf("%w: onedrive requires clientId and refreshToken", ErrInvalidConfig)
		}
		opts["client_id"] = strings.TrimSpace(profile.ClientID)
		if secret.ClientSecret != "" {
			opts["client_secret"] = secret.ClientSecret
		}
		opts["refresh_token"] = secret.RefreshToken

	default:
		return "", nil, fmt.Errorf("%w: %s", ErrUnsupportedScheme, scheme)
	}

	return string(scheme), opts, nil
}

// ScrubOptions returns a copy of opts with all secret option values replaced by "[REDACTED]".
// Safe to pass to structured loggers or UI diagnostics.
func ScrubOptions(opts map[string]string) map[string]string {
	out := make(map[string]string, len(opts))
	for k, v := range opts {
		if domain.IsForbiddenProfileOptionKey(k) && v != "" {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = v
	}
	return out
}

// ScrubString replaces any PEM private key blocks/lines and any non-empty credential
// material from secret found inside msg with "[REDACTED]".
func ScrubString(msg string, secret domain.BackupSecret) string {
	out := pemPrivateKeyBlockRe.ReplaceAllString(msg, "[REDACTED]")
	out = pemPrivateKeyHeaderRe.ReplaceAllString(out, "[REDACTED]")
	for _, sensitive := range []string{
		secret.SecretAccessKey,
		secret.Password,
		secret.PrivateKey,
		secret.Passphrase,
		secret.RefreshToken,
		secret.ClientSecret,
		secret.SyncPassphrase,
	} {
		if sensitive != "" {
			out = strings.ReplaceAll(out, sensitive, "[REDACTED]")
			if trimmed := strings.TrimSpace(sensitive); trimmed != "" && trimmed != sensitive {
				out = strings.ReplaceAll(out, trimmed, "[REDACTED]")
			}
		}
	}
	if secret.PrivateKey != "" {
		for _, line := range strings.Split(secret.PrivateKey, "\n") {
			t := strings.TrimSpace(line)
			if len(t) >= 24 && !strings.HasPrefix(t, "-----") {
				out = strings.ReplaceAll(out, t, "[REDACTED]")
			}
		}
	}
	return out
}

// ScrubError returns a new error with any raw PEM material or credentials from secret redacted.
func ScrubError(err error, secret domain.BackupSecret) error {
	if err == nil {
		return nil
	}
	return errors.New(ScrubString(err.Error(), secret))
}
