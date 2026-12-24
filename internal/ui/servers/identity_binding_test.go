package servers

import (
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestSameNameKeyPickerRoundTrip(t *testing.T) {
	t.Run("keys", func(t *testing.T) { checkSameNamePicker(t, false) })
	t.Run("agents", func(t *testing.T) { checkSameNamePicker(t, true) })
}

func checkSameNamePicker(t *testing.T, agents bool) {
	app := newTestApp(t)
	keys := []domain.Identity{
		{ID: uuid.MustParse("12345678-0000-4000-8000-000000000001"), PrivateKey: "fixture-a", PublicKey: "ssh-ed25519 first"},
		{ID: uuid.New(), PrivateKey: "fixture-b", PublicKey: "ssh-ed25519 office"},
		{ID: uuid.MustParse("87654321-0000-4000-8000-000000000002"), PrivateKey: "fixture-c", PublicKey: "ssh-ed25519 last"},
	}
	for i, name := range []string{"Ed25519 key", "Office Key", "Ed25519 key"} {
		if agents {
			sock := "/tmp/test-agent.sock"
			keys[i] = domain.Identity{ID: keys[i].ID}
			keys[i].SetAgentSocket(&sock)
		}
		keys[i].SetName(name)
		if err := app.SaveIdentity(keys[i]); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	app.OpenServerEditor(nil)
	tt.Frame()
	if err := tt.Focus("Address"); err != nil {
		t.Fatal(err)
	}
	tt.Type("127.0.0.1")
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v, texts %v", label, err, tt.Texts())
		}
		tt.Frame()
	}
	opts := newEditorController(app).sharedIdentityOptions()
	if len(opts) != 4 {
		t.Fatalf("got %d options", len(opts))
	}
	for i, k := range keys {
		if opts[i+1].Value != k.ID.String() {
			t.Fatalf("wrong option %d", i)
		}
	}
	if agents {
		// Agent identities are never selected by default.
		click(opts[0].Label)
		if err := tt.ChooseMenuItem(opts[1].Label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	for _, i := range []int{0, 1, 2, 0} {
		if !tt.HasText(opts[i+1].Label) {
			t.Fatalf("key %d not displayed: %v", i, tt.Texts())
		}
		click("Save")
		if len(app.Machines.Peek()) != 1 {
			t.Fatal("expected one saved server")
		}
		machineID := app.Machines.Peek()[0].ID
		assertStoredIdentity(t, app, machineID, keys[i].ID)
		app.OpenServerEditor(&machineID)
		tt.Frame()
		click(opts[i+1].Label)
		menu := tt.Menu()
		if len(menu) != len(opts) || !tt.SystemMenu().Items[i+1].Checked {
			t.Fatalf("wrong menu or checked state for %d: %q", i, menu)
		}
		if menu[1] == menu[3] {
			t.Fatalf("indistinguishable keys: %q", menu)
		}
		next := (i + 1) % len(keys)
		if err := tt.ChooseMenuItem(opts[next+1].Label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	assertHealthy(t, tt)
}

func assertStoredIdentity(t *testing.T, app *state.AppState, machineID, want uuid.UUID) {
	t.Helper()
	m, ok := app.MachineByID(machineID)
	if !ok {
		t.Fatal("machine missing from vault")
	}
	got, ok, err := m.AssociatedIdentityID()
	if err != nil || !ok || got != want {
		t.Fatalf("stored identity = %v, want %v (err %v)", got, want, err)
	}
}

func TestSavedAgentIdentityRoundTrip(t *testing.T) {
	for _, socket := range []string{"", domain.OnePasswordAgentSocket, "/tmp/test-agent.sock"} {
		t.Run("socket="+socket, func(t *testing.T) {
			app := newTestApp(t)
			var last uuid.UUID
			for range 2 {
				id := domain.Identity{ID: uuid.New()}
				id.SetName("Deploy")
				id.SetAgentSocket(&socket)
				if err := app.SaveIdentity(id); err != nil {
					t.Fatal(err)
				}
				last = id.ID
			}
			e := newEditorController(app)
			e.loadRequest(nil)
			e.address.Set("127.0.0.1")
			e.identityID.Set(last.String())
			e.save(false)
			if len(app.Machines.Peek()) != 1 {
				t.Fatalf("initial save failed: %s", e.editorErr.Peek())
			}
			mid := app.Machines.Peek()[0].ID
			assertStoredIdentity(t, app, mid, last)
			e.loadRequest(&state.EditorRequest{MachineID: &mid})
			e.label.Set("renamed")
			e.save(false)
			assertStoredIdentity(t, app, mid, last)
			if m, ok := app.MachineByID(mid); !ok || m.Name != "renamed" {
				t.Fatalf("edit failed: %s", e.editorErr.Peek())
			}
			if socket == "" || socket == domain.OnePasswordAgentSocket {
				e.loadRequest(&state.EditorRequest{MachineID: &mid})
				e.cred.Set(credAgent)
				e.save(false)
				assertStoredIdentity(t, app, mid, last)
			}
			if len(app.Identities.Peek()) != 2 {
				t.Fatal("unexpected identity created")
			}
		})
	}
}

func TestIdentityLabelsStableAcrossReorder(t *testing.T) {
	app := newTestApp(t)
	a := domain.Identity{ID: uuid.MustParse("12345678-0000-4000-8000-000000000001"), Username: "Deploy", Password: "fixture"}.Redacted()
	b := a
	b.ID = uuid.MustParse("12345678-0000-4000-8000-000000000002")
	e := newEditorController(app)
	app.Identities.Set([]domain.RedactedIdentity{a, b})
	first := e.sharedIdentityOptions()
	app.Identities.Set([]domain.RedactedIdentity{b, a})
	second := e.sharedIdentityOptions()
	if first[1].Label == first[2].Label || first[1] != second[2] || first[2] != second[1] {
		t.Fatalf("unstable or ambiguous labels: %v, %v", first, second)
	}
}

func TestAgentPresetRoundTrip(t *testing.T) {
	for _, preset := range []agentChoice{agentSystem, agent1Password} {
		t.Run(string(preset), func(t *testing.T) {
			app := newTestApp(t)
			e := newEditorController(app)
			e.loadRequest(nil)
			e.address.Set("127.0.0.1")
			e.cred.Set(credAgent)
			e.agent.Set(preset)
			e.save(false)
			if len(app.Machines.Peek()) != 1 || len(app.Identities.Peek()) != 1 {
				t.Fatalf("preset save failed: %s", e.editorErr.Peek())
			}
			mid := app.Machines.Peek()[0].ID
			id := app.Identities.Peek()[0].ID
			e.loadRequest(&state.EditorRequest{MachineID: &mid})
			if e.cred.Peek() != credIdentity || e.identityID.Peek() != id.String() || e.agent.Peek() != preset || e.isDirty() {
				t.Fatalf("reopened identity or preset does not match %s", preset)
			}
			e.cred.Set(credAgent)
			e.save(false)
			assertStoredIdentity(t, app, mid, id)
		})
	}
}
