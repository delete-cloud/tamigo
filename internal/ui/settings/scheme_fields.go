package settings

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/delete-cloud/tamio-mygo/internal/backup"
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
	"github.com/google/uuid"
)

// FieldSpec describes one form field in the OpenDAL backup profile wizard.
// Secret fields are strictly write-only and stored inside domain.BackupSecret
// (never in domain.BackupProfile.Options and never rendered back to the UI).
type FieldSpec struct {
	Key         string
	LabelEN     string
	LabelZH     string
	Placeholder string
	Secret      bool
	Required    bool
	Multiline   bool
	HelpEN      string
	HelpZH      string
}

// Label returns the localized field label for locale.
func (f FieldSpec) Label(loc i18n.Locale) string {
	if loc == i18n.LocaleZHCN && f.LabelZH != "" {
		return f.LabelZH
	}
	return f.LabelEN
}

// Help returns the localized helper hint for locale.
func (f FieldSpec) Help(loc i18n.Locale) string {
	if loc == i18n.LocaleZHCN && f.HelpZH != "" {
		return f.HelpZH
	}
	return f.HelpEN
}

// SchemeIcon returns the Lucide provider icon for an Apache OpenDAL backup scheme.
func SchemeIcon(scheme backup.Scheme) theme.IconName {
	switch scheme {
	case backup.SchemeS3:
		return theme.IconCloud
	case backup.SchemeWebDAV:
		return theme.IconGlobe
	case backup.SchemeFS:
		return theme.IconFolder
	case backup.SchemeSFTP:
		return theme.IconServer
	case backup.SchemeOSS, backup.SchemeCOS, backup.SchemeB2:
		return theme.IconDatabase
	case backup.SchemeGDrive, backup.SchemeDropbox, backup.SchemeOneDrive:
		return theme.IconCloudUpload
	default:
		return theme.IconHardDrive
	}
}

