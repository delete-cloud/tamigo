//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"fmt"
	"sync"

	pluginterm "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// desktopGhosttyRenderer wraps MyGo's Ghostty GPU terminal plugin for desktop OSes.
type desktopGhosttyRenderer struct {
	term *pluginterm.Terminal
	once sync.Once
}

// newPlatformRenderer constructs a Ghostty GPU terminal view attached to conn,
// wired with OSC 7 working-directory tracking and strict OSC 52 clipboard-read denial.
func newPlatformRenderer(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error) {
	if conn == nil {
		return nil, fmt.Errorf("terminal: PTY connection must not be nil")
	}

	fontSize := float32(cb.Prefs.TerminalFontSize)
	if fontSize <= 0 {
		fontSize = 13
	}

	opts := pluginterm.Options{
		Conn: conn,
		Font: pluginterm.Font{
			Size: fontSize,
		},
		// OSC 52 clipboard guard: allow program writes if needed, strictly deny silent reads.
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

func (r *desktopGhosttyRenderer) Close() error {
	var err error
	r.once.Do(func() {
		if r.term != nil {
			err = r.term.Close()
		}
	})
	return err
}
