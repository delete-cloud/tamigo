//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func sameRGBA(c s.Color, r, g, b, a uint8) bool {
	return c.R == r && c.G == g && c.B == b && c.A == a
}

func TestParseTerminalGhosttyConfigDefaults(t *testing.T) {
	cfg := parseTerminalGhosttyConfig(nil)
	if !cfg.pasteProtection {
		t.Fatal("clipboard-paste-protection must default to true (enabled)")
	}
	if !cfg.cursorBlink {
		t.Fatal("cursor-style-blink must default to true")
	}
	if cfg.backgroundOpacity != 1 {
		t.Fatalf("background-opacity default = %v, want 1", cfg.backgroundOpacity)
	}
	if cfg.fontFamily != "" || len(cfg.fontFeatures) != 0 || cfg.cellWidth != 0 || cfg.lineHeight != 0 {
		t.Fatalf("unexpected font defaults: %+v", cfg)
	}
	if cfg.colors.any() {
		t.Fatal("no colors should be overridden by default")
	}
	if cfg.base.Theme != "tamigo" || cfg.base.AllowClipboardWrite || cfg.base.CopyOnSelect || cfg.base.OptionAsAlt {
		t.Fatalf("unexpected base defaults: %+v", cfg.base)
	}

	opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: domain.DefaultPreferences()})
	if opts.NoClipboardWrite != true || opts.ClipboardRead != pluginterm.ClipboardDeny {
		t.Fatalf("clipboard safety defaults weakened: write=%v read=%v", opts.NoClipboardWrite, opts.ClipboardRead)
	}
	if opts.NoBlink || opts.Transparent || opts.OptionAsAlt || opts.MiddleClickPaste {
		t.Fatalf("unexpected bool option defaults: %+v", opts)
	}
	if opts.Font.Size != 13 || opts.Font.Family != "" || opts.Font.CellWidth != 0 || opts.Font.LineHeight != 0 {
		t.Fatalf("unexpected font option defaults: %+v", opts.Font)
	}
	if opts.ScrollMultiplier != (pluginterm.ScrollMultiplier{}) || opts.Scrollback != 0 || opts.ImageLimit != 0 {
		t.Fatalf("unexpected scroll/image defaults: %+v", opts)
	}
	if opts.Padding != (pluginterm.Padding{X: 6, Y: 4}) || opts.PaddingColor != pluginterm.PaddingBackground {
		t.Fatalf("unexpected padding defaults: %+v", opts.Padding)
	}
	if opts.RightClick != pluginterm.RightClickContextMenu {
		t.Fatalf("default RightClick = %v, want RightClickContextMenu", opts.RightClick)
	}
	if opts.Theme == nil || opts.DarkTheme == nil {
		t.Fatal("default tamigo theme must resolve non-nil light and dark themes")
	}
}

func TestParseTerminalGhosttyConfigLegacyKeys(t *testing.T) {
	prefs := domain.DefaultPreferences()
	prefs.GhosttyConfig = []byte("theme = dark\ncursor-style = bar\nminimum-contrast = 4.5\nclipboard-write = allow\ncopy-on-select = clipboard\nmacos-option-as-alt = left\n")
	opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})
	if opts.Cursor != pluginterm.CursorBar || opts.MinimumContrast != 4.5 || opts.NoClipboardWrite || !opts.OptionAsAlt || opts.CopyOnSelect != pluginterm.CopyOnSelectClipboard {
		t.Fatalf("legacy key mapping mismatch: %+v", opts)
	}
	darkBase := pluginterm.DarkTheme()
	if opts.Theme.Background != darkBase.Background || opts.DarkTheme.Background != darkBase.Background {
		t.Fatal("theme=dark must base both themes on DarkTheme")
	}

	prefs.GhosttyConfig = []byte("cursor-style = underline\ncopy-on-select = true\nmacos-option-as-alt = true\nclipboard-write = deny\n")
	opts = buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})
	if opts.Cursor != pluginterm.CursorUnderline || opts.CopyOnSelect != pluginterm.CopyOnSelectClipboard || !opts.OptionAsAlt || !opts.NoClipboardWrite {
		t.Fatalf("second legacy mapping mismatch: cursor=%v copy=%v alt=%v deny=%v", opts.Cursor, opts.CopyOnSelect, opts.OptionAsAlt, opts.NoClipboardWrite)
	}

	// OSC 52 safety red line: only explicit allow opens writes.
	for _, cfgText := range []string{"", "clipboard-write = deny", "clipboard-write = true", "clipboard-write = ALLOW-ish"} {
		prefs.GhosttyConfig = []byte(cfgText)
		if opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs}); !opts.NoClipboardWrite {
			t.Fatalf("NoClipboardWrite must be true for %q", cfgText)
		}
	}
}

