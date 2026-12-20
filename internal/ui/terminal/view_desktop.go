//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"fmt"
	"sync"

	"github.com/delete-cloud/tamigo/internal/ui/theme"
	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// desktopGhosttyRenderer wraps MyGo's Ghostty GPU terminal plugin for desktop OSes.
type desktopGhosttyRenderer struct {
	term *pluginterm.Terminal
	once sync.Once
}

func tamigoTerminalTheme() *pluginterm.Theme {
	return &pluginterm.Theme{
		Foreground: theme.CTerminalFg,
		Background: theme.CTerminalBg,
		Cursor:     theme.CTerminalCursor,
		CursorText: theme.CTerminalBg,
		Selection:  theme.CAccent.Alpha(0.35),
		Palette: [16]s.Color{
			theme.CTerminalBg,     // 0 black
			theme.CTerminalRed,    // 1 red
			theme.CTerminalGreen,  // 2 green
			theme.CTerminalYellow, // 3 yellow
			theme.CTerminalBlue,   // 4 blue
			theme.CAccent,         // 5 magenta (indigo)
			theme.CSeries2,        // 6 cyan
			theme.CTerminalFg,     // 7 white
			theme.CTerminalMuted,  // 8 bright black
			theme.CTerminalRed,    // 9 bright red
			theme.CTerminalGreen,  // 10 bright green
			theme.CTerminalYellow, // 11 bright yellow
			theme.CTerminalBlue,   // 12 bright blue
			theme.CTerminalCursor, // 13 bright magenta
			theme.CSeries2,        // 14 bright cyan
			theme.COnAccent,       // 15 bright white
		},
	}
}

// newPlatformRenderer constructs a Ghostty GPU terminal view attached to conn
// (or a native local shell PTY when cb.Local is true), wired with OSC 7
// working-directory tracking and strict OSC 52 clipboard-read denial.
func newPlatformRenderer(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
	if conn == nil && !cb.Local {
		return nil, fmt.Errorf("terminal: PTY connection must not be nil")
	}

	fontSize := float32(cb.Prefs.TerminalFontSize)
	if fontSize <= 0 {
		fontSize = 13
	}

	termTheme := tamigoTerminalTheme()
	opts := pluginterm.Options{
		Conn:             conn,
		ShellIntegration: cb.Local,
		Font: pluginterm.Font{
			Size: fontSize,
		},
		Theme:     termTheme,
		DarkTheme: termTheme,
		// OSC 52 clipboard guard: strictly deny silent reads; writes follow user preference.
		ClipboardRead: pluginterm.ClipboardDeny,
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

	term, err := pluginterm.New(opts)
	if err != nil {
		return nil, fmt.Errorf("terminal: init Ghostty view: %w", err)
	}
	return &desktopGhosttyRenderer{term: term}, nil
}

func (r *desktopGhosttyRenderer) Render() ui.Element {
	el := pluginterm.View(r.term).Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1))
	el.Focus()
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

func (r *desktopGhosttyRenderer) Close() error {
	var err error
	r.once.Do(func() {
		if r.term != nil {
			err = r.term.Close()
		}
	})
	return err
}
