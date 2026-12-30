package theme

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ButtonVariant selects the visual hierarchy of a button.
type ButtonVariant string

const (
	ButtonPrimary   ButtonVariant = "primary"
	ButtonSecondary ButtonVariant = "secondary" // Tamio "bordered" capsule
	ButtonDanger    ButtonVariant = "danger"
	ButtonGhost     ButtonVariant = "ghost" // Tamio "plain" capsule
)

// ButtonSize selects Tamio's regular (28pt) or small (22pt) control height.
type ButtonSize int

const (
	ButtonRegular ButtonSize = iota
	ButtonSmall
)

// TagStyle selects the fill and foreground tint of a Tag (RXTag).
type TagStyle int

const (
	TagNeutral TagStyle = iota
	TagAccent
	TagWarning
	TagSuccess
	TagDanger
)

// Option is one selectable choice in Segmented, Tabs, or Picker.
type Option[T comparable] struct {
	Value T
	Label string
	Icon  IconName
}

var (
	headerRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(S3),
	)
	headerTextColStyle = s.Of(
		s.Grow(1),
		s.MinWidth(0),
		s.Gap(2),
	)
	headerActionsRowStyle = s.Of(
		s.Align(s.Center),
		s.Gap(S2),
	)

	btnPrimaryRegular = s.Of(
		s.Height(ControlHeight),
		s.PaddingX(14),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.FontSize(FontBody),
		s.FontWeight(s.Semibold),
		s.Background(CAccentSolid),
		s.TextColor(COnAccent),
		s.BorderWidth(0),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 12, Color: CAccentSolid.Alpha(0.25)}),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.92)),
		PressMotion, s.Pressed(s.Opacity(0.76)),
	)
	btnPrimarySmall = s.Of(
		s.Height(SmallControlHeight),
		s.PaddingX(10),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(4),
		s.FontSize(FontCode),
		s.FontWeight(s.Semibold),
		s.Background(CAccentSolid),
		s.TextColor(COnAccent),
		s.BorderWidth(0),
		s.Shadow(s.BoxShadow{Y: 2, Blur: 10, Color: CAccentSolid.Alpha(0.22)}),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.92)),
		PressMotion, s.Pressed(s.Opacity(0.76)),
	)
	btnSecondaryRegular = s.Of(
		s.Height(ControlHeight),
		s.PaddingX(14),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.FontSize(FontBody),
		s.FontWeight(s.Medium),
		s.Background(CFill7),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(CFill11)),
		PressMotion, s.Pressed(s.Background(CFill16)),
	)
	btnSecondarySmall = s.Of(
		s.Height(SmallControlHeight),
		s.PaddingX(10),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(4),
		s.FontSize(FontCode),
		s.FontWeight(s.Medium),
		s.Background(CFill7),
		s.TextColor(s.Palette.Text),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(CFill11)),
		PressMotion, s.Pressed(s.Background(CFill16)),
	)
	btnDangerRegular = s.Of(
		s.Height(ControlHeight),
		s.PaddingX(14),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.FontSize(FontBody),
		s.FontWeight(s.Semibold),
		s.Background(CDanger),
		s.TextColor(COnAccent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.92)),
		PressMotion, s.Pressed(s.Opacity(0.76)),
	)
	btnDangerSmall = s.Of(
		s.Height(SmallControlHeight),
		s.PaddingX(10),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(4),
		s.FontSize(FontCode),
		s.FontWeight(s.Semibold),
		s.Background(CDanger),
		s.TextColor(COnAccent),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Opacity(0.92)),
		PressMotion, s.Pressed(s.Opacity(0.76)),
	)
	btnGhostRegular = s.Of(
		s.Height(ControlHeight),
		s.PaddingX(S2),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(5),
		s.FontSize(FontBody),
		s.FontWeight(s.Regular),
		s.Background(s.Transparent),
		s.TextColor(s.Palette.TextMuted),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(CFill7), s.TextColor(s.Palette.Text)),
		PressMotion, s.Pressed(s.Background(CFill12), s.TextColor(s.Palette.Text)),
	)
	btnGhostSmall = s.Of(
		s.Height(SmallControlHeight),
		s.PaddingX(S2),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(4),
		s.FontSize(FontCode),
		s.FontWeight(s.Regular),
		s.Background(s.Transparent),
		s.TextColor(s.Palette.TextMuted),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(CFill7), s.TextColor(s.Palette.Text)),
		PressMotion, s.Pressed(s.Background(CFill12), s.TextColor(s.Palette.Text)),
	)

	cardChromeStyle = s.Of(SurfaceMotion,
		s.Width(s.Fill),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5),
		s.BorderColor(s.Palette.Border),
		s.Radius(RadiusCard),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 16, Color: CCardShadow}),
		s.Overflow(s.Clip),
	)
	boxStyle = s.Of(SurfaceMotion,
		s.Width(s.Fill),
		s.Padding(S3),
		s.Gap(S3),
		s.Radius(RadiusBox),
		s.Background(CSurfaceSunken),
	)
	emptyStateStyle = s.Of(
		SurfaceMotion,
		s.Width(s.Fill),
		s.Padding(Space2XL),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(S3),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5),
		s.BorderColor(s.Palette.Border),
		s.Radius(RadiusCard),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 16, Color: CCardShadow}),
	)
	kvRowStyle = s.Of(
		s.Width(s.Fill),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.PaddingY(S1),
		s.Gap(S3),
	)
	gaugeColStyle = s.Of(
		s.Width(s.Fill),
		s.Gap(S1),
	)
	gaugeTopRowStyle = s.Of(
		s.Width(s.Fill),
		s.Justify(s.SpaceBetween),
		s.Align(s.Center),
	)
)