// SchemeFields returns the ordered non-secret and write-only secret fields for
// any of the 10 supported Apache OpenDAL backup schemes.
func SchemeFields(scheme backup.Scheme) []FieldSpec {
	switch scheme {
	case backup.SchemeS3:
		return []FieldSpec{
			{Key: "endpoint", LabelEN: "Endpoint URL", LabelZH: "端点 URL", Placeholder: "https://s3.us-east-1.amazonaws.com or R2/MinIO URL", HelpEN: "Leave default for AWS S3, or set custom URL for R2 / MinIO / B2-S3 / Wasabi.", HelpZH: "AWS S3 可填区域端点，R2 / MinIO / B2-S3 / Wasabi 填写自定义端点。"},
			{Key: "bucket", LabelEN: "Bucket", LabelZH: "存储桶 (Bucket)", Placeholder: "tamigo-backups", Required: true},
			{Key: "region", LabelEN: "Region", LabelZH: "区域 (Region)", Placeholder: "us-east-1 (or auto for R2)"},
			{Key: "root", LabelEN: "Root Prefix", LabelZH: "根目录前缀", Placeholder: "/tamigo"},
			{Key: "access_key_id", LabelEN: "Access Key ID", LabelZH: "Access Key ID", Placeholder: "AKIA...", Required: true},
			{Key: "secret_access_key", LabelEN: "Secret Access Key", LabelZH: "Secret Access Key", Placeholder: "Write-only secret", Secret: true, Required: true},
		}
	case backup.SchemeWebDAV:
		return []FieldSpec{
			{Key: "endpoint", LabelEN: "WebDAV Endpoint URL", LabelZH: "WebDAV 端点 URL", Placeholder: "https://dav.jianguoyun.com/dav/ or Nextcloud URL", Required: true},
			{Key: "root", LabelEN: "Remote Folder", LabelZH: "远程目录", Placeholder: "/tamigo"},
			{Key: "username", LabelEN: "Username", LabelZH: "用户名", Placeholder: "alice@example.com"},
			{Key: "password", LabelEN: "App Password", LabelZH: "应用专用密码", Placeholder: "Write-only password", Secret: true},
		}
	case backup.SchemeFS:
		return []FieldSpec{
			{Key: "root", LabelEN: "Local / iCloud Drive Folder", LabelZH: "本地 / iCloud 云盘目录", Placeholder: "/Users/you/Library/Mobile Documents/com~apple~CloudDocs/Tamigo", Required: true, HelpEN: "Supports local directories, NAS mounts, Syncthing folders, and iCloud Drive.", HelpZH: "支持本地目录、NAS 挂载、Syncthing 同步目录及 iCloud Drive 文件夹。"},
		}
	case backup.SchemeSFTP:
		return []FieldSpec{
			{Key: "endpoint", LabelEN: "Host:Port", LabelZH: "主机:端口", Placeholder: "backup.example.com:22", Required: true},
			{Key: "root", LabelEN: "Remote Root Path", LabelZH: "远程根目录", Placeholder: "/backups/tamigo"},
			{Key: "username", LabelEN: "SSH Username", LabelZH: "SSH 用户名", Placeholder: "tamigo", Required: true},
			{Key: "password", LabelEN: "Password (Optional if Key set)", LabelZH: "密码（如使用私钥可留空）", Placeholder: "Write-only password", Secret: true},
			{Key: "private_key", LabelEN: "SSH Private Key (PEM)", LabelZH: "SSH 私钥 (PEM)", Placeholder: "-----BEGIN OPENSSH PRIVATE KEY-----", Secret: true, Multiline: true},
		}
	case backup.SchemeOSS:
		return []FieldSpec{
			{Key: "endpoint", LabelEN: "OSS Endpoint", LabelZH: "OSS 端点", Placeholder: "https://oss-cn-hangzhou.aliyuncs.com", Required: true},
			{Key: "bucket", LabelEN: "Bucket", LabelZH: "存储桶 (Bucket)", Placeholder: "tamigo-oss", Required: true},
			{Key: "root", LabelEN: "Root Prefix", LabelZH: "根目录前缀", Placeholder: "/tamigo"},
			{Key: "access_key_id", LabelEN: "AccessKey ID", LabelZH: "AccessKey ID", Placeholder: "LTAI...", Required: true},
			{Key: "secret_access_key", LabelEN: "AccessKey Secret", LabelZH: "AccessKey Secret", Placeholder: "Write-only secret", Secret: true, Required: true},
		}
	case backup.SchemeCOS:
		return []FieldSpec{
			{Key: "endpoint", LabelEN: "COS Endpoint", LabelZH: "COS 端点", Placeholder: "https://tamigo-1250000000.cos.ap-shanghai.myqcloud.com", Required: true},
			{Key: "bucket", LabelEN: "Bucket", LabelZH: "存储桶 (Bucket)", Placeholder: "tamigo-1250000000", Required: true},
			{Key: "root", LabelEN: "Root Prefix", LabelZH: "根目录前缀", Placeholder: "/tamigo"},
			{Key: "access_key_id", LabelEN: "SecretId", LabelZH: "SecretId", Placeholder: "AKID...", Required: true},
			{Key: "secret_access_key", LabelEN: "SecretKey", LabelZH: "SecretKey", Placeholder: "Write-only secret", Secret: true, Required: true},
		}
	case backup.SchemeB2:
		return []FieldSpec{
			{Key: "bucket", LabelEN: "Bucket Name", LabelZH: "存储桶名称", Placeholder: "tamigo-b2", Required: true},
			{Key: "bucket_id", LabelEN: "Bucket ID", LabelZH: "存储桶 ID (bucket_id)", Placeholder: "4a48fe8875c6214145260818", Required: true},
			{Key: "root", LabelEN: "Root Prefix", LabelZH: "根目录前缀", Placeholder: "/tamigo"},
			{Key: "access_key_id", LabelEN: "Application Key ID", LabelZH: "Application Key ID", Placeholder: "004...", Required: true},
			{Key: "secret_access_key", LabelEN: "Application Key", LabelZH: "Application Key", Placeholder: "Write-only secret", Secret: true, Required: true},
		}
	case backup.SchemeGDrive:
		return []FieldSpec{
			{Key: "root", LabelEN: "Drive Folder Path", LabelZH: "云盘目录路径", Placeholder: "/Tamigo"},
			{Key: "client_id", LabelEN: "OAuth2 Client ID", LabelZH: "OAuth2 Client ID", Placeholder: "xxxx.apps.googleusercontent.com"},
			{Key: "client_secret", LabelEN: "OAuth2 Client Secret", LabelZH: "OAuth2 Client Secret", Placeholder: "Write-only OAuth secret", Secret: true},
			{Key: "refresh_token", LabelEN: "OAuth2 Refresh Token", LabelZH: "OAuth2 Refresh Token", Placeholder: "Write-only refresh token", Secret: true, Required: true},
		}
	case backup.SchemeDropbox:
		return []FieldSpec{
			{Key: "root", LabelEN: "Dropbox Path", LabelZH: "Dropbox 目录路径", Placeholder: "/Tamigo"},
			{Key: "client_id", LabelEN: "App Key (Client ID)", LabelZH: "App Key (Client ID)", Placeholder: "Dropbox app key", Required: true},
			{Key: "client_secret", LabelEN: "App Secret (Client Secret)", LabelZH: "App Secret (Client Secret)", Placeholder: "Write-only app secret", Secret: true, Required: true},
			{Key: "refresh_token", LabelEN: "OAuth2 Refresh Token", LabelZH: "OAuth2 Refresh Token", Placeholder: "Write-only refresh token", Secret: true, Required: true},
		}
	case backup.SchemeOneDrive:
		return []FieldSpec{
			{Key: "root", LabelEN: "OneDrive Folder Path", LabelZH: "OneDrive 目录路径", Placeholder: "/Tamigo"},
			{Key: "client_id", LabelEN: "OAuth2 Client ID", LabelZH: "OAuth2 Client ID", Placeholder: "Azure app client ID"},
			{Key: "client_secret", LabelEN: "OAuth2 Client Secret", LabelZH: "OAuth2 Client Secret", Placeholder: "Write-only client secret", Secret: true},
			{Key: "refresh_token", LabelEN: "OAuth2 Refresh Token", LabelZH: "OAuth2 Refresh Token", Placeholder: "Write-only refresh token", Secret: true, Required: true},
		}
	default:
		return nil
	}
}

