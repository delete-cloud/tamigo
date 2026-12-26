package terminal

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	mtermParityBarHeight      float32 = 52
	mtermParityChipSize       float32 = 36
	mtermParityChipGap        float32 = 8
	mtermParityBarPadX        float32 = 10
	mtermParityDividerSize    float32 = 6
	mtermParityCrossDivider   float32 = 22 // 8 + 6 + 8
	mtermParityDoubleTapEvery         = 300 * time.Millisecond
)

const (
	mtermParityKeyEscape        i18n.Key = "mterm.parity.key.escape"
	mtermParityKeyControl       i18n.Key = "mterm.parity.key.control"
	mtermParityKeyOption        i18n.Key = "mterm.parity.key.option"
	mtermParityKeyCommand       i18n.Key = "mterm.parity.key.command"
	mtermParityKeyTab           i18n.Key = "mterm.parity.key.tab"
	mtermParityKeyArrowLeft     i18n.Key = "mterm.parity.key.arrow_left"
	mtermParityKeyArrowUp       i18n.Key = "mterm.parity.key.arrow_up"
	mtermParityKeyArrowDown     i18n.Key = "mterm.parity.key.arrow_down"
	mtermParityKeyArrowRight    i18n.Key = "mterm.parity.key.arrow_right"
	mtermParityKeyPasteBody     i18n.Key = "mterm.parity.paste.body"
	mtermParityKeyPasteSummary  i18n.Key = "mterm.parity.paste.summary"
	mtermParityKeyPasteTrailing i18n.Key = "mterm.parity.paste.trailing_newline"
	mtermParityKeyPasteHidden   i18n.Key = "mterm.parity.paste.preview_hidden"
	mtermParityKeyPasteFailed   i18n.Key = "mterm.parity.paste.failed"
	mtermParityKeyPasteBusy     i18n.Key = "mterm.parity.paste.busy"
)

// MTermParityActivation is the sticky modifier lifecycle stage.
type MTermParityActivation uint8

const (
	MTermParityInactive MTermParityActivation = iota
	MTermParityArmed
	MTermParityLocked
)

// MTermParityStickyState is an immutable snapshot of the three sticky modifiers.
type MTermParityStickyState struct {
	Ctrl    MTermParityActivation
	Alt     MTermParityActivation
	Command MTermParityActivation
}

const (
	MTermParityModCtrl = iota
	MTermParityModAlt
	MTermParityModCommand
)

func mtermParityToggleStage(cur MTermParityActivation, lastTap time.Time, now time.Time) MTermParityActivation {
	switch cur {
	case MTermParityInactive:
		return MTermParityArmed
	case MTermParityArmed:
		if now.Sub(lastTap) < mtermParityDoubleTapEvery {
			return MTermParityLocked
		}
		return MTermParityInactive
	default:
		return MTermParityInactive
	}
}

// MTermParityStickyMachine is safe for concurrent use from bridge and UI goroutines.
type MTermParityStickyMachine struct {
	mu       sync.Mutex
	st       MTermParityStickyState
	lastCtrl time.Time
	lastAlt  time.Time
	lastCmd  time.Time
}

func MTermParityNewStickyMachine() *MTermParityStickyMachine {
	return &MTermParityStickyMachine{}
}

