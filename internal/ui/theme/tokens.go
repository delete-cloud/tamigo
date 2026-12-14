package theme

import (
	"github.com/delete-cloud/tamio-mygo/internal/domain"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CompactBreakpoint is the logical viewport width (in DIPs) below which views
// switch from desktop multi-pane layout to mobile/compact layout.
const CompactBreakpoint float32 = 720

// Spacing tokens (in DIPs).
const (
	SpaceXS  float32 = 4
	SpaceSM  float32 = 8
	SpaceMD  float32 = 12
	SpaceLG  float32 = 16
	SpaceXL  float32 = 24
	Space2XL float32 = 32
)

// Border radius tokens (in DIPs).
const (
	RadiusSM   float32 = 6
	RadiusMD   float32 = 8
	RadiusLG   float32 = 12
	RadiusPill float32 = 999
)

// Typography size tokens (in DIPs).
const (
	FontXS   float32 = 11
	FontSM   float32 = 12
	FontBase float32 = 13.5
	FontMD   float32 = 15
	FontLG   float32 = 18
	FontXL   float32 = 22
	Font2XL  float32 = 28
)

// Tone represents semantic status coloring shared across badges, dots, buttons, and toasts.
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

// ToneColor maps a semantic Tone to its dynamic MyGo Palette color token.
func ToneColor(tone Tone) s.Color {
	switch tone {
	case ToneAccent:
		return s.Palette.Accent
	case ToneOK:
		return s.Palette.Success
	case ToneWarn:
		return s.Palette.Warning
	case ToneDanger:
		return s.Palette.Danger
	default:
		return s.Palette.TextMuted
	}
}

// Light returns Tamio's precision-ops light theme.
func Light() *ui.Theme {
	t := ui.LightTheme()
	t.Dark = false
	t.Background = s.Hex("#F6F8FA")
	t.Surface = s.Hex("#FFFFFF")
	t.SurfaceHover = s.Hex("#EEF2F6")
	t.SurfacePressed = s.Hex("#E2E8F0")
	t.Border = s.Hex("#DCE3EC")
	t.BorderStrong = s.Hex("#BAC6D6")
	t.Text = s.Hex("#0F172A")
	t.TextMuted = s.Hex("#475569")
	t.Accent = s.Hex("#0284C7")
	t.AccentHover = s.Hex("#0369A1")
	t.AccentPressed = s.Hex("#075985")
	t.AccentText = s.Hex("#FFFFFF")
	t.Success = s.Hex("#16A34A")
	t.Warning = s.Hex("#D97706")
	t.Danger = s.Hex("#DC2626")
	t.Selection = s.RGBA(2, 132, 199, 0.16)
	t.Focus = s.Hex("#0EA5E9")
	t.Inverse = s.Hex("#0F172A")
	t.InverseText = s.Hex("#F8FAFC")
	t.Radius = RadiusMD
	t.FontSize = FontBase
	t.Spacing = SpaceXS
	return t
}

// Dark returns Tamio's precision-ops dark theme.
func Dark() *ui.Theme {
	t := ui.DarkTheme()
	t.Dark = true
	t.Background = s.Hex("#0B111B")
	t.Surface = s.Hex("#111927")
	t.SurfaceHover = s.Hex("#192436")
	t.SurfacePressed = s.Hex("#213047")
	t.Border = s.Hex("#223045")
	t.BorderStrong = s.Hex("#334663")
	t.Text = s.Hex("#F1F5F9")
	t.TextMuted = s.Hex("#94A3B8")
	t.Accent = s.Hex("#38BDF8")
	t.AccentHover = s.Hex("#0EA5E9")
	t.AccentPressed = s.Hex("#0284C7")
	t.AccentText = s.Hex("#082F49")
	t.Success = s.Hex("#22C55E")
	t.Warning = s.Hex("#F59E0B")
	t.Danger = s.Hex("#F87171")
	t.Selection = s.RGBA(56, 189, 248, 0.22)
	t.Focus = s.Hex("#38BDF8")
	t.Inverse = s.Hex("#F8FAFC")
	t.InverseText = s.Hex("#0F172A")
	t.Radius = RadiusMD
	t.FontSize = FontBase
	t.Spacing = SpaceXS
	return t
}

// ResolveTheme returns Light() or Dark() according to AppearanceMode and system dark state.
func ResolveTheme(mode domain.AppearanceMode, systemDark bool) *ui.Theme {
	switch mode {
	case domain.AppearanceLight:
		return Light()
	case domain.AppearanceDark:
		return Dark()
	default:
		if systemDark {
			return Dark()
		}
		return Light()
	}
}

// Reusable base style bundles shared across all Wave 2B views.
var (
	PageStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(SpaceXL),
		s.Gap(SpaceLG),
		s.Background(s.Palette.Background),
	)
	CompactPageStyle = s.Of(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Padding(SpaceMD),
		s.Gap(SpaceMD),
		s.Background(s.Palette.Background),
	)
	CardStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(SpaceLG),
		s.Gap(SpaceMD),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(RadiusLG),
	)
	TitleStyle = s.Of(
		s.FontSize(FontXL),
		s.FontWeight(s.Bold),
		s.TextColor(s.Palette.Text),
	)
	SectionTitleStyle = s.Of(
		s.FontSize(FontLG),
		s.FontWeight(s.Semibold),
		s.TextColor(s.Palette.Text),
	)
	SubtitleStyle = s.Of(
		s.FontSize(FontSM),
		s.TextColor(s.Palette.TextMuted),
	)
	BodyStyle = s.Of(
		s.FontSize(FontBase),
		s.TextColor(s.Palette.Text),
	)
	MutedStyle = s.Of(
		s.FontSize(FontSM),
		s.TextColor(s.Palette.TextMuted),
	)
	MonoStyle = s.Of(
		s.FontSize(FontSM),
		s.TextColor(s.Palette.Text),
	)
	DividerStyle = s.Of(
		s.Width(s.Fill),
		s.Height(1),
		s.Background(s.Palette.Border),
	)
)
