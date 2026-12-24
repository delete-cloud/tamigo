package servers

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

// All Connect tests inject Dial. No proxy, agent socket or network is used.
func newConnectApp(t *testing.T, dial state.DialFunc) *state.AppState {
	t.Helper()
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore())
	if err != nil {
		t.Fatal(err)
	}
	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	app, err := state.NewAppState(state.Options{Vault: vault, Catalog: cat, Dial: dial})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func editorHostKey(t *testing.T) xssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := xssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func connectEditor(t *testing.T, app *state.AppState) (*editorController, func() func()) {
	t.Helper()
	prev := domain.Identity{ID: uuid.New(), Password: "old-fixture"}
	prev.SetPrivate(true)
	if err := app.SaveIdentity(prev); err != nil {
		t.Fatal(err)
	}
	raw := prev.ID.String()
	m := domain.Machine{ID: uuid.New(), Name: "Fixture", RemoteAddress: "fixture.invalid", RemotePort: "22", AssociatedIdentity: &raw}
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	app.OpenServerEditor(&m.ID)
	e := newEditorController(app)
	e.loadRequest(app.EditorTarget.Peek())
	e.port.Set("2222")
	e.username.Set("test-user")
	e.proxyCommand.Set("fixture-proxy %h")
	posted := make(chan func(), 2)
	e.post = func(fn func()) { posted <- fn }
	return e, func() func() {
		t.Helper()
		select {
		case f := <-posted:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("connect did not return to UI")
			return nil
		}
	}
}

func assertOriginalServer(t *testing.T, app *state.AppState, id uuid.UUID) {
	t.Helper()
	m, ok := app.MachineByID(id)
	if !ok || m.RemotePort != "22" || m.ProxyCommand() != "" || !m.LastConnection.IsZero() {
		t.Fatal("original server changed")
	}
	ident, ok, err := m.AssociatedIdentityID()
	if !ok || err != nil {
		t.Fatal("lost original identity binding")
	}
	saved, err := app.Vault().Identity(ident)
	if err != nil || !saved.IsPrivate() || saved.Password != "old-fixture" || len(app.Vault().Identities()) != 1 {
		t.Fatal("old private credential changed or extra credential created")
	}
	if len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("terminal opened for unverified draft")
	}
}

func TestEditorConnectFailureThenExplicitSave(t *testing.T) {
	for _, mode := range []credMode{credNone, credPassword, credAgent} {
		t.Run(string(mode), func(t *testing.T) {
			key := editorHostKey(t)
			calls := 0
			app := newConnectApp(t, func(_ context.Context, o tssh.DialOptions) (*tssh.Client, error) {
				calls++
				m := o.Machine
				if m.RemotePort != "2222" || m.Username() != "test-user" || m.ProxyCommand() != "fixture-proxy %h" || o.Timeout <= 0 {
					t.Error("wrong draft settings")
				}
				switch mode {
				case credNone:
					if !m.SignsInWithoutCredentials() || o.Identity != nil || m.AssociatedIdentity != nil {
						t.Error("old credentials sent with none")
					}
				case credPassword:
					if o.Identity == nil || o.Identity.Password != "new-fixture" || !o.Identity.IsPrivate() {
						t.Error("replacement credential not used")
					}
				case credAgent:
					if o.Identity == nil || !o.Identity.UsesAgent() {
						t.Error("draft agent missing")
					}
				}
				if err := o.HostKeyChecker.VerifyHostKey(m.RemoteAddress, 2222, key); err != nil {
					t.Error(err)
				}
				return nil, errors.New("rejected new-fixture")
			})
			e, receive := connectEditor(t, app)
			e.cred.Set(mode)
			if mode == credPassword {
				e.passwordInput.Set("new-fixture")
			}
			target, id := app.EditorTarget.Peek(), e.editingID.Peek()
			gen := app.Vault().Generation()
			e.save(true)
			e.save(true)
			e.save(false)
			done := receive()
			assertOriginalServer(t, app, id)
			done()
			assertOriginalServer(t, app, id)
			if app.EditorTarget.Peek() != target || e.port.Peek() != "2222" || e.connecting.Peek() || e.editorErr.Peek() == "" || strings.Contains(e.editorErr.Peek(), "new-fixture") {
				t.Fatal("failure lost draft, leaked secret or failed to surface error")
			}
			if mode == credPassword && e.passwordInput.Peek() != "new-fixture" {
				t.Fatal("replacement input lost")
			}
			if app.Vault().Generation() != gen || len(app.Vault().KnownHosts()) != 0 {
				t.Fatal("failed verification wrote to the vault")
			}
			e.save(false)
			m, ok := app.MachineByID(id)
			if !ok || m.RemotePort != "2222" || calls != 1 || app.EditorTarget.Peek() != nil || e.passwordInput.Peek() != "" || len(app.ConsumeTerminalRequests()) != 0 {
				t.Fatal("explicit Save should persist without connecting")
			}
			if mode == credNone && (!m.SignsInWithoutCredentials() || len(app.Vault().Identities()) != 0) {
				t.Fatal("explicit Save did not remove orphaned credential")
			}
		})
	}
}

