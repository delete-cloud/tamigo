//go:build !ios && !android

package settings

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep the native terminal plugin out of the mobile WebView dependency graph.
type previewTheme = pluginterm.Theme

func bundledThemeNames() []string { return pluginterm.GhosttyThemes() }

func platformPreviewTheme(name string, darkWin bool) *previewTheme {
	var base *previewTheme
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "tamigo":
		base = tamigoPreviewTheme(darkWin)
	case "auto", "system":
		if darkWin {
			base = pluginterm.DarkTheme()
		} else {
			base = pluginterm.LightTheme()
		}
	case "dark":
		base = pluginterm.DarkTheme()
	case "light":
		base = pluginterm.LightTheme()
	default:
		if bt, err := pluginterm.GhosttyTheme(strings.TrimSpace(name)); err == nil && bt != nil {
			base = bt
		} else {
			base = tamigoPreviewTheme(darkWin)
		}
	}
	return base
}

func renderKeyboardCategory(app *state.AppState, loc i18n.Locale) {
	type actionGroup struct {
		action pluginterm.Action
		binds  []pluginterm.Keybind
	}
	var groups []actionGroup
	for _, kb := range pluginterm.DefaultKeybinds() {
		idx := slices.IndexFunc(groups, func(g actionGroup) bool { return g.action == kb.Action })
		if idx < 0 {
			groups = append(groups, actionGroup{action: kb.Action, binds: []pluginterm.Keybind{kb}})
		} else {
			groups[idx].binds = append(groups[idx].binds, kb)
		}
	}

	shortcutRows := []func(){
		func() {
			ui.Column().Style(s.Width(s.Fill), s.PaddingY(theme.S3), s.Gap(theme.S2)).Children(func() {
				ui.Text(tLoc(app, loc, i18n.KeySettingsKeyboardShortcutsDesc)).Style(theme.FHelp, s.Width(s.Fill))
			})
		},
	}
	for _, g := range groups {
		grp := g
		shortcutRows = append(shortcutRows, func() {
			desc := ""
			perf := false
			for _, kb := range grp.binds {
				if kb.Performable {
					perf = true
					break
				}
			}
			if perf {
				desc = trLoc(loc, "Passes key to the program when the action cannot run.", "当动作无法执行时，按键会透传给终端程序。")
			}
			theme.FormRow(shortcutActionLabel(app, loc, grp.action), desc, func() {
				ui.Row().Style(s.Direction(s.Horizontal), s.Wrap(true), s.Gap(theme.S2), s.Align(s.Center), s.Justify(s.End)).Children(func() {
					for _, kb := range grp.binds {
						theme.KeyHint(formatKeybind(kb))
					}
				})
			})
		})
	}
	renderGroup(tLoc(app, loc, i18n.KeySettingsKeyboardShortcutsReadonly), func() {
		theme.Tag(tLoc(app, loc, i18n.KeySettingsBadgeReadOnly), "", theme.TagNeutral)
	}, shortcutRows...)

	renderGroup(trLoc(loc, "Modifier Keys", "修饰键"), nil,
		func() {
			renderGSSwitchRow(app, loc,
				"Option key as Alt / Meta", "Option 键作为 Alt / Meta",
				newSessionDesc(app, loc, "Use macOS Option as Alt/Meta in programs (macos-option-as-alt, default false).", "在程序中将 macOS Option 键作为 Alt/Meta（macos-option-as-alt，默认关闭）。"),
				func(gs domain.GhosttySettings) bool { return gs.OptionAsAlt },
				func(gs *domain.GhosttySettings, v bool) { gs.OptionAsAlt = v })
		},
	)
}

func shortcutActionLabel(app *state.AppState, loc i18n.Locale, a pluginterm.Action) string {
	var key i18n.Key
	switch a {
	case pluginterm.ActionCopy:
		key = i18n.KeySettingsShortcutCopy
	case pluginterm.ActionPaste:
		key = i18n.KeySettingsShortcutPaste
	case pluginterm.ActionSelectAll:
		key = i18n.KeySettingsShortcutSelectAll
	case pluginterm.ActionClearScreen:
		key = i18n.KeySettingsShortcutClear
	case pluginterm.ActionIncreaseFontSize:
		key = i18n.KeySettingsShortcutZoomIn
	case pluginterm.ActionDecreaseFontSize:
		key = i18n.KeySettingsShortcutZoomOut
	case pluginterm.ActionResetFontSize:
		key = i18n.KeySettingsShortcutZoomReset
	case pluginterm.ActionScrollPageUp:
		key = i18n.KeySettingsShortcutScrollPageUp
	case pluginterm.ActionScrollPageDown:
		key = i18n.KeySettingsShortcutScrollPageDown
	case pluginterm.ActionScrollToTop:
		key = i18n.KeySettingsShortcutScrollTop
	case pluginterm.ActionScrollToBottom:
		key = i18n.KeySettingsShortcutScrollBottom
	default:
		return fmt.Sprintf("Action %d", int(a))
	}
	return tLoc(app, loc, key)
}

func formatKeybind(kb pluginterm.Keybind) string {
	keyPart := keyDisplayName(kb.Key)
	if runtime.GOOS != "darwin" {
		var parts []string
		if kb.Mods&ui.Ctrl != 0 {
			parts = append(parts, "Ctrl")
		}
		if kb.Mods&ui.Alt != 0 {
			parts = append(parts, "Alt")
		}
		if kb.Mods&ui.Shift != 0 {
			parts = append(parts, "Shift")
		}
		if kb.Mods&ui.Super != 0 {
			parts = append(parts, "Super")
		}
		parts = append(parts, keyPart)
		return strings.Join(parts, "+")
	}
	var sb strings.Builder
	if kb.Mods&ui.Ctrl != 0 {
		sb.WriteString("⌃")
	}
	if kb.Mods&ui.Alt != 0 {
		sb.WriteString("⌥")
	}
	if kb.Mods&ui.Shift != 0 {
		sb.WriteString("⇧")
	}
	if kb.Mods&ui.Super != 0 {
		sb.WriteString("⌘")
	}
	sb.WriteString(keyPart)
	return sb.String()
}

func keyDisplayName(k ui.Key) string {
	switch k {
	case ui.KeyEqual:
		return "="
	case ui.KeyMinus:
		return "-"
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeySpace:
		return "Space"
	case ui.KeyEnter:
		return "Enter"
	case ui.KeyTab:
		return "Tab"
	case ui.KeyEscape:
		return "Esc"
	case ui.KeyBackspace:
		return "⌫"
	case ui.KeyDelete:
		return "⌦"
	case ui.KeyInsert:
		return "Ins"
	case ui.KeyPageUp:
		return "PgUp"
	case ui.KeyPageDown:
		return "PgDn"
	case ui.KeyHome:
		return "Home"
	case ui.KeyEnd:
		return "End"
	case ui.KeyLeft:
		return "←"
	case ui.KeyRight:
		return "→"
	case ui.KeyUp:
		return "↑"
	case ui.KeyDown:
		return "↓"
	case ui.Key0:
		return "0"
	}
	if k >= ui.KeyA && k <= ui.KeyZ {
		return string(rune('A' + (k - ui.KeyA)))
	}
	if k >= ui.Key0 && k <= ui.Key9 {
		return string(rune('0' + (k - ui.Key0)))
	}
	return fmt.Sprintf("Key %d", int(k))
}
