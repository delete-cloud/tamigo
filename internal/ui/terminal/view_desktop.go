//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"fmt"
	"strings"
	"sync"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// desktopGhosttyRenderer wraps MyGo's Ghostty GPU terminal plugin for desktop OSes.
type desktopGhosttyRenderer struct {
	term              *pluginterm.Terminal
	once              sync.Once
	clipboard         desktopClipboard
	setClipboardWrite func(bool)
}

// tamigoTerminalTheme builds Tamigo's default Ghostty palette using concrete
// sRGB colors. plugins/terminal pushes VT colors (Foreground, Background,
// Cursor, Palette) via raw Color.R/G/B without resolving style.LightDark or
// style.Palette tokens; keeping every field concrete avoids blacked-out ANSI
// colors and stays independent of painter internals.
func tamigoTerminalTheme(dark bool) *pluginterm.Theme {
	bg := s.Hex("#16171A")
	if dark {
		bg = s.Hex("#121316")
	}
	return &pluginterm.Theme{
		Foreground: theme.CTerminalFg,
		Background: bg,
		Cursor:     theme.CTerminalCursor,
		CursorText: bg,
		Selection:  s.RGBA(0x85, 0x83, 0xFF, 0.35),
		Palette: [16]s.Color{
			s.Hex("#2E3138"),      // 0 black (distinct from dark terminal background)
			theme.CTerminalRed,    // 1 red
			theme.CTerminalGreen,  // 2 green
			theme.CTerminalYellow, // 3 yellow
			theme.CTerminalBlue,   // 4 blue
			s.Hex("#9B8CFF"),      // 5 magenta (indigo-violet)
			s.Hex("#56C7E8"),      // 6 cyan
			theme.CTerminalFg,     // 7 white
			theme.CTerminalMuted,  // 8 bright black
			s.Hex("#FF948C"),      // 9 bright red
			s.Hex("#7BE09B"),      // 10 bright green
			s.Hex("#F3D382"),      // 11 bright yellow
			s.Hex("#99C9FF"),      // 12 bright blue
			theme.CTerminalCursor, // 13 bright magenta
			s.Hex("#82DCF5"),      // 14 bright cyan
			theme.COnAccent,       // 15 bright white
		},
	}
}

func resolveTerminalThemes(themeName string) (light, dark *pluginterm.Theme) {
	switch strings.ToLower(strings.TrimSpace(themeName)) {
	case "", "tamigo":
		return tamigoTerminalTheme(false), tamigoTerminalTheme(true)
	case "auto", "system":
		// Returning nil, nil instructs MyGo's Ghostty view to follow the window's
		// light/dark appearance automatically via LightTheme / DarkTheme.
		return nil, nil
	case "dark":
		t := pluginterm.DarkTheme()
		return t, t
	case "light":
		t := pluginterm.LightTheme()
		return t, t
	default:
		if th, err := pluginterm.GhosttyTheme(strings.TrimSpace(themeName)); err == nil && th != nil {
			return th, th
		}
		return tamigoTerminalTheme(false), tamigoTerminalTheme(true)
	}
}

func resolveCursorStyle(style domain.TerminalCursorStyle) pluginterm.CursorStyle {
	switch style {
	case domain.TerminalCursorBar:
		return pluginterm.CursorBar
	case domain.TerminalCursorUnderline:
		return pluginterm.CursorUnderline
	default:
		return pluginterm.CursorBlock
	}
}

func resolveCopyOnSelect(enabled bool) pluginterm.CopyOnSelect {
	if enabled {
		return pluginterm.CopyOnSelectClipboard
	}
	return pluginterm.CopyOnSelectNone
}

