package theme

import (
	"bytes"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestConfirmationMotion(t *testing.T) {
	for _, w := range []float32{360, 1024} {
		for _, reduce := range []bool{false, true} {
			req := ui.NewSignal[*Confirm](nil)
			tt := ui.NewTesterWith(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff")))
				ConfirmDialog(req)
			}, w, 690, ui.TesterOptions{ReduceMotion: reduce})
			defer tt.Close()
			tt.Frame()
			shade := func() uint8 { return tt.Image().RGBAAt(20, 30).R }
			titleY := func() float32 {
				r, ok := tt.Find("Motion test")
				if !ok {
					t.Fatal("dialog missing")
				}
				return r.Y
			}
			before := shade()
			req.Set(&Confirm{Title: "Motion test", Cancel: "Cancel", Action: "Remove", OnConfirm: func() { t.Fatal("unexpected action") }})
			tt.Frame()
			y0, entering := titleY(), shade()
			tt.Advance(250 * time.Millisecond)
			y1, shown := titleY(), shade()
			if err := tt.Click("Cancel"); err != nil {
				t.Fatal(err)
			}
			if req.Peek() != nil {
				t.Fatal("animation delayed cancellation")
			}
			leaving := shade()
			tt.Advance(200 * time.Millisecond)
			after := shade()
			t.Log(w, reduce, y0, y1, before, entering, shown, leaving, after)
			if before != after || shown >= before {
				t.Error("backdrop did not settle")
			}
			if reduce {
				if y0 != y1 || entering != shown || leaving != after {
					t.Error("unexpected motion")
				}
			} else if y0 <= y1 || entering <= shown || leaving <= shown || leaving >= after {
				t.Error("missing dialog transition")
			}
		}
	}
}

func TestButtonPressMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		clicks := 0
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff")), s.Padding(30)).Children(func() {
				Button("Press", ButtonPrimary, func() { clicks++ }).Label("target").Style(s.Width(200))
			})
		}, 600, 400, ui.TesterOptions{ReduceMotion: reduce})
		defer tt.Close()
		tt.Frame()
		bounds := func() ui.Rect {
			r, ok := tt.Find("target")
			if !ok {
				t.Fatal("missing button")
			}
			return r
		}
		r := bounds()
		p := r.Center()
		tt.MoveTo(p)
		tt.Advance(time.Second)
		pixel := func() uint8 { return tt.Image().RGBAAt(int(r.X+25), int(p.Y)).R }
		hover := pixel()
		tt.Press(p, 0)
		first := pixel()
		tt.Advance(150 * time.Millisecond)
		held := pixel()
		width := bounds().W
		tt.Release(p)
		released := pixel()
		tt.Advance(150 * time.Millisecond)
		t.Log(reduce, r, width, hover, first, held, released, pixel(), clicks)
		if clicks != 1 || held == hover || pixel() != hover {
			t.Error("press did not restore")
		}
		if reduce && (first != held || released != hover || width != r.W) {
			t.Error("unexpected transition")
		}
		if !reduce && (first == held || first == hover || released == hover || released == held || width != r.W) {
			t.Error("missing transition")
		}
		p.X = r.X + 0.5
		tt.Press(p, 0)
		tt.Advance(150 * time.Millisecond)
		tt.Release(p)
		if clicks != 2 {
			t.Error("missed button edge")
		}
	}
}

func TestPickerMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		selected := ui.NewSignal(0)
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Background(s.Hex("#111111"))).Children(func() {
				Picker(selected, []Option[int]{{Value: 0, Label: "First"}, {Value: 1, Label: "Second"}}).Style(s.Width(180))
			})
		}, 390, 640, ui.TesterOptions{ReduceMotion: reduce})
		defer tt.Close()
		tt.SetSystemMenus(false)
		tt.Frame()
		if err := tt.Click("First"); err != nil {
			t.Fatal(err)
		}
		option := func() ui.Rect {
			r, ok := tt.Find("Second")
			if !ok {
				t.Fatal("menu missing", tt.Texts())
			}
			return r
		}
		early := option()
		tt.Advance(250 * time.Millisecond)
		final := option()
		t.Log(reduce, early, final)
		if reduce && early.Y != final.Y || !reduce && early.Y >= final.Y {
			t.Error("wrong menu transition")
		}
		// The selection commits before the menu finishes fading out.
		sample := func() uint8 { return tt.Image().RGBAAt(int(final.X+final.W-12), int(final.Center().Y)).R }
		tt.MoveTo(final.Center())
		tt.Advance(time.Second)
		open := sample()
		tt.ClickAt(final.Center())
		exit := sample()
		if selected.Peek() != 1 {
			t.Fatal("selection delayed")
		}
		tt.Advance(200 * time.Millisecond)
		gone := sample()
		t.Log(reduce, open, exit, gone)
		if open == gone || (reduce && exit != gone) || (!reduce && (exit == open || exit == gone)) {
			t.Error("wrong menu exit")
		}
	}
}

func TestRingMotion(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		used, empty := ui.NewSignal(.12), ui.NewSignal(false)
		tt := ui.NewTesterWith(func() { RingGauge(used.Get, nil, empty.Get) }, 64, 64, ui.TesterOptions{ReduceMotion: reduce})
		tt.Advance(time.Second)
		used.Set(.87)
		tt.Frame()
		if !tt.HasExactText("87%") {
			t.Fatal("delayed CPU label")
		}
		tt.Advance(48 * time.Millisecond)
		mid := bytes.Clone(tt.Image().Pix)
		tt.Advance(time.Second)
		if bytes.Equal(mid, tt.Image().Pix) != reduce || tt.FrameRequested() {
			t.Fatalf("arc did not settle correctly, reduce=%v", reduce)
		}
		if !reduce {
			used.Set(.24)
			tt.Frame()
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			tt.Frame()
			stopped := bytes.Clone(tt.Image().Pix)
			tt.Advance(time.Second)
			if !bytes.Equal(stopped, tt.Image().Pix) || tt.FrameRequested() {
				t.Fatal("arc did not stop on Reduce Motion")
			}
		}
		empty.Set(true)
		tt.Frame()
		if !tt.HasExactText("—") {
			t.Fatal("stale CPU label")
		}
		tt.Close()
	}
}
