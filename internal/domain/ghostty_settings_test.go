package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestGhosttySettingsParseAndUpdatePreservesCustomLines(t *testing.T) {
	// Empty config yields secure defaults (OSC 52 clipboard write denied, minimum-contrast off).
	def := ParseGhosttySettings(nil)
	if def.Theme != "tamigo" || def.CursorStyle != TerminalCursorBlock || def.MinimumContrast != 1 || def.AllowClipboardWrite || def.CopyOnSelect || def.OptionAsAlt {
		t.Fatalf("unexpected defaults: %+v", def)
	}

	raw := []byte("# User custom config\nbackground-opacity = 0.9\ntheme = Dracula\n")
	updated := UpdateGhosttySettings(raw, func(gs *GhosttySettings) {
		gs.Theme = "Catppuccin Mocha"
		gs.CursorStyle = TerminalCursorBar
		gs.MinimumContrast = 3
		gs.AllowClipboardWrite = true
		gs.CopyOnSelect = true
		gs.OptionAsAlt = true
	})

	text := string(updated)
	if !strings.Contains(text, "# User custom config") || !strings.Contains(text, "background-opacity = 0.9") {
		t.Fatalf("custom user lines were lost:\n%s", text)
	}
	if strings.Contains(text, "Dracula") {
		t.Fatalf("old theme value should have been replaced:\n%s", text)
	}

	parsed := ParseGhosttySettings(updated)
	if parsed.Theme != "Catppuccin Mocha" || parsed.CursorStyle != TerminalCursorBar || parsed.MinimumContrast != 3 || !parsed.AllowClipboardWrite || !parsed.CopyOnSelect || !parsed.OptionAsAlt {
		t.Fatalf("round-trip mismatch: %+v", parsed)
	}

	// Out-of-range minimum-contrast values are clamped to [1, 21].
	if got := ParseGhosttySettings([]byte("minimum-contrast = 0.5\n")).MinimumContrast; got != 1 {
		t.Fatalf("low minimum-contrast = %v, want 1", got)
	}
	if got := ParseGhosttySettings([]byte("minimum-contrast = 99\n")).MinimumContrast; got != 21 {
		t.Fatalf("high minimum-contrast = %v, want 21", got)
	}

	// Verify GhosttyConfig survives PreferencesToSyncItems -> ApplySyncItemsToPreferences.
	prefs := DefaultPreferences()
	prefs.GhosttyConfig = updated
	items := PreferencesToSyncItems(prefs)
	restored := ApplySyncItemsToPreferences(DefaultPreferences(), items)
	if string(restored.GhosttyConfig) != string(updated) {
		t.Fatalf("synced GhosttyConfig mismatch:\ngot:  %q\nwant: %q", restored.GhosttyConfig, updated)
	}
}