func TestParseTerminalGhosttyConfigAllExtendedKeys(t *testing.T) {
	raw := []byte(`# comment line
font-family = "JetBrains Mono"
font-feature = calt, liga=0,, cv11
font-feature = ss01 , +kern
adjust-cell-width = 105%
adjust-cell-height = 1.2
foreground = #112233
background = #44556680
cursor-color = #aabbcc
cursor-text = #010203
selection-foreground = #fedcba
selection-background = #101112
palette = 0=#000001
palette = 15=#00000f
palette = 3=#00ff00, 5=#0000ff
clipboard-paste-protection = false
cursor-style-blink = false
background-opacity = 0.5
window-padding-x = 12
window-padding-y = 9
window-padding-color = extend-always
right-click-action = copy-or-paste
middle-click-paste = true
mouse-scroll-multiplier = 1.5
scrollback-limit = 65536
image-storage-limit = 67108864
unknown-custom-key = keep-me
`)
	cfg := parseTerminalGhosttyConfig(raw)
	if cfg.fontFamily != "JetBrains Mono" {
		t.Fatalf("fontFamily = %q", cfg.fontFamily)
	}
	if want := []string{"calt", "liga=0", "cv11", "ss01", "+kern"}; !slices.Equal(cfg.fontFeatures, want) {
		t.Fatalf("fontFeatures = %v, want %v", cfg.fontFeatures, want)
	}
	if math.Abs(float64(cfg.cellWidth)-1.05) > 1e-5 || math.Abs(float64(cfg.lineHeight)-1.2) > 1e-5 {
		t.Fatalf("cell multipliers = %v, %v", cfg.cellWidth, cfg.lineHeight)
	}
	if cfg.colors.foreground == nil || !sameRGBA(*cfg.colors.foreground, 0x11, 0x22, 0x33, 255) {
		t.Fatalf("foreground = %+v", cfg.colors.foreground)
	}
	if cfg.colors.background == nil || cfg.colors.background.A != 0x80 || cfg.colors.background.R != 0x44 {
		t.Fatalf("background rgba = %+v", cfg.colors.background)
	}
	if cfg.colors.cursor == nil || cfg.colors.cursorText == nil || cfg.colors.selectionText == nil || cfg.colors.selection == nil {
		t.Fatal("expected all six color overrides set")
	}
	if !cfg.colors.hasPalette[0] || !cfg.colors.hasPalette[15] || !cfg.colors.hasPalette[3] || !cfg.colors.hasPalette[5] {
		t.Fatalf("expected palette indices 0,15,3,5 set: %v", cfg.colors.hasPalette)
	}
	if cfg.colors.palette[15].B != 0x0f || cfg.colors.palette[3].G != 0xff || cfg.colors.palette[5].B != 0xff {
		t.Fatalf("palette colors wrong: %v %v %v", cfg.colors.palette[15], cfg.colors.palette[3], cfg.colors.palette[5])
	}
	if cfg.pasteProtection || cfg.cursorBlink || cfg.backgroundOpacity != 0.5 {
		t.Fatalf("cursor/paste/opacity mismatch: %+v", cfg)
	}
	if cfg.paddingX != 12 || cfg.paddingY != 9 || cfg.paddingColor != "extend-always" {
		t.Fatalf("padding mismatch: %+v", cfg)
	}
	if cfg.rightClick != "copy-or-paste" || !cfg.middleClickPaste || cfg.scrollMultiplier != 1.5 {
		t.Fatalf("mouse/right-click mismatch: %+v", cfg)
	}
	if cfg.scrollback != 65536 || cfg.imageLimit != 67108864 {
		t.Fatalf("scrollback/image limit mismatch: %+v", cfg)
	}

	prefs := domain.DefaultPreferences()
	prefs.GhosttyConfig = raw
	opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})
	if opts.NoBlink != true || !opts.Transparent || opts.MiddleClickPaste != true {
		t.Fatalf("option bools mismatch: NoBlink=%v Transparent=%v MiddleClickPaste=%v", opts.NoBlink, opts.Transparent, opts.MiddleClickPaste)
	}
	if opts.Padding != (pluginterm.Padding{X: 12, Y: 9}) || opts.PaddingColor != pluginterm.PaddingExtendAlways {
		t.Fatalf("padding option = %+v color=%v", opts.Padding, opts.PaddingColor)
	}
	if opts.RightClick != pluginterm.RightClickCopyOrPaste {
		t.Fatalf("RightClick = %v, want CopyOrPaste", opts.RightClick)
	}
	if math.Abs(float64(opts.ScrollMultiplier.Precision-1.5)) > 1e-5 || math.Abs(float64(opts.ScrollMultiplier.Discrete-4.5)) > 1e-5 {
		t.Fatalf("ScrollMultiplier = %+v, want {1.5, 4.5}", opts.ScrollMultiplier)
	}
	if opts.Scrollback != 65536 || opts.ImageLimit != 67108864 {
		t.Fatalf("Scrollback=%d ImageLimit=%d", opts.Scrollback, opts.ImageLimit)
	}
	if opts.Font.Family != "JetBrains Mono" || math.Abs(float64(opts.Font.CellWidth-1.05)) > 1e-5 || math.Abs(float64(opts.Font.LineHeight-1.2)) > 1e-5 {
		t.Fatalf("Font options = %+v", opts.Font)
	}
	if opts.Theme == nil || opts.DarkTheme == nil {
		t.Fatal("expected non-nil themes with overrides")
	}
	for _, th := range []*pluginterm.Theme{opts.Theme, opts.DarkTheme} {
		if th.Foreground != *cfg.colors.foreground || th.Cursor != *cfg.colors.cursor || th.CursorText != *cfg.colors.cursorText ||
			th.SelectionText != *cfg.colors.selectionText || th.Selection != *cfg.colors.selection {
			t.Fatalf("theme color override missing: %+v", th)
		}
		// #44556680 alpha 0x80=128 * background-opacity 0.5 = 64.
		if th.Background.A != 64 || th.Background.R != 0x44 {
			t.Fatalf("background opacity alpha not multiplied onto base alpha: %+v", th.Background)
		}
		if th.Palette[0] != cfg.colors.palette[0] || th.Palette[15] != cfg.colors.palette[15] {
			t.Fatalf("palette override missing on theme")
		}
	}
}

