package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonVariant selects the visual hierarchy of a Theme button.
type ButtonVariant string

const (
	ButtonPrimary   ButtonVariant = "primary"
	ButtonSecondary ButtonVariant = "secondary"
	ButtonDanger    ButtonVariant = "danger"
	ButtonGhost     ButtonVariant = "ghost"
)

var (
	headerRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(SpaceMD),
	)
	headerTextColStyle = s.Of(
		s.Grow(1),
		s.Gap(2),
	)
	headerActionsRowStyle = s.Of(
		s.Align(s.Center),
		s.Gap(SpaceSM),
	)
	badgeBaseStyle = s.Of(
		s.PaddingX(SpaceSM),
		s.PaddingY(2),
		s.Radius(RadiusPill),
		s.FontSize(FontXS),
		s.FontWeight(s.Semibold),
		s.BorderWidth(1),
	)
	btnPrimaryStyle = s.Of(
		s.PaddingX(SpaceMD),
		s.PaddingY(SpaceSM),
		s.Radius(RadiusMD),
		s.Background(s.Palette.Accent),
		s.TextColor(s.Palette.AccentText),
		s.FontWeight(s.Semibold),
		s.Hover(s.Background(s.Palette.AccentHover)),
		s.Pressed(s.Background(s.Palette.AccentPressed)),
	)
	btnSecondaryStyle = s.Of(
		s.PaddingX(SpaceMD),
		s.PaddingY(SpaceSM),
		s.Radius(RadiusMD),
		s.Background(s.Palette.Surface),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	btnDangerStyle = s.Of(
		s.PaddingX(SpaceMD),
		s.PaddingY(SpaceSM),
		s.Radius(RadiusMD),
		s.Background(s.Palette.Danger),
		s.TextColor(s.Hex("#FFFFFF")),
		s.FontWeight(s.Semibold),
		s.Hover(s.Opacity(0.9)),
		s.Pressed(s.Opacity(0.8)),
	)
	btnGhostStyle = s.Of(
		s.PaddingX(SpaceSM),
		s.PaddingY(SpaceSM),
		s.Radius(RadiusMD),
		s.Background(s.Transparent),
		s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
	gaugeColStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(SpaceXS),
	)
	gaugeTopRowStyle = s.Of(
		s.Width(s.Fill),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
	)
	gaugeTrackStyle = s.Of(
		s.Width(s.Fill),
		s.Height(6),
		s.Radius(RadiusPill),
		s.Background(s.Palette.SurfaceHover),
		s.Overflow(s.Clip),
	)
	emptyStateStyle = s.Of(
		s.Width(s.Fill),
		s.Padding(Space2XL),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(SpaceSM),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Radius(RadiusLG),
	)
	kvRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.PaddingY(SpaceXS),
		s.Gap(SpaceMD),
	)
	tabStripStyle = s.Of(
		s.Align(s.Center),
		s.Gap(SpaceXS),
		s.Padding(SpaceXS),
		s.Radius(RadiusMD),
		s.Background(s.Palette.SurfaceHover),
	)
	tabBtnBaseStyle = s.Of(
		s.PaddingX(SpaceMD),
		s.PaddingY(SpaceXS),
		s.Radius(RadiusSM),
		s.FontSize(FontSM),
		s.FontWeight(s.Medium),
	)
)

// Card renders a bordered surface container with standard padding and spacing.
func Card(children func(), extra ...s.Attr) ui.Element {
	attrs := make([]s.Attr, 0, 1+len(extra))
	attrs = append(attrs, CardStyle)
	attrs = append(attrs, extra...)
	el := ui.Column().Style(attrs...)
	if children != nil {
		el.Children(children)
	}
	return el
}

// SectionHeader renders a title, optional subtitle, and optional right-aligned actions.
func SectionHeader[T, S ui.StringValue](title T, subtitle S, actions func()) ui.Element {
	return ui.Row().Style(headerRowStyle).Children(func() {
		ui.Column().Style(headerTextColStyle).Children(func() {
			ui.Text(title).Style(SectionTitleStyle)
			ui.Text(subtitle).Style(SubtitleStyle)
		})
		if actions != nil {
			ui.Row().Style(headerActionsRowStyle).Children(actions)
		}
	})
}

// Badge renders a semantic status pill.
func Badge[V ui.StringValue](text V, tone Tone) ui.Element {
	c := ToneColor(tone)
	return ui.Row().Style(
		badgeBaseStyle,
		s.BorderColor(c),
		s.Background(s.Palette.Surface),
		s.Align(s.Center),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(FontXS), s.FontWeight(s.Semibold), s.TextColor(c))
	})
}

