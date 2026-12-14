package terminal

import (
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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
		seq = arrowSeq('A', ctrl, alt)
		return seq
	case KeyDown:
		seq = arrowSeq('B', ctrl, alt)
		return seq
	case KeyRight:
		seq = arrowSeq('C', ctrl, alt)
		return seq
	case KeyLeft:
		seq = arrowSeq('D', ctrl, alt)
		return seq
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
		s.PaddingX(theme.SpaceSM),
		s.PaddingY(theme.SpaceXS),
		s.Gap(theme.SpaceXS),
		s.Background(s.Palette.Surface),
		s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(s.Palette.Border),
		s.Align(s.Center),
		s.Wrap(true),
	)
	extraKeyBtnStyle = s.Of(
		s.PaddingX(theme.SpaceSM),
		s.PaddingY(theme.SpaceXS),
		s.Radius(theme.RadiusSM),
		s.FontSize(theme.FontXS),
		s.FontWeight(s.Semibold),
		s.BorderWidth(1),
		s.BorderColor(s.Palette.Border),
		s.Background(s.Palette.Background),
		s.TextColor(s.Palette.Text),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)),
	)
)

// ExtraKeyBar renders the native mobile touch extra-key bar (ESC, TAB, CTRL, ALT,
// arrow keys, |, /, ~, Paste) with sticky CTRL and ALT toggles.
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

	keyButton := func(label string, k ExtraKey) {
		ui.Button(label).Style(extraKeyBtnStyle).OnClick(func() { sendKey(k) })
	}

	toggleButton := func(label string, sig *ui.Signal[bool]) {
		ui.Button(label).Style(
			extraKeyBtnStyle,
			s.Background(func() s.Color {
				if sig.Get() {
					return s.Palette.Accent
				}
				return s.Palette.Background
			}),
			s.TextColor(func() s.Color {
				if sig.Get() {
					return s.Palette.AccentText
				}
				return s.Palette.Text
			}),
		).OnClick(func() {
			sig.Set(!sig.Peek())
		})
	}

	return ui.Row().Style(extraKeyBarStyle).Children(func() {
		keyButton("ESC", KeyEsc)
		keyButton("TAB", KeyTab)
		toggleButton("CTRL", ctrlSig)
		toggleButton("ALT", altSig)
		keyButton("↑", KeyUp)
		keyButton("↓", KeyDown)
		keyButton("←", KeyLeft)
		keyButton("→", KeyRight)
		keyButton("|", KeyPipe)
		keyButton("/", KeySlash)
		keyButton("~", KeyTilde)
		ui.Button("Paste").Style(extraKeyBtnStyle).OnClick(func() {
			if onPaste != nil {
				onPaste()
			}
		})
	})
}
