package theme

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Sample the painted center of a white page on black, away from the
// translating edges. This checks opacity independently of layout.
func TestMotionOpacity(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		key := ui.NewSignal(0)
		tt := ui.NewTesterWith(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#000000"))).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Hex("#ffffff")), DetailMotion(key.Get))
			})
		}, 100, 80, ui.TesterOptions{ReduceMotion: reduce})
		value := func() uint8 { return tt.Image().RGBAAt(50, 40).R }
		full := value()
		key.Set(1)
		tt.Frame()
		first := value()
		if full != 255 || (reduce && first != full) || (!reduce && (first < 153 || first >= full)) {
			t.Fatalf("reduce=%v mount=%v first=%v", reduce, full, first)
		}
		tt.Advance(32 * time.Millisecond)
		before := value()
		key.Set(2)
		tt.Frame()
		if after := value(); after < before {
			t.Errorf("rapid tap dimmed the page %v -> %v", before, after)
		}
		tt.Advance(56 * time.Millisecond)
		if got := value(); got != full {
			t.Errorf("fade did not finish independently of slide: %v", got)
		}
		key.Set(1)
		tt.Frame()
		if got := value(); got != full {
			t.Errorf("interrupted slide restarted the fade: %v", got)
		}
		tt.Close()
	}
}
