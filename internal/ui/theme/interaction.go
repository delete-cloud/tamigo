package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	pressDuration    = 90 * time.Millisecond
	menuDuration     = 150 * time.Millisecond
	menuExitDuration = 100 * time.Millisecond
)

// microEase covers most of its distance early, so feedback feels immediate.
var microEase = ui.CubicBezier(0.2, 0.75, 0.25, 1)

func motionAllowed() bool {
	return !ui.Current().Preferences().ReduceMotion
}

// PressMotion keeps the whole hit target stationary. A pressed scale also shrinks
// MyGo's hit bounds, cancelling presses near the edge of a button.
var PressMotion = s.When(motionAllowed,
	ui.Animate(&ui.Transition{
		Colors: true, Opacity: true,
		Animation: ui.Animation{Duration: pressDuration, Ease: microEase},
	}),
)

// MotionMenu adds a short fade and slide to a menu drawn by the app. Native
// menus ignore the style and keep the system's behavior. A nil build stays
// nil, so callers can still test for a missing menu.
func MotionMenu(build func(*ui.Menu)) func(*ui.Menu) {
	if build == nil {
		return nil
	}
	return func(m *ui.Menu) {
		// Untracked: a preference change must not rebuild an open menu.
		if !ui.Untrack(ui.Current().Preferences).ReduceMotion {
			m.Style(
				ui.Animate(&ui.Transition{
					Opacity:      true,
					Pose:         true,
					Animation:    ui.Animation{Duration: menuDuration, Ease: microEase},
					ExitDuration: menuExitDuration,
				}),
				s.Enter(s.Opacity(0), s.Y(-4)),
				s.Exit(s.Opacity(0), s.Y(-2)),
			)
		}
		build(m)
	}
}

// SelectionMotion only interpolates paint. Selection, hit testing and
// keyboard focus change immediately, even when rapidly switching rows.
var SelectionMotion = s.When(motionAllowed,
	ui.Animate(&ui.Transition{
		Colors: true, Opacity: true,
		Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: microEase},
	}),
)

// DialogMotion is applied to the panel so MyGo can pair the backdrop
// with it and manage focus independently of the outgoing visual.
func DialogMotion() s.Attr {
	if ui.Untrack(ui.Current().Preferences).ReduceMotion {
		return s.Of()
	}
	return s.Of(
		ui.Animate(&ui.Transition{Animation: DetailAnimation(160 * time.Millisecond), Opacity: true, Pose: true, ExitDuration: 100 * time.Millisecond}),
		s.Enter(s.Opacity(0.55), s.Y(10)),
		s.Exit(s.Opacity(0), s.Y(4)),
	)
}
