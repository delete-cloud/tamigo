package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Unexported constants: keep the mswipeParity prefix for every unexported name.
const (
	mswipeParityDefaultActionWidth float32 = 88
	mswipeParityFullSwipeOvershoot float32 = 24
	mswipeParityFullSwipeFlingVel  float32 = -900
)

// MSwipeAction is one contextual action button revealed by swiping a row.
// Tamio's Servers buttons are text-only; Icon is optional for future callers.
type MSwipeAction struct {
	Label      string
	Icon       IconName
	Background s.Color
	Foreground s.Color
	Width      float32
	OnTap      func()
}

// MSwipeRowOptions configures MSwipeRow.
//
// Trailing order matches UIKit's UISwipeActionsConfiguration.actions:
// Trailing[0] is the OUTERMOST button (furthest right on LTR) and the target of
// a full left swipe (performsFirstActionWithFullSwipe). The strip lays out
// Trailing in reverse so Trailing[len-1] sits adjacent to the row content.
// Leading order also starts from the outermost edge: Leading[0] is leftmost.
type MSwipeRowOptions struct {
	ID          string
	OpenRowID   *ui.Signal[string] // shared per list: only one row stays open
	Leading     []MSwipeAction
	Trailing    []MSwipeAction
	FullSwipe   bool
	Background  s.Color // opaque foreground background; zero defaults to Palette.Surface
	Radius      float32 // outer clip radius (0 inside CardChrome, RadiusLG on standalone rows)
	Disabled    func() bool
	ContextMenu func(m *ui.Menu)
	Content     func() // foreground row content builder
}

// MSwipeRow renders a stationary button strip under an opaque sliding foreground.
// Closed buttons are unmounted via ui.Show so Find/Texts/Click cannot reach them.
func MSwipeRow(o MSwipeRowOptions) ui.Element {
	lw := float32(0)
	for _, a := range o.Leading {
		w := a.Width
		if w <= 0 {
			w = mswipeParityDefaultActionWidth
		}
		lw += w
	}
	tw := float32(0)
	for _, a := range o.Trailing {
		w := a.Width
		if w <= 0 {
			w = mswipeParityDefaultActionWidth
		}
		tw += w
	}
	openRowID := o.OpenRowID
	if openRowID == nil {
		openRowID = ui.NewSignal("")
	}
	offset := ui.NewSignal(ui.Point{})
	shown := ui.NewSignal(ui.Point{})

	clearShared := func() {
		if openRowID.Peek() == o.ID {
			openRowID.Set("")
		}
	}
	closeRow := func() {
		offset.Set(ui.Point{})
		clearShared()
	}
	runAction := func(a MSwipeAction) {
		closeRow()
		if a.OnTap != nil {
			a.OnTap()
		}
	}
	isDisabled := func() bool { return o.Disabled != nil && o.Disabled() }

	// Open-one-at-a-time and close on list reset. Compute always reads openRowID.Get().
	ui.Watch(func() string { return openRowID.Get() }, func(cur string, _ string) {
		if cur != o.ID && offset.Peek().X != 0 {
			offset.Set(ui.Point{})
		}
	})
	// Close when entering batch-selection mode. Compute reads openRowID.Get() first.
	ui.Watch(func() bool {
		_ = openRowID.Get()
		return isDisabled()
	}, func(dis bool, _ bool) {
		if dis && offset.Peek().X != 0 {
			offset.Set(ui.Point{})
			clearShared()
		}
	})

	bounds := &ui.Rect{X: -tw, Y: 0, W: lw + tw, H: 0}
	snapTo := func(x float32) float32 {
		if lw > 0 && x >= lw/2 {
			return lw
		}
		if tw > 0 && x <= -tw/2 {
			return -tw
		}
		return 0
	}

	bg := o.Background
	if !bg.IsSet() {
		bg = s.Palette.Surface
	}

	outer := ui.Row().Style(
		s.Position(s.Relative),
		s.Width(s.Fill),
		s.Overflow(s.Clip),
		s.Radius(o.Radius),
	)
	if o.ContextMenu != nil {
		outer = LiftMenu(outer, o.ContextMenu)
	}
	return outer.Children(func() {
		// Stationary strips behind the opaque foreground. Each side's buttons only
		// mount once that side is visually revealed, so closed rows expose nothing.
		if lw > 0 {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Width(lw)).Children(func() {
				ui.Show(func() bool { return shown.Get().X > 0.5 }, func() {
					for _, a := range o.Leading {
						act := a
						mswipeParityActionButton(act, runAction)
					}
				})
			})
		}
		if tw > 0 {
			ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(0), s.Width(tw)).Children(func() {
				ui.Show(func() bool { return shown.Get().X < -0.5 }, func() {
					for i := len(o.Trailing) - 1; i >= 0; i-- {
						act := o.Trailing[i]
						mswipeParityActionButton(act, runAction)
					}
				})
			})
		}

		fg := ui.Row().Style(
			s.Position(s.Relative),
			s.Width(s.Fill),
			s.Shrink(0),
			s.Background(bg),
		).Draggable(offset, ui.DraggableOptions{
			Axis:   s.Horizontal,
			Bounds: bounds,
			Rigid:  false,
			Shown:  shown,
			Snap: func(p ui.Point) ui.Point {
				if isDisabled() {
					return ui.Point{}
				}
				return ui.Point{X: snapTo(p.X), Y: p.Y}
			},
			OnDragEnd: func(v ui.Point) {
				x := shown.Peek().X
				// Full swipe performs the outermost action (Trailing[0] on left swipe,
				// Leading[0] on right swipe) and snaps the row closed, like Mail/Tamio
				// where Delete then asks for confirmation.
				if o.FullSwipe && !isDisabled() {
					if tw > 0 && (x <= -(tw+mswipeParityFullSwipeOvershoot) || (x <= -tw && v.X <= mswipeParityFullSwipeFlingVel)) {
						runAction(o.Trailing[0])
						return
					}
					if lw > 0 && (x >= lw+mswipeParityFullSwipeOvershoot || (x >= lw && v.X >= -mswipeParityFullSwipeFlingVel)) {
						runAction(o.Leading[0])
						return
					}
				}
				if isDisabled() {
					closeRow()
					return
				}
				rest := offset.Peek().X // Draggable sets offset to snapped target before OnDragEnd.
				if rest > 0.5 || rest < -0.5 {
					if openRowID.Peek() != o.ID {
						openRowID.Set(o.ID)
					}
				} else {
					clearShared()
				}
			},
		})
		fg.Children(func() {
			if o.Content != nil {
				o.Content()
			}
			// Tap-catcher lives INSIDE the sliding foreground: it never covers the
			// revealed buttons, moves with fg, and makes one tap close the row.
			ui.Show(func() bool { x := shown.Get().X; return x > 0.5 || x < -0.5 }, func() {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Top(0),
					s.Left(0),
					s.Right(0),
					s.Bottom(0),
					s.Background(s.Transparent),
				).OnClick(closeRow)
			})
		})
	})
}

