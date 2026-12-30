package app_test

import (
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestPaletteNavigation(t *testing.T) {
	st := newTestAppState(t)
	id := uuid.New()
	st.Machines.Set([]domain.Machine{{ID: id, Name: "Test palette server", RemoteAddress: "192.0.2.20"}})
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	search := func(q string) {
		tt.KeyPress(ui.Cmd, ui.KeyK)
		tt.Advance(300 * time.Millisecond)
		tt.Type(q)
		tt.Frame()
	}
	search("192.0.2")
	if !tt.HasExactText("Test palette server") {
		t.Fatalf("missing server: %v", tt.Texts())
	}
	tt.KeyPress(0, ui.KeyEnter)
	tt.Advance(300 * time.Millisecond)
	if sel := st.SelectedMachineID.Peek(); sel == nil || *sel != id || st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("expected inspector, got %v %v", sel, tt.Texts())
	}
	st.ServerRedaction.Set(domain.RedactedAll)
	search("192.0.2")
	if !tt.HasExactText("No matches") {
		t.Fatalf("redacted server surfaced: %v", tt.Texts())
	}
	tt.KeyPress(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	search("colors")
	tt.KeyPress(0, ui.KeyEnter)
	tt.Advance(300 * time.Millisecond)
	if st.ActiveRoute.Peek() != state.RouteSettings || st.SettingsTabRequest.Peek() != "colors" {
		t.Fatalf("wrong settings destination: %v", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatal(u)
	}
}

func TestAppearanceTransition(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		st := newTestAppState(t)
		prefs := st.Preferences.Peek()
		prefs.Appearance = domain.AppearanceLight
		st.Preferences.Set(prefs)
		tt := ui.NewTesterWith(func() { app.Shell(st, stubPages()) }, 1280, 820, ui.TesterOptions{ReduceMotion: reduce})
		tt.Advance(time.Second)
		sample := func() uint8 { return tt.Image().RGBAAt(950, 650).R }
		first := sample()
		prefs.Appearance = domain.AppearanceDark
		st.Preferences.Set(prefs)
		tt.Frame()
		tt.Advance(55 * time.Millisecond)
		mid := sample()
		tt.Advance(400 * time.Millisecond)
		last := sample()
		tt.Close()
		if first <= last || reduce && mid != last || !reduce && (mid >= first || mid <= last) {
			t.Errorf("reduce=%t: %d -> %d -> %d", reduce, first, mid, last)
		}
	}
}

func TestPaletteKeyboardAndLock(t *testing.T) {
	st := newTestAppState(t)
	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.Frame()
	tt.KeyPress(ui.Cmd, ui.KeyK)
	tt.Advance(300 * time.Millisecond)
	tt.Type("Settings")
	tt.Frame()
	tt.KeyPress(0, ui.KeyDown)
	tt.Frame()
	tt.KeyPress(0, ui.KeyEnter)
	tt.Advance(300 * time.Millisecond)
	if st.SettingsTabRequest.Peek() != "connection" {
		t.Errorf("arrow selection = %q", st.SettingsTabRequest.Peek())
	}
	tt.KeyPress(ui.Cmd, ui.KeyK)
	tt.Advance(300 * time.Millisecond)
	st.Locked.Set(true)
	tt.Advance(300 * time.Millisecond)
	if tt.HasExactText("General") {
		t.Fatal("lock left palette open")
	}
}