func (m *MTermParityStickyMachine) Snapshot() MTermParityStickyState {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

func (m *MTermParityStickyMachine) Toggle(slot int, now time.Time) MTermParityStickyState {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch slot {
	case MTermParityModCtrl:
		m.st.Ctrl = mtermParityToggleStage(m.st.Ctrl, m.lastCtrl, now)
		m.lastCtrl = now
	case MTermParityModAlt:
		m.st.Alt = mtermParityToggleStage(m.st.Alt, m.lastAlt, now)
		m.lastAlt = now
	case MTermParityModCommand:
		m.st.Command = mtermParityToggleStage(m.st.Command, m.lastCmd, now)
		m.lastCmd = now
	}
	return m.st
}

// ConsumeForNextKey returns the active booleans for this key press (armed OR locked),
// resets only armed stages to inactive, and keeps locked stages active.
func (m *MTermParityStickyMachine) ConsumeForNextKey() (ctrl, alt, super bool, next MTermParityStickyState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ctrl = m.st.Ctrl != MTermParityInactive
	alt = m.st.Alt != MTermParityInactive
	super = m.st.Command != MTermParityInactive
	if m.st.Ctrl == MTermParityArmed {
		m.st.Ctrl = MTermParityInactive
	}
	if m.st.Alt == MTermParityArmed {
		m.st.Alt = MTermParityInactive
	}
	if m.st.Command == MTermParityArmed {
		m.st.Command = MTermParityInactive
	}
	return ctrl, alt, super, m.st
}

func (m *MTermParityStickyMachine) Reset() MTermParityStickyState {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = MTermParityStickyState{}
	return m.st
}

// Item kinds for the Ghostty default 20-item accessory bar.
type MTermParityItemKind uint8

const (
	MTermParityKeyEsc MTermParityItemKind = iota
	MTermParityKeyTab
	MTermParityKeyCtrl
	MTermParityKeyAlt
	MTermParityKeyCommand
	MTermParityKeyDivider
	MTermParityKeyArrowLeft
	MTermParityKeyArrowUp
	MTermParityKeyArrowDown
	MTermParityKeyArrowRight
	MTermParityKeySymbol
	MTermParityKeyPaste
)

type MTermParityBarItem struct {
	Kind   MTermParityItemKind
	Symbol string
}

var mtermParityDefaultItems = []MTermParityBarItem{
	{Kind: MTermParityKeyEsc},
	{Kind: MTermParityKeyTab},
	{Kind: MTermParityKeyCtrl},
	{Kind: MTermParityKeyAlt},
	{Kind: MTermParityKeyCommand},
	{Kind: MTermParityKeyDivider},
	{Kind: MTermParityKeyArrowLeft},
	{Kind: MTermParityKeyArrowUp},
	{Kind: MTermParityKeyArrowDown},
	{Kind: MTermParityKeyArrowRight},
	{Kind: MTermParityKeyDivider},
	{Kind: MTermParityKeySymbol, Symbol: "|"},
	{Kind: MTermParityKeySymbol, Symbol: "/"},
	{Kind: MTermParityKeySymbol, Symbol: "~"},
	{Kind: MTermParityKeySymbol, Symbol: "-"},
	{Kind: MTermParityKeySymbol, Symbol: "_"},
	{Kind: MTermParityKeySymbol, Symbol: "`"},
	{Kind: MTermParityKeySymbol, Symbol: "'"},
	{Kind: MTermParityKeySymbol, Symbol: "\""},
	{Kind: MTermParityKeyPaste},
}

func MTermParityDefaultItems() []MTermParityBarItem {
	return append([]MTermParityBarItem(nil), mtermParityDefaultItems...)
}

func mtermParityArrowFinal(kind MTermParityItemKind) byte {
	switch kind {
	case MTermParityKeyArrowUp:
		return 'A'
	case MTermParityKeyArrowDown:
		return 'B'
	case MTermParityKeyArrowRight:
		return 'C'
	default:
		return 'D'
	}
}

func mtermParityArrowSeq(final byte, mod int, appCursor bool) []byte {
	if mod == 1 {
		prefix := byte('[')
		if appCursor {
			prefix = 'O'
		}
		return []byte{0x1b, prefix, final}
	}
	return []byte(fmt.Sprintf("\x1b[1;%d%c", mod, final))
}

// MTermParityEncodeBarKey encodes non-modifier bar items to PTY bytes.
// Paste returns nil because it goes through PasteController, not key encoding.
func MTermParityEncodeBarKey(item MTermParityBarItem, ctrl, alt, super, appCursor bool) []byte {
	mod := 1
	if alt {
		mod += 2
	}
	if ctrl {
		mod += 4
	}
	if super {
		mod += 8
	}
	switch item.Kind {
	case MTermParityKeyEsc:
		return []byte{0x1b}
	case MTermParityKeyTab:
		if alt {
			return []byte("\x1b\t")
		}
		return []byte{'\t'}
	case MTermParityKeyArrowLeft, MTermParityKeyArrowUp, MTermParityKeyArrowDown, MTermParityKeyArrowRight:
		return mtermParityArrowSeq(mtermParityArrowFinal(item.Kind), mod, appCursor)
	case MTermParityKeySymbol:
		if item.Symbol == "" {
			return nil
		}
		r := []rune(item.Symbol)[0]
		return ApplyModifiers(r, ctrl, alt)
	default:
		return nil
	}
}

// mtermParityConsumeTypedInput decides bytes for soft/hardware keyboard input that
// arrives via handleWebInput while sticky modifiers (ctrl, alt, super) are active.
// Pure function: caller passes ConsumeForNextKey's returned flags.
func mtermParityConsumeTypedInput(raw []byte, ctrl, alt, super bool) []byte {
	if len(raw) == 0 || (!ctrl && !alt && !super) {
		return raw
	}
	if raw[0] == 0x1b {
		return raw
	}
	if raw[0] < 0x20 || raw[0] == 0x7f {
		return raw
	}
	runes := []rune(string(raw))
	if len(runes) != 1 {
		return raw
	}
	return ApplyModifiers(runes[0], ctrl, alt)
}

func mtermParityProcessWebInput(m *MTermParityStickyMachine, raw []byte) (out []byte, next MTermParityStickyState) {
	if len(raw) == 0 {
		return nil, m.Snapshot()
	}
	ctrl, alt, super, next := m.ConsumeForNextKey()
	return mtermParityConsumeTypedInput(raw, ctrl, alt, super), next
}

type mtermParityAppCursorScanner struct {
	state    uint8
	enabled  bool
	params   [64]byte
	n        int
	over     bool
	intermed bool
}

func (s *mtermParityAppCursorScanner) Enabled() bool { return s.enabled }

func (s *mtermParityAppCursorScanner) resetCSI() {
	s.state = pasteScanCSI
	s.n = 0
	s.over = false
	s.intermed = false
}

func (s *mtermParityAppCursorScanner) finishCSI(final byte) {
	if s.over || s.intermed || s.n < 2 || s.params[0] != '?' || (final != 'h' && final != 'l') {
		return
	}
	for _, part := range strings.Split(string(s.params[1:s.n]), ";") {
		if part == "1" {
			s.enabled = (final == 'h')
		}
	}
}

func (s *mtermParityAppCursorScanner) Feed(p []byte) {
	for _, b := range p {
		switch s.state {
		case pasteScanGround:
			if b == 0x1b {
				s.state = pasteScanEsc
			} else if b == 0x9b {
				s.resetCSI()
			}
		case pasteScanEsc:
			switch {
			case b == '[':
				s.resetCSI()
			case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
				s.state = pasteScanStr
			case b == 0x1b:
			default:
				s.state = pasteScanGround
			}
		case pasteScanStr:
			switch b {
			case 0x07:
				s.state = pasteScanGround
			case 0x1b:
				s.state = pasteScanEsc
			case 0x18, 0x1a:
				s.state = pasteScanGround
			}
		case pasteScanCSI:
			switch {
			case b == 0x18 || b == 0x1a:
				s.state = pasteScanGround
			case b == 0x1b:
				s.state = pasteScanEsc
			case b >= 0x30 && b <= 0x3f:
				if s.n < len(s.params) {
					s.params[s.n] = b
					s.n++
				} else {
					s.over = true
				}
			case b >= 0x20 && b <= 0x2f:
				s.intermed = true
			case b >= 0x40 && b <= 0x7e:
				s.finishCSI(b)
				s.state = pasteScanGround
			}
		}
	}
}

type MTermParityKeyBarOptions struct {
	Sticky       *MTermParityStickyMachine
	StickySignal *ui.Signal[MTermParityStickyState]
	Now          func() time.Time
	AppCursor    func() bool
	Disabled     func() bool
	Locale       func() i18n.Locale
	OnSend       func([]byte)
	OnPaste      func()
}

var mtermParityScrollRowStyle = s.Of(
	s.Width(0), s.Grow(1), s.MinWidth(0), s.Shrink(0),
	s.Height(mtermParityBarHeight),
	s.Align(s.Center), s.Justify(s.Start),
	s.Gap(mtermParityChipGap), s.PaddingX(mtermParityBarPadX),
	s.Overflow(s.ScrollX),
)

var mtermParityChipBaseStyle = s.Of(
	s.Width(mtermParityChipSize), s.Height(mtermParityChipSize),
	s.MinWidth(mtermParityChipSize), s.Grow(0), s.Shrink(0),
	s.Radius(mtermParityChipSize/2),
	s.HitSlopX(4), s.HitSlopY(4),
	s.PaddingX(0), s.PaddingY(0),
	s.Align(s.Center), s.Justify(s.Center),
	s.Cursor(s.CursorPointer),
)

func mtermParityLabelKey(item MTermParityBarItem) i18n.Key {
	switch item.Kind {
	case MTermParityKeyEsc:
		return mtermParityKeyEscape
	case MTermParityKeyTab:
		return mtermParityKeyTab
	case MTermParityKeyCtrl:
		return mtermParityKeyControl
	case MTermParityKeyAlt:
		return mtermParityKeyOption
	case MTermParityKeyCommand:
		return mtermParityKeyCommand
	case MTermParityKeyArrowLeft:
		return mtermParityKeyArrowLeft
	case MTermParityKeyArrowUp:
		return mtermParityKeyArrowUp
	case MTermParityKeyArrowDown:
		return mtermParityKeyArrowDown
	case MTermParityKeyArrowRight:
		return mtermParityKeyArrowRight
	case MTermParityKeyPaste:
		return i18n.KeyTerminalPasteAction
	default:
		return i18n.Key("")
	}
}

func mtermParityChipLabel(item MTermParityBarItem, loc i18n.Locale) string {
	if item.Kind == MTermParityKeySymbol {
		return item.Symbol
	}
	return trLoc(nil, loc, mtermParityLabelKey(item))
}

func mtermParityStageOf(st MTermParityStickyState, kind MTermParityItemKind) MTermParityActivation {
	switch kind {
	case MTermParityKeyCtrl:
		return st.Ctrl
	case MTermParityKeyAlt:
		return st.Alt
	default:
		return st.Command
	}
}

// MTermParityKeyBar renders Ghostty's 20-item mobile accessory key bar in a
// single horizontally scrollable row of 36pt circular chips inside a 52pt bar.
func MTermParityKeyBar(opts MTermParityKeyBarOptions) ui.Element {
	if opts.Sticky == nil {
		opts.Sticky = MTermParityNewStickyMachine()
	}
	sig := opts.StickySignal
	if sig == nil {
		sig = ui.NewSignal(opts.Sticky.Snapshot())
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	localeFn := opts.Locale
	if localeFn == nil {
		localeFn = i18n.CurrentLocale
	}
	appCursorFn := opts.AppCursor
	if appCursorFn == nil {
		appCursorFn = func() bool { return false }
	}
	disabledFn := opts.Disabled
	if disabledFn == nil {
		disabledFn = func() bool { return false }
	}
	loc := localeFn()

	return ui.Row().Style(
		s.Width(s.Fill), s.Height(mtermParityBarHeight), s.Shrink(0),
		s.Background(s.Palette.Surface),
		s.BorderWidth(0.5, 0, 0, 0), s.BorderColor(s.Palette.Border),
	).Children(func() {
		ui.Row().Scrollbars(false).Style(mtermParityScrollRowStyle).Children(func() {
			items := MTermParityDefaultItems()
			for i := range items {
				item := items[i]
				if item.Kind == MTermParityKeyDivider {
					ui.Box().Style(
						s.Width(mtermParityDividerSize), s.Height(mtermParityDividerSize),
						s.Shrink(0), s.Radius(3),
						s.Background(s.Palette.TextMuted), s.Opacity(0.28),
					)
					continue
				}
				label := mtermParityChipLabel(item, loc)
				isMod := item.Kind == MTermParityKeyCtrl || item.Kind == MTermParityKeyAlt || item.Kind == MTermParityKeyCommand
				modSlot := -1
				switch item.Kind {
				case MTermParityKeyCtrl:
					modSlot = MTermParityModCtrl
				case MTermParityKeyAlt:
					modSlot = MTermParityModAlt
				case MTermParityKeyCommand:
					modSlot = MTermParityModCommand
				}

				btn := ui.ButtonBase().Label(label).Tooltip(label)
				if isMod {
					stageFn := func() MTermParityActivation {
						return mtermParityStageOf(sig.Get(), item.Kind)
					}
					btn = btn.Style(
						mtermParityChipBaseStyle,
						s.Background(func() s.Color {
							if stageFn() != MTermParityInactive {
								return theme.CAccentSolid
							}
							return theme.CSurfaceSunken
						}),
						s.BorderWidth(func() float32 {
							if stageFn() == MTermParityLocked {
								return 2
							}
							return 0.5
						}),
						s.BorderColor(func() s.Color {
							if stageFn() != MTermParityInactive {
								return theme.CAccentSolid
							}
							return s.Palette.Border
						}),
						s.TextColor(func() s.Color {
							if stageFn() != MTermParityInactive {
								return theme.COnAccent
							}
							return s.Palette.Text
						}),
					)
				} else {
					btn = btn.Style(
						mtermParityChipBaseStyle,
						s.Background(theme.CSurfaceSunken),
						s.BorderWidth(0.5),
						s.BorderColor(s.Palette.Border),
						s.TextColor(s.Palette.Text),
					)
				}

				btn.OnClick(func() {
					if disabledFn() {
						return
					}
					if isMod {
						st := opts.Sticky.Toggle(modSlot, nowFn())
						sig.Set(st)
						return
					}
					if item.Kind == MTermParityKeyPaste {
						_, _, _, next := opts.Sticky.ConsumeForNextKey()
						sig.Set(next)
						if opts.OnPaste != nil {
							opts.OnPaste()
						}
						return
					}
					ctrl, alt, super, next := opts.Sticky.ConsumeForNextKey()
					sig.Set(next)
					seq := MTermParityEncodeBarKey(item, ctrl, alt, super, appCursorFn())
					if len(seq) > 0 && opts.OnSend != nil {
						opts.OnSend(seq)
					}
				}).Children(func() {
					switch item.Kind {
					case MTermParityKeyArrowLeft:
						theme.Icon(theme.IconArrowLeft, 18, s.Color{})
					case MTermParityKeyArrowUp:
						theme.Icon(theme.IconArrowUp, 18, s.Color{})
					case MTermParityKeyArrowDown:
						theme.Icon(theme.IconArrowDown, 18, s.Color{})
					case MTermParityKeyArrowRight:
						theme.Icon(theme.IconArrowRight, 18, s.Color{})
					case MTermParityKeyPaste:
						theme.Icon(theme.IconClipboardCopy, 18, s.Color{})
					case MTermParityKeyEsc:
						ui.Text("⎋").Style(theme.MonoStyle, s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					case MTermParityKeyTab:
						ui.Text("⇥").Style(theme.MonoStyle, s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					case MTermParityKeyCtrl:
						ui.Text("⌃").Style(theme.MonoStyle, s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					case MTermParityKeyAlt:
						ui.Text("⌥").Style(theme.MonoStyle, s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					case MTermParityKeyCommand:
						ui.Text("⌘").Style(theme.MonoStyle, s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true))
					default:
						ui.Text(item.Symbol).Style(theme.MonoStyle, s.FontSize(13), s.FontWeight(s.Semibold), s.SingleLine(true))
					}
				})
			}
		})
	})
}
