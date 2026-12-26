//go:build ios || android

package settings

import (
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Wide mobile windows can show the settings preview. Use local colors without
// loading Ghostty's desktop-only theme catalog or changing the stored theme.
type previewTheme struct {
	Foreground, Background, Cursor, CursorText, Selection, SelectionText s.Color
	Palette                                                              [16]s.Color
}

func bundledThemeNames() []string { return nil }

func platformPreviewTheme(name string, darkWin bool) *previewTheme {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "light":
		darkWin = false
	case "dark":
		darkWin = true
	case "auto", "system":
	default:
		return tamigoPreviewTheme(darkWin)
	}
	th := ui.LightTheme()
	if darkWin {
		th = ui.DarkTheme()
	}
	return &previewTheme{Foreground: th.Text, Background: th.Background, Palette: tamigoPreviewTheme(darkWin).Palette}
}

// Match the commands registered by mobileWebViewRenderer.Render.
func renderKeyboardCategory(app *state.AppState, loc i18n.Locale) {
	mod := "Ctrl+"
	if ui.Cmd == ui.Super {
		mod = "⌘"
	}
	renderGroup(tLoc(app, loc, i18n.KeySettingsKeyboardShortcutsReadonly), nil,
		func() {
			theme.FormRow(tLoc(app, loc, i18n.KeySettingsShortcutCopy), "", func() { theme.KeyHint(mod + "C") })
		},
		func() {
			theme.FormRow(tLoc(app, loc, i18n.KeySettingsShortcutSelectAll), "", func() { theme.KeyHint(mod + "A") })
		},
	)
}
