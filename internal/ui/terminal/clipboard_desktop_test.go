//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func clickClipboardButton(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; %v", label, err, tt.Texts())
	}
	tt.Frame()
}

func TestDesktopPastePreview(t *testing.T) {
	c := &desktopClipboard{chinese: true}
	var sent []string
	tt := ui.NewTester(func() {
		c.render(func(s string) { sent = append(sent, s) })
	}, 650, 460)
	defer tt.Close()
	tt.Frame()
	if c.onPaste(transfer.TextData("echo 安全")) || c.onPaste(transfer.Data{}) {
		t.Fatal("ordinary paste was intercepted")
	}
	for _, s := range []string{"\n", "\r", "\t", "\x00", "\x1b", "\x7f", "\u0085", "\u2028", "\u2029"} {
		if !c.onPaste(transfer.TextData("a" + s)) {
			t.Fatalf("missed %q", s)
		}
		tt.Frame()
		if !tt.HasText("粘贴可能执行命令") {
			t.Fatalf("missing dialog for %q", s)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if tt.HasText("粘贴可能执行命令") {
			t.Fatal("escape did not dismiss")
		}
	}
	if got, truncated := pastePreview("a\n\x1b\r\u202e"); truncated || got != "a↵\n\\x1b\\r\\u202e" {
		t.Fatalf("unsafe preview %q", got)
	}
	first := strings.Repeat("界", 4000)
	full := first + "\ntrailing"
	if !c.onPaste(transfer.TextData(full)) {
		t.Fatal("missed newline after preview limit")
	}
	tt.Frame()
	if !tt.HasText("仅预览") || tt.HasText("trailing") {
		t.Fatal("missing truncation warning or unbounded preview")
	}
	clickClipboardButton(t, tt, "粘贴")
	if len(sent) != 1 || sent[0] != full {
		t.Fatal("confirmation didn't send the complete snapshot exactly once")
	}
}

func TestDesktopClipboardNoticeLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &desktopClipboard{chinese: true}
		tt := ui.NewTester(func() { c.render(func(string) { t.Error("unexpected paste") }) }, 640, 420)
		defer tt.Close()
		tt.SetClipboard("unchanged")
		check := func(want bool) {
			t.Helper()
			synctest.Wait()
			tt.Frame()
			if tt.HasExactText("允许一次") != want || tt.Clipboard() != "unchanged" {
				t.Fatalf("wanted notice %t, got %v", want, tt.Texts())
			}
		}
		c.blocked("first")
		check(true)
		time.Sleep(7 * time.Second)
		c.blocked("last")
		time.Sleep(2 * time.Second)
		check(true)
		time.Sleep(6 * time.Second)
		check(false)
		c.blocked("dismiss")
		check(true)
		clickClipboardButton(t, tt, "关闭")
		time.Sleep(29 * time.Second)
		c.blocked("quiet")
		check(false)
		time.Sleep(time.Second)
		c.blocked("again")
		check(true)
		c.onPaste(transfer.TextData("pending\r"))
		tt.Frame()
		c.stop()
		c.blocked("late")
		check(false)
		if tt.HasText("粘贴可能执行命令") || c.pending != "" {
			t.Fatal("pending requests survived teardown")
		}
	})
}

// Real plugin, synthetic PTY and ui.Tester's in-memory clipboard only.
// Require an explicit local library so tests never trigger MyGo's downloader.
type clipboardTestConn struct {
	mockPTY
	reader *io.PipeReader
	writer *io.PipeWriter
}

func (p *clipboardTestConn) Read(b []byte) (int, error) { return p.reader.Read(b) }
func (p *clipboardTestConn) Close() error               { return p.reader.Close() }

