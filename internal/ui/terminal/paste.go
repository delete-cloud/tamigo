package terminal

import (
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/egoist/mygo/ui"
)

func riskyPaste(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

func isRiskyPaste(text string) bool {
	return strings.IndexFunc(text, riskyPaste) >= 0
}

// Bound only the preview, never the risk check or the confirmed paste.
// Make otherwise invisible controls visible, including a trailing newline.
func pastePreview(text string) (string, bool) {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == 4000 {
			return b.String(), true
		}
		n++
		switch {
		case r == '\n':
			b.WriteString("↵\n")
		case riskyPaste(r) || unicode.Is(unicode.Cf, r):
			quoted := strconv.QuoteRuneToASCII(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), false
}

// normalizePasteNewlines canonicalizes CRLF and lone CR line breaks to LF.
func normalizePasteNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// encodePastePayload encodes text for a PTY without a host terminal emulator.
// Bracketed mode (DEC 2004) wraps in CSI 200~/201~ and strips ESC bytes so pasted
// text can never close the bracketed-paste envelope early; unbracketed mode
// turns line feeds into carriage returns like Enter.
func encodePastePayload(text string, bracketed bool) []byte {
	norm := normalizePasteNewlines(text)
	if norm == "" {
		return nil
	}
	if bracketed {
		norm = strings.ReplaceAll(norm, "\x1b", "")
		return []byte("\x1b[200~" + norm + "\x1b[201~")
	}
	return []byte(strings.ReplaceAll(norm, "\n", "\r"))
}

// encodeSnippetInput follows Tamio's snippet send/insert encoding:
// trim surrounding whitespace, CRLF/LF -> CR, and append CR when running.
func encodeSnippetInput(code string, run bool) []byte {
	trimmed := strings.TrimSpace(code)
	trimmed = strings.ReplaceAll(trimmed, "\r\n", "\r")
	trimmed = strings.ReplaceAll(trimmed, "\n", "\r")
	if trimmed == "" {
		return nil
	}
	if run {
		trimmed += "\r"
	}
	return []byte(trimmed)
}

const (
	pasteScanGround = iota
	pasteScanEsc
	pasteScanCSI
	pasteScanStr
)

// bracketedModeScanner tracks DEC private mode 2004 (bracketed paste) from a
// byte stream of PTY output. Feed is safe across arbitrary chunk boundaries and
// skips OSC/DCS/APC string payloads. Not safe for concurrent use.
type bracketedModeScanner struct {
	state    uint8
	enabled  bool
	params   [64]byte
	n        int
	over     bool
	intermed bool
}

func (s *bracketedModeScanner) Enabled() bool { return s.enabled }

func (s *bracketedModeScanner) Feed(p []byte) {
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
				// stay in ESC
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

func (s *bracketedModeScanner) resetCSI() {
	s.state = pasteScanCSI
	s.n = 0
	s.over = false
	s.intermed = false
}

func (s *bracketedModeScanner) finishCSI(final byte) {
	if s.over || s.intermed || s.n < 2 || s.params[0] != '?' || (final != 'h' && final != 'l') {
		return
	}
	body := s.params[1:s.n]
	for len(body) > 0 {
		part := body
		if i := indexByte(part, ';'); i >= 0 {
			part, body = body[:i], body[i+1:]
		} else {
			body = nil
		}
		if string(part) == "2004" {
			s.enabled = final == 'h'
		}
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// PasteController is the single paste-encoding and confirmation pipeline for
// renderers without MyGo's Ghostty paste wrapper (mobile WebView, key bars).
// Clean single-line text is delivered immediately; text with line breaks or
// control characters is held in Pending for a compact confirmation dialog.
type PasteController struct {
	Pending *ui.Signal[string]
	// Err holds metadata-only paste failure feedback; never paste content.
	Err *ui.Signal[string]

	bracketed     atomic.Bool
	protectionOff atomic.Bool
	closed        atomic.Bool
	sending       atomic.Bool
	cancelGen     atomic.Uint64
	busySeq       atomic.Uint64
	writeFailed   bool // UI thread only, cleared by explicit dismissal or cleanup
	post          func(func())
	deliver       func([]byte) error
	locale        func() i18n.Locale
}

func newPasteController(deliver func([]byte) error, post func(func()), locale func() i18n.Locale) *PasteController {
	pc := &PasteController{
		Pending: ui.NewSignal(""),
		Err:     ui.NewSignal(""),
		deliver: deliver,
		post:    post,
		locale:  locale,
	}
	return pc
}

func (pc *PasteController) postUI(fn func()) {
	if pc.post != nil {
		pc.post(fn)
		return
	}
	fn()
}

func (pc *PasteController) setErr(msg string) {
	if pc.Err != nil {
		pc.Err.Set(msg)
	}
}

func (pc *PasteController) dismissError() {
	pc.writeFailed = false
	pc.setErr("")
}

func (pc *PasteController) SetBracketed(on bool) { pc.bracketed.Store(on) }
func (pc *PasteController) Bracketed() bool      { return pc.bracketed.Load() }

func (pc *PasteController) SetProtectionDisabled(off bool) { pc.protectionOff.Store(off) }
func (pc *PasteController) ProtectionEnabled() bool        { return !pc.protectionOff.Load() }

func (pc *PasteController) tr(key i18n.Key) string {
	if pc.locale != nil {
		return trLoc(nil, pc.locale(), key)
	}
	return trLoc(nil, i18n.CurrentLocale(), key)
}

// PasteText normalizes newlines, checks paste protection, and either delivers
// immediately or queues a confirmation dialog on the UI thread.
func (pc *PasteController) PasteText(text string) error {
	if pc.closed.Load() || text == "" {
		return nil
	}
	if pc.ProtectionEnabled() && isRiskyPaste(text) {
		gen := pc.cancelGen.Load()
		pc.postUI(func() {
			if pc.closed.Load() || pc.cancelGen.Load() != gen || pc.Pending.Peek() != "" {
				return
			}
			pc.Pending.Set(text)
		})
		return nil
	}
	return pc.sendNow(text)
}

var errPasteBusy = errors.New("terminal: paste delivery already in progress")

func (pc *PasteController) sendNow(text string) error {
	payload := encodePastePayload(text, pc.bracketed.Load())
	if len(payload) == 0 || pc.closed.Load() || pc.deliver == nil {
		return nil
	}
	busySeq := pc.busySeq.Load()
	if !pc.sending.CompareAndSwap(false, true) {
		pc.reportBusy()
		return errPasteBusy
	}
	return pc.deliverPayload(payload, busySeq)
}

func (pc *PasteController) reportBusy() {
	seq := pc.busySeq.Add(1)
	gen := pc.cancelGen.Load()
	pc.postUI(func() {
		// Busy is transient: never overwrite a failure warning (queued or shown)
		// that tells the user a write may have partially reached the PTY.
		if pc.closed.Load() || pc.cancelGen.Load() != gen || pc.writeFailed || pc.busySeq.Load() != seq {
			return
		}
		pc.setErr(pc.tr(mtermParityKeyPasteBusy))
	})
}

// deliverPayload requires the sending slot to be held by the caller and releases it.
func (pc *PasteController) deliverPayload(payload []byte, busySeq uint64) error {
	defer pc.sending.Store(false)
	// Capture the lifecycle generation before entering delivery so a completion
	// arriving after Cancel, unmount cleanup or Close cannot write to Err.
	gen := pc.cancelGen.Load()
	if err := pc.deliver(payload); err != nil {
		// Never auto-retry a failed write: part of the payload may already be written.
		pc.postUI(func() {
			if pc.closed.Load() || pc.cancelGen.Load() != gen {
				return
			}
			pc.writeFailed = true
			pc.setErr(pc.tr(mtermParityKeyPasteFailed))
		})
		return err
	}
	pc.postUI(func() {
		// Success can clear busy feedback from before this attempt, never a
		// rejection during it or a warning about a different, partial write.
		if pc.closed.Load() || pc.cancelGen.Load() != gen || pc.writeFailed {
			return
		}
		if pc.busySeq.CompareAndSwap(busySeq, busySeq+1) {
			pc.setErr("")
		}
	})
	return nil
}

func (pc *PasteController) ConfirmPaste() error {
	text := pc.Pending.Peek()
	if text == "" || pc.closed.Load() {
		return nil
	}
	payload := encodePastePayload(text, pc.bracketed.Load())
	if len(payload) == 0 || pc.deliver == nil {
		pc.Pending.Set("")
		return nil
	}
	busySeq := pc.busySeq.Load()
	if !pc.sending.CompareAndSwap(false, true) {
		// Reserve the writer before clearing Pending: when a bridge write is still
		// in flight, keep the dialog open and explain why nothing was sent yet.
		// Never block the UI thread waiting on that write.
		pc.reportBusy()
		return errPasteBusy
	}
	pc.Pending.Set("")
	return pc.deliverPayload(payload, busySeq)
}

func (pc *PasteController) CancelPaste() {
	// Bump generation so already-posted confirmations from an unmounted view
	// cannot re-open Pending after cleanup.
	pc.cancelGen.Add(1)
	pc.Pending.Set("")
	pc.dismissError()
}

func (pc *PasteController) Close() {
	pc.closed.Store(true)
	pc.cancelGen.Add(1)
	pc.postUI(func() {
		pc.Pending.Set("")
		pc.dismissError()
	})
}

// Render mounts the compact confirmation modal for Pending.
func (pc *PasteController) Render() {
	mtermParityRenderPasteDialog(pc)
}
