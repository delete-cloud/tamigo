package domain

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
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
	GhosttyConfig              []byte          `json:"ghosttyConfig"`
	OpenInterfaceAutomatically bool            `json:"openInterfaceAutomatically"`
	DisableConfirmation        bool            `json:"disableConfirmation"`
	ShowHiddenFiles            bool            `json:"showHiddenFiles"`
	SSHTimeoutSeconds          int             `json:"sshTimeoutSeconds"`
	LiveMonitorEnabled         bool            `json:"liveMonitorEnabled"`
	MonitorIntervalSeconds     int             `json:"monitorIntervalSeconds"`
	Locale                     string          `json:"locale"`
	SyncKinds                  SyncKindToggles `json:"syncKinds"`
	MobileGlassDisabled        bool            `json:"mobileGlassDisabled,omitempty"`
	MCPEnabled                 bool            `json:"mcpEnabled"`
	BiometricLock              bool            `json:"biometricLock"`
	ActiveBackupProfileID      string          `json:"activeBackupProfileId,omitempty"`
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

// MarshalJSON ensures PrefKindData carrying non-nil empty bytes ([]byte{}) encodes
// an explicit empty base64 payload ("data":"") so clearing binary preferences
// (such as GhosttyConfig) survives JSON serialization and propagates across devices.
func (v PreferenceValue) MarshalJSON() ([]byte, error) {
	if v.Kind == PrefKindData && v.Data != nil && len(v.Data) == 0 {
		return json.Marshal(struct {
			Kind PreferenceValueKind `json:"kind"`
			Data string              `json:"data"`
		}{
			Kind: v.Kind,
			Data: "",
		})
	}
	type alias PreferenceValue
	return json.Marshal(alias(v))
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
		cp.Value.Data = make([]byte, len(pi.Value.Data))
		copy(cp.Value.Data, pi.Value.Data)
	}
	return cp
}

// ArrivingOver adopts a remote PreferenceItem verbatim.
func (pi PreferenceItem) ArrivingOver(_ *PreferenceItem) PreferenceItem {
	return pi.SyncContent()
}

// Canonical Tamio preference sync keys (shared across desktop/mobile and Tamio v2).
const (
	PrefKeyAppearance                 = "sb.moe.tamio.appearance"
	PrefKeyFrostedGlass               = "sb.moe.tamio.frostedGlass"
	PrefKeyTerminalFontSize           = "sb.moe.tamio.terminalFontSize"
	PrefKeyGhosttyConfiguration       = "sb.moe.tamio.ghosttyConfiguration"
	PrefKeyOpenInterfaceAutomatically = "sb.moe.tamio.openInterfaceAutomatically"
	PrefKeyDisableConfirmation        = "sb.moe.tamio.disableConfirmation"
	PrefKeyShowHiddenFiles            = "sb.moe.tamio.showHiddenFiles"
	PrefKeySSHTimeoutSeconds          = "sb.moe.tamio.sshTimeoutSeconds"
	PrefKeyLiveStatus                 = "sb.moe.tamio.liveStatus"
	PrefKeyMonitorIntervalSeconds     = "sb.moe.tamio.monitorIntervalSeconds"
	PrefKeyLocale                     = "sb.moe.tamio.locale"
)

// TerminalCursorStyle selects the terminal cursor shape stored in GhosttyConfig.
type TerminalCursorStyle string

const (
	TerminalCursorBlock     TerminalCursorStyle = "block"
	TerminalCursorBar       TerminalCursorStyle = "bar"
	TerminalCursorUnderline TerminalCursorStyle = "underline"
)

// GhosttySettings holds the structured terminal appearance and behavior options
// persisted inside Preferences.GhosttyConfig as Ghostty key = value lines so
// they sync cleanly across devices without breaking custom Ghostty directives.
type GhosttySettings struct {
	Theme               string
	CursorStyle         TerminalCursorStyle
	MinimumContrast     float32
	AllowClipboardWrite bool
	CopyOnSelect        bool
	OptionAsAlt         bool
}

// DefaultGhosttySettings returns the secure defaults for terminal sessions.
func DefaultGhosttySettings() GhosttySettings {
	return GhosttySettings{
		Theme:               "tamigo",
		CursorStyle:         TerminalCursorBlock,
		MinimumContrast:     1,
		AllowClipboardWrite: false,
		CopyOnSelect:        false,
		OptionAsAlt:         false,
	}
}

func clampMinimumContrast(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 1 {
		return 1
	}
	if v > 21 {
		return 21
	}
	return v
}