func clipboardRenderer(t *testing.T) (*desktopGhosttyRenderer, *ui.Tester, *clipboardTestConn) {
	t.Helper()
	if os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("set MYGO_GHOSTTY_VT to a cached local library")
	}
	reader, writer := io.Pipe()
	t.Cleanup(func() { writer.Close() })
	conn := &clipboardTestConn{reader: reader, writer: writer}
	renderer, err := newPlatformRenderer(conn, RendererCallbacks{Prefs: domain.DefaultPreferences()})
	if err != nil {
		t.Fatal(err)
	}
	r := renderer.(*desktopGhosttyRenderer)
	t.Cleanup(func() { r.Close() })
	if r.setClipboardWrite == nil {
		t.Fatal("MyGo clipboard observer incompatible")
	}
	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { r.Render() })
	}, 760, 500)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()
	return r, tt, conn
}

func TestDesktopClipboardGhosttyPaste(t *testing.T) {
	r, tt, conn := clipboardRenderer(t)
	tt.SetClipboard("safe")
	if !tt.Command("paste") || !waitFrames(tt, func() bool { return conn.WrittenString() == "safe" }) {
		t.Fatalf("safe paste: %q", conn.WrittenString())
	}
	r.term.Feed([]byte("\x1b[?2004h"))
	for _, action := range []string{"Cancel", "Paste"} {
		tt.SetClipboard("one\ntwo")
		if !tt.Command("paste") || !tt.HasText("one↵") || conn.WrittenString() != "safe" {
			t.Fatalf("paste escaped preview: %v, sent %q", tt.Texts(), conn.WrittenString())
		}
		tt.SetClipboard("changed")
		clickClipboardButton(t, tt, action)
	}
	if !waitFrames(tt, func() bool { return conn.WrittenString() == "safe\x1b[200~one\ntwo\x1b[201~" }) {
		t.Fatalf("bracketed snapshot: %q", conn.WrittenString())
	}
}

func TestDesktopClipboardGhosttyOSC52(t *testing.T) {
	r, tt, conn := clipboardRenderer(t)
	write := func(text string) {
		r.term.Feed([]byte("\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x1b"))
		r.term.Feed([]byte("\\"))
	}
	tt.SetClipboard("private")
	checkRead := func(wantReplies int) {
		t.Helper()
		_, err := io.WriteString(conn.writer, "\x1b]52;c;?\x1b\\")
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Repeat("\x1b]52;c;\x1b\\", wantReplies)
		if !waitFrames(tt, func() bool { return conn.WrittenString() == want }) || tt.HasText("Allow Once") {
			t.Fatal("OSC 52 read should get an empty reply without prompting")
		}
	}
	checkRead(1)
	if _, err := io.WriteString(conn.writer, "\x1b]52;c;Zmlyc3Q=\a"); err != nil {
		t.Fatal(err)
	}
	if !waitFrames(tt, func() bool { return tt.HasText("Allow Once") }) {
		t.Fatal("PTY reader missed an OSC 52 write")
	}
	write("latest")
	tt.Frame()
	if tt.Clipboard() != "private" || tt.HasText("latest") {
		t.Fatal("denied write changed clipboard or displayed payload")
	}
	clickClipboardButton(t, tt, "Allow Once")
	if tt.Clipboard() != "latest" || tt.HasText("Allow Once") {
		t.Fatal("did not allow only latest request")
	}
	write("blocked again")
	tt.Frame()
	if tt.Clipboard() != "latest" || !tt.HasText("Allow Once") {
		t.Fatal("allow once persisted")
	}
	setWrite := func(enabled bool) {
		p := domain.DefaultPreferences()
		p.GhosttyConfig = domain.UpdateGhosttySettings(nil, func(gs *domain.GhosttySettings) { gs.AllowClipboardWrite = enabled })
		r.ApplyPreferences(p)
	}
	setWrite(true)
	write("allowed")
	if !waitFrames(tt, func() bool { return tt.Clipboard() == "allowed" && !tt.HasText("Allow Once") }) {
		t.Fatal("global write opt-in ignored")
	}
	checkRead(2)
	setWrite(false)
	write("denied")
	tt.Frame()
	if tt.Clipboard() != "allowed" || !tt.HasText("Allow Once") {
		t.Fatal("global write opt-out ignored")
	}
}
