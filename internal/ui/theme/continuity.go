package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Indicator gives only the selected background a shared identity. The
// button, keyboard focus and hit bounds never leave their own slots.
func Indicator(group any, active func() bool, fill s.Color, radius float32) {
	type key struct{ group any }
	ui.Show(active, func() {
		ui.Box().IgnoreInput(true).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0),
			s.Background(fill), s.Radius(radius),
			ui.Animate(&ui.Transition{Match: key{group}, Position: true, Size: true, ScaleContent: true, Animation: ui.Animation{Duration: 185 * time.Millisecond, Ease: microEase}}))
	})
}

var SurfaceMotion = s.When(motionAllowed, ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: microEase}}))
var MeterMotion = s.When(motionAllowed, ui.Animate(&ui.Transition{Width: true, Colors: true, Animation: ui.Animation{Duration: 190 * time.Millisecond, Ease: microEase}}))

func Reflow(enabled func() bool) s.Attr {
	return s.When(func() bool { return motionAllowed() && enabled() }, ui.Animate(&ui.Transition{Position: true, Animation: DetailAnimation(190 * time.Millisecond)}))
}

// NoticeMotion is for transient, non-modal feedback only.
func NoticeMotion() s.Attr {
	if ui.Untrack(ui.Current().Preferences).ReduceMotion {
		return s.Of()
	}
	return s.Of(ui.Animate(&ui.Transition{Opacity: true, Pose: true, Animation: DetailAnimation(190 * time.Millisecond), ExitDuration: 130 * time.Millisecond}), s.Enter(s.Opacity(0), s.Y(7)), s.Exit(s.Opacity(0), s.Y(-4)))
}

// ItemMotion matches sessions across owner-list rebuilds. A keyed list can pass nil.
func ItemMotion(identity any) s.Attr {
	if ui.Untrack(ui.Current().Preferences).ReduceMotion {
		return s.Of()
	}
	return s.Of(ui.Animate(&ui.Transition{Match: identity, Position: true, Colors: true, Opacity: true, Pose: true, Animation: DetailAnimation(170 * time.Millisecond), ExitDuration: 110 * time.Millisecond}), s.Enter(s.Opacity(0.4), s.Scale(.95)), s.Exit(s.Opacity(0), s.Scale(.94)))
}

// LiftMenu lets the originating card follow its menu. Native menus retain
// their own feedback and never set PopoverMenuOpen.
func LiftMenu(row ui.Element, build func(*ui.Menu)) ui.Element {
	ctx := ui.Current()
	owner := ui.NewSignal(false)
	ui.Watch(ctx.PopoverMenuOpen, func(open, was bool) {
		if was && !open {
			owner.Set(false)
		}
	})
	row.Style(s.When(motionAllowed, ui.Animate(&ui.Transition{Pose: true, Shadow: true, Colors: true, Animation: DetailAnimation(170 * time.Millisecond)})),
		s.When(func() bool { return motionAllowed() && owner.Get() && ctx.PopoverMenuOpen() }, s.Scale(1.012), s.Y(-2), s.Shadow(s.BoxShadow{Y: 5, Blur: 18, Color: CCardShadow})))
	return row.ContextMenu(MotionMenu(func(m *ui.Menu) { owner.Set(true); build(m) }))
}

// Pulse only runs a frame clock while an operation is in flight.
func Pulse(active func() bool, child func()) {
	ui.Show(func() bool { return active() && motionAllowed() }, func() {
		phase := ui.Loop(1200*time.Millisecond, ui.Bounce(ui.EaseInOut))
		ui.Box().Style(s.Opacity(func() float32 { return .42 + .58*phase.Get() })).Children(child)
	}, child)
}

func HUDMotion() s.Attr {
	if ui.Untrack(ui.Current().Preferences).ReduceMotion {
		return s.Of()
	}
	return s.Of(ui.Animate(&ui.Transition{Opacity: true, Animation: DetailAnimation(200 * time.Millisecond), ExitDuration: 200 * time.Millisecond}), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)))
}

// ValueMotion eases in a new measurement without fabricating intermediate
// samples or delaying a change to an unknown or stale value.
func ValueMotion(value func() string) s.Attr {
	alpha := ui.NewAnimated(1, DetailAnimation(170*time.Millisecond))
	ui.Watch(value, func(current, previous string) {
		if previous == "" || current == "" || current == "—" || ui.Untrack(ui.Current().Preferences).ReduceMotion {
			alpha.Jump(1)
			return
		}
		alpha.Jump(.74)
		alpha.Set(1)
	})
	return ui.LiveOpacity(alpha)
}
