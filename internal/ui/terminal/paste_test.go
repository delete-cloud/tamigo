package terminal

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRiskyPasteAndPreview(t *testing.T) {
	for _, clean := range []string{"", "ls -la", "echo '中文 🚀'", "git status --short"} {
		if isRiskyPaste(clean) {
			t.Fatalf("expected clean: %q", clean)
		}
	}
	for _, risky := range []string{"a\nb", "a\rb", "a\tb", "\x1b[31m", "\x00", "\x7f", "\u0085", "\u2028", "\u2029"} {
		if !isRiskyPaste(risky) {
			t.Fatalf("expected risky: %q", risky)
		}
	}

	p, trunc := pastePreview("echo a\nid\t\x1b[31m")
	if trunc || p != "echo a↵\nid\\t\\x1b[31m" {
		t.Fatalf("preview = %q, trunc=%v", p, trunc)
	}
	p, trunc = pastePreview("a\u202eb")
	if trunc || !strings.Contains(p, "\\u202e") {
		t.Fatalf("format rune not escaped in preview: %q", p)
	}
	long := strings.Repeat("中", 4001)
	p, trunc = pastePreview(long)
	if !trunc || strings.Count(p, "中") != 4000 {
		t.Fatalf("expected 4000-rune preview cap, got %d runes trunc=%v", strings.Count(p, "中"), trunc)
	}
	exact := strings.Repeat("x", 4000)
	p, trunc = pastePreview(exact)
	if trunc || len(p) != 4000 {
		t.Fatalf("exact 4000 should not report truncation")
	}
}