func TestGhosttySettingsNewKeysDefaultsAndRoundTrip(t *testing.T) {
	def := DefaultGhosttySettings()
	if def.FontFamily != "" || def.FontFeatures != "" || def.CellWidth != 1 || def.CellHeight != 1 {
		t.Fatalf("font defaults: %+v", def)
	}
	if def.Foreground != "" || def.Background != "" || def.CursorColor != "" || def.CursorText != "" ||
		def.SelectionText != "" || def.SelectionBackground != "" || def.Palette != [16]string{} {
		t.Fatalf("color defaults: %+v", def)
	}
	if !def.CursorBlink || def.BackgroundOpacity != 1 || def.WindowPaddingX != 0 || def.WindowPaddingY != 0 ||
		def.WindowPaddingColor != "background" || def.RightClickAction != "context-menu" ||
		def.MiddleClickPaste || def.MouseScrollMultiplier != 1 ||
		def.ScrollbackLimit != 10*1024*1024 || def.ImageStorageLimit != 0 {
		t.Fatalf("behavior defaults: %+v", def)
	}

	raw := []byte("# keep comment\nunknown-option = keep-me\nfont-family = JetBrains Mono, Symbols Nerd Font\ncursor-style-blink = false\n")
	updated := UpdateGhosttySettings(raw, func(gs *GhosttySettings) {
		gs.FontFeatures = "calt=0, liga=0"
		gs.CellWidth = 1.05
		gs.CellHeight = 1.1
		gs.Foreground = "#AABBCC"
		gs.Background = "#112233"
		gs.CursorColor = "#223344"
		gs.CursorText = "#334455"
		gs.SelectionText = "#445566"
		gs.SelectionBackground = "#55667780"
		gs.WindowPaddingColor = "extend-always"
		gs.RightClickAction = "copy-or-paste"
		gs.MiddleClickPaste = true
		gs.MouseScrollMultiplier = 1.5
		gs.ScrollbackLimit = 20 * 1024 * 1024
		gs.ImageStorageLimit = 64 * 1024 * 1024
		gs.BackgroundOpacity = 0.85
		gs.WindowPaddingX = 8
		gs.WindowPaddingY = 6
	})
	text := string(updated)
	for _, want := range []string{
		"# keep comment", "unknown-option = keep-me",
		"font-family = JetBrains Mono, Symbols Nerd Font",
		"font-feature = calt=0, liga=0",
		"adjust-cell-width = 1.05",
		"adjust-cell-height = 1.1",
		"foreground = #aabbcc",
		"background = #112233",
		"cursor-color = #223344",
		"cursor-text = #334455",
		"selection-foreground = #445566",
		"selection-background = #55667780",
		"cursor-style-blink = false",
		"background-opacity = 0.85",
		"window-padding-x = 8",
		"window-padding-y = 6",
		"window-padding-color = extend-always",
		"right-click-action = copy-or-paste",
		"middle-click-paste = true",
		"mouse-scroll-multiplier = 1.5",
		"scrollback-limit = 20971520",
		"image-storage-limit = 67108864",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}

	p := ParseGhosttySettings(updated)
	if p.FontFamily != "JetBrains Mono, Symbols Nerd Font" || p.FontFeatures != "calt=0, liga=0" ||
		p.CellWidth != 1.05 || p.CellHeight != 1.1 ||
		p.Foreground != "#aabbcc" || p.Background != "#112233" || p.CursorColor != "#223344" || p.CursorText != "#334455" ||
		p.SelectionText != "#445566" || p.SelectionBackground != "#55667780" ||
		p.CursorBlink || p.BackgroundOpacity != 0.85 || p.WindowPaddingX != 8 || p.WindowPaddingY != 6 ||
		p.WindowPaddingColor != "extend-always" || p.RightClickAction != "copy-or-paste" ||
		!p.MiddleClickPaste || p.MouseScrollMultiplier != 1.5 || p.ScrollbackLimit != 20*1024*1024 || p.ImageStorageLimit != 64*1024*1024 {
		t.Fatalf("round-trip mismatch: %+v", p)
	}

	// Clearing optional values removes their lines from the config.
	cleared := string(UpdateGhosttySettings(updated, func(gs *GhosttySettings) {
		gs.FontFamily = ""
		gs.FontFeatures = ""
		gs.Foreground = ""
		gs.Background = ""
	}))
	for _, gone := range []string{"font-family =", "font-feature =", "foreground =", "background ="} {
		for _, line := range strings.Split(cleared, "\n") {
			if strings.HasPrefix(line, gone) {
				t.Errorf("expected %q line removed when reset to default, got %q", gone, line)
			}
		}
	}
	pc := ParseGhosttySettings([]byte(cleared))
	if pc.FontFamily != "" || pc.FontFeatures != "" || pc.Foreground != "" || pc.Background != "" {
		t.Fatalf("cleared values not default: %+v", pc)
	}
}

