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

	// Text (font-size lives in Preferences.TerminalFontSize).
	FontFamily   string  // font-family: comma-separated fallbacks; "" = system monospace (omitted)
	FontFeatures string  // font-feature: comma-separated features, e.g. "calt=0, liga=0"; "" = default (omitted)
	CellWidth    float32 // adjust-cell-width: 0.5–2.0 multiplier, default 1
	CellHeight   float32 // adjust-cell-height: 0.5–2.5 multiplier, default 1

	// Colors (#rrggbb or #rrggbbaa; "" = theme default, omitted from config).
	Foreground          string     // foreground
	Background          string     // background
	CursorColor         string     // cursor-color
	CursorText          string     // cursor-text
	SelectionText       string     // selection-foreground
	SelectionBackground string     // selection-background
	Palette             [16]string // palette = N=#rrggbb (N = 0..15); empty entry omits that index

	// Cursor.
	CursorBlink bool // cursor-style-blink: default true (MyGo Options.NoBlink = !CursorBlink)

	// Window.
	BackgroundOpacity  float32 // background-opacity: 0.1–1.0, default 1.0
	WindowPaddingX     float32 // window-padding-x: 0–32 DIP, default 0 (0 keeps MyGo default 6)
	WindowPaddingY     float32 // window-padding-y: 0–32 DIP, default 0 (0 keeps MyGo default 4)
	WindowPaddingColor string  // window-padding-color: background | extend | extend-always, default background

	// Input (mouse & clipboard).
	RightClickAction      string  // right-click-action: context-menu | paste | copy | copy-or-paste | ignore, default context-menu
	MiddleClickPaste      bool    // middle-click-paste: default false
	MouseScrollMultiplier float32 // mouse-scroll-multiplier: positive float, default 1 (Precision=m, Discrete=3*m)

	// Advanced (memory).
	ScrollbackLimit   int   // scrollback-limit: bytes >= 1024, default 10485760 (10 MB)
	ImageStorageLimit int64 // image-storage-limit: 0 = MyGo default 320 MB, >0 byte cap, -1 = refuse images
}

// DefaultGhosttySettings returns the secure defaults for terminal sessions.
func DefaultGhosttySettings() GhosttySettings {
	return GhosttySettings{
		Theme:                 "tamigo",
		CursorStyle:           TerminalCursorBlock,
		MinimumContrast:       1,
		AllowClipboardWrite:   false,
		CopyOnSelect:          false,
		OptionAsAlt:           false,
		CellWidth:             1,
		CellHeight:            1,
		CursorBlink:           true,
		BackgroundOpacity:     1,
		WindowPaddingColor:    "background",
		RightClickAction:      "context-menu",
		MouseScrollMultiplier: 1,
		ScrollbackLimit:       10 * 1024 * 1024,
		ImageStorageLimit:     0,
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

// parseGhosttyFloat parses a Ghostty numeric value; percentages such as "105%"
// divide by 100 ("105%" -> 1.05, "85%" -> 0.85).
func parseGhosttyFloat(val string, allowPercent bool) (float64, bool) {
	s := strings.TrimSpace(val)
	if allowPercent && strings.HasSuffix(s, "%") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f / 100, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func parseRangedFloat(val string, lo, hi, def float32, allowPercent bool) float32 {
	f, ok := parseGhosttyFloat(val, allowPercent)
	if !ok || f < float64(lo) || f > float64(hi) {
		return def
	}
	return float32(f)
}

func rangedFloat32(v, lo, hi, def float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < lo || v > hi {
		return def
	}
	return v
}

func positiveFloat32(v, def float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v <= 0 {
		return def
	}
	return v
}

func formatGhosttyFloat(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32)
}

// NormalizeGhosttyHex validates #rrggbb or #rrggbbaa (optional leading #) and
// canonicalizes to lowercase #rrggbb / #rrggbbaa. "" means theme default.
func NormalizeGhosttyHex(val string) (string, bool) {
	h := strings.TrimPrefix(strings.TrimSpace(val), "#")
	if h == "" {
		return "", true
	}
	if len(h) != 6 && len(h) != 8 {
		return "", false
	}
	if _, err := strconv.ParseUint(h, 16, 32); err != nil {
		return "", false
	}
	return "#" + strings.ToLower(h), true
}

func validWindowPaddingColor(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "background":
		return "background", true
	case "extend":
		return "extend", true
	case "extend-always":
		return "extend-always", true
	}
	return "background", false
}

func validRightClickAction(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "context-menu":
		return "context-menu", true
	case "paste":
		return "paste", true
	case "copy":
		return "copy", true
	case "copy-or-paste":
		return "copy-or-paste", true
	case "ignore":
		return "ignore", true
	}
	return "context-menu", false
}