// ProfileToNonSecretValues projects a saved BackupProfile into non-secret wizard
// field values. Secret fields are intentionally omitted so saved credentials
// are never loaded into UI signals.
func ProfileToNonSecretValues(p domain.BackupProfile) map[string]string {
	out := map[string]string{
		"endpoint":      p.Endpoint,
		"bucket":        p.Bucket,
		"region":        p.Region,
		"root":          p.Root,
		"username":      p.Username,
		"access_key_id": p.AccessKeyID,
		"client_id":     p.ClientID,
	}
	if p.Scheme == string(backup.SchemeSFTP) && out["endpoint"] == "" && p.Host != "" {
		port := p.Port
		if port == 0 {
			port = domain.DefaultSSHPort
		}
		out["endpoint"] = fmt.Sprintf("%s:%d", p.Host, port)
	}
	if p.Options != nil {
		if bid, ok := p.Options["bucket_id"]; ok {
			out["bucket_id"] = bid
		}
	}
	return out
}

// SecretFieldConfigured reports whether a write-only secret field is already
// stored for the profile according to its RedactedBackupSecret status.
func SecretFieldConfigured(r domain.RedactedBackupSecret, key string) bool {
	switch key {
	case "secret_access_key":
		return r.HasSecretAccessKey
	case "password":
		return r.HasPassword
	case "private_key":
		return r.HasPrivateKey
	case "refresh_token":
		return r.HasRefreshToken
	case "client_secret":
		return r.HasClientSecret
	default:
		return false
	}
}

// HasAnyConfiguredSecret reports whether a redacted backup secret has any credential set.
func HasAnyConfiguredSecret(r domain.RedactedBackupSecret) bool {
	return r.HasSecretAccessKey || r.HasPassword || r.HasPrivateKey || r.HasPassphrase || r.HasRefreshToken || r.HasClientSecret
}