// Card renders Tamio's elevated rounded-18 card container with 16pt padding.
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

// CardChrome renders Tamio's rounded-18 card surface with zero padding and clipping.
func CardChrome(children func(), extra ...s.Attr) ui.Element {
	attrs := make([]s.Attr, 0, 1+len(extra))
	attrs = append(attrs, cardChromeStyle)
	attrs = append(attrs, extra...)
	el := ui.Column().Style(attrs...)
	if children != nil {
		el.Children(children)
	}
	return el
}

// Box renders Tamio's sunken rounded-12 inset container (used inside ServerInspector).
func Box(children func(), extra ...s.Attr) ui.Element {
	attrs := make([]s.Attr, 0, 1+len(extra))
	attrs = append(attrs, boxStyle)
	attrs = append(attrs, extra...)
	el := ui.Column().Style(attrs...)
	if children != nil {
		el.Children(children)
	}
	return el
}

// Hairline renders a 1pt divider (horizontal when vertical=false, vertical when vertical=true).
func Hairline(vertical bool) ui.Element {
	if vertical {
		return ui.Box().Style(
			s.Width(1),
			s.Height(s.Fill),
			s.Shrink(0),
			s.Background(s.Palette.Border),
		)
	}
	return ui.Box().Style(
		s.Width(s.Fill),
		s.Height(1),
		s.Shrink(0),
		s.Background(s.Palette.Border),
	)
}

// CapsLabel renders Tamio's uppercase tracked 11pt medium caption label (Card.swift: CapsLabel).
func CapsLabel(text string, color s.Color) ui.Element {
	if color == (s.Color{}) {
		color = s.Palette.TextMuted
	}
	return ui.Text(strings.ToUpper(text)).Style(
		s.FontSize(FontCaption),
		s.FontWeight(s.Medium),
		s.LetterSpacing(CapsTracking),
		s.TextColor(color),
		s.SingleLine(true),
	)
}

// CardHead renders a 28pt card header row with a CapsLabel and optional trailing slot.
func CardHead(title string, trailing func()) ui.Element {
	return ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(ControlHeight),
		s.Align(s.Center),
		s.Gap(S2),
	).Children(func() {
		CapsLabel(title, s.Color{})
		ui.Spacer()
		if trailing != nil {
			ui.Row().Style(s.Align(s.Center), s.Gap(S2)).Children(trailing)
		}
	})
}

