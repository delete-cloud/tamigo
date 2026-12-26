package terminal

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestCompactTerminalHeaderPickerAndSnippets(t *testing.T) {
	app, m1, m2 := newTestAppState(t)
	ptys := make(chan *mockPTY, 4)
	ctrl := NewController(app,
		WithDialPTY(func(context.Context, uuid.UUID) (PTYConn, io.Closer, error) {
			p := &mockPTY{}
			ptys <- p
			return p, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			return &mockRenderer{conn: conn, cb: cb, label: cb.SessionID}, nil
		}))
	tt := ui.NewTester(func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { PageWithController(app, ctrl) })
	}, 360, 740)
	defer tt.Close()
	defer app.SetPostFn(nil)
	tt.SetSystemMenus(true)
	tt.Frame()
	tap := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v; on screen: %v", err, tt.Texts())
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	connected := func(n int) {
		t.Helper()
		if !waitFrames(tt, func() bool {
			tabs := ctrl.Tabs.Peek()
			return len(tabs) == n && tabs[n-1].Status.Peek() == StatusConnected
		}) {
			t.Fatalf("session %d did not connect", n)
		}
		tt.Advance(400 * time.Millisecond)
	}

	// Without a session the page itself lists the servers, names only.
	if r, ok := tt.Find("Connect to " + m1.Name); !ok || r.H < theme.TouchTarget {
		t.Fatalf("server row %v, %v in %v", r, ok, tt.Texts())
	}
	if tt.HasText(m1.RemoteAddress) {
		t.Error("server list exposes an address")
	}
	tap("Connect to " + m1.Name)
	connected(1)
	first := <-ptys

	// Everything in the header is on screen and big enough to hit.
	for _, label := range []string{"Terminal", "Files", "Monitor", "More actions"} {
		r, ok := tt.Find(label)
		if !ok || r.W < theme.TouchTarget || r.H < theme.TouchTarget || r.X+r.W > 360 {
			t.Errorf("%q at %v, %v", label, r, ok)
		}
	}

	// A new session is chosen on its own page, over the running one.
	tap("More actions")
	if !slices.Contains(tt.Menu(), "Snippets") || !slices.Contains(tt.Menu(), "Close Session") {
		t.Fatalf("session menu: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("New Terminal"); err != nil {
		t.Fatal(err)
	}
	tt.SetInsets(47, 0, 34, 0)
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	if back, ok := tt.Find("Back"); !ok || back.Y < 47 {
		t.Errorf("picker header under the status bar: %v, %v", back, ok)
	}
	tap("Connect to " + m2.Name)
	connected(2)
	second := <-ptys
	if _, ok := tt.Find("Connect to " + m1.Name); ok {
		t.Error("the picker stayed open after connecting")
	}

	// Tapping a snippet only types it; its play button runs it.
	ctrl.SnippetDrawer.Set(true)
	tt.Frame()
	tap("Check Disk")
	if got := second.WrittenString(); got != "df -h" {
		t.Fatalf("tap wrote %q, want the command without a newline", got)
	}
	if ctrl.SnippetDrawer.Peek() {
		t.Error("the drawer still covers the terminal")
	}
	ctrl.SnippetDrawer.Set(true)
	tt.Frame()
	tap("Run Check Disk")
	if got := second.WrittenString(); !strings.HasSuffix(got, "df -h\r") || first.WrittenString() != "" {
		t.Fatalf("play wrote %q, other session %q", got, first.WrittenString())
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func TestExtraKeysKeepOneLine(t *testing.T) {
	for _, width := range []float32{360, 430, 844} {
		tt := ui.NewTester(func() {
			ui.Themed(theme.Dark()).Children(func() { ExtraKeyBar(nil, nil, func([]byte) {}, func() {}) })
		}, width, 200)
		tt.Frame()
		esc, _ := tt.Find("ESC")
		tilde, _ := tt.Find("~")
		paste, ok := tt.Find("Paste")
		if !ok || paste.X+paste.W > width || esc.Y != tilde.Y || paste.Y+paste.H > theme.TouchTarget+1 {
			t.Errorf("%v: esc %v, ~ %v, paste %v", width, esc, tilde, paste)
		}
		tt.Close()
	}
}