func TestEditorConnectSuccessAndChangedHostKey(t *testing.T) {
	key := editorHostKey(t)
	app := newConnectApp(t, func(_ context.Context, o tssh.DialOptions) (*tssh.Client, error) {
		if o.Identity == nil || o.Identity.Password != "old-fixture" {
			t.Error("blank input should reuse stored credential")
		}
		return nil, o.HostKeyChecker.VerifyHostKey(o.Machine.RemoteAddress, 2222, key)
	})
	e, receive := connectEditor(t, app)
	id := e.editingID.Peek()
	gen := app.Vault().Generation()
	e.save(true)
	done := receive()
	assertOriginalServer(t, app, id)
	done()
	m, ok := app.MachineByID(id)
	reqs := app.ConsumeTerminalRequests()
	if !ok || m.LastConnection.IsZero() || m.RemotePort != "2222" || app.EditorTarget.Peek() != nil || len(reqs) != 1 || reqs[0].MachineID != id {
		t.Fatal("verified server did not persist and launch once")
	}
	if gen+1 != app.Vault().Generation() || len(app.KnownHosts.Peek()) != 1 {
		t.Fatal("first key and machine should commit together")
	}
	key = editorHostKey(t)
	app.OpenServerEditor(&id)
	e.loadRequest(app.EditorTarget.Peek())
	e.label.Set("changed")
	app.Locale.Set(i18n.LocaleZHCN)
	e.save(true)
	receive()()
	if !strings.Contains(e.editorErr.Peek(), "主机密钥") || app.EditorTarget.Peek() == nil || len(app.ConsumeTerminalRequests()) != 0 || gen+1 != app.Vault().Generation() {
		t.Fatal("changed host key must block saving and launch")
	}
}

func TestEditorConnectStaleSuccess(t *testing.T) {
	for _, action := range []string{"edit", "replace", "cancel", "close", "vault change"} {
		t.Run(action, func(t *testing.T) {
			app := newConnectApp(t, func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
				return nil, nil
			})
			e, receive := connectEditor(t, app)
			id := e.editingID.Peek()
			e.passwordInput.Set("replacement")
			e.save(true)
			done := receive()
			switch action {
			case "edit":
				e.passwordInput.Set("further-edit")
			case "replace":
				app.OpenServerEditor(nil)
				e.loadRequest(app.EditorTarget.Peek())
				e.address.Set("another.invalid")
			case "cancel":
				e.cancelConnect()
			case "close":
				e.forceClose()
			case "vault change":
				if err := app.SaveSnippet(domain.Snippet{ID: uuid.New(), Name: "fixture", Code: "fixture"}); err != nil {
					t.Fatal(err)
				}
			}
			target := app.EditorTarget.Peek()
			done()
			assertOriginalServer(t, app, id)
			if app.EditorTarget.Peek() != target || e.connecting.Peek() {
				t.Fatal("late success disturbed the current editor")
			}
			if action == "vault change" && e.editorErr.Peek() == "" {
				t.Fatal("save conflict not reported")
			}
		})
	}
}

func TestEditorConnectButtonCancelAndSave(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})
	app := newConnectApp(t, func(ctx context.Context, o tssh.DialOptions) (*tssh.Client, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	})
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()
	app.OpenServerEditor(nil)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	if err := tt.Focus("Address"); err != nil {
		t.Fatal(err)
	}
	tt.Type("fixture.invalid")
	click("Password")
	if err := tt.Focus("Server password"); err != nil {
		t.Fatal(err)
	}
	tt.Type("fixture")
	click("Connect")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("Connect did not start verification")
	}
	if !tt.HasText("Connecting") || len(app.Vault().Machines()) != 0 || len(app.Vault().Identities()) != 0 {
		t.Fatal("unverified draft persisted or missing progress")
	}
	click("Cancel")
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("Cancel did not stop dial")
	}
	click("Save")
	if len(app.Vault().Machines()) != 1 || len(app.Vault().Identities()) != 1 || len(app.ConsumeTerminalRequests()) != 0 {
		t.Fatal("explicit Save after cancel failed")
	}
	assertHealthy(t, tt)
}