// SectionTitle renders a 28pt section header above a card group (Form.swift: SectionTitle).
func SectionTitle(title string, trailing func()) ui.Element {
	return ui.Row().Style(
		s.Width(s.Fill),
		s.Height(ControlHeight),
		s.Align(s.Center),
		s.Gap(S2),
		s.When(Compact, s.Height(s.Auto), s.MinHeight(TouchSmallHeight)),
	).Children(func() {
		ui.Text(title).Style(FSectionTitle, s.SingleLine(true), s.MinWidth(0), s.When(Compact, s.SingleLine(false)))
		ui.Spacer()
		if trailing != nil {
			ui.Row().Style(s.Align(s.Center), s.Gap(S2)).Children(trailing)
		}
	})
}

// PageTitle renders Tamio's 26pt bold page title with optional secondary subtitle.
func PageTitle[T, S ui.StringValue](title T, subtitle S) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.Gap(S1)).Children(func() {
		ui.Text(title).Style(FPageTitle)
		if sStr, ok := any(subtitle).(string); ok {
			if sStr != "" {
				ui.Text(sStr).Style(SubtitleStyle)
			}
		} else {
			ui.Text(subtitle).Style(SubtitleStyle)
		}
	})
}

// HelpText renders Tamio's 11pt description/error line (Card.swift: HelpText).
func HelpText[V ui.StringValue](text V, isError bool) ui.Element {
	col := s.Palette.TextMuted
	if isError {
		col = CDanger
	}
	return ui.Text(text).Style(
		s.FontSize(FontCaption),
		s.TextColor(col),
		s.When(Compact, s.FontSize(13)),
	)
}

// SectionHeader renders a section title, optional subtitle, and right-aligned actions.
func SectionHeader[T, S ui.StringValue](title T, subtitle S, actions func()) ui.Element {
	return ui.Row().Style(headerRowStyle).Children(func() {
		ui.Column().Style(headerTextColStyle).Children(func() {
			ui.Text(title).Style(FSectionTitle)
			if sStr, ok := any(subtitle).(string); ok {
				if sStr != "" {
					ui.Text(sStr).Style(FHelp)
				}
			} else {
				ui.Text(subtitle).Style(FHelp)
			}
		})
		if actions != nil {
			ui.Row().Style(headerActionsRowStyle).Children(actions)
		}
	})
}

// Tag renders Tamio's filled 20pt tag pill (Status.swift: RXTag, no outline stroke).
func Tag[V ui.StringValue](text V, icon IconName, tagStyle TagStyle) ui.Element {
	bg := CSurfaceSunken
	fg := s.Palette.TextMuted
	switch tagStyle {
	case TagAccent:
		bg = CAccentFill
		fg = CAccent
	case TagWarning:
		bg = CWarning.Alpha(0.14)
		fg = CWarning
	case TagSuccess:
		bg = CSuccessHalo
		fg = CSuccess
	case TagDanger:
		bg = CDangerFill
		fg = CDanger
	}
	return ui.Row().Style(
		s.Height(20),
		s.PaddingX(6),
		s.Radius(RadiusSM),
		s.Background(bg),
		s.Align(s.Center),
		s.Gap(4),
		s.Shrink(0),
		s.When(Compact, s.Height(24), s.PaddingX(S2)),
	).Children(func() {
		if icon != "" {
			Icon(icon, 10, fg)
		}
		ui.Text(text).Style(
			s.FontSize(FontCaption),
			s.When(Compact, s.FontSize(12)),
			s.FontWeight(s.Medium),
			s.TextColor(fg),
			s.SingleLine(true),
		)
	})
}

// Badge renders a semantic filled status pill (upgraded to Tamio RXTag style).
func Badge[V ui.StringValue](text V, tone Tone) ui.Element {
	ts := TagNeutral
	switch tone {
	case ToneAccent:
		ts = TagAccent
	case ToneOK:
		ts = TagSuccess
	case ToneWarn:
		ts = TagWarning
	case ToneDanger:
		ts = TagDanger
	}
	return Tag(text, "", ts)
}

