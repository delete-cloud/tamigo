// Package theme is Tamigo's design system: the colour, type, spacing and
// radius tokens of Tamio's TamioDesign (Tokens.swift), its components and its
// gauges, drawn with MyGo.
//
// Values are in points (SwiftUI pt == MyGo DIP). "primary N%" in comments
// means black at N% in Light and white at N% in Dark, as SwiftUI resolves
// Color.primary.opacity(N).
package theme

import (
	"github.com/delete-cloud/tamigo/internal/domain"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CompactBreakpoint is the logical viewport width (in DIPs) below which views
// switch from the desktop sidebar layout to the phone layout.
const CompactBreakpoint float32 = 720

// Spacing: Tamio's 4pt grid (RX.Space.s1…s6). The older names stay as
// aliases so existing views keep compiling.
const (
	S1 float32 = 4
	S2 float32 = 8
	S3 float32 = 12
	S4 float32 = 16
	S5 float32 = 20
	S6 float32 = 24

	SpaceXS          = S1
	SpaceSM          = S2
	SpaceMD          = S3
	SpaceLG          = S4
	SpaceXL          = S6
	Space2XL float32 = 32
)

// Radii (RX.Radius). Corners are continuous on macOS automatically.
const (
	RadiusSM   float32 = 5
	RadiusMD   float32 = 7
	RadiusLG   float32 = 10
	RadiusBox  float32 = 12 // inspector boxes, activity rows
	RadiusCard float32 = 18
	RadiusPill float32 = 999
)

// Metrics (RX.*, MainWindow.*).
const (
	ControlHeight      float32 = 28
	SmallControlHeight float32 = 22
	ToolbarCapsule     float32 = 24
	SidebarWidth       float32 = 216
	SidebarInset       float32 = 8
	SidebarSpan                = SidebarWidth + SidebarInset*2
	ToolbarBand        float32 = 52
	TableRowHeight     float32 = 40
	DenseRowHeight     float32 = 32
	TableHeaderHeight  float32 = 28
	FormRowMinHeight   float32 = 56
	RowMinLabelWidth   float32 = 160
	InspectorWidth     float32 = 440
	StatusCardMinWidth float32 = 240
	GridGap            float32 = 12
	SnippetPanelWidth  float32 = 280
	EditorWidth        float32 = 540
	SettingsColumn     float32 = 216
	WindowMinWidth     float32 = 960
	WindowMinHeight    float32 = 640
)

// Type sizes. The older names stay for existing views.
const (
	FontAxis       float32 = 10
	FontCaption    float32 = 11
	FontCode       float32 = 12
	FontBody       float32 = 13
	FontMetricMD   float32 = 16
	FontSheetTitle float32 = 18
	FontPageTitle  float32 = 26
	FontMetricXL   float32 = 32

	FontXS           = FontCaption
	FontSM           = FontCode
	FontBase         = FontBody
	FontMD   float32 = 15
	FontLG           = FontSheetTitle
	FontXL   float32 = 22
	Font2XL          = FontPageTitle
)

// CapsTracking is the letter spacing of caption caps (0.04em of 11pt).
const CapsTracking float32 = 0.44

// Tone represents semantic status coloring shared across tags, dots, buttons and toasts.
type Tone string

const (
	ToneNeutral Tone = "neutral"
	ToneAccent  Tone = "accent"
	ToneOK      Tone = "ok"
	ToneWarn    Tone = "warn"
	ToneDanger  Tone = "danger"
)

// IsCompact reports whether width should render in compact (phone/narrow) mode.
func IsCompact(width float32) bool {
	return width > 0 && width < CompactBreakpoint
}

func hex(v string) s.Color { return s.Hex(v) }

func black(a float32) s.Color { return s.RGBA(0, 0, 0, a) }
func white(a float32) s.Color { return s.RGBA(255, 255, 255, a) }

// primary is SwiftUI's Color.primary.opacity(a).
func primary(a float32) s.Color { return s.LightDark(black(a), white(a)) }

// Colour tokens (RXPalette). Glass-dependent tokens (surface, hairline,
// secondary and tertiary ink) live in the ui.Theme palette instead, so the
// frosted-glass themes swap them: use s.Palette.Surface, s.Palette.Border,
// s.Palette.TextMuted and CInkTertiary.
var (
	CWindow        = s.LightDark(hex("#EEF0F5"), hex("#1B1C1F"))
	CSurfaceSolid  = s.LightDark(hex("#FFFFFF"), hex("#26272B"))
	CSurfaceSunken = s.LightDark(hex("#F1F2F5"), hex("#1F2023"))
	CPill          = s.LightDark(hex("#E3E5EB"), hex("#2F3135"))
	CHairlineSolid = s.LightDark(hex("#E3E5EA"), hex("#3A3B40"))
	CControlBorder = s.LightDark(hex("#8A8D96"), hex("#76787F"))
	CInk           = s.LightDark(hex("#1D1D1F"), hex("#F5F5F7"))
	CInkTertiary   = s.LightDark(hex("#707380"), hex("#8A8D96"))
	CAccent        = s.LightDark(hex("#4B49C8"), hex("#8583FF"))
	CAccentSolid   = s.LightDark(hex("#4B49C8"), hex("#5E5CE6"))
	COnAccent      = hex("#FFFFFF")
	CAccentFill    = s.LightDark(s.RGBA(0x4B, 0x49, 0xC8, 0.15), s.RGBA(0x85, 0x83, 0xFF, 0.18))
	CSeries2       = s.LightDark(hex("#3B94D6"), hex("#6CBCF2"))
	CSeries2Fill   = s.LightDark(s.RGBA(0x3B, 0x94, 0xD6, 0.20), s.RGBA(0x6C, 0xBC, 0xF2, 0.16))
	CSuccess       = s.LightDark(hex("#24A148"), hex("#34D158"))
	CSuccessHalo   = s.LightDark(s.RGBA(0x24, 0xA1, 0x48, 0.15), s.RGBA(0x34, 0xD1, 0x58, 0.20))
	CWarning       = s.LightDark(hex("#A86400"), hex("#FFB340"))
	CDanger        = s.LightDark(hex("#D93025"), hex("#FF6961"))
	CDangerFill    = s.LightDark(s.RGBA(0xD9, 0x30, 0x25, 0.12), s.RGBA(0xFF, 0x69, 0x61, 0.12))
	CRowSelected   = s.LightDark(hex("#E4E4F7"), hex("#34345A"))
	CRowHover      = s.LightDark(hex("#F4F5F8"), hex("#2C2D32"))
	CScrim         = s.LightDark(s.RGBA(0x14, 0x16, 0x1E, 0.40), black(0.55))
	CTabTrack      = s.LightDark(black(0.06), white(0.07))
	CTabSelected   = s.LightDark(hex("#FFFFFF"), white(0.18))
	COrange        = s.LightDark(hex("#FF9500"), hex("#FF9F0A"))
	CPurple        = s.LightDark(hex("#AF52DE"), hex("#BF5AF2"))
	CYellow        = s.LightDark(hex("#FFCC00"), hex("#FFD60A"))
	CFolder        = hex("#6BB5F5")

	// Fills of SwiftUI Color.primary.opacity(N) used by controls.
	CSidebarSelect  = primary(0.155)
	CSidebarHeader  = primary(0.26)
	CSidebarIcon    = primary(0.80)
	CSidebarCount   = primary(0.40)
	CSidebarCountOn = primary(0.50)
	CCategorySelect = primary(0.09)
	CFill6          = primary(0.06)
	CFill7          = primary(0.07)
	CFill8          = primary(0.08)
	CFill10         = primary(0.10)
	CFill11         = primary(0.11)
	CFill12         = primary(0.12)
	CFill16         = primary(0.16)
	CSegTrack       = primary(0.088)
	CSegDivider     = primary(0.26)

	// Phone snippet previews and editors are reading surfaces.
	CSnippetBg = s.LightDark(hex("#F3F4F8"), hex("#17181C"))
	CSnippetFg = s.LightDark(hex("#1D1D1F"), hex("#E6E7EA"))

	// Terminal surface in both themes.
	CTerminalBg     = s.LightDark(hex("#16171A"), hex("#121316"))
	CTerminalFg     = hex("#E6E7EA")
	CTerminalMuted  = hex("#8B8E96")
	CTerminalGreen  = hex("#5FD383")
	CTerminalBlue   = hex("#7CB7FF")
	CTerminalYellow = hex("#E8C26A")
	CTerminalRed    = hex("#FF7B72")
	CTerminalCursor = hex("#A9A7FF")

	// Frosted-glass window tint over the material (RXGlass.tint).
	CGlassTint = s.LightDark(s.RGBA(0xF2, 0xF3, 0xF6, 0.40), s.RGBA(0x2C, 0x2E, 0x33, 0.45))

	// Card shadow when glass is off.
	CCardShadow = s.LightDark(black(0.05), black(0.20))
)

func baseTheme(t *ui.Theme) *ui.Theme {
	t.Radius = RadiusMD
	t.FontSize = FontBody
	t.Spacing = S1
	return t
}

// Light returns Tamigo's solid light theme (Tamio RXPalette light values).
func Light() *ui.Theme {
	t := ui.LightTheme()
	t.Dark = false
	t.Background = hex("#EEF0F5")
	t.Surface = hex("#FFFFFF")
	t.SurfaceHover = hex("#F4F5F8")
	t.SurfacePressed = black(0.12)
	t.Border = hex("#E3E5EA")
	t.BorderStrong = hex("#8A8D96")
	t.Text = hex("#1D1D1F")
	t.TextMuted = hex("#5F6168")
	t.Accent = hex("#4B49C8")
	t.AccentHover = hex("#5755D4")
	t.AccentPressed = hex("#3F3DB0")
	t.AccentText = hex("#FFFFFF")
	t.Success = hex("#24A148")
	t.Warning = hex("#A86400")
	t.Danger = hex("#D93025")
	t.Selection = hex("#E4E4F7")
	t.Focus = s.RGBA(0x4B, 0x49, 0xC8, 0.5)
	t.Inverse = hex("#1D1D1F")
	t.InverseText = hex("#F5F5F7")
	return baseTheme(t)
}

// Dark returns Tamigo's solid dark theme (Tamio RXPalette dark values).
func Dark() *ui.Theme {
	t := ui.DarkTheme()
	t.Dark = true
	t.Background = hex("#1B1C1F")
	t.Surface = hex("#26272B")
	t.SurfaceHover = hex("#2C2D32")
	t.SurfacePressed = white(0.12)
	t.Border = hex("#3A3B40")
	t.BorderStrong = hex("#76787F")
	t.Text = hex("#F5F5F7")
	t.TextMuted = hex("#A1A3AA")
	t.Accent = hex("#8583FF")
	t.AccentHover = hex("#9997FF")
	t.AccentPressed = hex("#6F6DF0")
	t.AccentText = hex("#FFFFFF")
	t.Success = hex("#34D158")
	t.Warning = hex("#FFB340")
	t.Danger = hex("#FF6961")
	t.Selection = hex("#34345A")
	t.Focus = s.RGBA(0x85, 0x83, 0xFF, 0.5)
	t.Inverse = hex("#F5F5F7")
	t.InverseText = hex("#1D1D1F")
	return baseTheme(t)
}

// LightGlass is Light over the frosted window material: a transparent
// background, translucent cards, glass-edge hairlines and inks kept further
// from the background (Tamio's glassLight values).
func LightGlass() *ui.Theme {
	t := Light()
	t.Background = s.Transparent
	t.Surface = white(0.55)
	t.Border = black(0.08)
	t.TextMuted = hex("#44474E")
	return t
}

// DarkGlass is Dark over the frosted window material.
func DarkGlass() *ui.Theme {
	t := Dark()
	t.Background = s.Transparent
	t.Surface = white(0.07)
	t.Border = white(0.10)
	t.TextMuted = hex("#C6C8CE")
	return t
}

// ResolveTheme returns Light() or Dark() according to AppearanceMode and system dark state.
func ResolveTheme(mode domain.AppearanceMode, systemDark bool) *ui.Theme {
	return ResolveThemeWith(mode, systemDark, false)
}

// ResolveThemeWith also chooses the frosted-glass variant when glass is on.
func ResolveThemeWith(mode domain.AppearanceMode, systemDark, glass bool) *ui.Theme {
	dark := systemDark
	switch mode {
	case domain.AppearanceLight:
		dark = false
	case domain.AppearanceDark:
		dark = true
	}
	switch {
	case dark && glass:
		return DarkGlass()
	case dark:
		return Dark()
	case glass:
		return LightGlass()
	default:
		return Light()
	}
}

// SyncStatusTone keeps backup status colors consistent across settings and navigation.
func SyncStatusTone(status domain.BackupSyncStatus) Tone {
	switch status {
	case domain.BackupStatusSynced:
		return ToneOK
	case domain.BackupStatusSyncing:
		return ToneAccent
	case domain.BackupStatusLocked:
		return ToneWarn
	case domain.BackupStatusFailed, domain.BackupStatusUnreadable:
		return ToneDanger
	default:
		return ToneNeutral
	}
}

// ToneColor maps a semantic Tone to its colour token.
func ToneColor(tone Tone) s.Color {
	switch tone {
	case ToneAccent:
		return CAccent
	case ToneOK:
		return CSuccess
	case ToneWarn:
		return CWarning
	case ToneDanger:
		return CDanger
	default:
		return CInkTertiary
	}
}

// UsageColor is rxUsageColor: danger at 90% and over, warning at 75% and over.
func UsageColor(percent float64, base s.Color) s.Color {
	switch {
	case percent >= 90:
		return CDanger
	case percent >= 75:
		return CWarning
	default:
		return base
	}
}

// Type bundles (Font in Tokens.swift). Phone text steps up a size: the
// bundles hold the condition, so every view using them follows the window.
var (
	FPageTitle    = s.Of(s.FontSize(FontPageTitle), s.FontWeight(s.Bold), s.LetterSpacing(-0.26), s.TextColor(s.Palette.Text))
	FSheetTitle   = s.Of(s.FontSize(FontSheetTitle), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
	FMetricXL     = s.Of(s.FontSize(FontMetricXL), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text))
	FMetricMD     = s.Of(s.FontSize(FontMetricMD), s.FontWeight(s.Semibold), s.FontFeatures("tnum"), s.TextColor(s.Palette.Text))
	FSectionTitle = s.Of(s.FontSize(FontBody), s.When(Compact, s.FontSize(15)), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	FBody         = s.Of(s.FontSize(FontBody), s.When(Compact, s.FontSize(16)), s.TextColor(s.Palette.Text))
	FBodyStrong   = s.Of(s.FontSize(FontBody), s.When(Compact, s.FontSize(16)), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
	FCaption      = s.Of(s.FontSize(FontCaption), s.When(Compact, s.FontSize(13)), s.FontWeight(s.Medium), s.LetterSpacing(CapsTracking), s.TextColor(s.Palette.TextMuted))
	FHelp         = s.Of(s.FontSize(FontCaption), s.When(Compact, s.FontSize(13)), s.TextColor(s.Palette.TextMuted))
	FUnit         = s.Of(s.FontSize(FontBody), s.When(Compact, s.FontSize(15)), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
	FAxis         = s.Of(s.FontSize(FontAxis), s.When(Compact, s.FontSize(11)), s.FontFeatures("tnum"), s.TextColor(CInkTertiary))
	FCode         = s.Of(s.FontSize(FontCode), s.When(Compact, s.FontSize(14)), s.Font("monospace"), s.TextColor(s.Palette.Text))
	FTabular      = s.FontFeatures("tnum")
)

// Older style bundles, kept so existing views compile, now drawn to Tamio's
// measurements.
var (
	PageStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.PaddingX(S6),
		s.PaddingTop(S3),
		s.PaddingBottom(S6),
		s.Gap(S6),
	)
	CompactPageStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(S4),
		s.Gap(S3),
	)
	CardStyle = s.Of(
		SurfaceMotion,
		s.Width(s.Fill),
		s.Padding(S4),
		s.Gap(S3),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5),
		s.BorderColor(s.Palette.Border),
		s.Radius(RadiusCard),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 16, Color: CCardShadow}),
	)
	TitleStyle        = FPageTitle
	SectionTitleStyle = FSectionTitle
	SubtitleStyle     = s.Of(s.FontSize(FontBody), s.When(Compact, s.FontSize(14)), s.TextColor(s.Palette.TextMuted))
	BodyStyle         = FBody
	MutedStyle        = FHelp
	MonoStyle         = FCode
	DividerStyle      = s.Of(
		s.Width(s.Fill),
		s.Height(1),
		s.Background(s.Palette.Border),
	)
)

// TerminalPalette returns the same concrete ANSI colors for the settings
// preview and the desktop renderer. Each caller can apply overrides locally.
func TerminalPalette() [16]s.Color {
	return [16]s.Color{
		s.Hex("#2E3138"), // 0 black (distinct from dark terminal background)
		CTerminalRed,     // 1 red
		CTerminalGreen,   // 2 green
		CTerminalYellow,  // 3 yellow
		CTerminalBlue,    // 4 blue
		s.Hex("#9B8CFF"), // 5 magenta (indigo-violet)
		s.Hex("#56C7E8"), // 6 cyan
		CTerminalFg,      // 7 white
		CTerminalMuted,   // 8 bright black
		s.Hex("#FF948C"), // 9 bright red
		s.Hex("#7BE09B"), // 10 bright green
		s.Hex("#F3D382"), // 11 bright yellow
		s.Hex("#99C9FF"), // 12 bright blue
		CTerminalCursor,  // 13 bright magenta
		s.Hex("#82DCF5"), // 14 bright cyan
		COnAccent,        // 15 bright white
	}
}