func TestGhosttyConfigInvalidAndBoundaryValues(t *testing.T) {
	raw := []byte(`adjust-cell-width = 0.1
adjust-cell-height = 9
background-opacity = 0.01
window-padding-x = -4
window-padding-y = 99
palette = 16=#ffffff
palette = -1=#ffffff
palette = 2=#12345
palette = 1=#ffffff_extra
palette = 1 = #ffffff
palette = 3=#zzzzzz
foreground = 112233
background = #123
cursor-style-blink = maybe
clipboard-paste-protection = yes
middle-click-paste = 1
right-click-action = bogus
window-padding-color = rainbow
mouse-scroll-multiplier = -2
scrollback-limit = 100
image-storage-limit = abc
`)
	cfg := parseTerminalGhosttyConfig(raw)
	if cfg.cellWidth != 0 || cfg.lineHeight != 0 || cfg.backgroundOpacity != 1 {
		t.Fatalf("out-of-range scales must fall back to default: %v %v %v", cfg.cellWidth, cfg.lineHeight, cfg.backgroundOpacity)
	}
	if cfg.paddingX != 0 || cfg.paddingY != 0 {
		t.Fatalf("out-of-range padding must reset to 0: %v %v", cfg.paddingX, cfg.paddingY)
	}
	if cfg.colors.any() {
		t.Fatalf("invalid colors/palette must be ignored: %+v", cfg.colors)
	}
	if !cfg.pasteProtection || !cfg.cursorBlink || cfg.middleClickPaste || cfg.rightClick != "" || cfg.paddingColor != "" {
		t.Fatalf("invalid bool/enum values must keep defaults: %+v", cfg)
	}
	if cfg.scrollMultiplier != 0 || cfg.scrollback != 0 || cfg.imageLimit != 0 {
		t.Fatalf("invalid numeric limits must reset to default: %+v", cfg)
	}

	// image-storage-limit negative normalizes to -1 (refuse images); explicit 0 stays 0.
	if got := parseTerminalGhosttyConfig([]byte("image-storage-limit = -50\n")); got.imageLimit != -1 {
		t.Fatalf("negative image limit must normalize to -1, got %d", got.imageLimit)
	}
	if got := parseTerminalGhosttyConfig([]byte("image-storage-limit = 0\n")); !got.hasImageLimit || got.imageLimit != 0 {
		t.Fatalf("explicit image limit 0 mismatch: %+v", got)
	}
	if got := parseTerminalGhosttyConfig([]byte("scrollback-limit = 1024\n")); got.scrollback != 1024 {
		t.Fatalf("scrollback 1024 boundary must be accepted, got %d", got.scrollback)
	}
	// adjust-cell-width / height valid bounds.
	for _, tc := range []struct {
		text string
		cw   float32
		lh   float32
	}{
		{"adjust-cell-width = 50%\nadjust-cell-height = 250%", 0.5, 2.5},
		{"adjust-cell-width = 2.0\nadjust-cell-height = 0.5", 2.0, 0.5},
		{"adjust-cell-width = 0.49\nadjust-cell-height = 2.51", 0, 0},
	} {
		got := parseTerminalGhosttyConfig([]byte(tc.text))
		if got.cellWidth != tc.cw || got.lineHeight != tc.lh {
			t.Fatalf("%q -> cw=%v lh=%v, want %v %v", tc.text, got.cellWidth, got.lineHeight, tc.cw, tc.lh)
		}
	}
	// background-opacity bounds 0.1 and 1.0 accepted.
	for _, in := range []string{"0.1", "1.0", "50%"} {
		got := parseTerminalGhosttyConfig([]byte("background-opacity = " + in + "\n"))
		if got.backgroundOpacity <= 0 || got.backgroundOpacity > 1 {
			t.Fatalf("background-opacity %q -> %v", in, got.backgroundOpacity)
		}
	}
}

