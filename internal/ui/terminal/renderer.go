package terminal

import (
	"io"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/egoist/mygo/ui"
)

// PTYConn is the stream and resize contract required by terminal renderers.
// *internal/ssh.PTYSession implements this interface directly.
type PTYConn interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

// RendererCallbacks bridges terminal emulator events (OSC 7 directory changes,
// title updates, and session exit) back into the tab controller.
type RendererCallbacks struct {
	SessionID   string
	Local       bool
	Prefs       domain.Preferences
	PostFn      func(func())
	OnDirChange func(dir string)
	OnTitle     func(title string)
	OnExit      func(code int)
	// OnZoom reports terminal zoom gestures/keybinds (⌘=/⌘-/⌘0, Ctrl/⌘+wheel).
	// Returning handled in RendererFactory options stops the plugin from also
	// mutating its font directly; steps/reset are forwarded to the controller.
	OnZoom func(steps int, reset bool)
	// OnSearch reports live search match counts from the terminal emulator.
	OnSearch func(st TerminalSearchStatus)
	// ContextMenu appends Tamigo's items after the emulator's built-in menu items.
	ContextMenu func(m *ui.Menu)
}

// TerminalRenderer abstracts Desktop (Ghostty GPU) and Mobile (offline WebView)
// terminal rendering surfaces behind a uniform interface.
type TerminalRenderer interface {
	Render() ui.Element
	Write(data []byte) error
	Resize(cols, rows int) error
	Close() error
}

// FontSizeSetter is optionally implemented by renderers that support live font
// size updates from the Terminal toolbar (A− / A+).
type FontSizeSetter interface {
	SetFontSize(size float32)
}

// PreferencesApplier is optionally implemented by renderers that support live
// updates to terminal appearance/behavior preferences (font size, color theme,
// copy-on-select) when the user changes Settings.
type PreferencesApplier interface {
	ApplyPreferences(prefs domain.Preferences)
}

// RendererFactory creates a TerminalRenderer bound to conn.
// Defaults to newPlatformRenderer; injectable in headless unit tests.
type RendererFactory func(conn PTYConn, cb RendererCallbacks) (TerminalRenderer, error)

// TextPaster is optionally implemented by renderers that expose a protected
// paste path (bracketed paste + paste protection) for programmatic text pastes.
type TextPaster interface {
	PasteText(text string) error
}

// TerminalSearchStatus mirrors Ghostty's find status without binding callers
// to plugin types.
type TerminalSearchStatus struct {
	Text            string
	Total, Selected int
	Searching       bool
}

// TerminalSearcher is optionally implemented by renderers with native scrollback search.
type TerminalSearcher interface {
	Search(text string)
	SearchNext()
	SearchPrevious()
	EndSearch()
	SearchStatus() TerminalSearchStatus
}
