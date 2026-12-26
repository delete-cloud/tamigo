package theme

import "github.com/egoist/mygo/ui"

// OpenTerminalsRequests increments to ask the app shell to present the
// multi-select "Open Terminals…" picker. Lives in theme so feature pages
// (Servers, Home, Snippets, Vault) can trigger it without importing app.
var OpenTerminalsRequests = ui.NewSignal(0)

// RequestOpenTerminals asks the shell to present the Open Terminals picker on the UI thread.
func RequestOpenTerminals() {
	OpenTerminalsRequests.Update(func(n int) int { return n + 1 })
}