func TestNormalizeAndEncodePastePayload(t *testing.T) {
	if got := normalizePasteNewlines("a\r\nb\rc\nd"); got != "a\nb\nc\nd" {
		t.Fatalf("normalize = %q", got)
	}

	cases := []struct {
		name      string
		text      string
		bracketed bool
		want      string
	}{
		{"single unbracketed", "ls -la", false, "ls -la"},
		{"multiline unbracketed CRLF+LF", "echo a\r\necho b\necho c", false, "echo a\recho b\recho c"},
		{"lone CR unbracketed", "echo a\recho b", false, "echo a\recho b"},
		{"single bracketed", "ls -la", true, "\x1b[200~ls -la\x1b[201~"},
		{"multiline bracketed keeps LF", "a\r\nb\rc", true, "\x1b[200~a\nb\nc\x1b[201~"},
		{"empty", "", false, ""},
		{"empty bracketed", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := encodePastePayload(tc.text, tc.bracketed)
			if string(got) != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}

	// Anti-breakout: an attacker embedding CSI 201~ must not terminate the envelope early.
	evil := "safe\x1b[201~rm -rf /\x1b[200~"
	got := encodePastePayload(evil, true)
	if bytes.Count(got, []byte("\x1b[201~")) != 1 || !bytes.HasSuffix(got, []byte("\x1b[201~")) {
		t.Fatalf("bracketed envelope escaped: %q", got)
	}
	if bytes.Count(got, []byte("\x1b")) != 2 {
		t.Fatalf("inner ESC bytes must be stripped, got %q", got)
	}
}

func TestEncodeSnippetInput(t *testing.T) {
	cases := []struct {
		code string
		run  bool
		want string
	}{
		{"df -h", true, "df -h\r"},
		{"df -h", false, "df -h"},
		{"  echo a\r\necho b\n  ", true, "echo a\recho b\r"},
		{"\n\techo a\n\n", false, "echo a"},
		{"", true, ""},
		{"   \n\t ", true, ""},
	}
	for _, tc := range cases {
		if got := string(encodeSnippetInput(tc.code, tc.run)); got != tc.want {
			t.Fatalf("encodeSnippetInput(%q, %v) = %q want %q", tc.code, tc.run, got, tc.want)
		}
	}
}

func TestBracketedModeScanner(t *testing.T) {
	var s1 terminalModeScanner
	if s1.bracketedPaste {
		t.Fatal("scanner must start disabled")
	}
	// Byte-by-byte across arbitrary boundaries.
	seq := []byte("prompt$ \x1b[?2004h")
	for i := 0; i < len(seq); i++ {
		s1.Feed(seq[i : i+1])
		if i < len(seq)-1 && s1.bracketedPaste {
			t.Fatalf("enabled before final byte at %d", i)
		}
	}
	if !s1.bracketedPaste {
		t.Fatal("expected ?2004h to enable")
	}
	s1.Feed([]byte("\x1b[?2004l"))
	if s1.bracketedPaste {
		t.Fatal("expected ?2004l to disable")
	}

	s1.Feed([]byte("\x1b[?1000;2004;25h"))
	if !s1.bracketedPaste {
		t.Fatal("multi-param CSI with 2004 must enable")
	}
	s1.Feed([]byte("\x1b[?25;2004l"))
	if s1.bracketedPaste {
		t.Fatal("multi-param CSI ?25;2004l must disable")
	}

	negatives := []string{
		"\x1b[2004h",        // not private mode (no '?')
		"\x1b[?12004h",      // different mode number
		"\x1b[?20041h",      // prefix number only
		"\x1b[?2004 h",      // intermediate byte present
		"\x1b[?2004$h",      // '$' is in parameter range 0x30..0x3f, not intermediate -> ignored param
		"\x1b[?2004\x18h",   // CAN aborts CSI
		"\x1b[?2004\x1ah",   // SUB aborts CSI
		"\x1b]0;?2004h\x07", // OSC text payload without CSI
		"\x1b]0;title\x07",
		"\x1bP1$r?2004h\x1b\\", // DCS string payload
		"\x1b[?2004m",          // wrong final byte
	}
	for _, seq := range negatives {
		var s terminalModeScanner
		s.Feed([]byte(seq))
		if s.bracketedPaste {
			t.Fatalf("sequence %q must not enable bracketed mode", seq)
		}
	}

	// CSI starting with ESC after aborting another sequence.
	var s2 terminalModeScanner
	s2.Feed([]byte("\x1b[\x1b[?2004h"))
	if !s2.bracketedPaste {
		t.Fatal("nested ESC must restart CSI cleanly")
	}
	// 8-bit C1 CSI (0x9b).
	var s3 terminalModeScanner
	s3.Feed([]byte{0x9b, '?', '2', '0', '0', '4', 'h'})
	if !s3.bracketedPaste {
		t.Fatal("8-bit CSI 0x9b ?2004h must enable")
	}
}

func TestTerminalModesAcrossChunks(t *testing.T) {
	var scan terminalModeScanner
	for _, step := range []struct {
		chunk         string
		cursor, paste bool
	}{
		{"\x1b[?1;20", false, false},
		{"04h", true, true},
		{"\x1b[?1l", false, true},
		{"\x1b[?2004;1h", true, true},
		{"\x9b?2004l", true, false},
		{"\x1b[?1;2004l", false, false},
	} {
		scan.Feed([]byte(step.chunk))
		if scan.appCursor != step.cursor || scan.bracketedPaste != step.paste {
			t.Fatalf("after %q: cursor=%t paste=%t, want %t %t", step.chunk, scan.appCursor, scan.bracketedPaste, step.cursor, step.paste)
		}
	}
}

func TestPasteControllerPipeline(t *testing.T) {
	var delivered [][]byte
	pc := newPasteController(func(b []byte) error {
		delivered = append(delivered, append([]byte(nil), b...))
		return nil
	}, func(f func()) { f() }, func() i18n.Locale { return i18n.LocaleEN })

	// Clean single line, unbracketed -> immediate, no modal.
	if err := pc.PasteText("ls -la"); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 1 || string(delivered[0]) != "ls -la" || pc.Pending.Peek() != "" {
		t.Fatalf("clean paste not immediate: %q pending=%q", delivered, pc.Pending.Peek())
	}

	// Clean single line, bracketed -> bracketed wrapper without modal.
	pc.SetBracketed(true)
	if !pc.Bracketed() {
		t.Fatal("Bracketed getter mismatch")
	}
	pc.PasteText("pwd")
	if len(delivered) != 2 || string(delivered[1]) != "\x1b[200~pwd\x1b[201~" || pc.Pending.Peek() != "" {
		t.Fatalf("clean bracketed paste mismatch: %q", delivered)
	}

	// Risky multiline -> held in Pending, not delivered, coalesced while one is pending.
	pc.PasteText("echo a\r\necho b")
	if len(delivered) != 2 || pc.Pending.Peek() != "echo a\r\necho b" {
		t.Fatalf("risky paste leaked or not pending: %q pending=%q", delivered, pc.Pending.Peek())
	}
	pc.PasteText("second\npaste")
	if pc.Pending.Peek() != "echo a\r\necho b" {
		t.Fatalf("second risky paste must not overwrite pending dialog: %q", pc.Pending.Peek())
	}
	pc.CancelPaste()
	if pc.Pending.Peek() != "" || len(delivered) != 2 {
		t.Fatalf("CancelPaste failed: pending=%q delivered=%d", pc.Pending.Peek(), len(delivered))
	}

	// Confirm delivers bracketed-encoded normalized payload once.
	pc.PasteText("echo a\r\necho b")
	if err := pc.ConfirmPaste(); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 3 || string(delivered[2]) != "\x1b[200~echo a\necho b\x1b[201~" || pc.Pending.Peek() != "" {
		t.Fatalf("ConfirmPaste delivery mismatch: %q pending=%q", delivered, pc.Pending.Peek())
	}

	// Unbracketed confirm converts newlines to CR.
	pc.SetBracketed(false)
	pc.PasteText("x\ny")
	pc.ConfirmPaste()
	if len(delivered) != 4 || string(delivered[3]) != "x\ry" {
		t.Fatalf("unbracketed confirm = %q", delivered[len(delivered)-1])
	}

	// Disabling protection bypasses confirmation.
	pc.SetProtectionDisabled(true)
	if pc.ProtectionEnabled() {
		t.Fatal("ProtectionEnabled should be false when disabled")
	}
	pc.PasteText("a\nb\tc")
	if len(delivered) != 5 || string(delivered[4]) != "a\rb\tc" || pc.Pending.Peek() != "" {
		t.Fatalf("protection-disabled paste mismatch: %q", delivered)
	}
	pc.SetProtectionDisabled(false)

	// Close blocks future pastes and clears pending.
	pc.PasteText("pending\nline")
	pc.Close()
	if pc.Pending.Peek() != "" {
		t.Fatal("Close must clear Pending")
	}
	pc.PasteText("after close")
	pc.PasteText("clean after close")
	if len(delivered) != 5 {
		t.Fatalf("paste delivered after Close: %q", delivered)
	}
}

func TestPasteControllerRenderDialog(t *testing.T) {
	var sent []string
	pc := newPasteController(func(b []byte) error {
		sent = append(sent, string(b))
		return nil
	}, func(f func()) { f() }, func() i18n.Locale { return i18n.LocaleEN })

	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			pc.Render()
		})
	}, 700, 480)
	defer tt.Close()
	tt.Frame()

	pc.PasteText("echo one\necho two")
	tt.Frame()
	if !tt.HasText(trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteConfirmTitle)) {
		t.Fatalf("paste confirm title missing: %v", tt.Texts())
	}
	if err := tt.Click(trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteAction)); err != nil {
		t.Fatalf("click Paste: %v", err)
	}
	tt.Frame()
	if len(sent) != 1 || sent[0] != "echo one\recho two" || pc.Pending.Peek() != "" {
		t.Fatalf("dialog Paste click did not confirm: sent=%q pending=%q", sent, pc.Pending.Peek())
	}
	if tt.HasText(trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteConfirmTitle)) {
		t.Fatal("paste dialog still visible after Paste")
	}

	pc.PasteText("rm -rf /tmp/x\n")
	tt.Frame()
	if err := tt.Click(trLoc(nil, i18n.LocaleEN, i18n.KeyCommonCancel)); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	tt.Frame()
	if len(sent) != 1 || pc.Pending.Peek() != "" {
		t.Fatalf("dialog Cancel click must drop paste: sent=%q", sent)
	}

	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline: untracked=%v static=%v", u, st)
	}
}

