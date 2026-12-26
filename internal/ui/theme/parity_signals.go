package theme

import "github.com/egoist/mygo/ui"

// Cross-view UI action triggers shared by the shell, toolbars, and terminal.
// Increment on the UI thread to request the action; listeners subscribe with
// DynamicOn or Effect.
var (
	// FocusSearchRequests focuses the active page's toolbar search field (Cmd+F).
	FocusSearchRequests = ui.NewSignal(0)
	// ToggleSnippetPanelRequests toggles the terminal snippet panel (Opt+Cmd+S).
	ToggleSnippetPanelRequests = ui.NewSignal(0)
)
