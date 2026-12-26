package vault

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestIdentityAgentBothEditorsPreserveSocketAndPin(t *testing.T) {
	app := newTestApp(t, nil)
	_, pin, err := app.GenerateEd25519Key("saved")
	if err != nil {
		t.Fatal(err)
	}
	for _, socket := range []string{"", domain.OnePasswordAgentSocket, "~/agent dir/test.sock"} {
		id := domain.Identity{ID: uuid.New(), Username: "test", PublicKey: pin}
		id.SetAgentSocket(&socket)
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		c := newIdentitiesController(app)
		for _, route := range []string{"detail", "sheet"} {
			red, _ := app.IdentityByID(id.ID)
			if route == "detail" {
				c.loadDetail(red)
				c.detailComment.Set(route)
				c.saveDetail()
			} else {
				c.openEdit(red)
				c.comment.Set(route)
				c.saveEditor()
			}
			got, ok := app.IdentityByID(id.ID)
			if !ok || got.AgentSocket == nil || *got.AgentSocket != socket || got.PublicKey != pin || got.Comment != route {
				t.Fatalf("%s changed socket or pin for %q, errors %q %q", route, socket, c.detailErr.Peek(), c.editorErr.Peek())
			}
		}
	}
}

func TestIdentityAgentSocketChangesAndPinIsolation(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	c.openCreate()
	c.authMode.Set(identModeSSHAgent)
	c.editorAgent.custom.Set(true)
	c.editorAgent.path.Set("  ")
	c.saveEditor()
	if c.editorErr.Peek() == "" || len(app.Identities.Peek()) != 0 {
		t.Fatal("blank custom path must not select system agent")
	}
	c.editorAgent.path.Set("/fake/one.sock")
	c.saveEditor()
	id := c.detailID.Peek()
	if id == uuid.Nil || c.detailAgent.path.Peek() != "/fake/one.sock" {
		t.Fatal("custom path did not reach detail editor")
	}
	c.detailAgent.path.Set("/fake/two.sock")
	c.saveDetail()
	got, _ := app.IdentityByID(id)
	if got.AgentSocket == nil || *got.AgentSocket != "/fake/two.sock" {
		t.Fatal("custom path edit was lost")
	}
	c.detailAgent.custom.Set(false)
	c.saveDetail()
	got, _ = app.IdentityByID(id)
	if got.AgentSocket == nil || *got.AgentSocket != "" {
		t.Fatal("explicit system agent selection not saved")
	}
	c.openEdit(domain.Identity{ID: uuid.New(), PrivateKey: "fake", PublicKey: "local key"}.Redacted())
	if c.editorAgent.selected.Peek() != "" || c.editorAgent.path.Peek() != "" {
		t.Fatal("local key or previous path leaked into agent editor")
	}
}

func TestIdentityAgentRefreshAndPick(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	path := "/fake/agent.sock"
	id := domain.Identity{ID: uuid.New(), Username: "test"}
	id.SetAgentSocket(&path)
	if err := app.SaveIdentity(id); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for range 2 {
		_, pub, err := app.GenerateEd25519Key("same")
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, strings.TrimSpace(pub))
	}
	c.detailAgent.list = func(socket string) ([]string, error) {
		if socket != path {
			return nil, errors.New("wrong socket")
		}
		return lines, nil
	}
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 1280, 960)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()
	click := func(text string) {
		t.Helper()
		if err := tt.Click(text); err != nil {
			t.Fatalf("%s: %v, texts %v", text, err, tt.Texts())
		}
		tt.Frame()
	}
	click("Refresh keys")
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) && c.detailAgent.result.Peek() != nil && c.detailAgent.result.Peek().loading {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	click("Any key in this agent")
	menu := tt.Menu()
	if len(menu) != 3 || menu[1] == menu[2] {
		t.Fatalf("expected distinct agent keys, menu %v, texts %v", menu, tt.Texts())
	}
	if err := tt.ChooseMenuItem(menu[2]); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click("Save")
	got, _ := app.IdentityByID(id.ID)
	if got.PublicKey != lines[1] || got.AgentSocket == nil || *got.AgentSocket != path {
		t.Fatal("did not save selected key and socket")
	}
	click("More")
	tt.Frame()
	if err := tt.ChooseMenuItem("Edit in Sheet"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.editorAgent.selected.Peek() != lines[1] || !tt.HasText(menu[2]) {
		t.Fatal("sheet did not load latest selection")
	}
	assertHealthy(t, tt)
}

func TestIdentityAgentMissingOrRenamedKey(t *testing.T) {
	app := newTestApp(t, nil)
	_, pub, err := app.GenerateEd25519Key("saved")
	if err != nil {
		t.Fatal(err)
	}
	pub = strings.TrimSpace(pub)
	renamed := formatPublicKeyWithComment(pub, "renamed")
	for _, result := range []*agentKeyResult{nil, {err: errors.New("offline")}, {}, {lines: []string{renamed}}} {
		opts := agentKeyOptions(i18n.LocaleZHCN, pub, result)
		if len(opts) != 2 || opts[0].Value != "" || opts[1].Value != pub {
			t.Fatal("refresh lost or duplicated the selected key")
		}
		if result != nil && result.err == nil && strings.Contains(opts[1].Label, "未找到") != (len(result.lines) == 0) {
			t.Fatal("missing key status must match key material")
		}
	}
}

func TestIdentityAgentRefreshInvalidatedOnPathChange(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	sock := "/fake/original.sock"
	_, pub, err := app.GenerateEd25519Key("saved")
	if err != nil {
		t.Fatal(err)
	}
	id := domain.Identity{ID: uuid.New(), Username: "test", PublicKey: pub}
	id.SetAgentSocket(&sock)
	if err := app.SaveIdentity(id); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	c.editorAgent.list = func(string) ([]string, error) {
		<-release
		return []string{pub}, nil
	}
	tt := ui.NewTester(mountPage(app, func(*state.AppState) ui.Element { return c.page() }), 390, 900)
	defer tt.Close()
	tt.Frame()
	c.openEdit(id.Redacted())
	tt.Frame()
	if err := tt.Click("Refresh keys"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if r := c.editorAgent.result.Peek(); r == nil || !r.loading {
		t.Fatal("expected pending refresh")
	}
	c.editorAgent.path.Set("/fake/another.sock")
	tt.Frame()
	if c.editorAgent.result.Peek() != nil || c.editorAgent.selected.Peek() != pub {
		t.Fatal("socket change must invalidate results without clearing the selected key")
	}
	assertHealthy(t, tt)
}