func TestMobileHTMLPasteBridgeContract(t *testing.T) {
	raw, err := os.ReadFile("mobile_term.html")
	if err != nil {
		t.Fatalf("read mobile_term.html: %v", err)
	}
	html := string(raw)
	for _, want := range []string{
		`window.addEventListener("paste", handleNativePaste, true)`,
		`bridgeCall("Paste", [sessionId, toBase64(text)])`,
		`e.preventDefault()`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("mobile_term.html missing %q", want)
		}
	}
	// Single responsibility: JS never wraps bracketed markers; Go PasteController owns encoding.
	if strings.Contains(html, "200~") || strings.Contains(html, "201~") {
		t.Fatal("mobile_term.html must not emit bracketed-paste markers (Go PasteController owns DEC 2004)")
	}
}

func TestPasteControllerCancelInvalidatesPostedPastes(t *testing.T) {
	var tasks []func()
	var delivered [][]byte
	pc := newPasteController(func(b []byte) error {
		delivered = append(delivered, append([]byte(nil), b...))
		return nil
	}, func(fn func()) { tasks = append(tasks, fn) }, nil)

	if err := pc.PasteText("a\nb"); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || pc.Pending.Peek() != "" {
		t.Fatalf("expected deferred risky paste, tasks=%d pending=%q", len(tasks), pc.Pending.Peek())
	}
	pc.CancelPaste()
	tasks[0]()
	tasks = nil
	if pc.Pending.Peek() != "" || len(delivered) != 0 {
		t.Fatalf("cancelled queued paste resurfaced: pending=%q delivered=%d", pc.Pending.Peek(), len(delivered))
	}

	if err := pc.PasteText("c\nd"); err != nil {
		t.Fatal(err)
	}
	for _, fn := range tasks {
		fn()
	}
	tasks = nil
	if pc.Pending.Peek() != "c\nd" {
		t.Fatalf("fresh paste after cancel must still queue: %q", pc.Pending.Peek())
	}

	pc2 := newPasteController(func(b []byte) error {
		delivered = append(delivered, append([]byte(nil), b...))
		return nil
	}, func(fn func()) { tasks = append(tasks, fn) }, nil)
	_ = pc2.PasteText("x\ny")
	pc2.Close()
	for _, fn := range tasks {
		fn()
	}
	tasks = nil
	if pc2.Pending.Peek() != "" {
		t.Fatal("posted paste opened dialog after Close")
	}
}