func TestGhosttySettingsPercentFormsAndInvalidFallbacks(t *testing.T) {
	raw := []byte(strings.Join([]string{
		"adjust-cell-width = 105%",
		"adjust-cell-height = 110%",
		"background-opacity = 85%",
		"mouse-scroll-multiplier = 150%",
		"window-padding-x = 200%", // 2.0 in [0,32]
	}, "\n"))
	p := ParseGhosttySettings(raw)
	if p.CellWidth != 1.05 || p.CellHeight != 1.1 || p.BackgroundOpacity != 0.85 || p.MouseScrollMultiplier != 1.5 || p.WindowPaddingX != 2 {
		t.Fatalf("percent parse mismatch: %+v", p)
	}

	bad := ParseGhosttySettings([]byte(strings.Join([]string{
		"adjust-cell-width = 99",
		"adjust-cell-height = abc",
		"background-opacity = 0",
		"window-padding-x = -3",
		"window-padding-y = 50",
		"mouse-scroll-multiplier = 0",
		"foreground = blue",
		"cursor-color = #12",
		"cursor-style-blink = maybe",
		"window-padding-color = weird",
		"right-click-action = nope",
		"middle-click-paste = maybe",
		"scrollback-limit = 512",
		"image-storage-limit = notanumber",
		"palette = 16=#ffffff",
		"palette = -1=#ffffff",
		"palette = 3=nothex",
		"palette = 3=#123456",
		"palette = 4=zzzzzz",
	}, "\n")))
	d := DefaultGhosttySettings()
	if bad.CellWidth != d.CellWidth || bad.CellHeight != d.CellHeight || bad.BackgroundOpacity != d.BackgroundOpacity ||
		bad.WindowPaddingX != 0 || bad.WindowPaddingY != 0 || bad.MouseScrollMultiplier != d.MouseScrollMultiplier ||
		bad.Foreground != "" || bad.CursorColor != "" || !bad.CursorBlink ||
		bad.WindowPaddingColor != "background" || bad.RightClickAction != "context-menu" || bad.MiddleClickPaste ||
		bad.ScrollbackLimit != d.ScrollbackLimit || bad.ImageStorageLimit != 0 {
		t.Fatalf("invalid values did not fall back to defaults: %+v", bad)
	}
	if bad.Palette[3] != "#123456" {
		t.Fatalf("palette index 3 valid value lost: %q", bad.Palette[3])
	}
	if bad.Palette[4] != "" || bad.Palette[16-1] != "" || bad.Palette[0] != "" {
		t.Fatalf("palette invalid entries leaked: %v", bad.Palette[:6])
	}

	// Update also sanitizes out-of-range struct values written by callers.
	sanitized := ParseGhosttySettings(UpdateGhosttySettings(nil, func(gs *GhosttySettings) {
		gs.CellWidth = 0.1
		gs.CellHeight = 99
		gs.BackgroundOpacity = 2
		gs.MouseScrollMultiplier = -5
		gs.WindowPaddingColor = "bad"
		gs.RightClickAction = "bad"
		gs.ImageStorageLimit = -50
		gs.Foreground = "not-a-color"
	}))
	if sanitized.CellWidth != 1 || sanitized.CellHeight != 1 || sanitized.BackgroundOpacity != 1 ||
		sanitized.MouseScrollMultiplier != 1 || sanitized.WindowPaddingColor != "background" ||
		sanitized.RightClickAction != "context-menu" || sanitized.ImageStorageLimit != -1 || sanitized.Foreground != "" {
		t.Fatalf("Update sanitize mismatch: %+v", sanitized)
	}
	// Negative ImageStorageLimit and zero ScrollbackLimit semantics.
	img := ParseGhosttySettings(UpdateGhosttySettings(nil, func(gs *GhosttySettings) {
		gs.ImageStorageLimit = 512 * 1024 * 1024
	}))
	if img.ImageStorageLimit != 512*1024*1024 {
		t.Fatalf("ImageStorageLimit = %d, want 536870912", img.ImageStorageLimit)
	}
}