// StatusDot renders a solid circular status indicator dot.
func StatusDot(tone Tone, size float32) ui.Element {
	if size <= 0 {
		size = 8
	}
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Shrink(0),
		s.Radius(RadiusPill),
		s.Background(ToneColor(tone)),
	)
}

// DynamicStatusDot renders a reactive circular status indicator dot driven by toneFn.
func DynamicStatusDot(toneFn func() Tone, size float32) ui.Element {
	if size <= 0 {
		size = 8
	}
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Shrink(0),
		s.Radius(RadiusPill),
		s.Background(func() s.Color { return ToneColor(toneFn()) }),
	)
}

// StatusDotHalo renders Tamio's large 14pt status dot with a 26pt success halo.
func StatusDotHalo(toneFn func() Tone) ui.Element {
	return ui.Box().Style(
		s.Size(26, 26),
		s.Shrink(0),
		s.Radius(RadiusPill),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Background(func() s.Color {
			if toneFn() == ToneOK {
				return CSuccessHalo
			}
			return s.Transparent
		}),
	).Children(func() {
		DynamicStatusDot(toneFn, 14)
	})
}

// SymbolTile renders Tamio's rounded square icon badge (Status.swift: SymbolTile).
func SymbolTile(icon IconName, size float32, tinted bool) ui.Element {
	if size <= 0 {
		size = 28
	}
	rad := float32(6)
	if size >= 28 {
		rad = RadiusLG
	}
	bg := CSurfaceSunken
	fg := s.Palette.TextMuted
	if tinted {
		bg = CAccentFill
		fg = CAccent
	}
	return ui.Box().Style(
		s.Width(size),
		s.Height(size),
		s.Shrink(0),
		s.Radius(rad),
		s.Background(bg),
		s.Align(s.Center),
		s.Justify(s.Center),
	).Children(func() {
		Icon(icon, size*0.5, fg)
	})
}

// KeyHint renders Tamio's subtle keyboard shortcut badge (Card.swift: KeyHint).
func KeyHint(text string) ui.Element {
	return ui.Box().Style(
		s.PaddingX(5),
		s.PaddingY(2),
		s.Radius(4),
		s.Background(CSurfaceSunken),
		s.Shrink(0),
	).Children(func() {
		ui.Text(text).Style(
			s.FontSize(FontCaption),
			s.FontWeight(s.Medium),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		)
	})
}

func buttonStyleFor(variant ButtonVariant, size ButtonSize) s.Attr {
	switch variant {
	case ButtonPrimary:
		if size == ButtonSmall {
			return btnPrimarySmall
		}
		return btnPrimaryRegular
	case ButtonDanger:
		if size == ButtonSmall {
			return btnDangerSmall
		}
		return btnDangerRegular
	case ButtonGhost:
		if size == ButtonSmall {
			return btnGhostSmall
		}
		return btnGhostRegular
	default:
		if size == ButtonSmall {
			return btnSecondarySmall
		}
		return btnSecondaryRegular
	}
}

// Button renders a Tamio capsule action button at regular height (28pt).
func Button[V ui.StringValue](label V, variant ButtonVariant, onClick func()) ui.Element {
	return ButtonWith(label, "", variant, ButtonRegular, onClick)
}

// SmallButton renders a Tamio capsule action button at small height (22pt).
func SmallButton[V ui.StringValue](label V, variant ButtonVariant, onClick func()) ui.Element {
	return ButtonWith(label, "", variant, ButtonSmall, onClick)
}

