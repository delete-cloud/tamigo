//go:build !ios && !android

package settings

import (
	"github.com/delete-cloud/tamigo/internal/domain"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	"strings"
	"testing"
)

func TestSettingsKeyboardReadOnlyNoFreeTextKeybinds(t *testing.T) {
	app := newTestApp(t, nil)
	tt := newParitySettingsTester(t, app, 1280, 820, false)
	clickSettingsLabel(t, tt, "Keyboard")

	if !tt.HasExactText("Built-in Shortcuts (Read-only)") || !tt.HasExactText("Read-only") || !tt.HasExactText("Modifier Keys") {
		t.Fatalf("keyboard read-only structure missing: %v", tt.Texts())
	}
	if hasPreviewMounted(tt) {
		t.Fatal("keyboard category must not show preview")
	}
	binds := pluginterm.DefaultKeybinds()
	if len(binds) == 0 {
		t.Fatal("DefaultKeybinds returned empty")
	}
	texts := tt.Texts()
	for _, kb := range binds {
		hint := formatKeybind(kb)
		if hint == "" {
			t.Fatalf("empty formatted keybind for %+v", kb)
		}
		found := false
		for _, s := range texts {
			if s == hint {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("keybind hint %q not rendered", hint)
		}
	}

	// No free-text inputs on keyboard shortcuts section: hex/font labels absent.
	for _, inputLbl := range []string{"Font family input", "Foreground hex value", "Palette 3 hex value"} {
		if err := tt.Focus(inputLbl); err == nil {
			t.Fatalf("unexpected text input %q focusable on keyboard page", inputLbl)
		}
	}

	// Option-as-Alt is a real persisted Ghostty setting.
	clickSettingsLabel(t, tt, "Option key as Alt / Meta")
	if gs := domain.ParseGhosttySettings(app.Preferences.Peek().GhosttyConfig); !gs.OptionAsAlt {
		t.Fatal("OptionAsAlt did not persist true")
	}
	if !strings.Contains(string(app.Preferences.Peek().GhosttyConfig), "macos-option-as-alt = true") {
		t.Fatalf("macos-option-as-alt line missing: %q", app.Preferences.Peek().GhosttyConfig)
	}
	assertNoReactiveBugs(t, tt)
}
