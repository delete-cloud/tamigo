package terminal

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestMTermParityPasteSummaryMetadataOnly(t *testing.T) {
	cases := []struct {
		in      string
		lines   int
		bytes   int
		trail   bool
		summary string
	}{
		{"a\nb", 2, 3, false, "2 lines, 3 bytes"},
		{"a\nb\r\n", 2, 5, true, "2 lines, 5 bytes"},
		{"a\tb", 1, 3, false, "1 lines, 3 bytes"},
		{"x\n", 1, 2, true, "1 lines, 2 bytes"},
	}
	enTmpl := trLoc(nil, i18n.LocaleEN, mtermParityKeyPasteSummary)
	for _, tc := range cases {
		info := mtermParitySummarizePaste(tc.in)
		if info.lines != tc.lines || info.bytes != tc.bytes || info.trailingNewline != tc.trail {
			t.Fatalf("summarize(%q) = %+v, want lines=%d bytes=%d trail=%v", tc.in, info, tc.lines, tc.bytes, tc.trail)
		}
		if got := mtermParityFormatPasteSummary(info, enTmpl); got != tc.summary {
			t.Fatalf("EN summary(%q) = %q, want %q", tc.in, got, tc.summary)
		}
	}

	secretMarker := "TOP_SECRET_CLIPBOARD_FRAGMENT_424242"
	secretInfo := mtermParitySummarizePaste(secretMarker + "\nsecond line")
	if fmtStr := fmt.Sprintf("%+v", secretInfo); strings.Contains(fmtStr, secretMarker) {
		t.Fatalf("mtermParityPasteInfo leaked secret marker: %s", fmtStr)
	}

	zhInfo := mtermParitySummarizePaste("a\nb")
	gotZH := mtermParityFormatPasteSummary(zhInfo, trLoc(nil, i18n.LocaleZHCN, mtermParityKeyPasteSummary))
	if gotZH != "2 行，3 字节" {
		t.Fatalf("ZH summary = %q, want %q", gotZH, "2 行，3 字节")
	}
}