// BuildProfileAndSecret splits form values strictly into a non-secret BackupProfile
// and a BackupSecret, validating via domain.BackupProfile.Validate().
func BuildProfileAndSecret(
	existingID uuid.UUID,
	scheme backup.Scheme,
	name string,
	autoSync bool,
	retentionRaw string,
	values map[string]string,
) (domain.BackupProfile, domain.BackupSecret, error) {
	if _, err := backup.ParseScheme(string(scheme)); err != nil {
		return domain.BackupProfile{}, domain.BackupSecret{}, err
	}
	id := existingID
	if id == uuid.Nil {
		id = uuid.New()
	}

	retention := 10
	if trimmed := strings.TrimSpace(retentionRaw); trimmed != "" {
		parsed, err := strconv.Atoi(trimmed)
		if err != nil || parsed < 1 || parsed > 500 {
			return domain.BackupProfile{}, domain.BackupSecret{}, fmt.Errorf("%w: retention count must be between 1 and 500", backup.ErrInvalidConfig)
		}
		retention = parsed
	}

	val := func(k string) string {
		return strings.TrimSpace(values[k])
	}

	profile := domain.BackupProfile{
		ID:             id,
		Name:           strings.TrimSpace(name),
		Scheme:         string(scheme),
		Endpoint:       val("endpoint"),
		Bucket:         val("bucket"),
		Region:         val("region"),
		Root:           val("root"),
		Username:       val("username"),
		AccessKeyID:    val("access_key_id"),
		ClientID:       val("client_id"),
		AutoSync:       autoSync,
		RetentionCount: retention,
	}
	if scheme == backup.SchemeB2 && val("bucket_id") != "" {
		profile.Options = map[string]string{"bucket_id": val("bucket_id")}
	}
	if err := profile.Validate(); err != nil {
		return domain.BackupProfile{}, domain.BackupSecret{}, err
	}

	secret := domain.BackupSecret{
		ProfileID:       id,
		SecretAccessKey: values["secret_access_key"],
		Password:        values["password"],
		PrivateKey:      values["private_key"],
		RefreshToken:    strings.TrimSpace(values["refresh_token"]),
		ClientSecret:    values["client_secret"],
	}
	return profile, secret, nil
}

// MCPClientConfigJSON builds a copy-ready Claude Desktop / Cursor MCP JSON snippet
// invoking the cross-platform tamigo-mcp stdio relay.
// Uses TAMIGO_MCP_SOCKET on Unix (macOS/Linux) and TAMIGO_MCP_ENDPOINT on Windows.
func MCPClientConfigJSON(endpoint string) string {
	return mcpClientConfigJSONForOS(endpoint, runtime.GOOS)
}

func mcpClientConfigJSONForOS(endpoint, goos string) string {
	serverCfg := map[string]any{
		"command": "tamigo-mcp",
	}
	if trimmed := strings.TrimSpace(endpoint); trimmed != "" {
		envKey := "TAMIGO_MCP_SOCKET"
		if goos == "windows" {
			envKey = "TAMIGO_MCP_ENDPOINT"
		}
		serverCfg["env"] = map[string]string{
			envKey: trimmed,
		}
	}
	doc := map[string]any{
		"mcpServers": map[string]any{
			"tamigo": serverCfg,
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		panic(fmt.Sprintf("settings: marshal MCP config: %v", err))
	}
	return string(raw)
}

func tr(app *state.AppState, en, zh string) string {
	if app.Locale.Get() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func trLoc(loc i18n.Locale, en, zh string) string {
	if loc == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func tLoc(app *state.AppState, loc i18n.Locale, key i18n.Key) string {
	val, err := app.Catalog().Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return val
}

func trNow(app *state.AppState, en, zh string) string {
	if app.Locale.Peek() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func profileTargetSummary(p domain.BackupProfile) string {
	switch backup.Scheme(p.Scheme) {
	case backup.SchemeFS:
		return p.Root
	case backup.SchemeS3, backup.SchemeOSS, backup.SchemeCOS, backup.SchemeB2:
		if p.Endpoint != "" {
			return fmt.Sprintf("%s (%s)", p.Bucket, p.Endpoint)
		}
		if p.Region != "" {
			return fmt.Sprintf("%s (%s)", p.Bucket, p.Region)
		}
		return p.Bucket
	case backup.SchemeWebDAV:
		if p.Root != "" {
			return p.Endpoint + p.Root
		}
		return p.Endpoint
	case backup.SchemeSFTP:
		ep := p.Endpoint
		if ep == "" && p.Host != "" {
			ep = fmt.Sprintf("%s:%d", p.Host, p.Port)
		}
		if p.Username != "" {
			return fmt.Sprintf("%s@%s%s", p.Username, ep, p.Root)
		}
		return ep
	default:
		if p.Root != "" {
			return p.Root
		}
		return "/"
	}
}
