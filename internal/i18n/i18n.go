package i18n

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

//go:embed en.json zh-CN.json
var catalogFS embed.FS

// Locale identifies a supported UI language.
type Locale string

const (
	LocaleEN   Locale = "en"
	LocaleZHCN Locale = "zh-CN"
)

// Key identifies a typed localized message entry.
type Key string

const (
	KeyAppName                Key = "app.name"
	KeyAppTagline             Key = "app.tagline"
	KeyNavHome                Key = "nav.home"
	KeyNavManage              Key = "nav.manage"
	KeyNavSessions            Key = "nav.sessions"
	KeyNavServers             Key = "nav.servers"
	KeyNavTerminal            Key = "nav.terminal"
	KeyNavFiles               Key = "nav.files"
	KeyNavMonitor             Key = "nav.monitor"
	KeyNavIdentities          Key = "nav.identities"
	KeyNavSnippets            Key = "nav.snippets"
	KeyNavPortForwards        Key = "nav.port_forwards"
	KeyNavSettings            Key = "nav.settings"
	KeyNavMore                Key = "nav.more"
	KeyHomeTitle              Key = "home.title"
	KeyHomeEmpty              Key = "home.empty"
	KeyServersAdd             Key = "servers.add"
	KeyServersImportSSHConfig Key = "servers.import_ssh_config"
	KeyBackupTitle            Key = "backup.title"
	KeyBackupSyncNow          Key = "backup.sync_now"
	KeyBackupStatusOff        Key = "backup.status.off"
	KeyBackupStatusIdle       Key = "backup.status.idle"
	KeyBackupStatusSyncing    Key = "backup.status.syncing"
	KeyBackupStatusSynced     Key = "backup.status.synced"
	KeyBackupStatusLocked     Key = "backup.status.locked"
	KeyBackupStatusFailed     Key = "backup.status.failed"
	KeyMCPTitle               Key = "mcp.title"
	KeyMCPApprovalPrompt      Key = "mcp.approval_prompt"
	KeyCommonSave             Key = "common.save"
	KeyCommonCancel           Key = "common.cancel"
	KeyCommonDelete           Key = "common.delete"
)

var (
	// ErrUnsupportedLocale indicates a requested locale tag is not shipped.
	ErrUnsupportedLocale = errors.New("i18n: unsupported locale")
	// ErrMissingKey indicates a catalog does not define the requested message key.
	ErrMissingKey = errors.New("i18n: missing translation key")
)

// Catalog holds immutable localized message tables and active locale selection.
type Catalog struct {
	mu       sync.RWMutex
	active   Locale
	messages map[Locale]map[Key]string
}

var defaultCatalog = mustLoadDefault()

func mustLoadDefault() *Catalog {
	c, err := NewCatalog()
	if err != nil {
		panic(fmt.Sprintf("i18n: failed to load embedded catalogs: %v", err))
	}
	return c
}

// NewCatalog loads and validates embedded English and Simplified Chinese catalogs.
func NewCatalog() (*Catalog, error) {
	files := map[Locale]string{
		LocaleEN:   "en.json",
		LocaleZHCN: "zh-CN.json",
	}
	msgs := make(map[Locale]map[Key]string, len(files))
	for loc, file := range files {
		raw, err := catalogFS.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("i18n: read %s: %w", file, err)
		}
		var parsed map[string]string
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("i18n: parse %s: %w", file, err)
		}
		m := make(map[Key]string, len(parsed))
		for k, v := range parsed {
			if strings.TrimSpace(v) == "" {
				return nil, fmt.Errorf("i18n: %s has empty translation for key %q", file, k)
			}
			m[Key(k)] = v
		}
		msgs[loc] = m
	}
	return &Catalog{
		active:   LocaleEN,
		messages: msgs,
	}, nil
}

// SupportedLocales returns all shipped locales in deterministic order.
func SupportedLocales() []Locale {
	return []Locale{LocaleEN, LocaleZHCN}
}

// ParseLocale normalizes common BCP 47 tags (e.g. "zh", "zh-Hans", "zh_CN", "en-US")
// into a supported Locale, failing fast on unsupported tags.
func ParseLocale(tag string) (Locale, error) {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	switch {
	case norm == "en" || strings.HasPrefix(norm, "en-"):
		return LocaleEN, nil
	case norm == "zh" || norm == "zh-cn" || norm == "zh-hans" || strings.HasPrefix(norm, "zh-hans-") || strings.HasPrefix(norm, "zh-sg"):
		return LocaleZHCN, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedLocale, tag)
	}
}

// Locale returns the currently active locale.
func (c *Catalog) Locale() Locale {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}

// SetLocale switches the active locale after validating it.
func (c *Catalog) SetLocale(loc Locale) error {
	if _, ok := c.messages[loc]; !ok {
		return fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	c.mu.Lock()
	c.active = loc
	c.mu.Unlock()
	return nil
}

// Lookup retrieves the message for key in the specified locale, returning an error
// if either locale or key is missing (zero silent fallback).
func (c *Catalog) Lookup(loc Locale, key Key) (string, error) {
	table, ok := c.messages[loc]
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	val, ok := table[key]
	if !ok {
		return "", fmt.Errorf("%w: %q in locale %q", ErrMissingKey, key, loc)
	}
	return val, nil
}

// Keys returns all sorted message keys defined for loc.
func (c *Catalog) Keys(loc Locale) ([]Key, error) {
	table, ok := c.messages[loc]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedLocale, loc)
	}
	keys := make([]Key, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys, nil
}

// T returns the localized string for key in the active locale.
// Panics on an unknown typed key so missing catalog entries are caught immediately.
func (c *Catalog) T(key Key) string {
	loc := c.Locale()
	msg, err := c.Lookup(loc, key)
	if err != nil {
		panic(err.Error())
	}
	return msg
}

// Tf formats the localized template for key in the active locale using fmt.Sprintf.
func (c *Catalog) Tf(key Key, args ...any) string {
	return fmt.Sprintf(c.T(key), args...)
}

// Default returns the process-wide default Catalog.
func Default() *Catalog { return defaultCatalog }

// SetLocale sets the active locale on the default Catalog.
func SetLocale(loc Locale) error { return defaultCatalog.SetLocale(loc) }

// CurrentLocale returns the active locale on the default Catalog.
func CurrentLocale() Locale { return defaultCatalog.Locale() }

// T looks up key in the default Catalog.
func T(key Key) string { return defaultCatalog.T(key) }

// Tf formats key in the default Catalog.
func Tf(key Key, args ...any) string { return defaultCatalog.Tf(key, args...) }
