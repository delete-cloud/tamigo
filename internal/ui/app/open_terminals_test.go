package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/app"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func saveOpenTerminalsHosts(t *testing.T, st *state.AppState) (alpha, beta, gamma, zeta domain.Machine) {
	t.Helper()
	alpha = domain.Machine{ID: uuid.New(), Name: "alpha-01", RemoteAddress: "10.0.0.1", RemotePort: "2222", Group: "Dev"}
	beta = domain.Machine{ID: uuid.New(), Name: "beta-01", RemoteAddress: "10.0.0.2", RemotePort: "22", Group: "Prod"}
	gamma = domain.Machine{ID: uuid.New(), Name: "Gamma-DB", RemoteAddress: "10.1.0.5", RemotePort: "22", Group: "Prod"}
	zeta = domain.Machine{ID: uuid.New(), Name: "zeta-09", RemoteAddress: "192.168.1.9", RemotePort: "22"}
	for _, m := range []domain.Machine{zeta, gamma, beta, alpha} {
		if err := st.SaveMachine(m); err != nil {
			t.Fatalf("SaveMachine(%s): %v", m.Name, err)
		}
	}
	return
}

func TestOpenTerminalsDialogSelectionFilterAndCancel(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newTestAppState(t)
	alpha, beta, _, _ := saveOpenTerminalsHosts(t, st)

	tt := ui.NewTester(func() {
		st.SetPostFn(ui.Current().Post)
		app.Shell(st, stubPages())
	}, 1280, 820)
	defer tt.Close()
	defer st.SetPostFn(nil)
	tt.Frame()

	if tt.HasText("Open Terminals") || tt.HasExactText("0 selected") {
		t.Fatal("picker must not auto-open on shell mount")
	}

	app.RequestOpenTerminals()
	tt.Frame()
	if !tt.HasExactText("Open Terminals") || !tt.HasExactText("0 selected") {
		t.Fatalf("picker did not open with 0 selected: %v", tt.Texts())
	}
	if !tt.HasExactText("Select All") || !tt.HasExactText("Cancel") || !tt.HasExactText("Open") {
		t.Fatalf("picker controls missing: %v", tt.Texts())
	}
	// Disabled Open ignores clicks: dialog stays open and nothing is enqueued.
	_ = tt.Click("Open")
	tt.Frame()
	if !tt.HasExactText("0 selected") || len(st.TerminalRequests.Peek()) != 0 {
		t.Fatal("Open must be inert when nothing is selected")
	}

	// Case-insensitive name sort independent of insertion order.
	prevY := float32(-1)
	for _, name := range []string{"alpha-01", "beta-01", "Gamma-DB", "zeta-09"} {
		r, ok := tt.Find(name)
		if !ok || r.Y <= prevY {
			t.Fatalf("row %q missing or out of sort order (Y=%v prev=%v): %v", name, r.Y, prevY, tt.Texts())
		}
		prevY = r.Y
	}
	if !tt.HasExactText("10.0.0.1:2222") || !tt.HasExactText("Dev") {
		t.Fatalf("row subtitle or group tag missing: %v", tt.Texts())
	}

	// Toggle one row twice.
	if err := tt.Click("alpha-01"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("1 selected") || !tt.HasExactText("Select All") {
		t.Fatalf("single row toggle failed: %v", tt.Texts())
	}
	if err := tt.Click("alpha-01"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("0 selected") {
		t.Fatalf("second click should deselect row: %v", tt.Texts())
	}

	// Filter to group "Prod", then select/deselect filtered rows only.
	if err := tt.Click("Search servers"); err != nil {
		t.Fatal(err)
	}
	tt.Type("prod")
	tt.Frame()
	if _, ok := tt.Find("beta-01"); !ok {
		t.Fatal("beta-01 should match Prod filter")
	}
	if _, ok := tt.Find("Gamma-DB"); !ok {
		t.Fatal("Gamma-DB should match Prod filter")
	}
	if _, ok := tt.Find("alpha-01"); ok {
		t.Fatal("alpha-01 must be filtered out")
	}
	if _, ok := tt.Find("zeta-09"); ok {
		t.Fatal("zeta-09 must be filtered out")
	}

	if err := tt.Click("Select All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("2 selected") || !tt.HasExactText("Deselect All") {
		t.Fatalf("filtered Select All should select 2 filtered rows: %v", tt.Texts())
	}
	if err := tt.Click("Deselect All"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("0 selected") || !tt.HasExactText("Select All") {
		t.Fatalf("filtered Deselect All should clear filtered selection: %v", tt.Texts())
	}

	// Clear search and select alpha-01 while beta-01 stays unselected, then Cancel.
	if err := tt.Focus("Search servers"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Frame()
	if _, ok := tt.Find(alpha.Name); !ok {
		t.Fatal("clearing search should restore alpha-01 row")
	}
	if err := tt.Click("alpha-01"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("1 selected") {
		t.Fatalf("expected 1 selected after picking alpha-01, got %v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasExactText("1 selected") || tt.HasExactText("Select All") {
		t.Fatal("Cancel did not dismiss picker")
	}
	if len(st.TerminalRequests.Peek()) != 0 || len(terminal.Shared(st).Tabs.Peek()) != 0 || st.ActiveRoute.Peek() != state.RouteHome {
		t.Fatal("Cancel must not open any terminal or change route")
	}

	// Reopening resets selection and search; a saved host added later appears.
	if err := st.SaveMachine(domain.Machine{ID: uuid.New(), Name: "delta-02", RemoteAddress: "10.2.0.2", RemotePort: "22"}); err != nil {
		t.Fatal(err)
	}
	app.RequestOpenTerminals()
	tt.Frame()
	if !tt.HasExactText("0 selected") {
		t.Fatal("reopened picker must reset selection count")
	}
	if _, ok := tt.Find("delta-02"); !ok {
		t.Fatal("reopened picker should list newly saved machine")
	}
	if _, ok := tt.Find("Search servers"); !ok {
		t.Fatal("reopened picker should reset search query")
	}
	if err := tt.Click(beta.Name); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.HasExactText("1 selected") || tt.HasExactText("Select All") {
		t.Fatal("Esc did not close picker")
	}

	// Locked app ignores open requests and closes an open picker.
	app.RequestOpenTerminals()
	tt.Frame()
	st.SetLocked(true)
	tt.Frame()
	if tt.HasExactText("Select All") {
		t.Fatal("locking app must close picker")
	}
	app.RequestOpenTerminals()
	tt.Frame()
	if tt.HasExactText("Select All") {
		t.Fatal("locked app must ignore RequestOpenTerminals")
	}
	st.SetLocked(false)
	tt.Frame()

	if reads := tt.Untracked(); len(reads) > 0 {
		t.Fatalf("untracked reads: %v", reads)
	}
}

func TestOpenTerminalsConfirmOpensIndependentSessions(t *testing.T) {
	t.Run("background keeps current route and opens new tabs", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		st := newTestAppState(t)
		if err := st.UpdatePreferences(func(p *domain.Preferences) { p.OpenInterfaceAutomatically = false }); err != nil {
			t.Fatal(err)
		}
		alpha, beta, gamma, _ := saveOpenTerminalsHosts(t, st)
		// Seed a pre-existing terminal for alpha so reuseExisting=true would reuse it.
		tc := terminal.Shared(st)
		existing := &terminal.Tab{
			ID: "pre-alpha", MachineID: alpha.ID, HostLabel: alpha.Name,
			Title: ui.NewSignal("pre"), Status: ui.NewSignal(terminal.StatusConnected),
			Renderer: ui.NewSignal[terminal.TerminalRenderer](nil),
		}
		tc.Tabs.Set([]*terminal.Tab{existing})
		seedIDs := map[string]bool{"pre-alpha": true}

		tt := ui.NewTester(func() {
			st.SetPostFn(ui.Current().Post)
			app.Shell(st, stubPages())
		}, 1280, 820)
		defer tt.Close()
		defer st.SetPostFn(nil)
		tt.Frame()

		app.RequestOpenTerminals()
		tt.Frame()
		for _, name := range []string{"alpha-01", "beta-01", "Gamma-DB"} {
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if !tt.HasExactText("3 selected") {
			t.Fatalf("expected 3 selected, got %v", tt.Texts())
		}
		if err := tt.Click("Open"); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			tt.Advance(50 * time.Millisecond)
		}
		if tt.HasExactText("3 selected") || tt.HasExactText("Select All") {
			t.Fatal("confirm did not close picker")
		}
		if st.ActiveRoute.Peek() != state.RouteHome {
			t.Fatalf("ActiveRoute = %q, want RouteHome with OpenInterfaceAutomatically=false", st.ActiveRoute.Peek())
		}
		tabs := tc.Tabs.Peek()
		if len(tabs) != 4 {
			t.Fatalf("expected 3 NEW background tabs alongside existing tab (4 total), got %d", len(tabs))
		}
		counts := map[uuid.UUID]int{}
		for _, tab := range tabs {
			counts[tab.MachineID]++
			if tab.ID != "pre-alpha" && seedIDs[tab.ID] {
				t.Fatalf("duplicate tab ID %q", tab.ID)
			}
		}
		if counts[alpha.ID] != 2 || counts[beta.ID] != 1 || counts[gamma.ID] != 1 {
			t.Fatalf("tab machine counts = %v, want alpha=2 beta=1 gamma=1 (reuseExisting=false)", counts)
		}
	})

	t.Run("auto open routes to terminal with fresh requests", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		st := newTestAppState(t)
		if err := st.UpdatePreferences(func(p *domain.Preferences) { p.OpenInterfaceAutomatically = true }); err != nil {
			t.Fatal(err)
		}
		alpha, _, gamma, zeta := saveOpenTerminalsHosts(t, st)

		tt := ui.NewTester(func() {
			st.SetPostFn(ui.Current().Post)
			app.Shell(st, stubPages())
		}, 1280, 820)
		defer tt.Close()
		defer st.SetPostFn(nil)
		tt.Frame()

		app.RequestOpenTerminals()
		tt.Frame()
		// Pick zeta and alpha (reverse machine order) to verify store-order confirm.
		for _, name := range []string{"zeta-09", "alpha-01"} {
			if err := tt.Click(name); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		if err := tt.Click("Open"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()

		if st.ActiveRoute.Peek() != state.RouteTerminal {
			t.Fatalf("ActiveRoute = %q, want RouteTerminal when OpenInterfaceAutomatically=true", st.ActiveRoute.Peek())
		}
		wantIDs := []uuid.UUID{}
		for _, m := range st.Machines.Peek() {
			if m.ID == alpha.ID || m.ID == zeta.ID {
				wantIDs = append(wantIDs, m.ID)
			}
		}
		if len(wantIDs) != 2 {
			t.Fatalf("expected alpha and zeta in store machines, got %v", wantIDs)
		}
		if st.ActiveSessionMachineID.Peek() == nil || *st.ActiveSessionMachineID.Peek() != wantIDs[len(wantIDs)-1] {
			t.Fatalf("ActiveSessionMachineID = %v, want last confirmed machine %s", st.ActiveSessionMachineID.Peek(), wantIDs[len(wantIDs)-1])
		}
		reqs := st.TerminalRequests.Peek()
		if len(reqs) != 2 {
			t.Fatalf("expected 2 enqueued terminal requests, got %d", len(reqs))
		}
		gotIDs := []uuid.UUID{reqs[0].MachineID, reqs[1].MachineID}
		if !slices.Equal(gotIDs, wantIDs) {
			t.Fatalf("request machine order = %v, want store order %v (gamma=%s excluded)", gotIDs, wantIDs, gamma.ID)
		}
		for _, req := range reqs {
			if req.ReuseExisting {
				t.Fatal("Open Terminals confirm must use reuseExisting=false")
			}
			if req.Local {
				t.Fatal("remote machine request must not be Local")
			}
		}
	})
}