func mswipeParityActionButton(a MSwipeAction, run func(MSwipeAction)) {
	w := a.Width
	if w <= 0 {
		w = mswipeParityDefaultActionWidth
	}
	bg := a.Background
	if !bg.IsSet() {
		bg = CDanger
	}
	fg := a.Foreground
	if !fg.IsSet() {
		fg = COnAccent
	}
	ui.ButtonBase().Label(a.Label).Style(
		s.Width(w),
		s.Height(s.Fill),
		s.MinHeight(56),
		s.Shrink(0),
		s.Direction(s.Horizontal),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Gap(S1),
		s.PaddingX(S2),
		s.Background(bg),
		s.BorderWidth(0),
		s.Cursor(s.CursorPointer),
	).OnClick(func() { run(a) }).Children(func() {
		if a.Icon != "" {
			Icon(a.Icon, 18, fg)
		}
		ui.Text(a.Label).Style(s.FontSize(17), s.FontWeight(s.Regular), s.TextColor(fg), s.MaxLines(2))
	})
}

// MSwipeConfirm mirrors Tamio's UIBridge.requiresConfirmation alert: Title is the
// message, Message is informative, Action is confirmTitle (never "Delete…").
type MSwipeConfirm struct {
	Title       string
	Message     string
	Cancel      string
	Action      string
	Destructive bool
	OnConfirm   func()
}

// MSwipeConfirmDialog mounts a modal confirmation dialog without editing
// theme/confirm.go. Destructive actions use ButtonDanger; non-destructive ones
// (Duplicate, Forget Host Key) use ButtonPrimary. Mount once per page/list.
func MSwipeConfirmDialog(req *ui.Signal[*MSwipeConfirm]) {
	ui.DialogFor(req, func(c *MSwipeConfirm, panel ui.Element) {
		panel.Style(DialogMotion(), s.Width(s.Fill), s.MaxWidth(400), s.Padding(S5), s.Gap(S4), s.Background(CSurfaceSolid), s.Radius(RadiusCard))
		ui.Column().Style(s.Width(s.Fill), s.Gap(S2)).Children(func() {
			ui.Text(c.Title).Style(s.FontSize(17), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text), s.MaxLines(3))
			if c.Message != "" {
				ui.Text(c.Message).Style(FBody, s.TextColor(s.Palette.TextMuted))
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(S2), s.Wrap(true)).Children(func() {
			Button(c.Cancel, ButtonSecondary, func() { req.Set(nil) })
			variant := ButtonPrimary
			if c.Destructive {
				variant = ButtonDanger
			}
			Button(c.Action, variant, func() {
				if req.Peek() != c {
					return
				}
				req.Set(nil)
				if c.OnConfirm != nil {
					c.OnConfirm()
				}
			})
		})
	})
}