func TestBackgroundOpacityWithOpaqueBackground(t *testing.T) {
	prefs := domain.DefaultPreferences()
	prefs.GhosttyConfig = []byte("background = #102030\nbackground-opacity = 0.5\n")
	opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})
	if !opts.Transparent || !sameRGBA(opts.Theme.Background, 0x10, 0x20, 0x30, 128) || !sameRGBA(opts.DarkTheme.Background, 0x10, 0x20, 0x30, 128) {
		t.Fatalf("opaque bg alpha*0.5 expected 128: %+v", opts.Theme.Background)
	}
}

func TestFontFamilyRepeatedAndFontFeaturesAndPartialPadding(t *testing.T) {
	cfg := parseTerminalGhosttyConfig([]byte("font-family = Menlo\nfont-family = \"SF Mono\"\n"))
	if cfg.fontFamily != "Menlo, SF Mono" {
		t.Fatalf("repeated font-family must join as fallback list: %q", cfg.fontFamily)
	}
	prefs := domain.DefaultPreferences()
	prefs.GhosttyConfig = []byte("window-padding-x = 14\nwindow-padding-y = 0\n")
	if got := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs}).Padding; got != (pluginterm.Padding{X: 14, Y: 4}) {
		t.Fatalf("partial padding X only = %+v, want {14, 4}", got)
	}
	prefs.GhosttyConfig = []byte("window-padding-y = 11\n")
	if got := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs}).Padding; got != (pluginterm.Padding{X: 6, Y: 11}) {
		t.Fatalf("partial padding Y only = %+v, want {6, 11}", got)
	}
}

func TestResolveRightClickAndPaddingColorAndCursorStyle(t *testing.T) {
	rc := map[string]pluginterm.RightClickAction{
		"context-menu":   pluginterm.RightClickContextMenu,
		"paste":          pluginterm.RightClickPaste,
		"copy":           pluginterm.RightClickCopy,
		"copy-or-paste":  pluginterm.RightClickCopyOrPaste,
		"ignore":         pluginterm.RightClickIgnore,
		"":               pluginterm.RightClickContextMenu,
		"unknown-action": pluginterm.RightClickContextMenu,
	}
	for in, want := range rc {
		if got := resolveRightClick(in); got != want {
			t.Fatalf("resolveRightClick(%q) = %v, want %v", in, got, want)
		}
	}
	pc := map[string]pluginterm.PaddingColor{
		"background":    pluginterm.PaddingBackground,
		"extend":        pluginterm.PaddingExtend,
		"extend-always": pluginterm.PaddingExtendAlways,
		"":              pluginterm.PaddingBackground,
	}
	for in, want := range pc {
		if got := resolvePaddingColor(in); got != want {
			t.Fatalf("resolvePaddingColor(%q) = %v, want %v", in, got, want)
		}
	}
	if resolveCursorStyle(domain.TerminalCursorBar) != pluginterm.CursorBar ||
		resolveCursorStyle(domain.TerminalCursorUnderline) != pluginterm.CursorUnderline ||
		resolveCursorStyle(domain.TerminalCursorBlock) != pluginterm.CursorBlock {
		t.Fatal("cursor style mapping mismatch")
	}
	if resolveCopyOnSelect(true) != pluginterm.CopyOnSelectClipboard || resolveCopyOnSelect(false) != pluginterm.CopyOnSelectNone {
		t.Fatal("copy-on-select mapping mismatch")
	}
}

