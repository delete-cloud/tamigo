package servers

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Check the first painted frame without moving the pointer off the row.
// A correct selection signal alone doesn't guarantee visible feedback.
func TestServerRowSelectionVisibleUnderPointer(t *testing.T) {
	for _, dark := range []bool{false, true} {
		app := newTestApp(t)
		m := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "192.0.2.10", RemotePort: "22", Attachment: map[string]string{"auth": "none"}}
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
		tt := ui.NewTesterWith(mountServersWithTheme(app, dark), 1280, 820, ui.TesterOptions{Dark: dark})
		defer tt.Close()
		tt.Frame()
		r, ok := tt.Find(m.Name)
		if !ok {
			t.Fatal("missing server row")
		}
		// Sample the empty space just to the right of the name.
		fill := func() color.RGBA { return tt.Image().RGBAAt(int(r.X+r.W+8), int(r.Center().Y)) }
		tt.MoveTo(r.Center())
		tt.Advance(200 * time.Millisecond)
		hover := fill()
		tt.ClickAt(r.Center())
		clicked := fill()
		tt.Advance(200 * time.Millisecond)
		selected := fill()
		tt.MoveTo(ui.Point{})
		tt.Advance(200 * time.Millisecond)
		if clicked == hover || clicked == selected || selected == hover || fill() != selected {
			t.Errorf("dark=%v hover=%v click=%v selected=%v after pointer left=%v", dark, hover, clicked, selected, fill())
		}
		assertHealthy(t, tt)
	}
}

// Sample an empty strip through the rows. A crossfade can light up the
// endpoints, but cannot carry a single row of color across this strip.
func TestServerHighlightSlides(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		app := newTestApp(t)
		for _, name := range []string{"alpha", "beta", "charlie", "delta"} {
			if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: name, RemoteAddress: name + ".test", RemotePort: "22"}); err != nil {
				t.Fatal(err)
			}
		}
		tt := ui.NewTesterWith(mountServersWithTheme(app, false), 1280, 820, ui.TesterOptions{ReduceMotion: reduce})
		defer tt.Close()
		tt.Frame()
		find := func(name string) ui.Rect {
			r, ok := tt.Find(name)
			if !ok {
				t.Fatal("missing", name)
			}
			return r
		}
		a, b, d := find("alpha"), find("beta"), find("delta")
		x := int(a.X + a.W + 70)
		step := int(b.Y - a.Y)
		first, last := int(a.Center().Y), int(d.Center().Y)
		tt.ClickAt(a.Center())
		tt.Advance(250 * time.Millisecond)
		selected := tt.Image().RGBAAt(x, first)
		if selected == tt.Image().RGBAAt(x, last) {
			t.Fatal("initial selection missing")
		}
		center := func() int {
			img := tt.Image()
			sum, n := 0, 0
			for y := first - step/2; y < last+step/2; y++ {
				if img.RGBAAt(x, y) == selected {
					sum += y
					n++
				}
			}
			if n < step-2 || n > step+2 {
				t.Fatalf("expected one highlight, found %d pixels, want %d", n, step)
			}
			return sum / n
		}
		tt.ClickAt(d.Center())
		prev := first - 1
		crossed := false
		for i := 0; i < 17; i++ {
			y := center()
			if y < prev || y > last+1 || reduce && y < last-1 {
				t.Fatalf("reduce=%t frame=%d y=%d after %d, target=%d", reduce, i, y, prev, last)
			}
			crossed = crossed || y > first+step/2 && y < last-step/2
			prev = y
			tt.Frame()
		}
		if prev < last-1 || !reduce && !crossed {
			t.Fatalf("selection did not travel to the last row, y=%d", prev)
		}
		tt.ClickAt(a.Center())
		tt.Frame()
		tt.ClickAt(b.Center())
		tt.Advance(250 * time.Millisecond)
		if y := center(); y < first+step-1 || y > first+step+1 || find("beta") != b {
			t.Fatalf("retarget missed beta: %d", y)
		}
		assertHealthy(t, tt)
	}
}

func TestServerHighlightFollowsScrolledAndFilteredRows(t *testing.T) {
	app := newTestApp(t)
	for i := 0; i < 28; i++ {
		name := fmt.Sprintf("host-%02d", i)
		group := "East"
		if i >= 25 {
			group = "West"
		}
		if err := app.SaveMachine(domain.Machine{ID: uuid.New(), Name: name, Group: group, RemoteAddress: name + ".test", RemotePort: "22"}); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(mountServersWithTheme(app, true), 1280, 640)
	defer tt.Close()
	tt.Frame()
	at := func(label string) ui.Point {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatal("missing", label)
		}
		return r.Center()
	}
	fill := func(label string) color.RGBA {
		p := at(label)
		return tt.Image().RGBAAt(int(p.X)+152, int(p.Y))
	}
	tt.ClickAt(at("host-00"))
	tt.Advance(time.Second)
	selected := fill("host-00")
	if selected == fill("host-01") {
		t.Fatal("missing highlight")
	}
	tt.Scroll(at("host-03"), 0, 2000)
	tt.Advance(time.Second)
	tt.ClickAt(at("host-26"))
	tt.Advance(time.Second)
	if fill("host-26") != selected {
		t.Fatal("highlight missing after scrolling")
	}
	tt.ClickAt(at("West"))
	if fill("host-26") != selected || fill("host-25") == selected {
		t.Fatal("filter displaced highlight")
	}
	tt.ClickAt(at("East"))
	tt.Advance(time.Second)
	if fill("host-01") == selected {
		t.Fatal("selection followed the index instead of the server")
	}
	assertHealthy(t, tt)
}

func TestServerQuickLook(t *testing.T) {
	app := newTestApp(t)
	m := domain.Machine{ID: uuid.New(), Name: "preview", RemoteAddress: "192.0.2.14", RemotePort: "2222", Attachment: map[string]string{"auth": "none"}}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(mountServersWithTheme(app, false), 1280, 820)
	defer tt.Close()
	tt.Frame()
	if err := tt.Click(m.Name); err != nil {
		t.Fatal(err)
	}
	space := func() { tt.KeyPress(0, ui.KeySpace); tt.Advance(260 * time.Millisecond) }
	space()
	if !tt.HasExactText("SSH · 2222") {
		t.Fatalf("no preview: %v", tt.Texts())
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if tt.Clipboard() != m.RemoteAddress || !tt.HasExactText("Copied") {
		t.Fatalf("missing confirmation %v", tt.Texts())
	}
	tt.Advance(1550 * time.Millisecond)
	if tt.HasExactText("Copied") {
		t.Fatal("stale confirmation")
	}
	space()
	if tt.HasExactText("SSH · 2222") {
		t.Fatal("preview still open")
	}
	old := time.Now().Add(-24 * time.Hour)
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{m.ID: {CollectedAt: old, Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 91}}}})
	space()
	if !tt.HasText("CPU 91% (" + old.Local().Format(time.DateTime) + ")") {
		t.Fatal("cached sample missing timestamp")
	}
	space()
	app.ServerRedaction.Set(domain.RedactedAll)
	tt.Frame()
	space()
	if tt.HasExactText("SSH · 2222") || tt.HasExactText(m.RemoteAddress) {
		t.Fatal("redacted preview")
	}
}
