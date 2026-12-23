//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"context"
	"io"
	"sync"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestBuildDesktopTerminalOptionsAppliesThemeCursorAndOSC52(t *testing.T) {
	defPrefs := domain.DefaultPreferences()
	opts := buildDesktopTerminalOptions(&mockPTY{}, RendererCallbacks{Prefs: defPrefs})
	if !opts.NoClipboardWrite {
		t.Fatal("default terminal options must deny OSC 52 clipboard writes (NoClipboardWrite=true)")
	}
	if opts.ClipboardRead != pluginterm.ClipboardDeny {
		t.Fatalf("ClipboardRead = %v, want ClipboardDeny", opts.ClipboardRead)
	}
	if opts.Cursor != pluginterm.CursorBlock {
		t.Fatalf("default Cursor = %v, want CursorBlock", opts.Cursor)
	}
	if opts.Theme == nil || opts.DarkTheme == nil {
		t.Fatal("default tamigo theme should populate Theme and DarkTheme")
	}

	customPrefs := domain.DefaultPreferences()
	customPrefs.TerminalFontSize = 16
	customPrefs.GhosttyConfig = domain.UpdateGhosttySettings(nil, func(gs *domain.GhosttySettings) {
		gs.Theme = "Catppuccin Mocha"
		gs.CursorStyle = domain.TerminalCursorBar
		gs.AllowClipboardWrite = true
		gs.CopyOnSelect = true
		gs.OptionAsAlt = true
	})
	customOpts := buildDesktopTerminalOptions(&mockPTY{}, RendererCallbacks{Prefs: customPrefs})
	if customOpts.Font.Size != 16 {
		t.Fatalf("Font.Size = %v, want 16", customOpts.Font.Size)
	}
	if customOpts.NoClipboardWrite {
		t.Fatal("expected NoClipboardWrite=false when AllowClipboardWrite=true")
	}
	if customOpts.Cursor != pluginterm.CursorBar {
		t.Fatalf("Cursor = %v, want CursorBar", customOpts.Cursor)
	}
	if customOpts.CopyOnSelect != pluginterm.CopyOnSelectClipboard {
		t.Fatalf("CopyOnSelect = %v, want CopyOnSelectClipboard", customOpts.CopyOnSelect)
	}
	if !customOpts.OptionAsAlt {
		t.Fatal("expected OptionAsAlt=true")
	}
	wantMocha, err := pluginterm.GhosttyTheme("Catppuccin Mocha")
	if err != nil {
		t.Fatalf("GhosttyTheme(Catppuccin Mocha): %v", err)
	}
	if customOpts.Theme == nil || customOpts.Theme.Background != wantMocha.Background {
		t.Fatalf("theme background = %v, want Catppuccin Mocha %v", customOpts.Theme, wantMocha.Background)
	}

	// Auto theme returns nil, nil so MyGo follows window light/dark.
	autoPrefs := domain.DefaultPreferences()
	autoPrefs.GhosttyConfig = domain.UpdateGhosttySettings(nil, func(gs *domain.GhosttySettings) {
		gs.Theme = "auto"
	})
	autoOpts := buildDesktopTerminalOptions(&mockPTY{}, RendererCallbacks{Prefs: autoPrefs})
	if autoOpts.Theme != nil || autoOpts.DarkTheme != nil {
		t.Fatal("auto theme must leave Theme and DarkTheme nil to follow window appearance")
	}
}

func assertConcreteColor(t *testing.T, name string, c s.Color) {
	t.Helper()
	// MyGo's style.LightDark / style.Palette colors carry a non-zero internal
	// token and leave R=G=B=0. plugins/terminal reads c.R, c.G, c.B directly,
	// so any unresolved adaptive/token color silently turns into pure black.
	concrete := s.RGBA(c.R, c.G, c.B, float32(c.A)/255.0)
	if c != concrete {
		t.Errorf("%s is an unresolved adaptive/token style.Color (R=%d G=%d B=%d A=%d); plugins/terminal requires concrete RGB colors", name, c.R, c.G, c.B, c.A)
	}
}

func TestTamigoTerminalThemeUsesConcreteRGBColors(t *testing.T) {
	light, dark := resolveTerminalThemes("tamigo")
	if light == nil || dark == nil {
		t.Fatal("tamigo theme must return non-nil light and dark themes")
	}
	for label, th := range map[string]*pluginterm.Theme{"light": light, "dark": dark} {
		assertConcreteColor(t, label+".Foreground", th.Foreground)
		assertConcreteColor(t, label+".Background", th.Background)
		assertConcreteColor(t, label+".Cursor", th.Cursor)
		assertConcreteColor(t, label+".CursorText", th.CursorText)
		assertConcreteColor(t, label+".Selection", th.Selection)
		if th.Background.R == 0 && th.Background.G == 0 && th.Background.B == 0 {
			t.Errorf("%s.Background resolved to pure #000000", label)
		}
		for i, c := range th.Palette {
			assertConcreteColor(t, label+".Palette", c)
			if i >= 1 && c.R == 0 && c.G == 0 && c.B == 0 {
				t.Errorf("%s.Palette[%d] is pure #000000 (invisible on dark background)", label, i)
			}
			if c == th.Background {
				t.Errorf("%s.Palette[%d] equals Background %v (invisible text)", label, i, th.Background)
			}
		}
	}
}

