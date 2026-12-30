package app

import (
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	mnavParityEdgeWidth float32 = 16
	mnavParityEdgeSlop  float32 = 8
)

type mnavParitySwipeState struct {
	down         bool
	locked       bool
	cancelled    bool
	x0, y0       float32
	prevT, prevX float64
	lastT, lastX float64
}

func mnavParityAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func mnavParityEdgeEnabled(appLocked func() bool, canBack func() bool) func() bool {
	return func() bool {
		return canBack() && !theme.KeyboardShown() && !appLocked()
	}
}

// mnavParityEdgeStrip mounts the left-bezel strip once per shown lifetime.
// tryBack receives final dx and speed and must call the shared back handler
// only when thresholds pass. PointerCancel never triggers back.
func mnavParityEdgeStrip(app *state.AppState, mMode *ui.Signal[mobileMode], drag *ui.Animated, tryBack func(dx float32, vx float64, hasSpeed bool)) {
	st := &mnavParitySwipeState{}
	ui.OnCleanup(func() { drag.Jump(0) })
	uiCtx := ui.Current()
	// A popover menu's outside press dismisses it inside pointerDown before
	// hit-testing, then falls through to this strip in the same event. Swallow
	// only that press so dismissing a menu never doubles as an edge-swipe back.
	menuGuard := struct{ open, pending bool }{}
	ui.Watch(func() bool { return uiCtx.PopoverMenuOpen() }, func(open bool, _ bool) {
		if menuGuard.open && !open {
			menuGuard.pending = true
			uiCtx.Post(func() { menuGuard.pending = false })
		}
		menuGuard.open = open
	})
	ui.Box().Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Top(func() float32 {
			barH := theme.MobileBarHeight
			if theme.ShortWindow() {
				barH = theme.MobileBarShortHeight
			}
			return ui.Current().SafeArea().Get().Top + barH
		}),
		s.Bottom(func() float32 {
			reserve := float32(0)
			if mobileTabBarShown(app, mMode) {
				switch {
				case theme.ShortWindow():
					reserve = mobileTabBarShortHeight
				case theme.MobileGlass():
					reserve = mobileTabBarHeight + 2*mobileTabMargin
				default:
					reserve = mobileTabBarHeight
				}
			}
			return ui.Current().SafeArea().Get().Bottom + reserve
		}),
		s.Width(mnavParityEdgeWidth),
		s.ZIndex(5),
	).DragAxis(s.Horizontal).OnPointer(func(ev ui.PointerEvent) {
		if ev.Pointer == ui.PointerMouse && ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			*st = mnavParitySwipeState{}
			if menuGuard.pending {
				menuGuard.pending = false
				return
			}
			*st = mnavParitySwipeState{
				down: true, x0: ev.Window.X, y0: ev.Window.Y,
				prevT: ev.Time, prevX: float64(ev.Window.X), lastT: ev.Time, lastX: float64(ev.Window.X),
			}
		case ui.PointerMove:
			if !st.down || st.cancelled {
				return
			}
			dx := ev.Window.X - st.x0
			dy := ev.Window.Y - st.y0
			adx, ady := mnavParityAbs(dx), mnavParityAbs(dy)
			if !st.locked && ady >= mnavParityEdgeSlop && ady > adx*1.25 {
				st.cancelled = true
				return
			}
			if dx >= mnavParityEdgeSlop && adx >= ady*1.5 {
				st.locked = true
			}
			if st.locked && !ui.Untrack(uiCtx.Preferences).ReduceMotion {
				drag.Jump(max(0, min(dx, uiCtx.Size().Peek().Width)))
			}
			if ev.Time > 0 {
				if st.lastT > 0 && ev.Time > st.lastT {
					st.prevT, st.prevX = st.lastT, st.lastX
				}
				st.lastT, st.lastX = ev.Time, float64(ev.Window.X)
			}
		case ui.PointerCancel:
			drag.Set(0)
			*st = mnavParitySwipeState{}
		case ui.PointerRelease:
			drag.Set(0)
			if !st.down || st.cancelled {
				*st = mnavParitySwipeState{}
				return
			}
			dx := ev.Window.X - st.x0
			dy := ev.Window.Y - st.y0
			locked := st.locked || (dx >= mnavParityEdgeSlop && mnavParityAbs(dx) >= mnavParityAbs(dy)*1.5)
			vx, hasSpeed := float64(0), false
			lastT, lastX := st.lastT, st.lastX
			if ev.Time > 0 {
				lastT, lastX = ev.Time, float64(ev.Window.X)
			}
			if lastT > st.prevT && st.prevT > 0 {
				vx = (lastX - st.prevX) / ((lastT - st.prevT) / 1000.0)
				hasSpeed = true
			}
			*st = mnavParitySwipeState{}
			if !locked {
				return
			}
			tryBack(dx, vx, hasSpeed)
		}
	})
}

func mnavParityHeaderPolicyProvider(app *state.AppState, mMode *ui.Signal[mobileMode]) func() theme.MNavParityHeaderPolicy {
	openTerminals := &theme.MNavParityNavAction{
		Icon:  theme.IconSquareTerminal,
		Label: func() string { return app.T(i18n.KeyHomeOpenTerminals) },
		Enabled: func() bool {
			return len(app.Machines.Get()) > 0
		},
		OnClick: func() { RequestOpenTerminals() },
	}
	return func() theme.MNavParityHeaderPolicy {
		if mMode.Get() != mobileModeRoute {
			return theme.MNavParityHeaderPolicy{}
		}
		switch app.ActiveRoute.Get() {
		case state.RouteHome, state.RouteIdentities, state.RouteSnippets, state.RoutePortForward:
			return theme.MNavParityHeaderPolicy{PlainPrimary: true}
		case state.RouteServers:
			return theme.MNavParityHeaderPolicy{PlainPrimary: true, BeforePrimary: openTerminals}
		default:
			return theme.MNavParityHeaderPolicy{}
		}
	}
}