func TestResolveThemesAndColorOverrides(t *testing.T) {
	light, dark := resolveTerminalThemes("auto")
	if light != nil || dark != nil {
		t.Fatal("theme=auto without overrides must return nil, nil so MyGo follows window appearance")
	}
	cfg := parseTerminalGhosttyConfig([]byte("theme = auto\nbackground = #202124\n"))
	light, dark = resolveConfigThemes(cfg)
	if light == nil || dark == nil || light.Background != *cfg.colors.background || dark.Background != *cfg.colors.background {
		t.Fatalf("auto theme with background override must override both light/dark bases: %v %v", light, dark)
	}
	if light.Foreground != pluginterm.LightTheme().Foreground || dark.Foreground != pluginterm.DarkTheme().Foreground {
		t.Fatal("auto theme bases must retain LightTheme/DarkTheme foregrounds")
	}

	// Base theme struct must not be mutated by overrides.
	base := pluginterm.DarkTheme()
	beforeBg := base.Background
	op := applyColorOverrides(base, terminalColorOverrides{background: &s.Color{R: 1, G: 2, B: 3, A: 255}}, 0.5)
	if base.Background != beforeBg || op == base {
		t.Fatal("applyColorOverrides must copy, not mutate shared base theme")
	}

	if l, d := resolveTerminalThemes("nonexistent-tamigo-test-theme-zz9"); l == nil || d == nil || l.Background != tamigoTerminalTheme(false).Background {
		t.Fatal("unknown theme name must fall back to tamigo palette")
	}
	if names := pluginterm.GhosttyThemes(); len(names) > 0 {
		name := names[0]
		want, err := pluginterm.GhosttyTheme(name)
		if err == nil {
			l, d := resolveTerminalThemes(name)
			if l == nil || d == nil || l.Background != want.Background {
				t.Fatalf("GhosttyTheme(%q) not used by resolveTerminalThemes", name)
			}
		}
	}
	// Absolute theme file path.
	dir := t.TempDir()
	p := filepath.Join(dir, "custom-theme")
	if err := os.WriteFile(p, []byte("background = #0a0b0c\nforeground = #fafbfc\n"), 0o600); err == nil {
		l, d := resolveTerminalThemes(p)
		if l == nil || d == nil || !sameRGBA(l.Background, 0x0a, 0x0b, 0x0c, 255) {
			t.Fatalf("absolute Ghostty theme file path not resolved: %+v", l)
		}
	}
}