// ButtonWith renders a Tamio capsule action button with optional leading Lucide icon and size.
func ButtonWith[V ui.StringValue](label V, icon IconName, variant ButtonVariant, size ButtonSize, onClick func()) ui.Element {
	st := buttonStyleFor(variant, size)
	touch, glyph := touchRegular, touchGlyphSm
	if size == ButtonSmall {
		touch, glyph = touchSmall, touchGlyphXS
	}
	var btn ui.Element
	if icon == "" {
		if variant == ButtonPrimary {
			btn = ui.PrimaryButton(label).Style(st, touch)
		} else {
			btn = ui.Button(label).Style(st, touch)
		}
	} else {
		iconSize := float32(14)
		if size == ButtonSmall {
			iconSize = 12
		}
		btn = ui.ButtonBase().Style(st, s.Direction(s.Horizontal), touch).Children(func() {
			Icon(icon, iconSize, s.Color{}).Style(glyph)
			ui.Text(label).Style(s.SingleLine(true))
		})
	}
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

// IconButton renders Tamio's circular icon-only capsule button (28×28 regular, 22×22 small).
func IconButton(icon IconName, help string, variant ButtonVariant, size ButtonSize, onClick func()) ui.Element {
	dim := ControlHeight
	iconSize := float32(14)
	touch, glyph := touchIcon, touchGlyph
	if size == ButtonSmall {
		dim = SmallControlHeight
		iconSize = 13
		touch, glyph = touchIconSm, touchGlyphSm
	}
	st := buttonStyleFor(variant, size)
	btn := ui.ButtonBase().Style(
		st,
		s.Width(dim),
		s.Height(dim),
		s.Padding(0),
		s.Shrink(0),
		touch,
	).Children(func() {
		Icon(icon, iconSize, s.Color{}).Style(glyph)
	})
	if help != "" {
		btn.Tooltip(help)
		btn.Label(help)
	}
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

// ToolbarPrimary renders Tamio's 24pt primary toolbar capsule ("+ New" / "Reconnect").
func ToolbarPrimary(title string, icon IconName, onClick func()) ui.Element {
	btn := ui.ButtonBase().Style(
		s.Height(ToolbarCapsule),
		s.PaddingLeft(9),
		s.PaddingRight(11),
		s.Radius(RadiusPill),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(3),
		s.Background(CAccentSolid),
		s.TextColor(COnAccent),
		s.Cursor(s.CursorPointer),
		s.Shrink(0),
		s.Hover(s.Opacity(0.92)),
		PressMotion, s.Pressed(s.Opacity(0.76)),
	).Children(func() {
		if icon != "" {
			Icon(icon, 11, COnAccent)
		}
		ui.Text(title).Style(
			s.FontSize(12.5),
			s.FontWeight(s.Semibold),
			s.TextColor(COnAccent),
			s.SingleLine(true),
		)
	})
	if onClick != nil {
		btn.OnClick(onClick)
	}
	return btn
}

var optionStyle = s.Of(
	s.Pressed(s.Opacity(0.80)),
	s.Height(24),
	s.PaddingX(12),
	s.Radius(6),
	s.Direction(s.Horizontal),
	s.Align(s.Center),
	s.Justify(s.Center),
	s.Gap(5),
	s.Cursor(s.CursorPointer),
)

func optionLabel[T comparable](sel *ui.Signal[T], item Option[T], size s.Attr) {
	if item.Icon != "" {
		Icon(item.Icon, 12, s.Color{}).Style(touchGlyphXS)
	}
	ui.Text(item.Label).Style(
		size,
		s.FontWeight(func() s.Weight {
			if sel.Get() == item.Value {
				return s.Medium
			}
			return s.Regular
		}),
		s.SingleLine(true),
	)
}

// Segmented renders Tamio's RXSegmented control (24pt segments inside a radius-6 track).
func Segmented[T comparable](sel *ui.Signal[T], opts []Option[T], fullWidth bool) ui.Element {
	// Leave room for longer labels in four-way controls on small phones.
	narrow := func() bool {
		w := ui.Current().Size().Get().Width
		return fullWidth && len(opts) >= 4 && w > 0 && w < 360
	}
	trackAttrs := []s.Attr{
		s.Align(s.Center),
		s.Padding(2),
		s.Radius(6),
		s.Background(CSegTrack),
		s.When(Compact, s.Radius(RadiusLG)),
	}
	if fullWidth {
		trackAttrs = append(trackAttrs, s.Width(s.Fill))
	}
	return ui.Row().Style(trackAttrs...).Children(func() {
		for idx, opt := range opts {
			i := idx
			item := opt
			if i > 0 {
				prevVal := opts[i-1].Value
				ui.Box().Style(
					s.Width(1),
					s.Height(14),
					s.Shrink(0),
					SelectionMotion,
					s.Background(func() s.Color {
						cur := sel.Get()
						if cur == item.Value || cur == prevVal {
							return s.Transparent
						}
						return CSegDivider
					}),
				)
			}
			itemAttrs := []s.Attr{
				optionStyle,
				SelectionMotion,
				s.Background(s.Transparent),
				s.TextColor(func() s.Color {
					if sel.Get() == item.Value {
						return COnAccent
					}
					return s.Palette.Text
				}),
			}
			itemAttrs = append(itemAttrs, s.When(Compact, s.Height(TouchSmallHeight), s.Radius(8), s.HitSlopY(touchSlop)))
			if fullWidth {
				itemAttrs = append(itemAttrs, s.Grow(1),
					s.When(Compact, s.MinWidth(0), s.PaddingX(S1)),
					s.When(narrow, s.PaddingX(2)),
				)
			}
			ui.ButtonBase().Style(itemAttrs...).OnClick(func() {
				sel.Set(item.Value)
			}).Children(func() {
				Indicator(sel, func() bool { return sel.Get() == item.Value }, CAccentSolid, 6)
				optionLabel(sel, item, s.Of(
					s.FontSize(FontBody),
					s.When(Compact, s.FontSize(14)),
					s.When(narrow, s.FontSize(FontSM)),
				))
			})
		}
	})
}

// Tabs renders Tamio's RXTabs segmented tab bar (radius-8 track, pad 2, 24pt pill tabs).
func Tabs[T comparable](sel *ui.Signal[T], opts []Option[T]) ui.Element {
	return ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(CTabTrack),
	).Children(func() {
		for _, opt := range opts {
			item := opt
			ui.ButtonBase().Style(
				s.MinWidth(52),
				optionStyle,
				SelectionMotion,
				s.Background(s.Transparent),
				s.When(func() bool { return sel.Get() != item.Value }, s.Hover(s.Background(CFill6))),
				s.TextColor(s.Palette.Text),
				s.When(Compact, s.Height(TouchSmallHeight), s.HitSlopY(touchSlop)),
			).OnClick(func() {
				sel.Set(item.Value)
			}).Children(func() {
				Indicator(sel, func() bool { return sel.Get() == item.Value }, CTabSelected, 6)
				optionLabel(sel, item, s.Of(s.FontSize(12.5), s.When(Compact, s.FontSize(14))))
			})
		}
	})
}

// SearchField renders Tamio's RXSearchField (28pt height, radius 7, primary 6% fill).
func SearchField(value *ui.Signal[string], prompt string, width float32) ui.Element {
	attrs := []s.Attr{
		s.Height(ControlHeight),
		s.Radius(RadiusMD),
		s.Background(CFill6),
		s.BorderWidth(0),
		s.FontSize(FontBody),
		s.TextColor(s.Palette.Text),
		s.PlaceholderColor(s.Palette.TextMuted),
	}
	if width > 0 {
		attrs = append(attrs, s.Width(width))
	} else {
		attrs = append(attrs, s.Width(s.Fill))
	}
	attrs = append(attrs, s.When(Compact, s.Height(MobileFieldHeight), s.Radius(RadiusLG), s.FontSize(16)))
	attrs = append(attrs, s.When(MobileGlass, s.Radius(RadiusPill), s.Background(s.LightDark(white(.84), white(.10))), s.BorderWidth(.5), s.BorderColor(s.LightDark(s.RGBA(40, 44, 90, .10), white(.14)))))
	el := ui.SearchField(value).Placeholder(prompt)
	el.Style(attrs...)
	return el.Element
}

// TextField renders Tamio's RXTextFieldStyle input (28pt height, radius 10, primary 6% fill + 0.5pt hairline).
func TextField(value *ui.Signal[string], placeholder string, mono bool) *ui.TextInputElement {
	in := ui.TextInput(value).Placeholder(placeholder)
	attrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(ControlHeight),
		s.PaddingX(S2),
		s.Radius(RadiusLG),
		s.Background(CFill6),
		s.BorderWidth(0.5),
		s.BorderColor(CFill8),
		s.TextColor(s.Palette.Text),
		s.PlaceholderColor(s.Palette.TextMuted),
	}
	if mono {
		attrs = append(attrs, s.FontSize(FontCode), s.Font("monospace"))
	} else {
		attrs = append(attrs, s.FontSize(FontBody))
	}
	attrs = append(attrs, touchField)
	in.Style(attrs...)
	if mono {
		// Hosts, users, paths and keys: a phone keyboard must not rewrite them.
		in.Capitalize(ui.CapitalizeNone).Autocorrect(false)
	}
	return in
}