type prefsTrackingRenderer struct {
	*mockRenderer
	mu      sync.Mutex
	applied []domain.Preferences
}

func (r *prefsTrackingRenderer) ApplyPreferences(prefs domain.Preferences) {
	r.mu.Lock()
	r.applied = append(r.applied, prefs)
	r.mu.Unlock()
	r.SetFontSize(float32(prefs.TerminalFontSize))
}

func (r *prefsTrackingRenderer) AppliedCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.applied)
}

func TestRequestCloseTabConfirmationAndLivePreferences(t *testing.T) {
	app, m1, _ := newTestAppState(t)

	var rend *prefsTrackingRenderer
	ctrl := NewController(
		app,
		WithDialPTY(func(_ context.Context, _ uuid.UUID) (PTYConn, io.Closer, error) {
			return &mockPTY{}, nil, nil
		}),
		WithRendererFactory(func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
			rend = &prefsTrackingRenderer{mockRenderer: &mockRenderer{conn: conn, cb: cb, label: "confirm-test"}}
			return rend, nil
		}),
	)

	tt := ui.NewTester(func() {
		if uiCtx := ui.Current(); uiCtx != nil {
			app.SetPostFn(uiCtx.Post)
		}
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			PageWithController(app, ctrl)
		})
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()

	app.OpenTerminalForMachine(m1.ID)
	if !waitFrames(tt, func() bool {
		tabs := ctrl.Tabs.Peek()
		return len(tabs) == 1 && tabs[0].Status.Peek() == StatusConnected
	}) {
		t.Fatal("tab did not connect")
	}
	tab := ctrl.Tabs.Peek()[0]

	// Updating GhosttyConfig / FontSize in Preferences propagates to open renderer.
	if err := app.UpdatePreferences(func(p *domain.Preferences) {
		p.TerminalFontSize = 15
		p.GhosttyConfig = domain.UpdateGhosttySettings(p.GhosttyConfig, func(gs *domain.GhosttySettings) {
			gs.Theme = "Dracula"
		})
	}); err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}
	tt.Frame()
	if rend.AppliedCount() == 0 || rend.FontSize() != 15 {
		t.Fatalf("expected ApplyPreferences with font 15, got count=%d font=%v", rend.AppliedCount(), rend.FontSize())
	}

	// With DisableConfirmation=false (default), RequestCloseTab prompts instead of closing.
	ctrl.RequestCloseTab(tab.ID)
	tt.Frame()
	if len(ctrl.Tabs.Peek()) != 1 {
		t.Fatal("tab must remain open while awaiting confirmation")
	}
	if !tt.HasText("Close Active Session?") {
		t.Fatalf("expected confirmation sheet, got texts: %v", tt.Texts())
	}

	// Cancel dismisses prompt, discards continuation, and keeps tab open.
	continued := 0
	ctrl.RequestCloseTabThen(tab.ID, func() { continued++ })
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click(Cancel): %v", err)
	}
	tt.Frame()
	if ctrl.PendingCloseTabID.Peek() != "" || len(ctrl.Tabs.Peek()) != 1 || continued != 0 {
		t.Fatalf("Cancel must dismiss prompt, skip continuation, and keep tab open (continued=%d)", continued)
	}

	// Confirm closes tab cleanly and invokes continuation callback.
	ctrl.RequestCloseTabThen(tab.ID, func() { continued++ })
	tt.Frame()
	if err := tt.Click("Close Session"); err != nil {
		t.Fatalf("Click(Close Session): %v", err)
	}
	tt.Frame()
	if len(ctrl.Tabs.Peek()) != 0 || continued != 1 {
		t.Fatalf("expected 0 tabs and continuation=1 after confirming close, got tabs=%d continued=%d", len(ctrl.Tabs.Peek()), continued)
	}

	// With DisableConfirmation=true, RequestCloseTab closes immediately without prompting.
	if err := app.UpdatePreferences(func(p *domain.Preferences) {
		p.DisableConfirmation = true
	}); err != nil {
		t.Fatalf("UpdatePreferences(DisableConfirmation): %v", err)
	}
	tt.Frame()
	app.OpenTerminalForMachine(m1.ID)
	if !waitFrames(tt, func() bool {
		tabs := ctrl.Tabs.Peek()
		return len(tabs) == 1 && tabs[0].Status.Peek() == StatusConnected
	}) {
		t.Fatal("second tab did not connect")
	}
	ctrl.RequestCloseTab(ctrl.Tabs.Peek()[0].ID)
	tt.Frame()
	if ctrl.PendingCloseTabID.Peek() != "" || len(ctrl.Tabs.Peek()) != 0 {
		t.Fatalf("expected immediate close when DisableConfirmation=true, got tabs=%d pending=%q", len(ctrl.Tabs.Peek()), ctrl.PendingCloseTabID.Peek())
	}
}
