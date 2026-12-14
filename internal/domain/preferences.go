package domain

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// AppearanceMode selects the UI color theme.
type AppearanceMode string

const (
	AppearanceSystem AppearanceMode = "system"
	AppearanceLight  AppearanceMode = "light"
	AppearanceDark   AppearanceMode = "dark"
)

// SyncKindToggles controls which of the 7 Tamio entity categories participate in sync.
type SyncKindToggles struct {
	Servers      bool `json:"servers"`
	Identities   bool `json:"identities"`
	Snippets     bool `json:"snippets"`
	PortForwards bool `json:"portForwards"`
	KnownHosts   bool `json:"knownHosts"`
	Settings     bool `json:"settings"`
	Activity     bool `json:"activity"`
}

// DefaultSyncKindToggles enables all 7 sync categories by default.
func DefaultSyncKindToggles() SyncKindToggles {
	return SyncKindToggles{
		Servers:      true,
		Identities:   true,
		Snippets:     true,
		PortForwards: true,
		KnownHosts:   true,
		Settings:     true,
		Activity:     true,
	}
}

// Preferences holds user-facing application settings (aligned with Tamio SyncedSettings).
type Preferences struct {
	Appearance                 AppearanceMode  `json:"appearance"`
	FrostedGlass               bool            `json:"frostedGlass"`
	TerminalFontSize           int             `json:"terminalFontSize"`
	GhosttyConfig              []byte          `json:"ghosttyConfig,omitempty"`
	OpenInterfaceAutomatically bool            `json:"openInterfaceAutomatically"`
	DisableConfirmation        bool            `json:"disableConfirmation"`
	ShowHiddenFiles            bool            `json:"showHiddenFiles"`
	SSHTimeoutSeconds          int             `json:"sshTimeoutSeconds"`
	LiveMonitorEnabled         bool            `json:"liveMonitorEnabled"`
	MonitorIntervalSeconds     int             `json:"monitorIntervalSeconds"`
	Locale                     string          `json:"locale"`
	SyncKinds                  SyncKindToggles `json:"syncKinds"`
}

// DefaultPreferences returns sensible defaults for a fresh installation.
func DefaultPreferences() Preferences {
	return Preferences{
		Appearance:                 AppearanceSystem,
		FrostedGlass:               true,
		TerminalFontSize:           13,
		OpenInterfaceAutomatically: true,
		DisableConfirmation:        false,
		ShowHiddenFiles:            false,
		SSHTimeoutSeconds:          15,
		LiveMonitorEnabled:         true,
		MonitorIntervalSeconds:     5,
		Locale:                     "en",
		SyncKinds:                  DefaultSyncKindToggles(),
	}
}

// Validate checks Preferences invariants fail-fast.
func (p Preferences) Validate() error {
	switch p.Appearance {
	case AppearanceSystem, AppearanceLight, AppearanceDark:
	default:
		return fmt.Errorf("%w: invalid appearance %q", ErrValidation, p.Appearance)
	}
	if p.TerminalFontSize < 8 || p.TerminalFontSize > 48 {
		return fmt.Errorf("%w: terminalFontSize %d out of range [8, 48]", ErrValidation, p.TerminalFontSize)
	}
	if p.SSHTimeoutSeconds < 1 || p.SSHTimeoutSeconds > 300 {
		return fmt.Errorf("%w: sshTimeoutSeconds %d out of range [1, 300]", ErrValidation, p.SSHTimeoutSeconds)
	}
	if p.MonitorIntervalSeconds < 1 || p.MonitorIntervalSeconds > 3600 {
		return fmt.Errorf("%w: monitorIntervalSeconds %d out of range [1, 3600]", ErrValidation, p.MonitorIntervalSeconds)
	}
	return nil
}

// PreferenceValueKind tags the union value of a synced preference item.
type PreferenceValueKind string

const (
	PrefKindBool   PreferenceValueKind = "bool"
	PrefKindInt    PreferenceValueKind = "int"
	PrefKindString PreferenceValueKind = "string"
	PrefKindData   PreferenceValueKind = "data"
)

// PreferenceValue holds one typed preference value for per-key LWW sync.
type PreferenceValue struct {
	Kind   PreferenceValueKind `json:"kind"`
	Bool   *bool               `json:"bool,omitempty"`
	Int    *int                `json:"int,omitempty"`
	String *string             `json:"string,omitempty"`
	Data   []byte              `json:"data,omitempty"`
}

// Validate ensures PreferenceValue carries the payload matching its Kind.
func (v PreferenceValue) Validate() error {
	switch v.Kind {
	case PrefKindBool:
		if v.Bool == nil {
			return fmt.Errorf("%w: bool preference missing bool value", ErrValidation)
		}
	case PrefKindInt:
		if v.Int == nil {
			return fmt.Errorf("%w: int preference missing int value", ErrValidation)
		}
	case PrefKindString:
		if v.String == nil {
			return fmt.Errorf("%w: string preference missing string value", ErrValidation)
		}
	case PrefKindData:
		if v.Data == nil {
			return fmt.Errorf("%w: data preference missing data payload", ErrValidation)
		}
	default:
		return fmt.Errorf("%w: unknown preference value kind %q", ErrValidation, v.Kind)
	}
	return nil
}

// PreferenceItem is one synced preference key/value entry (compatible with Tamio PreferenceItem).
type PreferenceItem struct {
	ID    uuid.UUID       `json:"id"`
	Key   string          `json:"key"`
	Value PreferenceValue `json:"value"`
}

// NewPreferenceItem builds a PreferenceItem with the deterministic ID matching Tamio.
func NewPreferenceItem(key string, value PreferenceValue) PreferenceItem {
	return PreferenceItem{
		ID:    PreferenceID(key),
		Key:   key,
		Value: value,
	}
}

// PreferenceID computes the deterministic UUID for a preference key, matching
// Tamio's PreferenceItem.id(for:) SHA-256 bit-masking algorithm.
func PreferenceID(key string) uuid.UUID {
	sum := sha256.Sum256([]byte("preference:" + key))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0F) | 0x50
	b[8] = (b[8] & 0x3F) | 0x80
	return uuid.UUID(b)
}

// Validate checks PreferenceItem invariants fail-fast.
func (pi PreferenceItem) Validate() error {
	if pi.ID == uuid.Nil {
		return fmt.Errorf("%w: preferenceItem id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(pi.Key) == "" {
		return fmt.Errorf("%w: preferenceItem key must not be empty", ErrValidation)
	}
	return pi.Value.Validate()
}

// SyncID implements SyncItem[PreferenceItem].
func (pi PreferenceItem) SyncID() uuid.UUID { return pi.ID }

// SyncContent returns a deep-copied PreferenceItem for sync hashing.
func (pi PreferenceItem) SyncContent() PreferenceItem {
	cp := pi
	if pi.Value.Data != nil {
		cp.Value.Data = append([]byte(nil), pi.Value.Data...)
	}
	return cp
}

// ArrivingOver adopts a remote PreferenceItem verbatim.
func (pi PreferenceItem) ArrivingOver(_ *PreferenceItem) PreferenceItem {
	return pi.SyncContent()
}
