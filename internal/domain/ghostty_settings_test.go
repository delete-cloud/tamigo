package domain

import (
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