// StatusDot renders a solid circular status indicator dot.
func StatusDot(tone Tone, size float32) ui.Element {
	if size <= 0 {
		size = 8
	}
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Radius(RadiusPill),
		s.Background(ToneColor(tone)),
	)
}

// DynamicStatusDot renders a reactive status indicator dot driven by toneFn.
func DynamicStatusDot(toneFn func() Tone, size float32) ui.Element {
	if size <= 0 {
		size = 8
	}
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Radius(RadiusPill),
		s.Background(func() s.Color { return ToneColor(toneFn()) }),
	)
}

// Button renders a styled action button in the requested ButtonVariant.
func Button[V ui.StringValue](label V, variant ButtonVariant, onClick func()) ui.Element {
	var btn ui.Element
	switch variant {
	case ButtonPrimary:
		btn = ui.PrimaryButton(label).Style(btnPrimaryStyle)
	case ButtonDanger:
		btn = ui.Button(label).Style(btnDangerStyle)
	case ButtonGhost:
		btn = ui.Button(label).Style(btnGhostStyle)
	default:
		btn = ui.Button(label).Style(btnSecondaryStyle)
	}
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

// GaugeTone returns the semantic Tone for a utilization percentage in [0, 100].
func GaugeTone(pct float64) Tone {
	switch {
	case pct >= 85:
		return ToneDanger
	case pct >= 70:
		return ToneWarn
	default:
		return ToneOK
	}
}

// GaugeBar renders a labeled reactive CPU/MEM/DISK progress bar.
// percentFn returns a value in [0, 100] (clamped automatically).
func GaugeBar[L, D ui.StringValue](label L, percentFn func() float64, detail D) ui.Element {
	return ui.Column().Style(gaugeColStyle).Children(func() {
		ui.Row().Style(gaugeTopRowStyle).Children(func() {
			ui.Text(label).Style(s.FontSize(FontSM), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
			ui.Text(detail).Style(MutedStyle)
		})
		ui.Box().Style(gaugeTrackStyle).Children(func() {
			ui.Box().Style(
				s.Height(s.Fill),
				s.Radius(RadiusPill),
				s.Width(func() s.Length {
					p := clampPercent(percentFn())
					return s.Percent(float32(p))
				}),
				s.Background(func() s.Color {
					return ToneColor(GaugeTone(clampPercent(percentFn())))
				}),
			)
		})
	})
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// EmptyState renders a centered placeholder panel with optional CTA button builder.
func EmptyState[T, D ui.StringValue](title T, description D, action func()) ui.Element {
	return ui.Column().Style(emptyStateStyle).Children(func() {
		ui.Text(title).Style(s.FontSize(FontMD), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
		ui.Text(description).Style(MutedStyle, s.TextAlign(s.Center))
		if action != nil {
			ui.Row().Style(s.MarginTop(SpaceSM)).Children(action)
		}
	})
}

// KeyValueRow renders a two-column label/value pair.
func KeyValueRow[K, V ui.StringValue](key K, value V) ui.Element {
	return ui.Row().Style(kvRowStyle).Children(func() {
		ui.Text(key).Style(MutedStyle)
		ui.Text(value).Style(BodyStyle, s.FontWeight(s.Medium))
	})
}

// TabItem defines one tab inside TabStrip.
type TabItem struct {
	ID      string
	Label   string
	LabelFn func() string // Optional reactive label; overrides Label when non-nil.
}

// TabStrip renders a segmented horizontal tab bar bound to active.
func TabStrip(items []TabItem, active *ui.Signal[string], onSelect func(string)) ui.Element {
	return ui.Row().Style(tabStripStyle).Children(func() {
		for _, item := range items {
			it := item
			labelFn := it.LabelFn
			if labelFn == nil {
				staticLabel := it.Label
				labelFn = func() string { return staticLabel }
			}
			ui.Button(labelFn).Style(
				tabBtnBaseStyle,
				s.Background(func() s.Color {
					if active.Get() == it.ID {
						return s.Palette.Surface
					}
					return s.Transparent
				}),
				s.TextColor(func() s.Color {
					if active.Get() == it.ID {
						return s.Palette.Text
					}
					return s.Palette.TextMuted
				}),
			).OnClick(func() {
				active.Set(it.ID)
				if onSelect != nil {
					onSelect(it.ID)
				}
			})
		}
	})
}