func TestGhosttySettingsPaletteIndicesDoNotOverwriteEachOther(t *testing.T) {
	var lines []string
	var want [16]string
	lines = append(lines, "# user palette", "cursor-click-to-move = true")
	for i := 0; i < 16; i++ {
		hex := fmt.Sprintf("#%02x%02x%02x", i*16, 255-i*10, i+30)
		want[i] = hex
		// Deliberately interleave out-of-order indices like Ghostty configs do.
	}
	for i := 15; i >= 0; i-- {
		lines = append(lines, fmt.Sprintf("palette = %d=%s", i, want[i]))
	}
	raw := []byte(strings.Join(lines, "\n") + "\n")
	got := ParseGhosttySettings(raw)
	if got.Palette != want {
		t.Fatalf("palette parse cross-indexed:\ngot  %v\nwant %v", got.Palette, want)
	}

	updated := UpdateGhosttySettings(raw, func(gs *GhosttySettings) {
		gs.Palette[5] = "#010203"
		gs.Palette[0] = ""
		gs.Palette[15] = "#FFEEDD"
	})
	text := string(updated)
	if !strings.Contains(text, "# user palette") || !strings.Contains(text, "cursor-click-to-move = true") {
		t.Fatalf("unknown lines/comments lost:\n%s", text)
	}
	// Old repeated palette lines must all be replaced (not 16 stale + new appended).
	if n := strings.Count(text, "palette ="); n != 15 {
		t.Fatalf("palette line count = %d, want 15:\n%s", n, text)
	}
	// Verify strict ascending index order in output.
	lastIdx := -1
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "palette = ") {
			var idx int
			if _, err := fmt.Sscanf(line, "palette = %d=", &idx); err != nil {
				t.Fatalf("parse output line %q: %v", line, err)
			}
			if idx <= lastIdx {
				t.Fatalf("palette indices out of order: %d after %d", idx, lastIdx)
			}
			lastIdx = idx
		}
	}
	reparsed := ParseGhosttySettings(updated)
	want[5] = "#010203"
	want[0] = ""
	want[15] = "#ffeedd"
	if reparsed.Palette != want {
		t.Fatalf("palette update mismatch:\ngot  %v\nwant %v", reparsed.Palette, want)
	}
}

func TestGhosttySettingsLegacySixKeysExactFormatAndSync(t *testing.T) {
	raw := []byte("# mine\nkeybind = super+t=new_tab\nfont-family-bold = Bold Mono\n")
	out := UpdateGhosttySettings(raw, func(gs *GhosttySettings) {
		gs.Theme = "Dracula"
		gs.CursorStyle = TerminalCursorUnderline
		gs.MinimumContrast = 2.5
		gs.AllowClipboardWrite = true
		gs.CopyOnSelect = true
		gs.OptionAsAlt = true
		gs.FontFamily = "Fira Code, Menlo"
		gs.Palette[0] = "#000001"
	})
	text := string(out)
	for _, line := range []string{
		"# mine", "keybind = super+t=new_tab", "font-family-bold = Bold Mono",
		"theme = Dracula", "cursor-style = underline", "minimum-contrast = 2.5",
		"clipboard-write = allow", "copy-on-select = clipboard", "macos-option-as-alt = true",
		"font-family = Fira Code, Menlo", "palette = 0=#000001",
	} {
		if !strings.Contains(text, line) {
			t.Fatalf("missing exact legacy/managed line %q:\n%s", line, text)
		}
	}

	prefs := DefaultPreferences()
	if err := prefs.Validate(); err != nil {
		t.Fatalf("DefaultPreferences().Validate(): %v", err)
	}
	prefs.GhosttyConfig = out
	prefs.TerminalFontSize = 16
	restored := ApplySyncItemsToPreferences(DefaultPreferences(), PreferencesToSyncItems(prefs))
	if string(restored.GhosttyConfig) != string(out) || restored.TerminalFontSize != 16 {
		t.Fatalf("sync round-trip mismatch")
	}
	if err := restored.Validate(); err != nil {
		t.Fatalf("restored.Validate(): %v", err)
	}
}
