package home_test

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/home"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestInspectorTabsFillTrackAcrossLocales(t *testing.T) {
	app := newTestAppState(t)
	m := domain.Machine{ID: uuid.New(), Name: "Test host", RemoteAddress: "192.0.2.1", RemotePort: "22"}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	app.SelectMachine(&m.ID)
	const width = 1280
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { home.Page(app) })
	}, width, 800)
	defer tt.Close()
	tt.Frame()
	tt.Advance(500 * time.Millisecond)

	left := width - theme.InspectorWidth + theme.S4
	right := width - theme.S3 - theme.S4
	keys := []i18n.Key{i18n.KeyInspectorOverview, i18n.KeyInspectorProcesses, i18n.KeyInspectorContainers, i18n.KeyInspectorActivity}
	for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
		app.Locale.Set(loc)
		tt.Frame()
		if err := tt.Click(app.TLoc(loc, keys[0])); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for i, key := range keys {
			label := app.TLoc(loc, key)
			r, ok := tt.Find(label)
			want := left + (float32(i)+0.5)*(right-left)/4
			if x := r.Center().X; !ok || x < want-2 || x > want+2 {
				t.Fatalf("%s center = %v, want %v within 2pt", label, x, want)
			}
		}
		// Click inside the track, well beyond the last label's text.
		r, _ := tt.Find(app.TLoc(loc, i18n.KeyInspectorActivity))
		tt.ClickAt(ui.Point{X: right - 6, Y: r.Center().Y})
		tt.Frame()
		if !tt.HasExactText(app.TLoc(loc, i18n.KeyInspectorNoActivity)) {
			t.Fatalf("%s: right edge did not select Activity", loc)
		}
	}
	assertNoReactiveBugs(t, tt)
}