// FormRow renders Tamio's RXFormRow (minHeight 56, padV 10, title 13pt + description 11pt + trailing control).
func FormRow(title, description string, control func()) ui.Element {
	return ui.Row().Style(
		s.Width(s.Fill),
		s.MinHeight(FormRowMinHeight),
		s.PaddingY(10),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(S4),
		s.Wrap(true),
	).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(RowMinLabelWidth), s.Gap(2)).Children(func() {
			ui.Text(title).Style(FBody)
			if description != "" {
				ui.Text(description).Style(FHelp)
			}
		})
		if control != nil {
			ui.Row().Style(s.Align(s.Center), s.Shrink(0), s.Gap(S2)).Children(control)
		}
	})
}

// SwitchRow renders a FormRow with a MyGo Switch control (Form.swift: SwitchRow).
func SwitchRow(title, description string, on *ui.Signal[bool]) ui.Element {
	return FormRow(title, description, func() {
		ui.Switch(on, "").Style(TouchSwitch)
	})
}

// DividedStack renders a vertical stack of rows separated by 1pt Hairlines (Form.swift: RXDividedStack).
func DividedStack(rows ...func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill)).Children(func() {
		written := 0
		for _, r := range rows {
			if r == nil {
				continue
			}
			if written > 0 {
				Hairline(false)
			}
			r()
			written++
		}
	})
}

