//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strings"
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
		gs.MinimumContrast = 3
		gs.AllowClipboardWrite = true
		gs.CopyOnSelect = true
		gs.OptionAsAlt = true
	})
	customOpts := buildDesktopTerminalOptions(&mockPTY{}, RendererCallbacks{Prefs: customPrefs})
	if customOpts.Font.Size != 16 {
		t.Fatalf("Font.Size = %v, want 16", customOpts.Font.Size)
	}
	if customOpts.MinimumContrast != 3 {
		t.Fatalf("MinimumContrast = %v, want 3", customOpts.MinimumContrast)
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

func assertConcreteColor(t *testing.T, name string, c s.Color, requireSet bool) {
	t.Helper()
	if !c.IsSet() {
		if requireSet {
			t.Errorf("%s is unset; expected a concrete RGB color", name)
		}
		return
	}
	// MyGo's style.LightDark / style.Palette colors carry an unresolved theme
	// token (c.Themed() == true) and leave R=G=B=0. plugins/terminal converts
	// VT colors using raw R/G/B, so any themed token turns into pure black.
	if c.Themed() {
		t.Errorf("%s is an unresolved adaptive/token style.Color (R=%d G=%d B=%d A=%d); plugins/terminal requires concrete RGB colors", name, c.R, c.G, c.B, c.A)
	}
}

func sameRGB(a, b s.Color) bool {
	return a.R == b.R && a.G == b.G && a.B == b.B
}

func wcagContrast(a, b s.Color) float64 {
	lum := func(c s.Color) float64 {
		lin := func(u uint8) float64 {
			f := float64(u) / 255.0
			if f <= 0.04045 {
				return f / 12.92
			}
			return math.Pow((f+0.055)/1.055, 2.4)
		}
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestTamigoTerminalThemeUsesConcreteRGBColors(t *testing.T) {
	for _, name := range []string{"", "tamigo", "does-not-exist"} {
		light, dark := resolveTerminalThemes(name)
		if light == nil || dark == nil {
			t.Fatalf("resolveTerminalThemes(%q) must return non-nil light and dark themes", name)
		}
		if !sameRGB(light.Background, s.Hex("#16171A")) {
			t.Errorf("theme %q light.Background = #%02X%02X%02X, want #16171A", name, light.Background.R, light.Background.G, light.Background.B)
		}
		if !sameRGB(dark.Background, s.Hex("#121316")) {
			t.Errorf("theme %q dark.Background = #%02X%02X%02X, want #121316", name, dark.Background.R, dark.Background.G, dark.Background.B)
		}
		for label, th := range map[string]*pluginterm.Theme{"light": light, "dark": dark} {
			prefix := fmt.Sprintf("%q.%s", name, label)
			assertConcreteColor(t, prefix+".Foreground", th.Foreground, true)
			assertConcreteColor(t, prefix+".Background", th.Background, true)
			assertConcreteColor(t, prefix+".Cursor", th.Cursor, false)
			assertConcreteColor(t, prefix+".CursorText", th.CursorText, false)
			assertConcreteColor(t, prefix+".Selection", th.Selection, false)
			if th.Selection.A == 0 || th.Selection.A == 255 {
				t.Errorf("%s.Selection alpha = %d, want translucent (0 < A < 255)", prefix, th.Selection.A)
			}
			for i, c := range th.Palette {
				assertConcreteColor(t, fmt.Sprintf("%s.Palette[%d]", prefix, i), c, true)
				if sameRGB(c, th.Background) {
					t.Errorf("%s.Palette[%d] RGB (#%02X%02X%02X) equals Background", prefix, i, c.R, c.G, c.B)
				}
				ratio := wcagContrast(c, th.Background)
				minRatio := 4.5
				if i == 0 {
					minRatio = 1.3
				}
				if ratio < minRatio {
					t.Errorf("%s.Palette[%d] (#%02X%02X%02X) contrast vs bg = %.2f:1, want >= %.1f:1", prefix, i, c.R, c.G, c.B, ratio, minRatio)
				}
			}
		}
	}

	// Verify mobile_term.html ansiPalette array matches desktop tamigoTerminalTheme by exact index.
	rawHTML, err := os.ReadFile("mobile_term.html")
	if err != nil {
		t.Fatalf("read mobile_term.html: %v", err)
	}
	arrRe := regexp.MustCompile(`(?s)var\s+ansiPalette\s*=\s*\[(.*?)\]`)
	m := arrRe.FindStringSubmatch(string(rawHTML))
	if len(m) < 2 {
		t.Fatal("could not locate ansiPalette array in mobile_term.html")
	}
	hexRe := regexp.MustCompile(`"#[0-9A-Fa-f]{6}"`)
	gotEntries := hexRe.FindAllString(m[1], -1)
	desktop := tamigoTerminalTheme(true)
	if len(gotEntries) != len(desktop.Palette) {
		t.Fatalf("mobile_term.html ansiPalette length = %d, want %d", len(gotEntries), len(desktop.Palette))
	}
	for i, c := range desktop.Palette {
		wantHex := fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
		gotHex := strings.Trim(gotEntries[i], `"`)
		if !strings.EqualFold(gotHex, wantHex) {
			t.Errorf("mobile_term.html ansiPalette[%d] = %s, want desktop %s", i, gotHex, wantHex)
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