func TestHomeDesktopCardSelection(t *testing.T) {
	app := newTestAppState(t)
	for _, m := range []domain.Machine{
		{ID: uuid.New(), Name: "alpha", RemotePort: "22", RemoteAddress: "10.0.0.1", Group: "East"},
		{ID: uuid.New(), Name: "beta", RemotePort: "22", RemoteAddress: "10.0.0.2", Group: "East"},
		{ID: uuid.New(), Name: "gamma", RemotePort: "22", RemoteAddress: "10.0.0.3", Group: "West"},
	} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { home.Page(app) })
	}, 1280, 800)
	defer tt.Close()
	tt.Frame()
	click := func(label string, mods ui.Modifiers) {
		t.Helper()
		tt.HoldModifiers(mods)
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.HoldModifiers(0)
		tt.Frame()
	}
	expect := func(label string) {
		t.Helper()
		if !slices.Contains(tt.Texts(), label) {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
	}
	click("ALPHA", 0)
	if app.SelectedMachineID.Peek() == nil {
		t.Fatal("single click did not open inspector")
	}
	click("GAMMA", ui.Shift)
	expect("3 selected")
	if app.SelectedMachineID.Peek() != nil {
		t.Fatal("multi selection kept inspector")
	}
	click("BETA", ui.Cmd)
	expect("2 selected")
	if len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("modified click triggered double-click")
	}
	tt.SetSystemMenus(true)
	if err := tt.RightClick("GAMMA"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tt.Menu(), "Copy Addresses (2)") || slices.Contains(tt.Menu(), "Edit…") {
		t.Fatalf("wrong actions for selected card: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("Copy Addresses (2)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "10.0.0.1\n10.0.0.3" {
		t.Fatalf("copied %q", got)
	}
	if err := tt.RightClick("BETA"); err != nil {
		t.Fatal(err)
	}
	tt.CloseMenu()
	tt.Frame()
	if slices.Contains(tt.Texts(), "2 selected") || app.SelectedMachineID.Peek() == nil {
		t.Fatal("right-clicking another server should switch to that server")
	}
	click("GAMMA", ui.Cmd)
	click("Delete…", 0)
	expect("Cancel")
	click("Cancel", 0)
	expect("2 selected")
	click("East", 0)
	tt.Frame()
	if slices.Contains(tt.Texts(), "Cancel") || slices.Contains(tt.Texts(), "2 selected") || len(app.Machines.Peek()) != 3 || app.SelectedMachineID.Peek() == nil {
		t.Fatalf("filtering failed to narrow selection: %v", tt.Texts())
	}
	click("ALPHA", ui.Cmd)
	expect("2 selected")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if slices.Contains(tt.Texts(), "2 selected") {
		t.Fatal("escape did not clear selection")
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Frame()
	expect("2 selected")
	click("Open Terminals", 0)
	requests := app.ConsumeTerminalRequests()
	all := app.Machines.Peek()
	if len(requests) != 2 || requests[0].MachineID != all[0].ID || requests[1].MachineID != all[1].ID {
		t.Fatalf("wrong terminal requests: %+v", requests)
	}
	click("BETA", ui.Cmd)
	click("ALPHA", ui.Cmd)
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	expect("Cancel")
	tt.Resize(390, 844)
	tt.Frame()
	tt.Frame()
	tt.Resize(1280, 800)
	tt.Frame()
	tt.Frame()
	if slices.Contains(tt.Texts(), "Cancel") || slices.Contains(tt.Texts(), "2 selected") {
		t.Fatal("desktop selection or delete confirmation survived switching to compact mode")
	}
	click("BETA", ui.Cmd)
	click("ALPHA", ui.Cmd)
	click("Delete…", 0)
	expect("Cancel")
	click("Delete", 0)
	tt.Frame()
	if machines := app.Machines.Peek(); len(machines) != 1 || machines[0].Group != "West" {
		t.Fatalf("expected only hidden West server to remain")
	}
	assertNoReactiveBugs(t, tt)
}

func TestHomeCompactGroupsAndCardActions(t *testing.T) {
	app := newTestAppState(t)
	for _, m := range []domain.Machine{
		{ID: uuid.New(), Name: "alpha", RemotePort: "22", RemoteAddress: "10.0.0.1", Group: "East"},
		{ID: uuid.New(), Name: "beta", RemotePort: "22", RemoteAddress: "10.0.0.2", Group: "West"},
	} {
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(func() {
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { home.Page(app) })
	}, 390, 844)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	for _, chip := range []string{"All", "East", "West"} {
		if r, ok := tt.Find(chip); !ok || r.H < 36 {
			t.Fatalf("group chip %q missing or too small: %+v in %v", chip, r, tt.Texts())
		}
	}
	if err := tt.Click("West"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts := tt.Texts(); !slices.Contains(texts, "BETA") || slices.Contains(texts, "ALPHA") {
		t.Fatalf("wrong compact filter %v", texts)
	}
	if err := tt.Click("All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if texts := tt.Texts(); !slices.Contains(texts, "BETA") || !slices.Contains(texts, "ALPHA") {
		t.Fatalf("All did not reset the filter: %v", texts)
	}

	// A card's own buttons are the frequent action and a menu with the rest.
	for _, label := range []string{"Connect to alpha", "More actions for alpha"} {
		if r, ok := tt.Find(label); !ok || r.W < 44 || r.H < 44 {
			t.Fatalf("%q is not a full touch target: %+v", label, r)
		}
	}
	if err := tt.Click("More actions for alpha"); err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{"Open Terminal", "Open Files", "Open Live Monitor", "Edit Server"} {
		if !slices.Contains(tt.Menu(), item) {
			t.Fatalf("menu is missing %q: %v", item, tt.Menu())
		}
	}
	tt.CloseMenu()
	if err := tt.Click("Connect to alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.ConsumeTerminalRequests()) != 1 || app.SelectedMachineID.Peek() != nil {
		t.Fatal("Connect should open a terminal and nothing else")
	}
	assertNoReactiveBugs(t, tt)
}
