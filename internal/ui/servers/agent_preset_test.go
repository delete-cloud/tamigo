package servers

import (
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

func TestAgentPresetAvoidsImplicitKeySelection(t *testing.T) {
	for _, tc := range []struct {
		name            string
		private, pinned bool
	}{
		{"private", true, false}, {"pinned", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newTestApp(t)
			socket := ""
			other := domain.Identity{ID: uuid.New()}
			other.SetAgentSocket(&socket)
			other.SetPrivate(tc.private)
			if tc.pinned {
				other.PublicKey = string(xssh.MarshalAuthorizedKey(editorHostKey(t)))
			}
			if err := app.SaveIdentity(other); err != nil {
				t.Fatal(err)
			}
			e := newEditorController(app)
			e.loadRequest(nil)
			e.address.Set("fixture.invalid")
			e.cred.Set(credAgent)
			e.save(false)
			if len(app.Machines.Peek()) != 1 {
				t.Fatal(e.editorErr.Peek())
			}
			m := app.Machines.Peek()[0]
			id, ok, _ := m.AssociatedIdentityID()
			if !ok || id == other.ID {
				t.Fatalf("new server silently used %s identity", tc.name)
			}
			if tc.pinned {
				e.loadRequest(&state.EditorRequest{MachineID: &m.ID})
				e.identityID.Set(other.ID.String())
				e.cred.Set(credAgent)
				e.save(false)
				assertStoredIdentity(t, app, m.ID, other.ID)
			}
		})
	}
}

func TestPrivateAgentReopenPreservesBinding(t *testing.T) {
	app := newTestApp(t)
	socket := "/tmp/fixture-custom-agent.sock"
	private := domain.Identity{ID: uuid.New(), PublicKey: string(xssh.MarshalAuthorizedKey(editorHostKey(t)))}
	private.SetPrivate(true)
	private.SetAgentSocket(&socket)
	if err := app.SaveIdentity(private); err != nil {
		t.Fatal(err)
	}
	id := private.ID.String()
	m := domain.Machine{ID: uuid.New(), RemoteAddress: "fixture.invalid", RemotePort: "22", AssociatedIdentity: &id}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	e := newEditorController(app)
	e.loadRequest(&state.EditorRequest{MachineID: &m.ID})
	e.comment.Set("edit only")
	e.save(false)
	assertStoredIdentity(t, app, m.ID, private.ID)
}