func TestMTermParityPasteConfirmFlowAndNoSecretLeak(t *testing.T) {
	var sent []string
	pc := newPasteController(func(b []byte) error {
		sent = append(sent, string(b))
		return nil
	}, func(f func()) { f() }, func() i18n.Locale { return i18n.LocaleEN })

	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			pc.Render()
		})
	}, 390, 700)
	defer tt.Close()
	tt.Frame()

	title := trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteConfirmTitle)
	cancelLabel := trLoc(nil, i18n.LocaleEN, i18n.KeyCommonCancel)
	pasteLabel := trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteAction)
	hiddenText := trLoc(nil, i18n.LocaleEN, mtermParityKeyPasteHidden)
	trailText := trLoc(nil, i18n.LocaleEN, mtermParityKeyPasteTrailing)

	secret := "-----BEGIN OPENSSH PRIVATE KEY-----\nSECRET_PRIV_KEY_BODY_998877\n-----END OPENSSH PRIVATE KEY-----\n"
	tt.SetClipboard(secret)
	_ = pc.PasteText(secret)
	tt.Frame()

	if pc.Pending.Peek() != secret {
		t.Fatalf("Pending should hold internal text until decision, got %q", pc.Pending.Peek())
	}
	if !tt.HasText(title) {
		t.Fatalf("paste confirm title missing: %v", tt.Texts())
	}
	if !tt.HasText(hiddenText) {
		t.Fatalf("hidden-preview notice missing: %v", tt.Texts())
	}
	if !tt.HasText(trailText) {
		t.Fatalf("trailing newline warning missing: %v", tt.Texts())
	}
	secretLines := strings.Split(secret, "\n")
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "SECRET_PRIV_KEY_BODY_998877") || strings.Contains(txt, "OPENSSH PRIVATE KEY") {
			t.Fatalf("secret marker leaked into UI text %q", txt)
		}
		for _, line := range secretLines {
			if len(line) > 4 && strings.Contains(txt, line) {
				t.Fatalf("secret line %q leaked into UI text %q", line, txt)
			}
		}
	}
	if len(sent) != 0 {
		t.Fatalf("nothing must be sent before confirmation: %q", sent)
	}
	if err := tt.Click(cancelLabel); err != nil {
		t.Fatalf("click Cancel: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if len(sent) != 0 || pc.Pending.Peek() != "" {
		t.Fatalf("Cancel must send 0 bytes and clear Pending: sent=%q pending=%q", sent, pc.Pending.Peek())
	}

	_ = pc.PasteText("echo one\necho two\n")
	tt.Frame()
	if err := tt.Click(pasteLabel); err != nil {
		t.Fatalf("click Paste: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if len(sent) != 1 || sent[0] != "echo one\recho two\r" {
		t.Fatalf("unbracketed confirm = %q, want [echo one\\recho two\\r]", sent)
	}

	pc.SetBracketed(true)
	_ = pc.PasteText("one\ntwo\x1b\n")
	tt.Frame()
	if err := tt.Click(pasteLabel); err != nil {
		t.Fatalf("click Paste (bracketed): %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if len(sent) != 2 || sent[1] != "\x1b[200~one\ntwo\n\x1b[201~" {
		t.Fatalf("bracketed confirm = %q", sent)
	}
	pc.SetBracketed(false)

	_ = pc.PasteText("ls -la")
	tt.Frame()
	if len(sent) != 3 || sent[2] != "ls -la" {
		t.Fatalf("single-line paste must send immediately: %q", sent)
	}
	if tt.HasText(title) {
		t.Fatalf("dialog still visible after single-line paste: %v", tt.Texts())
	}

	pc.SetProtectionDisabled(true)
	_ = pc.PasteText("a\nb")
	tt.Frame()
	if len(sent) != 4 || sent[3] != "a\rb" || pc.Pending.Peek() != "" {
		t.Fatalf("protection-disabled multiline = %q pending=%q", sent, pc.Pending.Peek())
	}
	pc.SetProtectionDisabled(false)

	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline: untracked=%v static=%v", u, st)
	}
}

func TestMTermParityKeyBarPasteClipboardAndStickyIntegration(t *testing.T) {
	sticky := MTermParityNewStickyMachine()
	sig := ui.NewSignal(sticky.Snapshot())
	var sent []string
	pc := newPasteController(func(b []byte) error {
		sent = append(sent, string(b))
		return nil
	}, func(f func()) { f() }, func() i18n.Locale { return i18n.LocaleEN })

	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			MTermParityKeyBar(MTermParityKeyBarOptions{
				Sticky:       sticky,
				StickySignal: sig,
				Locale:       func() i18n.Locale { return i18n.LocaleEN },
				OnSend:       func(b []byte) { sent = append(sent, string(b)) },
				OnPaste: func() {
					if ui.Current() != nil {
						if text := ui.Current().Clipboard().Text(); text != "" {
							_ = pc.PasteText(text)
						}
					}
				},
			})
			pc.Render()
		})
	}, 1000, 500)
	defer tt.Close()
	tt.Frame()

	pasteBarLabel := trLoc(nil, i18n.LocaleEN, i18n.KeyTerminalPasteAction)
	cancelLabel := trLoc(nil, i18n.LocaleEN, i18n.KeyCommonCancel)

	tt.SetClipboard("whoami")
	if err := tt.Click(pasteBarLabel); err != nil {
		t.Fatalf("click bar Paste: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if len(sent) != 1 || sent[0] != "whoami" || pc.Pending.Peek() != "" {
		t.Fatalf("clean clipboard paste via bar mismatch: sent=%q pending=%q", sent, pc.Pending.Peek())
	}

	tt.SetClipboard("cmd1\ncmd2")
	if err := tt.Click("Control"); err != nil {
		t.Fatalf("click Control: %v", err)
	}
	tt.Frame()
	if sig.Peek().Ctrl != MTermParityArmed {
		t.Fatal("Control not armed")
	}
	if err := tt.Click(pasteBarLabel); err != nil {
		t.Fatalf("click bar Paste (risky): %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if pc.Pending.Peek() != "cmd1\ncmd2" || len(sent) != 1 {
		t.Fatalf("risky paste must be held pending: pending=%q sent=%q", pc.Pending.Peek(), sent)
	}
	if sig.Peek().Ctrl != MTermParityInactive || sticky.Snapshot().Ctrl != MTermParityInactive {
		t.Fatalf("Paste chip must consume armed Ctrl: sig=%v machine=%v", sig.Peek().Ctrl, sticky.Snapshot().Ctrl)
	}

	if err := tt.Click(cancelLabel); err != nil {
		t.Fatalf("click unique Cancel in dialog: %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if pc.Pending.Peek() != "" || len(sent) != 1 {
		t.Fatalf("Cancel must send 0 bytes: sent=%q pending=%q", sent, pc.Pending.Peek())
	}

	tt.SetClipboard("p1\np2")
	if err := tt.Click(pasteBarLabel); err != nil {
		t.Fatalf("click bar Paste (p1): %v; texts=%v", err, tt.Texts())
	}
	tt.Frame()
	if pc.Pending.Peek() != "p1\np2" {
		t.Fatalf("expected p1\\np2 pending, got %q", pc.Pending.Peek())
	}
	_ = pc.ConfirmPaste()
	tt.Frame()
	if len(sent) != 2 || sent[1] != "p1\rp2" {
		t.Fatalf("ConfirmPaste after bar Paste = %q", sent)
	}

	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("reactive discipline: untracked=%v static=%v", u, st)
	}
}

func TestMTermParityCompactHeaderSubtitleAndMobileHTMLGuards(t *testing.T) {
	app, m1, _ := newTestAppState(t)
	ctrl := NewController(app,
		WithDialPTY(func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
			return &mockPTY{}, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			return &mockRenderer{conn: conn, cb: cb, label: cb.SessionID}, nil
		}))
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 360, 740)
	defer tt.Close()
	defer app.SetPostFn(nil)
	tt.Frame()

	tab := ctrl.OpenTab(m1.ID, "")
	if tab == nil {
		t.Fatal("OpenTab returned nil")
	}
	if !waitFrames(tt, func() bool {
		tabs := ctrl.Tabs.Peek()
		return len(tabs) > 0 && tabs[0].Status.Peek() == StatusConnected
	}) {
		t.Fatalf("session did not reach StatusConnected; texts=%v", tt.Texts())
	}
	tt.Frame()

	m := m1
	for _, cand := range app.Machines.Peek() {
		if cand.ID == m1.ID {
			m = cand
			break
		}
	}
	want := mtermParitySessionSubtitle(m, "", false)
	if want == "" || !tt.HasText(want) {
		t.Fatalf("compact subtitle %q not on screen: %v", want, tt.Texts())
	}
	if u, st := tt.Untracked(), tt.StaticEffects(); len(u)+len(st) > 0 {
		t.Fatalf("compact subtitle reactive discipline: untracked=%v static=%v", u, st)
	}

	raw, err := os.ReadFile("mobile_term.html")
	if err != nil {
		t.Fatalf("read mobile_term.html: %v", err)
	}
	html := string(raw)
	for _, wantSub := range []string{
		`bridgeCall("Zoom", [sessionId, steps])`,
		`window.__tamioTermGetSelection =`,
		`window.__tamioTermSelectAll =`,
		`mode === 1`,
		`appCursorKeys ?`,
	} {
		if !strings.Contains(html, wantSub) {
			t.Fatalf("mobile_term.html missing %q", wantSub)
		}
	}
	for _, forbidden := range []string{
		"user-select: none",
		"user-select:none",
		"-webkit-user-select: none",
		"200~",
		"201~",
		"window.mygo.TamioMobileTerm",
	} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("mobile_term.html contains forbidden substring %q", forbidden)
		}
	}
}