func parseBoolStrict(val string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func sanitizeGhosttySettings(gs *GhosttySettings) {
	def := DefaultGhosttySettings()
	gs.Theme = strings.TrimSpace(gs.Theme)
	if gs.Theme == "" {
		gs.Theme = def.Theme
	}
	switch gs.CursorStyle {
	case TerminalCursorBlock, TerminalCursorBar, TerminalCursorUnderline:
	default:
		gs.CursorStyle = def.CursorStyle
	}
	gs.MinimumContrast = clampMinimumContrast(gs.MinimumContrast)
	gs.FontFamily = strings.TrimSpace(gs.FontFamily)
	gs.FontFeatures = strings.TrimSpace(gs.FontFeatures)
	gs.CellWidth = rangedFloat32(gs.CellWidth, 0.5, 2.0, def.CellWidth)
	gs.CellHeight = rangedFloat32(gs.CellHeight, 0.5, 2.5, def.CellHeight)

	for _, p := range []*string{&gs.Foreground, &gs.Background, &gs.CursorColor, &gs.CursorText, &gs.SelectionText, &gs.SelectionBackground} {
		if h, ok := NormalizeGhosttyHex(*p); ok {
			*p = h
		} else {
			*p = ""
		}
	}
	for i := range gs.Palette {
		if h, ok := NormalizeGhosttyHex(gs.Palette[i]); ok {
			gs.Palette[i] = h
		} else {
			gs.Palette[i] = ""
		}
	}

	gs.BackgroundOpacity = rangedFloat32(gs.BackgroundOpacity, 0.1, 1.0, def.BackgroundOpacity)
	gs.WindowPaddingX = rangedFloat32(gs.WindowPaddingX, 0, 32, def.WindowPaddingX)
	gs.WindowPaddingY = rangedFloat32(gs.WindowPaddingY, 0, 32, def.WindowPaddingY)
	gs.WindowPaddingColor, _ = validWindowPaddingColor(gs.WindowPaddingColor)
	gs.RightClickAction, _ = validRightClickAction(gs.RightClickAction)
	gs.MouseScrollMultiplier = positiveFloat32(gs.MouseScrollMultiplier, def.MouseScrollMultiplier)
	if gs.ScrollbackLimit < 1024 {
		gs.ScrollbackLimit = def.ScrollbackLimit
	}
	if gs.ImageStorageLimit < 0 {
		gs.ImageStorageLimit = -1
	}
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
		case "font-family":
			if val != "" {
				if gs.FontFamily != "" {
					gs.FontFamily += ", " + val
				} else {
					gs.FontFamily = val
				}
			}
		case "font-feature":
			if val != "" {
				if gs.FontFeatures != "" {
					gs.FontFeatures += ", " + val
				} else {
					gs.FontFeatures = val
				}
			}
		case "adjust-cell-width":
			gs.CellWidth = parseRangedFloat(val, 0.5, 2.0, 1, true)
		case "adjust-cell-height":
			gs.CellHeight = parseRangedFloat(val, 0.5, 2.5, 1, true)
		case "foreground":
			gs.Foreground, _ = NormalizeGhosttyHex(val)
		case "background":
			gs.Background, _ = NormalizeGhosttyHex(val)
		case "cursor-color":
			gs.CursorColor, _ = NormalizeGhosttyHex(val)
		case "cursor-text":
			gs.CursorText, _ = NormalizeGhosttyHex(val)
		case "selection-foreground":
			gs.SelectionText, _ = NormalizeGhosttyHex(val)
		case "selection-background":
			gs.SelectionBackground, _ = NormalizeGhosttyHex(val)
		case "palette":
			idxStr, hexStr, ok := strings.Cut(val, "=")
			if !ok {
				continue
			}
			n, err := strconv.Atoi(strings.TrimSpace(idxStr))
			if err != nil || n < 0 || n > 15 {
				continue
			}
			gs.Palette[n], _ = NormalizeGhosttyHex(hexStr)
		case "cursor-style-blink":
			gs.CursorBlink, _ = parseBoolStrictDefault(val, true)
		case "background-opacity":
			gs.BackgroundOpacity = parseRangedFloat(val, 0.1, 1.0, 1.0, true)
		case "window-padding-x":
			gs.WindowPaddingX = parseRangedFloat(val, 0, 32, 0, true)
		case "window-padding-y":
			gs.WindowPaddingY = parseRangedFloat(val, 0, 32, 0, true)
		case "window-padding-color":
			gs.WindowPaddingColor, _ = validWindowPaddingColor(val)
		case "right-click-action":
			gs.RightClickAction, _ = validRightClickAction(val)
		case "middle-click-paste":
			gs.MiddleClickPaste, _ = parseBoolStrict(val)
		case "mouse-scroll-multiplier":
			f, ok := parseGhosttyFloat(val, true)
			if !ok || f <= 0 {
				gs.MouseScrollMultiplier = 1
			} else {
				gs.MouseScrollMultiplier = float32(f)
			}
		case "scrollback-limit":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1024 {
				gs.ScrollbackLimit = 10 * 1024 * 1024
			} else {
				gs.ScrollbackLimit = n
			}
		case "image-storage-limit":
			n, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				gs.ImageStorageLimit = 0
			} else if n < 0 {
				gs.ImageStorageLimit = -1
			} else {
				gs.ImageStorageLimit = n
			}
		}
	}
	return gs
}