// Simulates the exact output of R3A's domain.UpdateGhosttySettings at non-default
// values and at defaults to guarantee cross-lane key/value compatibility.
func TestR3AFormattedGhosttyConfigRoundTrip(t *testing.T) {
	r3aOut := fmt.Sprintf(`theme = %s
cursor-style = %s
minimum-contrast = %s
clipboard-write = %s
copy-on-select = %s
macos-option-as-alt = %s
font-family = %s
font-feature = %s
adjust-cell-width = %s
adjust-cell-height = %s
foreground = %s
background = %s
cursor-color = %s
cursor-text = %s
selection-foreground = %s
selection-background = %s
palette = 1=%s
palette = 12=%s
cursor-style-blink = %s
background-opacity = %s
window-padding-x = %s
window-padding-y = %s
window-padding-color = %s
right-click-action = %s
middle-click-paste = %s
mouse-scroll-multiplier = %s
scrollback-limit = %d
image-storage-limit = %d
`, "dark", "underline", "2.5", "deny", "clipboard", "true",
		"JetBrains Mono, monospace", "calt=0, liga=0", "1.1", "1.25",
		"#d8dee9", "#2e3440", "#88c0d0", "#2e3440", "#e5e9f0", "#434c5e",
		"#bf616a", "#a3be8c",
		"false", "0.85", "10", "6", "extend", "paste", "true", "1.25",
		20971520, 1048576)

	prefs := domain.DefaultPreferences()
	prefs.GhosttyConfig = []byte(r3aOut)
	prefs.TerminalFontSize = 17
	opts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})

	if opts.Font.Family != "JetBrains Mono, monospace" || !slices.Equal(opts.Font.Features, []string{"calt=0", "liga=0"}) || opts.Font.Size != 17 {
		t.Fatalf("R3A font mapping mismatch: %+v", opts.Font)
	}
	if math.Abs(float64(opts.Font.CellWidth-1.1)) > 1e-5 || math.Abs(float64(opts.Font.LineHeight-1.25)) > 1e-5 {
		t.Fatalf("R3A cell multiplier mismatch: cw=%v lh=%v", opts.Font.CellWidth, opts.Font.LineHeight)
	}
	if !opts.NoBlink || opts.Cursor != pluginterm.CursorUnderline || opts.MinimumContrast != 2.5 || !opts.NoClipboardWrite ||
		opts.CopyOnSelect != pluginterm.CopyOnSelectClipboard || !opts.OptionAsAlt {
		t.Fatalf("R3A legacy/cursor flags mismatch")
	}
	if !opts.Transparent {
		t.Fatal("Transparent must be true when background-opacity < 1")
	}
	if opts.Theme.Background.A != uint8(math.Round(255*0.85)) {
		t.Fatalf("R3A background opacity alpha = %d, want %d", opts.Theme.Background.A, uint8(math.Round(255*0.85)))
	}
	if !sameRGBA(opts.Theme.Background, 0x2e, 0x34, 0x40, opts.Theme.Background.A) {
		t.Fatalf("R3A background RGB mismatch: %+v", opts.Theme.Background)
	}
	if opts.Padding != (pluginterm.Padding{X: 10, Y: 6}) || opts.PaddingColor != pluginterm.PaddingExtend ||
		opts.RightClick != pluginterm.RightClickPaste || !opts.MiddleClickPaste {
		t.Fatalf("R3A window/mouse options mismatch: pad=%+v color=%v rc=%v mid=%v", opts.Padding, opts.PaddingColor, opts.RightClick, opts.MiddleClickPaste)
	}
	if math.Abs(float64(opts.ScrollMultiplier.Precision-1.25)) > 1e-5 || math.Abs(float64(opts.ScrollMultiplier.Discrete-3.75)) > 1e-5 {
		t.Fatalf("R3A scroll multiplier = %+v", opts.ScrollMultiplier)
	}
	if opts.Scrollback != 20971520 || opts.ImageLimit != 1048576 {
		t.Fatalf("R3A limits mismatch: scrollback=%d image=%d", opts.Scrollback, opts.ImageLimit)
	}
	if !sameRGBA(opts.Theme.Palette[1], 0xbf, 0x61, 0x6a, 255) || !sameRGBA(opts.Theme.Palette[12], 0xa3, 0xbe, 0x8c, 255) {
		t.Fatalf("R3A palette entries not applied: %+v", opts.Theme.Palette[1])
	}

	// Now feed R3A defaults (what UpdateGhosttySettings writes when user only touches font-family):
	// zero values for padding/multipliers must not change MyGo's default look.
	prefs.GhosttyConfig = []byte(`theme = tamigo
cursor-style = block
minimum-contrast = 1
clipboard-write = deny
copy-on-select = false
macos-option-as-alt = false
font-family = Menlo
adjust-cell-width = 1
adjust-cell-height = 1
cursor-style-blink = true
background-opacity = 1
window-padding-x = 0
window-padding-y = 0
window-padding-color = background
right-click-action = context-menu
middle-click-paste = false
mouse-scroll-multiplier = 1
scrollback-limit = 10485760
image-storage-limit = 0
`)
	defOpts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: prefs})
	defPrefs := domain.DefaultPreferences()
	baseOpts := buildDesktopTerminalOptions(nil, RendererCallbacks{Prefs: defPrefs})
	if defOpts.Padding != baseOpts.Padding || defOpts.PaddingColor != baseOpts.PaddingColor ||
		defOpts.Transparent != baseOpts.Transparent || defOpts.NoBlink != baseOpts.NoBlink ||
		defOpts.RightClick != baseOpts.RightClick || defOpts.Scrollback != 10*1024*1024 ||
		defOpts.ImageLimit != baseOpts.ImageLimit || defOpts.ScrollMultiplier != (pluginterm.ScrollMultiplier{Precision: 1, Discrete: 3}) {
		t.Fatalf("R3A explicit default values altered terminal defaults: %+v vs %+v", defOpts, baseOpts)
	}
	// Scrollback 10485760 equals MyGo's default when Options.Scrollback==0 (terminal.go: 10<<20).
	// ScrollMultiplier{1,3} is identity in MyGo rows() (Precision>0 multiplies by 1, Discrete/3 = 1).
	if defOpts.Font.CellWidth != 1 || defOpts.Font.LineHeight != 1 || defOpts.Font.Family != "Menlo" {
		t.Fatalf("R3A font defaults mismatch: %+v", defOpts.Font)
	}
}

