package backup

import (
	"fmt"
	"maps"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

// secretOptionKeys enumerates OpenDAL operator option keys whose values must
// always be scrubbed before logging or displaying to the UI.
var secretOptionKeys = map[string]struct{}{
	"secret_access_key": {},
	"access_key_secret": {},
	"secret_key":        {},
	"application_key":   {},
	"session_token":     {},
	"security_token":    {},
	"password":          {},
	"key":               {},
	"private_key":       {},
	"passphrase":        {},
	"refresh_token":     {},
	"access_token":      {},
	"client_secret":     {},
	"token":             {},
}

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

// BuildOperatorConfig constructs the OpenDAL scheme name and option map for all
// Tier 1 (s3, webdav, fs, sftp, oss, cos, b2) and Tier 2 (gdrive, dropbox, onedrive)
// backends from a validated non-secret BackupProfile and its BackupSecret.
// Fails fast if required backend configuration or credentials are missing.
func BuildOperatorConfig(profile domain.BackupProfile, secret domain.BackupSecret) (string, map[string]string, error) {
	scheme, err := ValidateProfile(profile)
	if err != nil {
		return "", nil, err
	}
	if secret.ProfileID != uuid.Nil && secret.ProfileID != profile.ID {
		return "", nil, fmt.Errorf("%w: secret profileId %s does not match profile id %s",
			ErrInvalidConfig, secret.ProfileID, profile.ID)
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
		if secret.PrivateKey != "" {
			opts["key"] = secret.PrivateKey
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
		if strings.TrimSpace(profile.AccessKeyID) == "" || secret.SecretAccessKey == "" {
			return "", nil, fmt.Errorf("%w: b2 requires accessKeyId (application_key_id) and secretAccessKey (application_key)", ErrInvalidConfig)
		}
		opts["bucket"] = strings.TrimSpace(profile.Bucket)
		opts["application_key_id"] = strings.TrimSpace(profile.AccessKeyID)
		opts["application_key"] = secret.SecretAccessKey

	case SchemeGDrive:
		if secret.RefreshToken == "" {
			return "", nil, fmt.Errorf("%w: gdrive requires OAuth refreshToken", ErrInvalidConfig)
		}
		setIfNonEmpty("client_id", profile.ClientID)
		if secret.ClientSecret != "" {
			opts["client_secret"] = secret.ClientSecret
		}
		opts["refresh_token"] = secret.RefreshToken

	case SchemeDropbox:
		if secret.RefreshToken == "" || strings.TrimSpace(profile.ClientID) == "" || secret.ClientSecret == "" {
			return "", nil, fmt.Errorf("%w: dropbox requires clientId, clientSecret, and refreshToken", ErrInvalidConfig)
		}
		opts["client_id"] = strings.TrimSpace(profile.ClientID)
		opts["client_secret"] = secret.ClientSecret
		opts["refresh_token"] = secret.RefreshToken

	case SchemeOneDrive:
		if secret.RefreshToken == "" {
			return "", nil, fmt.Errorf("%w: onedrive requires OAuth refreshToken", ErrInvalidConfig)
		}
		setIfNonEmpty("client_id", profile.ClientID)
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
		norm := strings.ToLower(strings.TrimSpace(k))
		if _, isSecret := secretOptionKeys[norm]; isSecret && v != "" {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = v
	}
	return out
}

// ScrubString replaces any non-empty credential material from secret found inside msg with "[REDACTED]".
func ScrubString(msg string, secret domain.BackupSecret) string {
	out := msg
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
		}
	}
	return out
}