func parseBoolStrictDefault(val string, def bool) (bool, bool) {
	b, ok := parseBoolStrict(val)
	if !ok {
		return def, false
	}
	return b, true
}

// UpdateGhosttySettings parses raw, mutates the structured settings via fn, and
// re-encodes them while preserving any unknown user Ghostty config lines and comments.
func UpdateGhosttySettings(raw []byte, fn func(*GhosttySettings)) []byte {
	gs := ParseGhosttySettings(raw)
	if fn != nil {
		fn(&gs)
	}
	sanitizeGhosttySettings(&gs)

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
	blink := "false"
	if gs.CursorBlink {
		blink = "true"
	}
	midPaste := "false"
	if gs.MiddleClickPaste {
		midPaste = "true"
	}

	managedOrder := []string{
		"theme",
		"cursor-style",
		"minimum-contrast",
		"clipboard-write",
		"copy-on-select",
		"macos-option-as-alt",
		"font-family",
		"font-feature",
		"adjust-cell-width",
		"adjust-cell-height",
		"foreground",
		"background",
		"cursor-color",
		"cursor-text",
		"selection-foreground",
		"selection-background",
		"palette",
		"cursor-style-blink",
		"background-opacity",
		"window-padding-x",
		"window-padding-y",
		"window-padding-color",
		"right-click-action",
		"middle-click-paste",
		"mouse-scroll-multiplier",
		"scrollback-limit",
		"image-storage-limit",
	}
	managedValues := map[string]string{
		"theme":                   gs.Theme,
		"cursor-style":            string(gs.CursorStyle),
		"minimum-contrast":        strconv.FormatFloat(float64(gs.MinimumContrast), 'g', -1, 32),
		"clipboard-write":         clipWrite,
		"copy-on-select":          copySel,
		"macos-option-as-alt":     optAlt,
		"font-family":             gs.FontFamily,
		"font-feature":            gs.FontFeatures,
		"adjust-cell-width":       formatGhosttyFloat(gs.CellWidth),
		"adjust-cell-height":      formatGhosttyFloat(gs.CellHeight),
		"foreground":              gs.Foreground,
		"background":              gs.Background,
		"cursor-color":            gs.CursorColor,
		"cursor-text":             gs.CursorText,
		"selection-foreground":    gs.SelectionText,
		"selection-background":    gs.SelectionBackground,
		"cursor-style-blink":      blink,
		"background-opacity":      formatGhosttyFloat(gs.BackgroundOpacity),
		"window-padding-x":        formatGhosttyFloat(gs.WindowPaddingX),
		"window-padding-y":        formatGhosttyFloat(gs.WindowPaddingY),
		"window-padding-color":    gs.WindowPaddingColor,
		"right-click-action":      gs.RightClickAction,
		"middle-click-paste":      midPaste,
		"mouse-scroll-multiplier": formatGhosttyFloat(gs.MouseScrollMultiplier),
		"scrollback-limit":        strconv.Itoa(gs.ScrollbackLimit),
		"image-storage-limit":     strconv.FormatInt(gs.ImageStorageLimit, 10),
	}

	// replacementLines returns the canonical lines replacing a managed key.
	// Optional string settings return nil (omit line) when empty; palette returns
	// non-empty entries in index order 0..15.
	replacementLines := func(key string) []string {
		if key == "palette" {
			var lines []string
			for i, hex := range gs.Palette {
				if hex != "" {
					lines = append(lines, fmt.Sprintf("palette = %d=%s", i, hex))
				}
			}
			return lines
		}
		val, ok := managedValues[key]
		if !ok {
			return nil
		}
		switch key {
		case "font-family", "font-feature", "foreground", "background", "cursor-color", "cursor-text", "selection-foreground", "selection-background":
			if val == "" {
				return nil
			}
		}
		return []string{fmt.Sprintf("%s = %s", key, val)}
	}

	written := make(map[string]bool, len(managedOrder))
	var out []string
	appendManaged := func(key string) {
		if !written[key] {
			out = append(out, replacementLines(key)...)
			written[key] = true
		}
	}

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
				if _, ok := managedValues[key]; ok || key == "palette" {
					appendManaged(key)
					continue
				}
			}
			out = append(out, line)
		}
	}
	for _, key := range managedOrder {
		if !written[key] {
			appendManaged(key)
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