// ParseGhosttySettings extracts structured terminal settings from a Ghostty config blob.
func ParseGhosttySettings(raw []byte) GhosttySettings {
	gs := DefaultGhosttySettings()
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		val := strings.TrimSpace(trimmed[eq+1:])
		switch key {
		case "theme":
			if val != "" {
				gs.Theme = val
			}
		case "cursor-style":
			switch strings.ToLower(val) {
			case string(TerminalCursorBlock):
				gs.CursorStyle = TerminalCursorBlock
			case string(TerminalCursorBar):
				gs.CursorStyle = TerminalCursorBar
			case string(TerminalCursorUnderline):
				gs.CursorStyle = TerminalCursorUnderline
			}
		case "minimum-contrast":
			if f, err := strconv.ParseFloat(val, 32); err == nil {
				gs.MinimumContrast = clampMinimumContrast(float32(f))
			}
		case "clipboard-write":
			gs.AllowClipboardWrite = strings.EqualFold(val, "allow")
		case "copy-on-select":
			low := strings.ToLower(val)
			gs.CopyOnSelect = low == "clipboard" || low == "true"
		case "macos-option-as-alt":
			low := strings.ToLower(val)
			gs.OptionAsAlt = low == "true" || low == "left" || low == "right"
		}
	}
	return gs
}

