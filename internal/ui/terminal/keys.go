package terminal

import (
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ExtraKey identifies a virtual terminal key in the mobile touch toolbar.
type ExtraKey string

const (
	KeyEsc   ExtraKey = "ESC"
	KeyTab   ExtraKey = "TAB"
	KeyUp    ExtraKey = "UP"
	KeyDown  ExtraKey = "DOWN"
	KeyLeft  ExtraKey = "LEFT"
	KeyRight ExtraKey = "RIGHT"
	KeyPipe  ExtraKey = "|"
	KeySlash ExtraKey = "/"
	KeyTilde ExtraKey = "~"
)

// ExtraKeyBytes translates a virtual toolbar key (with optional sticky Ctrl/Alt
// modifiers) into the VT100/xterm byte sequence sent to a PTY.
func ExtraKeyBytes(key ExtraKey, ctrl, alt bool) []byte {
	var seq []byte
	switch key {
	case KeyEsc:
		seq = []byte{0x1b}
	case KeyTab:
		seq = []byte{'\t'}
	case KeyUp:
		return arrowSeq('A', ctrl, alt)
	case KeyDown:
		return arrowSeq('B', ctrl, alt)
	case KeyRight:
		return arrowSeq('C', ctrl, alt)
	case KeyLeft:
		return arrowSeq('D', ctrl, alt)
	case KeyPipe:
		seq = []byte{'|'}
	case KeySlash:
		seq = []byte{'/'}
	case KeyTilde:
		seq = []byte{'~'}
	default:
		if len(key) == 1 {
			return ApplyModifiers(rune(key[0]), ctrl, alt)
		}
		return nil
	}
	if alt && len(seq) > 0 && seq[0] != 0x1b {
		return append([]byte{0x1b}, seq...)
	}
	return seq
}

func arrowSeq(dir byte, ctrl, alt bool) []byte {
	mod := 1
	if alt {
		mod += 2
	}
	if ctrl {
		mod += 4
	}
	if mod == 1 {
		return []byte{0x1b, '[', dir}
	}
	return []byte{0x1b, '[', '1', ';', byte('0' + mod), dir}
}

// ApplyModifiers applies sticky Ctrl and/or Alt modifiers to a typed ASCII rune
// (e.g., Ctrl+C -> 0x03, Ctrl+D -> 0x04, Alt+b -> "\x1bb").
func ApplyModifiers(r rune, ctrl, alt bool) []byte {
	var out []byte
	if ctrl {
		switch {
		case r >= 'a' && r <= 'z':
			out = []byte{byte(r - 'a' + 1)}
		case r >= 'A' && r <= 'Z':
			out = []byte{byte(r - 'A' + 1)}
		case r == '@' || r == ' ':
			out = []byte{0x00}
		case r == '[':
			out = []byte{0x1b}
		case r == '\\':
			out = []byte{0x1c}
		case r == ']':
			out = []byte{0x1d}
		case r == '^':
			out = []byte{0x1e}
		case r == '_':
			out = []byte{0x1f}
		default:
			out = []byte(string(r))
		}
	} else {
		out = []byte(string(r))
	}
	if alt && len(out) > 0 {
		return append([]byte{0x1b}, out...)
	}
	return out
}

var (
	extraKeyBarStyle = s.Of(
		s.Width(s.Fill),
		s.Height(theme.TouchTarget),
		s.Shrink(0),
		s.PaddingRight(theme.S1),
		s.Gap(4),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Align(s.Center),
	)
	// The keys keep to one line, which scrolls, so that they never take a
	// second line from the terminal above the keyboard.
	extraKeyScrollStyle = s.Of(
		s.Grow(1),
		s.Width(0),
		s.MinWidth(0),
		s.Height(theme.TouchTarget),
		s.PaddingX(theme.S1),
		s.Align(s.Center),
		s.Gap(4),
		s.Overflow(s.ScrollX),
	)
	extraKeyChipStyle = s.Of(
		s.Height(theme.TouchSmallHeight),
		s.HitSlopY(4),
		s.Shrink(0),
		s.MinWidth(40),
		s.PaddingX(8),
		s.Radius(theme.RadiusMD),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(4),
		s.FontSize(14),
		s.FontWeight(s.Semibold),
		s.BorderWidth(0.5),
		s.BorderColor(s.Palette.Border),
		s.Background(theme.CSurfaceSunken),
		s.TextColor(s.Palette.Text),
		s.Cursor(s.CursorPointer),
		s.Hover(s.Background(theme.CFill10)),
		s.Pressed(s.Background(theme.CFill16)),
	)
)

// ExtraKeyBar renders Tamigo's 44pt mobile touch extra-key accessory bar
// (ESC, TAB, sticky CTRL/ALT, arrow keys, |, /, ~, Paste) with capsule chips and Lucide icons.
func ExtraKeyBar(ctrlSig, altSig *ui.Signal[bool], onSend func([]byte), onPaste func()) ui.Element {
	if ctrlSig == nil {
		ctrlSig = ui.NewSignal(false)
	}
	if altSig == nil {
		altSig = ui.NewSignal(false)
	}

	sendKey := func(k ExtraKey) {
		c := ctrlSig.Peek()
		a := altSig.Peek()
		if seq := ExtraKeyBytes(k, c, a); len(seq) > 0 && onSend != nil {
			onSend(seq)
		}
		if c {
			ctrlSig.Set(false)
		}
		if a {
			altSig.Set(false)
		}
	}

	keyChip := func(label string, k ExtraKey) {
		ui.ButtonBase().Label(label).Style(extraKeyChipStyle).OnClick(func() {
			sendKey(k)
		}).Children(func() {
			ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
		})
	}

	iconKeyChip := func(icon theme.IconName, label string, k ExtraKey) {
		ui.ButtonBase().Label(label).Tooltip(label).Style(extraKeyChipStyle, s.PaddingX(6)).OnClick(func() {
			sendKey(k)
		}).Children(func() {
			theme.Icon(icon, 18, s.Color{})
		})
	}

	toggleChip := func(label string, sig *ui.Signal[bool]) {
		ui.ButtonBase().Label(label).Style(
			extraKeyChipStyle,
			s.Background(func() s.Color {
				if sig.Get() {
					return theme.CAccentSolid
				}
				return theme.CSurfaceSunken
			}),
			s.BorderColor(func() s.Color {
				if sig.Get() {
					return theme.CAccentSolid
				}
				return s.Palette.Border
			}),
			s.TextColor(func() s.Color {
				if sig.Get() {
					return theme.COnAccent
				}
				return s.Palette.Text
			}),
		).OnClick(func() {
			sig.Set(!sig.Peek())
		}).Children(func() {
			ui.Text(label).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
		})
	}

	return ui.Row().Style(extraKeyBarStyle).Children(func() {
		ui.Row().Scrollbars(false).Style(extraKeyScrollStyle).Children(func() {
			keyChip("ESC", KeyEsc)
			keyChip("TAB", KeyTab)
			toggleChip("CTRL", ctrlSig)
			iconKeyChip(theme.IconArrowUp, "↑", KeyUp)
			iconKeyChip(theme.IconArrowDown, "↓", KeyDown)
			iconKeyChip(theme.IconArrowLeft, "←", KeyLeft)
			iconKeyChip(theme.IconArrowRight, "→", KeyRight)
			toggleChip("ALT", altSig)
			keyChip("|", KeyPipe)
			keyChip("/", KeySlash)
			keyChip("~", KeyTilde)
		})
		// Paste stays in reach whatever the keys are scrolled to.
		ui.ButtonBase().Label("Paste").Tooltip("Paste from clipboard").Style(extraKeyChipStyle).OnClick(func() {
			if onPaste != nil {
				onPaste()
			}
		}).Children(func() {
			theme.Icon(theme.IconClipboardCopy, 18, s.Color{})
		})
	})
}