func buildDesktopTerminalOptions(conn PTYConn, cb RendererCallbacks) pluginterm.Options {
	fontSize := float32(cb.Prefs.TerminalFontSize)
	if fontSize <= 0 {
		fontSize = 13
	}
	gs := domain.ParseGhosttySettings(cb.Prefs.GhosttyConfig)
	lightTheme, darkTheme := resolveTerminalThemes(gs.Theme)

	return pluginterm.Options{
		Conn:             conn,
		ShellIntegration: cb.Local,
		Font: pluginterm.Font{
			Size: fontSize,
		},
		Theme:           lightTheme,
		DarkTheme:       darkTheme,
		Cursor:          resolveCursorStyle(gs.CursorStyle),
		MinimumContrast: gs.MinimumContrast,
		OptionAsAlt:     gs.OptionAsAlt,
		CopyOnSelect:    resolveCopyOnSelect(gs.CopyOnSelect),
		// OSC 52 clipboard guard: strictly deny silent reads; deny writes by default
		// unless explicitly enabled by the user in Terminal settings.
		NoClipboardWrite: !gs.AllowClipboardWrite,
		ClipboardRead:    pluginterm.ClipboardDeny,
		OnDirChange: func(dir string) {
			if cb.OnDirChange != nil {
				cb.OnDirChange(dir)
			}
		},
		OnTitle: func(title string) {
			if cb.OnTitle != nil {
				cb.OnTitle(title)
			}
		},
		OnExit: func(code int) {
			if cb.OnExit != nil {
				cb.OnExit(code)
			}
		},
	}
}

// newPlatformRenderer constructs a Ghostty GPU terminal view attached to conn
// (or a native local shell PTY when cb.Local is true), wired with OSC 7
// working-directory tracking, Ghostty theme/cursor preferences, and strict
// OSC 52 clipboard guards.
func newPlatformRenderer(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
	if conn == nil && !cb.Local {
		return nil, fmt.Errorf("terminal: PTY connection must not be nil")
	}

	opts := buildDesktopTerminalOptions(conn, cb)
	r := &desktopGhosttyRenderer{}
	r.clipboard.chinese = cb.Prefs.Locale == "zh-CN"
	opts.OnPaste = r.clipboard.onPaste
	onExit := opts.OnExit
	opts.OnExit = func(code int) {
		r.clipboard.stop()
		onExit(code)
	}
	if conn != nil {
		ready := make(chan struct{})
		defer close(ready)
		opts.Conn = desktopStartupConn{conn, ready}
	}
	term, err := pluginterm.New(opts)
	if err != nil {
		return nil, fmt.Errorf("terminal: init Ghostty view: %w", err)
	}
	r.term = term
	r.setClipboardWrite = observeBlockedWrites(term, r.clipboard.blocked)
	return r, nil
}

func (r *desktopGhosttyRenderer) Render() ui.Element {
	el := pluginterm.View(r.term).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))
	el.Focus()
	r.clipboard.render(r.term.Paste)
	return el
}

func (r *desktopGhosttyRenderer) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	r.term.Send(data)
	return nil
}

func (r *desktopGhosttyRenderer) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return fmt.Errorf("terminal: invalid size %dx%d", cols, rows)
	}
	r.term.Resize(cols, rows)
	return nil
}

func (r *desktopGhosttyRenderer) SetFontSize(size float32) {
	if r.term == nil || size <= 0 {
		return
	}
	r.term.SetFont(pluginterm.Font{Size: size})
}

func (r *desktopGhosttyRenderer) ApplyPreferences(prefs domain.Preferences) {
	if r.term == nil {
		return
	}
	if prefs.TerminalFontSize >= 8 && prefs.TerminalFontSize <= 48 {
		r.term.SetFont(pluginterm.Font{Size: float32(prefs.TerminalFontSize)})
	}
	gs := domain.ParseGhosttySettings(prefs.GhosttyConfig)
	lightTheme, darkTheme := resolveTerminalThemes(gs.Theme)
	r.term.SetTheme(lightTheme, darkTheme)
	r.term.SetMinimumContrast(gs.MinimumContrast)
	r.term.SetCopyOnSelect(resolveCopyOnSelect(gs.CopyOnSelect))
	r.clipboard.chinese = prefs.Locale == "zh-CN"
	if r.setClipboardWrite != nil {
		r.setClipboardWrite(gs.AllowClipboardWrite)
		if gs.AllowClipboardWrite {
			r.clipboard.dismiss(false)
		}
	}
}

func (r *desktopGhosttyRenderer) Close() error {
	var err error
	r.once.Do(func() {
		r.clipboard.stop()
		if r.term != nil {
			err = r.term.Close()
		}
	})
	return err
}
