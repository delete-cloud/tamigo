package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CopyAction acknowledges the clipboard write only after the host confirms it.
func CopyAction[V ui.StringValue](label V, value func() string, report func(error)) ui.Element {
	return copyControl(label, value, report, false, nil)
}

func CopyIcon(label string, value func() string) ui.Element {
	return copyControl(label, value, nil, true, nil).Tooltip(label)
}

func copyControl[V ui.StringValue](label V, value func() string, report func(error), iconOnly bool, clearFeedback func()) ui.Element {
	ctx := ui.Current()
	copied := ui.NewSignal(false)
	var cancel func()
	var seq int
	reset := func() {
		seq++
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(reset)
	btn := ui.ButtonBase().Label(label)
	if iconOnly {
		btn.Style(buttonStyleFor(ButtonGhost, ButtonSmall), touchIconSm, s.Width(22), s.Height(22), s.Padding(0))
	} else {
		btn.Style(buttonStyleFor(ButtonSecondary, ButtonSmall), s.Direction(s.Horizontal), touchSmall)
	}
	return btn.OnClick(func() {
		reset()
		rev := seq
		copied.Set(false)
		if clearFeedback != nil {
			clearFeedback()
		}
		text := value()
		if text == "" {
			return
		}
		ctx.WriteClipboardThen(text, func(err error) {
			if rev != seq {
				return
			}
			if err == nil {
				copied.Set(true)
			}
			cancel = ctx.After(1500*time.Millisecond, func() {
				copied.Set(false)
				if clearFeedback != nil {
					clearFeedback()
				}
			})
			if report != nil {
				report(err)
			}
		})
	}).Children(func() {
		ui.DynamicOn(copied.Get, func(ok bool) {
			if ok {
				Icon(IconCheck, 12, CSuccess).Style(touchGlyphXS, NoticeMotion())
			} else {
				Icon(IconCopy, 12, s.Color{}).Style(touchGlyphXS)
			}
		})
		if !iconOnly {
			ui.Text(label).Style(s.SingleLine(true))
		}
	})
}

// Preview presents the list metadata immediately and may mount a read-only body.
type Preview struct {
	Icon                 IconName
	Title, Detail, Value string
	Body                 func()
}

func QuickLook(item *ui.Signal[*Preview], zh bool) {
	ui.DialogFor(item, func(p *Preview, panel ui.Element) {
		dismiss := func() { item.Set(nil) }
		panel.OverlayShortcut(0, ui.KeySpace, dismiss).Style(DialogMotion(), s.Width(s.Fill), s.MaxWidth(460), s.MaxHeight(s.Fill), s.Padding(20), s.Gap(14), s.Radius(18), s.Background(CSurfaceSolid))
		close, copyTitle, done, failed := "Close", "Copy", "Copied", "Copy failed"
		if zh {
			close, copyTitle, done, failed = "关闭", "复制", "已复制", "复制失败"
		}
		ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Width(s.Fill)).Children(func() {
			Icon(p.Icon, 20, CAccent)
			ui.Text(p.Title).Style(FBodyStrong, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			IconButton(IconX, close, ButtonGhost, ButtonSmall, dismiss)
		})
		ui.Text(p.Value).Style(FBody, s.Width(s.Fill), s.MaxLines(4))
		ui.Text(p.Detail).Style(FHelp, s.Width(s.Fill), s.MaxLines(3))
		if p.Body != nil {
			p.Body()
		}
		feedback := ui.NewSignal("")
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			copyControl(func() string {
				if msg := feedback.Get(); msg != "" {
					return msg
				}
				return copyTitle
			}, func() string { return p.Value }, func(err error) {
				if err == nil {
					feedback.Set(done)
				} else {
					feedback.Set(failed)
				}
			}, false, func() { feedback.Set("") })
		})
	})
}
