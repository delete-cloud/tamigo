package app

import (
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

const mnavParityMaxDepth = 16

// mnavParityNav owns the compact shell's push destinations. It is mutated only
// from route watchers and event handlers on the UI thread, never during render.
type mnavParityNav struct {
	app           *state.AppState
	mMode         *ui.Signal[mobileMode]
	origin        *ui.Signal[mobileOrigin]
	history       []mobileOrigin
	intentParent  *mobileOrigin
	popConsumeFor state.Route
	tabTarget     mobileOrigin // explicit bottom-bar action, consumed by the next page change
}

func mnavParityNewNav(app *state.AppState, mMode *ui.Signal[mobileMode], origin *ui.Signal[mobileOrigin]) *mnavParityNav {
	return &mnavParityNav{app: app, mMode: mMode, origin: origin}
}

func mnavParityDefaultOrigin(m mobileMode) mobileOrigin {
	if m == mobileModeMore || m == mobileModeSessions {
		return mobileOrigin{mode: m}
	}
	return mobileOrigin{mode: mobileModeRoute}
}

func (n *mnavParityNav) clearHistoryOnly() {
	n.history = nil
	n.tabTarget = mobileOrigin{}
	n.intentParent = nil
	n.popConsumeFor = ""
}

func (n *mnavParityNav) syncOriginLocked() {
	if len(n.history) > 0 {
		n.origin.Set(n.history[len(n.history)-1])
		return
	}
	if n.mMode.Peek() == mobileModeRoute {
		n.origin.Set(mobileOrigin{mode: mobileModeRoute, route: n.app.ActiveRoute.Peek()})
		return
	}
	n.origin.Set(mnavParityDefaultOrigin(n.mMode.Peek()))
}

func (n *mnavParityNav) canShellBack() bool {
	return n.mMode.Get() == mobileModeRoute && mobilePushed(n.app.ActiveRoute.Get())
}

func (n *mnavParityNav) open(from mobileMode, route state.Route) {
	n.tabTarget = mobileOrigin{}
	p := mobileOrigin{mode: from}
	if from == mobileModeRoute {
		p.route = n.app.ActiveRoute.Peek()
	}
	n.intentParent = &p
	n.origin.Set(p)
	if n.app.ActiveRoute.Peek() == route {
		n.intentParent = nil
		n.history = []mobileOrigin{p}
		n.mMode.Set(mobileModeRoute)
		return
	}
	n.app.Navigate(route)
}

// onRoute runs inside ui.Watch(app.ActiveRoute.Get, ...). Teardown guard stays
// in the caller before calling onRoute. It never calls AppState post methods.
func (n *mnavParityNav) onRoute(route, prev state.Route) {
	if n.popConsumeFor != "" {
		expected := n.popConsumeFor
		n.popConsumeFor = ""
		if route == expected {
			n.syncOriginLocked()
			n.mMode.Set(mobileModeRoute)
			return
		}
	}
	modeBefore := n.mMode.Peek()
	n.mMode.Set(mobileModeRoute)
	if !mobilePushed(route) {
		n.history = nil
		n.intentParent = nil
		n.origin.Set(mobileOrigin{mode: mobileModeRoute, route: route})
		return
	}
	if modeBefore == mobileModeRoute && route.IsSession() && prev.IsSession() && n.intentParent == nil {
		n.syncOriginLocked()
		return
	}
	if n.intentParent != nil {
		p := *n.intentParent
		n.intentParent = nil
		if p.mode != mobileModeRoute {
			n.history = []mobileOrigin{p}
		} else {
			n.pushHistoryLocked(p)
		}
		n.origin.Set(p)
		return
	}
	if modeBefore != mobileModeRoute {
		p := mobileOrigin{mode: modeBefore}
		n.history = []mobileOrigin{p}
		n.origin.Set(p)
		return
	}
	if prev == "" {
		n.history = nil
		n.origin.Set(mobileOrigin{mode: mobileModeRoute})
		return
	}
	p := mobileOrigin{mode: mobileModeRoute, route: prev}
	n.pushHistoryLocked(p)
	n.origin.Set(p)
}

func (n *mnavParityNav) pushHistoryLocked(p mobileOrigin) {
	n.history = append(n.history, p)
	if len(n.history) > mnavParityMaxDepth {
		n.history = append([]mobileOrigin(nil), n.history[len(n.history)-mnavParityMaxDepth:]...)
	}
}

// back performs the navigation portion of back. Modal/drawer precedence is
// handled by mnavParityBackHandler before calling back. Event handlers only.
func (n *mnavParityNav) back() {
	if n.mMode.Peek() != mobileModeRoute || !mobilePushed(n.app.ActiveRoute.Peek()) {
		return
	}
	n.tabTarget = mobileOrigin{}
	var to mobileOrigin
	if len(n.history) > 0 {
		to = n.history[len(n.history)-1]
		n.history = n.history[:len(n.history)-1]
	} else {
		to = n.origin.Peek().resolve(n.app.ActiveRoute.Peek())
	}
	to = to.resolve(n.app.ActiveRoute.Peek())
	if to.mode != mobileModeRoute {
		n.popConsumeFor = ""
		n.mMode.Set(to.mode)
		n.origin.Set(to)
		return
	}
	if to.route == "" {
		to.route = state.RouteHome
	}
	n.mMode.Set(mobileModeRoute)
	n.syncOriginLocked()
	if n.app.ActiveRoute.Peek() == to.route {
		n.popConsumeFor = ""
		return
	}
	n.popConsumeFor = to.route
	n.app.Navigate(to.route)
}

func (n *mnavParityNav) resetToHub(m mobileMode) {
	n.clearHistoryOnly()
	target := mobileOrigin{mode: m}
	n.tabTarget = target
	n.mMode.Set(m)
	n.origin.Set(target)
}

func (n *mnavParityNav) resetToTabRoot(route state.Route) {
	n.clearHistoryOnly()
	target := mobileOrigin{mode: mobileModeRoute, route: route}
	n.tabTarget = target
	n.origin.Set(target)
	if n.app.ActiveRoute.Peek() == route {
		n.mMode.Set(mobileModeRoute)
		return
	}
	// Keep a visible hub until onRoute receives the requested page. Revealing
	// its old underlying route first would also change the slide direction.
	n.app.Navigate(route)
}

func mnavParityPlainBack(cur state.Route, to mobileOrigin) bool {
	return cur == state.RouteTerminal && to.mode == mobileModeRoute && to.route != ""
}

// mnavParityBackHandler is the single shell back pipeline for chevron/shell
// back target, KeyEscape, KeyBack fallback, and edge-swipe release.
func (n *mnavParityNav) mnavParityBackHandler() {
	if n.app.Locked.Peek() {
		return
	}
	ctx := ui.Current()
	if ctx.PopoverMenuOpen() {
		return
	}
	snippetDrawer := terminal.Shared(n.app).SnippetDrawer
	if snippetDrawer != nil && snippetDrawer.Peek() {
		snippetDrawer.Set(false)
		return
	}
	if inner, ok := theme.MNavParityInnerBack(); ok && inner.Go != nil {
		inner.Go()
		return
	}
	n.back()
}