// Picker renders Tamio's RXPicker dropdown button (28pt height, primary 6% fill, chevrons-up-down icon, native menu).
func Picker[T comparable](sel *ui.Signal[T], opts []Option[T]) ui.Element {
	labelOf := func() string {
		cur := sel.Get()
		for _, o := range opts {
			if o.Value == cur {
				return o.Label
			}
		}
		if len(opts) > 0 {
			return opts[0].Label
		}
		return ""
	}
	return ui.ButtonBase().Style(
		s.Height(ControlHeight),
		s.PaddingX(S2),
		s.Radius(RadiusMD),
		s.Background(CFill6),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.SpaceBetween),
		s.Gap(S2),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(CFill10)),
		PressMotion, s.Pressed(s.Background(CFill16)),
		s.When(Compact, s.Height(TouchTarget), s.PaddingX(S3), s.Radius(RadiusLG)),
	).Menu(MotionMenu(func(m *ui.Menu) {
		cur := sel.Peek()
		for _, opt := range opts {
			item := opt
			mi := m.Item(item.Label).Checked(cur == item.Value).OnClick(func() {
				sel.Set(item.Value)
			})
			if item.Icon != "" {
				mi.Icon(MenuIcon(item.Icon))
			}
		}
	})).Children(func() {
		ui.Text(labelOf).Style(FBody, s.SingleLine(true), s.MinWidth(0))
		Icon(IconChevronsUpDown, 12, s.Palette.TextMuted).Style(touchGlyphXS)
	})
}