// UpdateGhosttySettings parses raw, mutates the structured settings via fn, and
// re-encodes them while preserving any unknown user Ghostty config lines and comments.
func UpdateGhosttySettings(raw []byte, fn func(*GhosttySettings)) []byte {
	gs := ParseGhosttySettings(raw)
	if fn != nil {
		fn(&gs)
	}
	if strings.TrimSpace(gs.Theme) == "" {
		gs.Theme = "tamigo"
	}
	switch gs.CursorStyle {
	case TerminalCursorBlock, TerminalCursorBar, TerminalCursorUnderline:
	default:
		gs.CursorStyle = TerminalCursorBlock
	}
	gs.MinimumContrast = clampMinimumContrast(gs.MinimumContrast)

	clipWrite := "deny"
	if gs.AllowClipboardWrite {
		clipWrite = "allow"
	}
	copySel := "false"
	if gs.CopyOnSelect {
		copySel = "clipboard"
	}
	optAlt := "false"
	if gs.OptionAsAlt {
		optAlt = "true"
	}

	managedOrder := []string{
		"theme",
		"cursor-style",
		"minimum-contrast",
		"clipboard-write",
		"copy-on-select",
		"macos-option-as-alt",
	}
	managedValues := map[string]string{
		"theme":               gs.Theme,
		"cursor-style":        string(gs.CursorStyle),
		"minimum-contrast":    strconv.FormatFloat(float64(gs.MinimumContrast), 'g', -1, 32),
		"clipboard-write":     clipWrite,
		"copy-on-select":      copySel,
		"macos-option-as-alt": optAlt,
	}
	written := make(map[string]bool, len(managedValues))

	var out []string
	if len(raw) > 0 {
		lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				out = append(out, line)
				continue
			}
			if eq := strings.IndexByte(trimmed, '='); eq > 0 {
				key := strings.TrimSpace(trimmed[:eq])
				if val, ok := managedValues[key]; ok {
					if !written[key] {
						out = append(out, fmt.Sprintf("%s = %s", key, val))
						written[key] = true
					}
					continue
				}
			}
			out = append(out, line)
		}
	}
	for _, key := range managedOrder {
		if !written[key] {
			out = append(out, fmt.Sprintf("%s = %s", key, managedValues[key]))
		}
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

// PreferencesToSyncItems converts the syncable fields of Preferences into per-key
// PreferenceItem entries keyed by canonical preference key. Device-local settings
// (SyncKinds, MobileGlassDisabled, MCPEnabled, BiometricLock, ActiveBackupProfileID) are excluded.
func PreferencesToSyncItems(p Preferences) map[string]PreferenceItem {
	strItem := func(key, val string) PreferenceItem {
		v := val
		return NewPreferenceItem(key, PreferenceValue{Kind: PrefKindString, String: &v})
	}
	boolItem := func(key string, val bool) PreferenceItem {
		v := val
		return NewPreferenceItem(key, PreferenceValue{Kind: PrefKindBool, Bool: &v})
	}
	intItem := func(key string, val int) PreferenceItem {
		v := val
		return NewPreferenceItem(key, PreferenceValue{Kind: PrefKindInt, Int: &v})
	}

	ghostty := make([]byte, len(p.GhosttyConfig))
	copy(ghostty, p.GhosttyConfig)

	items := map[string]PreferenceItem{
		PrefKeyAppearance:                 strItem(PrefKeyAppearance, string(p.Appearance)),
		PrefKeyFrostedGlass:               boolItem(PrefKeyFrostedGlass, p.FrostedGlass),
		PrefKeyTerminalFontSize:           intItem(PrefKeyTerminalFontSize, p.TerminalFontSize),
		PrefKeyGhosttyConfiguration:       NewPreferenceItem(PrefKeyGhosttyConfiguration, PreferenceValue{Kind: PrefKindData, Data: ghostty}),
		PrefKeyOpenInterfaceAutomatically: boolItem(PrefKeyOpenInterfaceAutomatically, p.OpenInterfaceAutomatically),
		PrefKeyDisableConfirmation:        boolItem(PrefKeyDisableConfirmation, p.DisableConfirmation),
		PrefKeyShowHiddenFiles:            boolItem(PrefKeyShowHiddenFiles, p.ShowHiddenFiles),
		PrefKeySSHTimeoutSeconds:          intItem(PrefKeySSHTimeoutSeconds, p.SSHTimeoutSeconds),
		PrefKeyLiveStatus:                 boolItem(PrefKeyLiveStatus, p.LiveMonitorEnabled),
		PrefKeyMonitorIntervalSeconds:     intItem(PrefKeyMonitorIntervalSeconds, p.MonitorIntervalSeconds),
		PrefKeyLocale:                     strItem(PrefKeyLocale, p.Locale),
	}
	return items
}

// ApplySyncItemsToPreferences merges synced PreferenceItem entries onto p,
// validating each field against Preferences invariants and leaving device-local
// fields (SyncKinds, MobileGlassDisabled, MCPEnabled, BiometricLock, ActiveBackupProfileID) untouched.
func ApplySyncItemsToPreferences(p Preferences, items map[string]PreferenceItem) Preferences {
	out := p
	if p.GhosttyConfig != nil {
		out.GhosttyConfig = make([]byte, len(p.GhosttyConfig))
		copy(out.GhosttyConfig, p.GhosttyConfig)
	}
	for _, item := range items {
		switch item.Key {
		case PrefKeyAppearance:
			if item.Value.Kind == PrefKindString && item.Value.String != nil {
				mode := AppearanceMode(*item.Value.String)
				if mode == AppearanceSystem || mode == AppearanceLight || mode == AppearanceDark {
					out.Appearance = mode
				}
			}
		case PrefKeyFrostedGlass:
			if item.Value.Kind == PrefKindBool && item.Value.Bool != nil {
				out.FrostedGlass = *item.Value.Bool
			}
		case PrefKeyTerminalFontSize:
			if item.Value.Kind == PrefKindInt && item.Value.Int != nil {
				if v := *item.Value.Int; v >= 8 && v <= 48 {
					out.TerminalFontSize = v
				}
			}
		case PrefKeyGhosttyConfiguration:
			if item.Value.Kind == PrefKindData && item.Value.Data != nil {
				out.GhosttyConfig = make([]byte, len(item.Value.Data))
				copy(out.GhosttyConfig, item.Value.Data)
			}
		case PrefKeyOpenInterfaceAutomatically:
			if item.Value.Kind == PrefKindBool && item.Value.Bool != nil {
				out.OpenInterfaceAutomatically = *item.Value.Bool
			}
		case PrefKeyDisableConfirmation:
			if item.Value.Kind == PrefKindBool && item.Value.Bool != nil {
				out.DisableConfirmation = *item.Value.Bool
			}
		case PrefKeyShowHiddenFiles:
			if item.Value.Kind == PrefKindBool && item.Value.Bool != nil {
				out.ShowHiddenFiles = *item.Value.Bool
			}
		case PrefKeySSHTimeoutSeconds:
			if item.Value.Kind == PrefKindInt && item.Value.Int != nil {
				if v := *item.Value.Int; v >= 1 && v <= 300 {
					out.SSHTimeoutSeconds = v
				}
			}
		case PrefKeyLiveStatus:
			if item.Value.Kind == PrefKindBool && item.Value.Bool != nil {
				out.LiveMonitorEnabled = *item.Value.Bool
			}
		case PrefKeyMonitorIntervalSeconds:
			if item.Value.Kind == PrefKindInt && item.Value.Int != nil {
				if v := *item.Value.Int; v >= 1 && v <= 3600 {
					out.MonitorIntervalSeconds = v
				}
			}
		case PrefKeyLocale:
			if item.Value.Kind == PrefKindString && item.Value.String != nil {
				if loc := strings.TrimSpace(*item.Value.String); loc != "" {
					out.Locale = loc
				}
			}
		}
	}
	return out
}