func TestBuildDesktopTerminalOptionsCallbacksAndFontPreservation(t *testing.T) {
	var zoomSteps int
	var zoomReset bool
	var searchGot TerminalSearchStatus
	cb := RendererCallbacks{
		Prefs: func() domain.Preferences {
			p := domain.DefaultPreferences()
			p.TerminalFontSize = 21
			p.GhosttyConfig = []byte("font-family = Fira Code\nfont-feature = calt, cv08\nadjust-cell-width = 1.08\nadjust-cell-height = 115%\n")
			return p
		}(),
		OnZoom:   func(steps int, reset bool) { zoomSteps, zoomReset = steps, reset },
		OnSearch: func(st TerminalSearchStatus) { searchGot = st },
	}
	opts := buildDesktopTerminalOptions(nil, cb)
	if opts.OnZoom == nil || !opts.OnZoom(pluginterm.Zoom{Steps: -2, Reset: true}) || zoomSteps != -2 || !zoomReset {
		t.Fatalf("OnZoom option bridge broken: steps=%d reset=%v", zoomSteps, zoomReset)
	}
	if opts.OnSearch == nil {
		t.Fatal("OnSearch must be wired when cb.OnSearch set")
	}
	opts.OnSearch(pluginterm.SearchStatus{Text: "err", Total: 5, Selected: 3, Searching: true})
	if searchGot.Text != "err" || searchGot.Total != 5 || searchGot.Selected != 3 || !searchGot.Searching {
		t.Fatalf("OnSearch bridge mismatch: %+v", searchGot)
	}
	if opts.Font.Size != 21 || opts.Font.Family != "Fira Code" || !slices.Equal(opts.Font.Features, []string{"calt", "cv08"}) {
		t.Fatalf("persisted font size not used in buildDesktopTerminalOptions: %+v", opts.Font)
	}

	// sameTerminalFont must be sensitive to every field that SetFont applies.
	last := opts.Font
	f2 := last
	f2.Size = 30
	if sameTerminalFont(last, f2) {
		t.Fatal("different sizes must not be sameTerminalFont")
	}
	f2 = last
	f2.CellWidth = 1.2
	if sameTerminalFont(last, f2) {
		t.Fatal("different CellWidth must not be sameTerminalFont")
	}
	f2 = last
	f2.Features = append([]string(nil), f2.Features[:1]...)
	if sameTerminalFont(last, f2) {
		t.Fatal("different Features must not be sameTerminalFont")
	}
}

func TestDesktopClipboardProtectionToggle(t *testing.T) {
	c := &desktopClipboard{}
	if !c.protectionEnabled() {
		t.Fatal("clipboard protection must be enabled by default")
	}
	c.setProtectionDisabled(true)
	if c.protectionEnabled() {
		t.Fatal("setProtectionDisabled(true) did not disable protection")
	}
	if c.requestPaste("echo a\necho b") {
		t.Fatal("requestPaste must return false when protection disabled")
	}
	c.setProtectionDisabled(false)
	// With no mounted view yet, requestPaste is a safe pass-through (returns false, never panics).
	if c.requestPaste("a\nb") {
		t.Fatal("unmounted clipboard view cannot present dialog; must not trap paste silently")
	}
}