// GaugeTone returns the semantic Tone for a utilization percentage in [0, 100],
// using Tamio's 75% (warning) / 90% (danger) thresholds.
func GaugeTone(pct float64) Tone {
	switch {
	case pct >= 90:
		return ToneDanger
	case pct >= 75:
		return ToneWarn
	default:
		return ToneOK
	}
}

// GaugeBar renders a labeled reactive progress bar (kept for backwards compatibility;
// new screens should prefer RingGauge / UsageBar).
func GaugeBar[L, D ui.StringValue](label L, percentFn func() float64, detail D) ui.Element {
	return ui.Column().Style(gaugeColStyle).Children(func() {
		ui.Row().Style(gaugeTopRowStyle).Children(func() {
			ui.Text(label).Style(s.FontSize(FontCode), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text))
			ui.Text(detail).Style(FHelp, FTabular)
		})
		UsageBar(func() float64 {
			if percentFn == nil {
				return 0
			}
			return clampPercent(percentFn()) / 100
		}, CSuccess, true, 6)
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

// EmptyState renders a centered placeholder card with optional CTA button builder.
func EmptyState[T, D ui.StringValue](title T, description D, action func()) ui.Element {
	return ui.Column().Style(emptyStateStyle).Children(func() {
		ui.Text(title).Style(FBodyStrong)
		ui.Text(description).Style(FHelp, s.TextAlign(s.Center))
		if action != nil {
			ui.Row().Style(s.MarginTop(S2)).Children(action)
		}
	})
}

// EmptyStateIcon renders Tamio's EmptyStateView with a 28pt icon, title, help text, and optional CTA.
func EmptyStateIcon[T, D ui.StringValue](icon IconName, title T, description D, actionTitle string, action func()) ui.Element {
	return ui.Column().Style(emptyStateStyle).Children(func() {
		if icon != "" {
			Icon(icon, 28, CInkTertiary)
		}
		ui.Text(title).Style(FBodyStrong)
		ui.Text(description).Style(FHelp, s.TextAlign(s.Center))
		if actionTitle != "" && action != nil {
			ui.Row().Style(s.MarginTop(S2)).Children(func() {
				Button(actionTitle, ButtonPrimary, action)
			})
		}
	})
}

// KeyValueRow renders a two-column label/value pair.
func KeyValueRow[K, V ui.StringValue](key K, value V) ui.Element {
	return ui.Row().Style(kvRowStyle).Children(func() {
		ui.Text(key).Style(FHelp)
		ui.Text(value).Style(FBody, s.FontWeight(s.Medium))
	})
}

// TabItem defines one tab inside TabStrip.
type TabItem struct {
	ID      string
	Label   string
	LabelFn func() string // Optional reactive label; overrides Label when non-nil.
}

// TabStrip renders a Tamio RXTabs-styled horizontal tab bar bound to active.
func TabStrip(items []TabItem, active *ui.Signal[string], onSelect func(string)) ui.Element {
	return ui.Row().Style(
		s.Align(s.Center),
		s.Padding(2),
		s.Gap(2),
		s.Radius(8),
		s.Background(CTabTrack),
	).Children(func() {
		for _, item := range items {
			it := item
			labelFn := it.LabelFn
			if labelFn == nil {
				staticLabel := it.Label
				labelFn = func() string { return staticLabel }
			}
			ui.ButtonBase().Label(labelFn).Style(s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.MinWidth(52),
				s.Height(24),
				s.PaddingX(12),
				s.Radius(6),
				s.BorderWidth(0),
				s.When(Compact, s.Height(TouchSmallHeight), s.HitSlopY(touchSlop)),
			).Children(func() {
				selected := func() bool { return active.Get() == it.ID }
				Indicator(active, selected, CTabSelected, 6)
				ui.Text(labelFn).Style(s.FontSize(12.5), s.TextColor(s.Palette.Text), s.When(selected, s.FontWeight(s.Medium)), s.When(Compact, s.FontSize(14)))
			}).OnClick(func() {
				active.Set(it.ID)
				if onSelect != nil {
					onSelect(it.ID)
				}
			})
		}
	})
}