func TestEditorConnectSharedIdentityReplacesPrivateOnlyAfterSuccess(t *testing.T) {
	key := editorHostKey(t)
	shared := domain.Identity{ID: uuid.New(), Password: "shared-fixture"}
	app := newConnectApp(t, func(_ context.Context, o tssh.DialOptions) (*tssh.Client, error) {
		if o.Identity == nil || o.Identity.ID != shared.ID || o.Identity.Password != shared.Password {
			t.Error("did not dial with the selected shared identity")
		}
		return nil, o.HostKeyChecker.VerifyHostKey(o.Machine.RemoteAddress, 2222, key)
	})
	e, receive := connectEditor(t, app)
	old, id := *e.existingPrivateID, e.editingID.Peek()
	if err := app.SaveIdentity(shared); err != nil {
		t.Fatal(err)
	}
	e.cred.Set(credIdentity)
	e.identityID.Set(shared.ID.String())
	gen := app.Vault().Generation()
	e.save(true)
	done := receive()
	assertStoredIdentity(t, app, id, old)
	if app.Vault().Generation() != gen {
		t.Fatal("verification changed the saved identity")
	}
	done()
	assertStoredIdentity(t, app, id, shared.ID)
	if _, ok := app.IdentityByID(old); ok || len(app.Vault().Identities()) != 1 || app.Vault().Generation() != gen+1 {
		t.Fatal("expected one atomic replacement with orphan cleanup")
	}
	if req := app.ConsumeTerminalRequests(); len(req) != 1 || req[0].MachineID != id {
		t.Fatal("missing terminal request after replacement")
	}
}

func TestEditorRejectsChangedServerBeforeVerifyOrSave(t *testing.T) {
	app := newTestApp(t)
	m := domain.Machine{ID: uuid.New(), Name: "Before", RemoteAddress: "fixture.invalid", RemotePort: "22"}
	m.SetSignsInWithoutCredentials(true)
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	c := newEditorController(app)
	c.loadRequest(&state.EditorRequest{MachineID: &m.ID})
	m.Name = "Synced"
	if err := app.SaveMachine(m); err != nil {
		t.Fatal(err)
	}
	for _, connect := range []bool{true, false} {
		c.save(connect)
		got, _ := app.MachineByID(m.ID)
		if got.Name != "Synced" || c.editorErr.Peek() == "" || c.connecting.Peek() {
			t.Fatal("applied a stale server edit")
		}
	}
}

func TestDeletedIdentityCannotReplacePrivateCredential(t *testing.T) {
	app := newTestApp(t)
	e, _ := connectEditor(t, app)
	id := e.editingID.Peek()
	before, _ := app.MachineByID(id)
	previous, _, _ := before.AssociatedIdentityID()
	shared := domain.Identity{ID: uuid.New(), Password: "test-only"}
	if err := app.SaveIdentity(shared); err != nil {
		t.Fatal(err)
	}
	e.cred.Set(credIdentity)
	e.identityID.Set(shared.ID.String())
	if err := app.DeleteIdentity(shared.ID); err != nil {
		t.Fatal(err)
	}
	e.save(false)
	assertStoredIdentity(t, app, id, previous)
	if _, ok := app.IdentityByID(previous); !ok || e.editorErr.Peek() == "" {
		t.Fatal("lost private credential")
	}
}

func TestPrivateCredentialReplacedWhileEditing(t *testing.T) {
	app := newTestApp(t)
	e, _ := connectEditor(t, app)
	id := *e.existingPrivateID
	updated, err := app.Vault().Identity(id)
	if err != nil {
		t.Fatal(err)
	}
	e.passwordInput.Set("draft")
	updated.Password = "current"
	if err := app.SaveIdentity(updated); err != nil {
		t.Fatal(err)
	}
	e.save(false)
	got, err := app.Vault().Identity(id)
	if err != nil || got.Password != updated.Password || e.editorErr.Peek() == "" {
		t.Fatal("stale draft overwrote a newer credential")
	}
}

func TestPrivateCredentialChangeBlocksDetach(t *testing.T) {
	for _, connect := range []bool{false, true} {
		app := newConnectApp(t, func(context.Context, tssh.DialOptions) (*tssh.Client, error) {
			t.Error("stale editor dialed")
			return nil, nil
		})
		e, _ := connectEditor(t, app)
		id := *e.existingPrivateID
		e.cred.Set(credNone)
		updated, err := app.Vault().Identity(id)
		if err != nil {
			t.Fatal(err)
		}
		updated.Password = "updated"
		if err := app.SaveIdentity(updated); err != nil {
			t.Fatal(err)
		}
		e.save(connect)
		assertStoredIdentity(t, app, e.editingID.Peek(), id)
		got, err := app.Vault().Identity(id)
		if err != nil || got.Password != updated.Password || e.connecting.Peek() || e.editorErr.Peek() == "" {
			t.Fatal("stale editor detached newer private identity")
		}
	}
}