// Real Ghostty VT + font + paste + search verification. Skipped unless
// MYGO_GHOSTTY_VT points to a cached libghostty-vt (never auto-downloads).
func TestDesktopGhosttyLivePreferencesAndPasteAndSearch(t *testing.T) {
	if os.Getenv("MYGO_GHOSTTY_VT") == "" {
		t.Skip("set MYGO_GHOSTTY_VT to a cached local library")
	}
	reader, writer := io.Pipe()
	t.Cleanup(func() { writer.Close() })
	conn := &clipboardTestConn{reader: reader, writer: writer}

	prefs := domain.DefaultPreferences()
	prefs.Locale = "en"
	prefs.TerminalFontSize = 14
	prefs.GhosttyConfig = []byte("font-family = Menlo\nfont-feature = calt, liga=0\nadjust-cell-width = 1.1\nadjust-cell-height = 1.15\n")

	renderer, err := newPlatformRenderer(conn, RendererCallbacks{Prefs: prefs})
	if err != nil {
		t.Fatal(err)
	}
	r := renderer.(*desktopGhosttyRenderer)
	t.Cleanup(func() { r.Close() })

	tt := ui.NewTester(func() {
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { r.Render() })
	}, 760, 500)
	t.Cleanup(tt.Close)
	tt.Frame()
	tt.Frame()

	// ApplyPreferences with a new font size must preserve Family/Features/CellWidth/LineHeight.
	p2 := prefs
	p2.TerminalFontSize = 20
	r.ApplyPreferences(p2)
	if r.lastFont.Size != 20 || r.lastFont.Family != "Menlo" ||
		!slices.Equal(r.lastFont.Features, []string{"calt", "liga=0"}) ||
		math.Abs(float64(r.lastFont.CellWidth-1.1)) > 1e-5 || math.Abs(float64(r.lastFont.LineHeight-1.15)) > 1e-5 {
		t.Fatalf("ApplyPreferences lost font fields: %+v", r.lastFont)
	}

	// Enable bracketed paste in VT emulator; clean single-line PasteText must be
	// wrapped by Ghostty (proving it does NOT raw-Send) without confirmation dialog.
	r.term.Feed([]byte("\x1b[?2004h"))
	if err := r.PasteText("ls -la"); err != nil {
		t.Fatal(err)
	}
	if !waitFrames(tt, func() bool { return conn.WrittenString() == "\x1b[200~ls -la\x1b[201~" }) {
		t.Fatalf("clean PasteText did not go through Ghostty bracketed paste: %q", conn.WrittenString())
	}
	if tt.HasText("Paste text that could run commands?") {
		t.Fatal("clean single-line paste must not show risk dialog")
	}

	// Risky multiline paste is held by confirmation and sends on Paste.
	r.PasteText("echo one\necho two")
	tt.Frame()
	if !tt.HasText("Paste text that could run commands?") {
		t.Fatalf("risky PasteText did not show confirmation: %v", tt.Texts())
	}
	if conn.WrittenString() != "\x1b[200~ls -la\x1b[201~" {
		t.Fatalf("risky paste leaked before confirmation: %q", conn.WrittenString())
	}
	clickClipboardButton(t, tt, "Paste")
	want := "\x1b[200~ls -la\x1b[201~\x1b[200~echo one\necho two\x1b[201~"
	if !waitFrames(tt, func() bool { return conn.WrittenString() == want }) {
		t.Fatalf("confirmed paste mismatch: %q want %q", conn.WrittenString(), want)
	}

	// Live toggle of clipboard-paste-protection=false bypasses confirmation immediately.
	p3 := p2
	p3.GhosttyConfig = append(append([]byte(nil), p2.GhosttyConfig...), []byte("\nclipboard-paste-protection = false\n")...)
	r.ApplyPreferences(p3)
	r.PasteText("a\nb")
	if !waitFrames(tt, func() bool { return conn.WrittenString() == want+"\x1b[200~a\nb\x1b[201~" }) {
		t.Fatalf("live paste-protection disable did not take effect: %q", conn.WrittenString())
	}

	// Search APIs against real Ghostty search engine.
	r.term.Feed([]byte("needle one\r\nneedle two\r\n"))
	tt.Frame()
	r.Search("needle")
	if !waitFrames(tt, func() bool { return !r.SearchStatus().Searching && r.SearchStatus().Total == 2 }) {
		t.Fatalf("Ghostty search did not find 2 matches: %+v", r.SearchStatus())
	}
	r.SearchNext()
	tt.Frame()
	st := r.SearchStatus()
	if st.Total != 2 {
		t.Fatalf("SearchNext lost total count: %+v", st)
	}
	r.SearchPrevious()
	r.EndSearch()
	tt.Frame()
	if r.SearchStatus().Text != "" && r.SearchStatus().Total != 0 {
		t.Fatalf("EndSearch did not clear search state: %+v", r.SearchStatus())
	}
}
