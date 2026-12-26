package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PageShift describes the incoming content. Its zero value also cancels
// unfinished motion, for example when switching to a terminal.
type PageShift struct {
	offset ui.Point
	detail bool
}

func Rise() PageShift { return PageShift{offset: ui.Point{Y: 5}} }

func TabShift(forward bool) PageShift {
	return PageShift{offset: ui.Point{X: signedDistance(12, forward)}}
}

func DetailShift(forward bool) PageShift {
	return PageShift{offset: ui.Point{X: signedDistance(22, forward)}, detail: true}
}

func signedDistance(distance float32, forward bool) float32 {
	if forward {
		return distance
	}
	return -distance
}

func DetailAnimation(duration time.Duration) ui.Animation {
	return ui.Animation{Duration: duration, Ease: ui.CubicBezier(0.32, 0.72, 0, 1)}
}

// PageMotion animates only a change of navigation key. The existing page
// lifecycle, layout and focus stay independent of the paint-time tracks.
func PageMotion[K comparable](key func() K, shift func(from, to K) PageShift) s.Attr {
	ease := ui.CubicBezier(0.2, 0.75, 0.25, 1)
	standard := ui.Animation{Duration: 190 * time.Millisecond, Ease: ease}
	x, y := ui.NewAnimated(0, standard), ui.NewAnimated(0, standard)
	alpha := ui.NewAnimated(1, ui.Animation{Duration: 120 * time.Millisecond, Ease: ease})
	mounted := false
	ui.Watch(key, func(next, prev K) {
		// Watch also runs once at mount, including after a responsive remount.
		if !mounted {
			mounted = true
			return
		}
		d := shift(prev, next)
		if d == (PageShift{}) {
			x.Jump(0)
			y.Jump(0)
			alpha.Jump(1)
			return
		}
		// An interrupted slide keeps its current fade, even when the shorter
		// opacity track has already finished. Never dim twice on rapid taps.
		if x.Settled() && y.Settled() && alpha.Settled() {
			alpha.Jump(0.6)
			alpha.Set(1)
		}
		slide := standard
		if d.detail {
			slide = DetailAnimation(240 * time.Millisecond)
		}
		x.Jump(d.offset.X)
		y.Jump(d.offset.Y)
		x.Animate(0, slide)
		y.Animate(0, slide)
	})
	return s.Of(ui.LivePose(ui.AnimatedPose{X: x, Y: y}), ui.LiveOpacity(alpha))
}

func RevealMotion[K comparable](key func() K) s.Attr {
	return PageMotion(key, func(_, _ K) PageShift { return Rise() })
}

// A negative depth represents a wide layout, so resizing isn't navigation.
func DetailMotion(depth func() int) s.Attr {
	return PageMotion(depth, func(from, to int) PageShift {
		if from < 0 || to < 0 {
			return PageShift{}
		}
		return DetailShift(to > from)
	})
}