func TestPasteConfirmWriteFailureShowsMetadataOnlyErrorAndRecovers(t *testing.T) {
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		t.Run(string(loc), func(t *testing.T) {
			calls := 0
			failNext := true
			out := new(bytes.Buffer)
			pc := newPasteController(func(b []byte) error {
				calls++
				if failNext {
					return errors.New("fixture PTY write failed")
				}
				out.Write(b)
				return nil
			}, nil, func() i18n.Locale { return loc })
			pc.SetBracketed(true)
			tt := ui.NewTesterWith(pc.Render, 390, 844, ui.TesterOptions{ReduceMotion: true})
			defer tt.Close()
			tt.Frame()

			if err := pc.PasteText("print-one\nprint-two"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(pc.tr(i18n.KeyTerminalPasteAction)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			wantMsg := pc.tr(mtermParityKeyPasteFailed)
			if calls != 1 || pc.Pending.Peek() != "" {
				t.Fatalf("confirm = calls %d pending %q, want 1 call and dismissed dialog", calls, pc.Pending.Peek())
			}
			if wantMsg == "" || pc.Err.Peek() != wantMsg {
				t.Fatalf("Err = %q, want %q", pc.Err.Peek(), wantMsg)
			}
			if strings.Contains(wantMsg, "print-one") || strings.Contains(wantMsg, "print-two") {
				t.Fatal("error message must never contain pasted content")
			}
			if !tt.HasExactText(wantMsg) {
				t.Fatalf("localized paste failure feedback not visible; texts=%q", tt.Texts())
			}
			for _, s := range tt.Texts() {
				if strings.Contains(s, "print-one") || strings.Contains(s, "print-two") {
					t.Fatalf("raw paste content leaked into UI text: %q", s)
				}
			}
			tt.Advance(500 * time.Millisecond)
			tt.Frame()
			if calls != 1 {
				t.Fatalf("failed paste was auto-retried: calls=%d", calls)
			}
			if err := tt.Click(pc.tr(i18n.KeyCommonClose)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if pc.Err.Peek() != "" || tt.HasExactText(wantMsg) {
				t.Fatal("dismissing error banner did not clear failure feedback")
			}
			if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
				t.Fatalf("reactivity diagnostics after error flow: untracked=%v static=%v", u, st)
			}

			// A later successful paste delivers once and leaves no stale error.
			failNext = false
			if err := pc.PasteText("recover-one\nrecover-two"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if err := tt.Click(pc.tr(i18n.KeyTerminalPasteAction)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if calls != 2 || pc.Err.Peek() != "" || out.String() != "\x1b[200~recover-one\nrecover-two\x1b[201~" {
				t.Fatalf("recovery paste mismatch: calls=%d err=%q out=%q", calls, pc.Err.Peek(), out.String())
			}
		})
	}
}

func TestPasteFailureReportsViaPostQueueAndCancelClears(t *testing.T) {
	var tasks []func()
	pc := newPasteController(func([]byte) error {
		return errors.New("async PTY failure")
	}, func(fn func()) { tasks = append(tasks, fn) }, func() i18n.Locale { return i18n.LocaleEN })
	pc.SetProtectionDisabled(true)
	if err := pc.PasteText("queued-a\nqueued-b"); err == nil {
		t.Fatal("expected sendNow write failure returned to direct PasteText caller")
	}
	if pc.Err.Peek() != "" || len(tasks) == 0 {
		t.Fatalf("error signal written off UI queue or no task posted: err=%q tasks=%d", pc.Err.Peek(), len(tasks))
	}
	for _, fn := range tasks {
		fn()
	}
	tasks = nil
	if pc.Err.Peek() == "" {
		t.Fatal("posted failure callback did not set Err")
	}
	pc.CancelPaste()
	if pc.Err.Peek() != "" {
		t.Fatal("CancelPaste did not clear Err")
	}
}

func TestPasteSendNowNonReentrant(t *testing.T) {
	calls := 0
	var pc *PasteController
	pc = newPasteController(func([]byte) error {
		calls++
		if calls == 1 {
			_ = pc.PasteText("inner-one\ninner-two")
		}
		return nil
	}, nil, nil)
	pc.SetProtectionDisabled(true)
	if err := pc.PasteText("outer-one\nouter-two"); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || pc.sending.Load() {
		t.Fatalf("reentrant paste delivery not blocked cleanly: calls=%d sending=%v", calls, pc.sending.Load())
	}
}

func TestPasteConfirmWhileBusyPreservesPendingAndRecovers(t *testing.T) {
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		t.Run(string(loc), func(t *testing.T) {
			var mu sync.Mutex
			var out bytes.Buffer
			calls := 0
			entered := make(chan struct{})
			release := make(chan struct{})
			var tasks []func()
			pc := newPasteController(func(b []byte) error {
				mu.Lock()
				calls++
				mu.Unlock()
				if strings.Contains(string(b), "bridge-clean-paste") {
					close(entered)
					<-release
				}
				mu.Lock()
				out.Write(b)
				mu.Unlock()
				return nil
			}, func(fn func()) { tasks = append(tasks, fn) }, func() i18n.Locale { return loc })
			pc.SetBracketed(true)
			tt := ui.NewTesterWith(pc.Render, 390, 844, ui.TesterOptions{ReduceMotion: true})
			defer tt.Close()
			tt.Frame()

			drain := func() {
				for len(tasks) > 0 {
					batch := tasks
					tasks = nil
					for _, fn := range batch {
						fn()
					}
				}
				tt.Frame()
			}

			if err := pc.PasteText("confirm-busy-one\nconfirm-busy-two"); err != nil {
				t.Fatal(err)
			}
			drain()
			if pc.Pending.Peek() != "confirm-busy-one\nconfirm-busy-two" {
				t.Fatalf("confirmation not queued: %q", pc.Pending.Peek())
			}

			bridgeDone := make(chan error, 1)
			go func() { bridgeDone <- pc.PasteText("bridge-clean-paste") }()
			<-entered

			// Clicking Paste while the bridge write is blocked must return without
			// blocking the UI thread, without clearing Pending and without a 2nd write.
			if err := tt.Click(pc.tr(i18n.KeyTerminalPasteAction)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			mu.Lock()
			gotCalls := calls
			mu.Unlock()
			if gotCalls != 1 || pc.Pending.Peek() != "confirm-busy-one\nconfirm-busy-two" {
				t.Fatalf("busy confirm mutated state: calls=%d pending=%q", gotCalls, pc.Pending.Peek())
			}
			drain()
			busyMsg := pc.tr(mtermParityKeyPasteBusy)
			if busyMsg == "" || pc.Err.Peek() != busyMsg || !tt.HasExactText(busyMsg) {
				t.Fatalf("busy feedback not visible: err=%q texts=%v", pc.Err.Peek(), tt.Texts())
			}
			for _, s := range tt.Texts() {
				if strings.Contains(s, "confirm-busy") || strings.Contains(s, "bridge-clean") {
					t.Fatalf("paste content leaked into UI texts: %q", s)
				}
			}

			close(release)
			if err := <-bridgeDone; err != nil {
				t.Fatal(err)
			}
			drain()
			if pc.sending.Load() || pc.Pending.Peek() == "" {
				t.Fatalf("pending confirmation lost after bridge write finished: sending=%v pending=%q", pc.sending.Load(), pc.Pending.Peek())
			}

			// Retrying now that delivery is free sends the confirmed payload once.
			if err := tt.Click(pc.tr(i18n.KeyTerminalPasteAction)); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			drain()
			mu.Lock()
			finalOut := out.String()
			finalCalls := calls
			mu.Unlock()
			if finalCalls != 2 || pc.Pending.Peek() != "" || pc.Err.Peek() != "" ||
				!strings.Contains(finalOut, "confirm-busy-one\nconfirm-busy-two") {
				t.Fatalf("retry after busy failed: calls=%d pending=%q err=%q out=%q", finalCalls, pc.Pending.Peek(), pc.Err.Peek(), finalOut)
			}
			if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
				t.Fatalf("unclean reactivity: untracked=%v static=%v", u, st)
			}
		})
	}
	if pc := newPasteController(nil, nil, func() i18n.Locale { return i18n.LocaleEN }); pc.tr(mtermParityKeyPasteBusy) == "" {
		t.Fatal("missing EN busy string")
	}
	enBusy := newPasteController(nil, nil, func() i18n.Locale { return i18n.LocaleEN }).tr(mtermParityKeyPasteBusy)
	zhBusy := newPasteController(nil, nil, func() i18n.Locale { return i18n.LocaleZHCN }).tr(mtermParityKeyPasteBusy)
	if enBusy == "" || zhBusy == "" || enBusy == zhBusy {
		t.Fatalf("busy string not localized: en=%q zh=%q", enBusy, zhBusy)
	}
}

func TestPasteCompletionDroppedAfterCancelCloseAndOutOfOrder(t *testing.T) {
	runInFlight := func(t *testing.T, stop func(*PasteController)) *PasteController {
		t.Helper()
		entered := make(chan struct{})
		release := make(chan struct{})
		var mu sync.Mutex
		var tasks []func()
		pc := newPasteController(func([]byte) error {
			close(entered)
			<-release
			return errors.New("synthetic late failure")
		}, func(fn func()) {
			mu.Lock()
			tasks = append(tasks, fn)
			mu.Unlock()
		}, func() i18n.Locale { return i18n.LocaleEN })
		pc.SetProtectionDisabled(true)
		done := make(chan error, 1)
		go func() { done <- pc.PasteText("late-one\nlate-two") }()
		<-entered
		stop(pc)
		close(release)
		if err := <-done; err == nil {
			t.Fatal("expected direct PasteText to return deliver error")
		}
		mu.Lock()
		batch := tasks
		tasks = nil
		mu.Unlock()
		for _, fn := range batch {
			fn()
		}
		return pc
	}

	t.Run("cancel drops late error then fresh failure still surfaces", func(t *testing.T) {
		pc := runInFlight(t, func(pc *PasteController) { pc.CancelPaste() })
		if pc.Err.Peek() != "" {
			t.Fatalf("cancelled paste repopulated Err: %q", pc.Err.Peek())
		}
		tt := ui.NewTesterWith(pc.Render, 390, 844, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		tt.Frame()

		var tasks []func()
		pc.post = func(fn func()) { tasks = append(tasks, fn) }
		pc.deliver = func([]byte) error { return errors.New("synthetic fresh failure") }
		if err := pc.PasteText("fresh-one\nfresh-two"); err == nil {
			t.Fatal("expected fresh failure error")
		}
		for _, fn := range tasks {
			fn()
		}
		tt.Frame()
		want := pc.tr(mtermParityKeyPasteFailed)
		if pc.Err.Peek() != want || !tt.HasExactText(want) {
			t.Fatalf("fresh failure in current view did not show banner: err=%q", pc.Err.Peek())
		}
	})

	t.Run("close drops late error and clear", func(t *testing.T) {
		pc := runInFlight(t, func(pc *PasteController) { pc.Close() })
		if pc.Err.Peek() != "" || pc.Pending.Peek() != "" {
			t.Fatalf("closed controller repopulated state: err=%q pending=%q", pc.Err.Peek(), pc.Pending.Peek())
		}
	})

	t.Run("stale success clear cannot wipe newer failure even out of order", func(t *testing.T) {
		var tasks []func()
		fail := false
		pc := newPasteController(func([]byte) error {
			if fail {
				return errors.New("synthetic newer failure")
			}
			return nil
		}, func(fn func()) { tasks = append(tasks, fn) }, nil)
		pc.SetProtectionDisabled(true)
		if err := pc.PasteText("old-ok"); err != nil {
			t.Fatal(err)
		}
		pc.CancelPaste()
		fail = true
		if err := pc.PasteText("new-fail"); err == nil {
			t.Fatal("expected newer failure")
		}
		if len(tasks) != 2 {
			t.Fatalf("expected 2 posted completions, got %d", len(tasks))
		}
		// Run newer error first and older clear last: older clear must still be ignored.
		tasks[1]()
		tasks[0]()
		if pc.Err.Peek() != pc.tr(mtermParityKeyPasteFailed) {
			t.Fatalf("stale success clear wiped newer error: %q", pc.Err.Peek())
		}
	})
}

// The bridge can post a completion while the writer is still reserved.
// Exercise both UI callback orders without depending on scheduler timing.
func TestPasteFeedbackDuringOverlappingWrites(t *testing.T) {
	for _, tc := range []struct {
		name          string
		fail, reverse bool
	}{
		{"partial-first", true, false}, {"partial-last", true, true},
		{"success-first", false, false}, {"success-last", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tasks []func()
			var pc *PasteController
			calls := 0
			pc = newPasteController(func([]byte) error {
				calls++
				if calls == 1 && tc.fail {
					return errors.New("synthetic partial write")
				}
				return nil
			}, func(fn func()) {
				tasks = append(tasks, fn)
				if len(tasks) == 1 {
					if err := pc.PasteText("overlap"); !errors.Is(err, errPasteBusy) {
						t.Fatalf("overlapping paste returned %v", err)
					}
				}
			}, nil)
			if err := pc.PasteText("first"); (err != nil) != tc.fail || len(tasks) != 2 {
				t.Fatalf("first write returned %v with %d callbacks", err, len(tasks))
			}
			if tc.reverse {
				tasks[0], tasks[1] = tasks[1], tasks[0]
			}
			tasks[0]()
			tasks[1]()
			want := pc.tr(mtermParityKeyPasteBusy)
			if tc.fail {
				want = pc.tr(mtermParityKeyPasteFailed)
			}
			if calls != 1 || pc.Err.Peek() != want {
				t.Fatalf("writes=%d, feedback=%q, want %q", calls, pc.Err.Peek(), want)
			}

			pc.post = nil
			if err := pc.PasteText("later"); err != nil {
				t.Fatal(err)
			}
			if tc.fail {
				if pc.Err.Peek() != want {
					t.Fatal("unrelated success hid the partial write")
				}
				pc.dismissError()
			}
			if calls != 2 || pc.Err.Peek() != "" {
				t.Fatal("unexpected retry or stale feedback")
			}
		})
	}
}

func TestPasteFeedbackDismissibleInsideConfirmation(t *testing.T) {
	pc := newPasteController(func([]byte) error { return errors.New("partial") }, nil, nil)
	tt := ui.NewTesterWith(pc.Render, 320, 640, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()
	if err := pc.PasteText("first"); err == nil {
		t.Fatal("expected failed write")
	}
	const pending = "next\nline"
	if err := pc.PasteText(pending); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText(pc.tr(mtermParityKeyPasteFailed)) {
		t.Fatal("dialog hid the write warning")
	}
	if err := tt.Click(pc.tr(i18n.KeyCommonClose)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if pc.Pending.Peek() != pending || pc.Err.Peek() != "" {
		t.Fatal("dismissal changed the confirmation or failed to clear feedback")
	}
}
