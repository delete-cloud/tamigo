package app_test

import (
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/ui/app"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestOpenInterfaceAutomaticallyDisabledKeepsCurrentRoute(t *testing.T) {
	st := newTestAppState(t)
	if err := st.UpdatePreferences(func(p *domain.Preferences) {
		p.OpenInterfaceAutomatically = false
	}); err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}
	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "bg-box",
		RemoteAddress: "127.0.0.1",
		RemotePort:    "1",
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	tt := ui.NewTester(func() { app.Shell(st, stubPages()) }, 1280, 820)
	defer tt.Close()
	tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Bottom: 34, ControlsLeft: 20})
	tt.Frame()

	st.OpenTerminalForMachine(m.ID)
	tt.Frame()
	tt.Frame()

	if st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatalf("ActiveRoute = %q, want RouteHome when OpenInterfaceAutomatically=false", st.ActiveRoute.Peek())
	}
	if len(terminal.Shared(st).Tabs.Peek()) != 1 {
		t.Fatalf("expected background terminal tab to be opened in Shared controller, got %d", len(terminal.Shared(st).Tabs.Peek()))
	}
}
