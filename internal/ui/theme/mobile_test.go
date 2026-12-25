package theme

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCompactSizeIncludesLandscapePhones(t *testing.T) {
	for _, tc := range []struct {
		w, h  float32
		want  bool
		short bool
	}{
		{360, 640, true, false}, {390, 844, true, false}, {430, 932, true, false},
		{640, 360, true, true}, {844, 390, true, true}, {932, 430, true, true},
		{768, 1024, false, false}, {1024, 720, false, false}, {960, 640, false, false}, {1280, 820, false, false},
		{0, 0, false, false},
	} {
		size := ui.Size{Width: tc.w, Height: tc.h}
		if got := IsCompactSize(size); got != tc.want {
			t.Errorf("IsCompactSize(%v×%v) = %v, want %v", tc.w, tc.h, got, tc.want)
		}
		if got := IsShortSize(size); got != tc.short {
			t.Errorf("IsShortSize(%v×%v) = %v, want %v", tc.w, tc.h, got, tc.short)
		}
	}
}

// Shared controls are a full touch target on phones and keep Tamio's
// measurements on desktop.
func TestSharedControlsFollowTheWindow(t *testing.T) {
	text, search := ui.NewSignal(""), ui.NewSignal("")
	seg := ui.NewSignal("a")
	small := 0
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(S4), s.Padding(S4)).Children(func() {
			Button("Regular", ButtonPrimary, func() {})
			SmallButton("Small", ButtonSecondary, func() { small++ })
			IconButton(IconPlus, "Plus", ButtonGhost, ButtonRegular, func() {})
			IconButton(IconX, "Tiny", ButtonGhost, ButtonSmall, func() {})
			TextField(text, "host", true).Label("Field")
			SearchField(search, "Find", 0).Label("Search")
			Segmented(seg, []Option[string]{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Beta"}}, true)
			ui.Text("Body").Style(FBody)
			ui.Text("Override").Style(FBody, s.FontSize(30))
			MoreButton("More actions", func(m *ui.Menu) { m.Item("One") })
		})
	}, 1280, 820)
	defer tt.Close()
	tt.Frame()
	height := func(name string) float32 {
		t.Helper()
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("%q not shown", name)
		}
		return r.H
	}
	desktopBody, desktopOverride := height("Body"), height("Override")
	for name, want := range map[string]float32{"Regular": 28, "Small": 22, "Plus": 28, "Tiny": 22, "Field": 28, "Search": 28, "More actions": 28} {
		if got := height(name); got != want {
			t.Errorf("desktop %s height = %v, want %v", name, got, want)
		}
	}

	tt.Resize(360, 780)
	tt.Frame()
	for name, want := range map[string]float32{"Regular": 44, "Small": 36, "Plus": 44, "Tiny": 36, "Field": 44, "Search": 44, "More actions": 44} {
		if got := height(name); got != want {
			t.Errorf("phone %s height = %v, want %v", name, got, want)
		}
	}
	if got := height("Body"); got <= desktopBody {
		t.Errorf("body text did not grow on a phone: %v <= %v", got, desktopBody)
	}
	if got := height("Override"); got != desktopOverride {
		t.Errorf("an explicit size after the bundle must win: %v != %v", got, desktopOverride)
	}

	// The drawn 36pt button answers a finger 3pt above it.
	r, _ := tt.Find("Small")
	tt.FingerDown(ui.Point{X: r.Center().X, Y: r.Y - 3})
	tt.FingerUp(ui.Point{X: r.Center().X, Y: r.Y - 3})
	if small != 1 {
		t.Errorf("touch in the slop of the small button: clicks = %d, want 1", small)
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func TestMobileHeaderHasOneBackAndFitsNarrowPhones(t *testing.T) {
	pushed := ui.NewSignal(true)
	wentBack, created := 0, 0
	query := ui.NewSignal("")
	title := "生产环境 — a very long production cluster name that cannot fit"
	tt := ui.NewTester(func() {
		ProvideMobileChrome(BackNav{Label: func() string { return "Parent" }, Go: func() { wentBack++ }}, pushed.Get, func() bool { return false }, func() float32 { return 0 })
		PageScaffold(title, ToolbarSpec{
			Trailing: func() { MoreButton("Page actions", func(m *ui.Menu) { m.Item("One") }) },
			Primary:  &ToolbarAction{Title: "New thing", Icon: IconPlus, Primary: true, OnClick: func() { created++ }},
			Search:   query,
		}, true, nil, func() { ui.Text("content") })
	}, 360, 640)
	defer tt.Close()
	tt.Frame()

	back, ok := tt.Find("Parent")
	if !ok || back.W < TouchTarget || back.H < TouchTarget {
		t.Fatalf("back button = %+v, %v", back, ok)
	}
	heading, _ := tt.Find(title)
	actions, _ := tt.Find("Page actions")
	create, _ := tt.Find("New thing")
	if heading.X < back.X+back.W || heading.X+heading.W > actions.X || create.X+create.W > 360 {
		t.Fatalf("header overlaps: back=%+v title=%+v actions=%+v new=%+v", back, heading, actions, create)
	}
	for _, name := range []string{"Parent", "New thing"} {
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	if wentBack != 1 || created != 1 {
		t.Fatalf("back=%d created=%d", wentBack, created)
	}
	tt.Key(0, ui.KeyBack)
	if wentBack != 2 {
		t.Fatalf("system back should follow the visible parent once, got %d total", wentBack)
	}
	pushed.Set(false)
	tt.Frame()
	if _, ok := tt.Find("Parent"); ok {
		t.Fatal("a root page shows a back button")
	}
	tt.Key(0, ui.KeyBack)
	if wentBack != 2 {
		t.Fatal("system back kept a stale target on the root page")
	}
	tt.Resize(1280, 820)
	tt.Frame()
	if n := countText(tt.Texts(), title); n != 1 {
		t.Fatalf("desktop title shown %d times", n)
	}
	if u, e := tt.Untracked(), tt.StaticEffects(); len(u)+len(e) > 0 {
		t.Fatalf("reactive diagnostics: %v %v", u, e)
	}
}

func countText(texts []string, want string) (n int) {
	for _, text := range texts {
		if text == want {
			n++
		}
	}
	return n
}
