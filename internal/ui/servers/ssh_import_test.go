package servers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/delete-cloud/tamigo/internal/domain"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/google/uuid"
)

func TestSSHImportAgentPinsSidecarBySocketAndKey(t *testing.T) {
	app := newTestApp(t)
	ctrl := newController(app)
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b.pub"), filepath.Join(dir, "c")
	var keys []string
	for _, path := range []string{a, b, c} {
		_, pub, err := app.GenerateEd25519Key("test")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, canonicalImportedKey(pub))
		if err := os.WriteFile(publicKeyPath(path), []byte(keys[len(keys)-1]+" new-comment\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save := func(socket, key string, private bool) uuid.UUID {
		id := domain.Identity{ID: uuid.New(), PublicKey: key}
		id.SetAgentSocket(&socket)
		id.SetPrivate(private)
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		return id.ID
	}
	pinned := save("", keys[0]+" old-comment", false)
	anyKey := save("", "", false)
	save("/different", keys[1], false)
	save("", keys[1], true)
	save("", keys[2], false)
	ctrl.importText.Set("IdentityAgent $SSH_AUTH_SOCK\nHost first\n IdentityFile \"" + a + "\"\nHost second again\n IdentityFile \"" + b + "\"\nHost any\nHost missing\n IdentityFile \"" + c + ".missing\"")
	ctrl.parseImportPreview()
	cands := ctrl.importCandidates.Peek()
	if len(cands) != 5 {
		t.Fatalf("preview: %s", ctrl.importErr.Peek())
	}
	for i, file := range []string{a, b, b, "", c + ".missing"} {
		cands[i].Credential.Set("agent:" + file)
	}
	ctrl.commitImport()
	if ctrl.importErr.Peek() == "" || len(app.Vault().Machines()) != 0 || len(app.Vault().Identities()) != 5 {
		t.Fatal("missing sidecar must never fall back to any other key")
	}
	cands[4].Selected.Set(false)
	ctrl.commitImport()
	machines := app.Machines.Peek()
	if len(machines) != 4 || len(app.Identities.Peek()) != 6 {
		t.Fatalf("import failed: %s", ctrl.importErr.Peek())
	}
	for _, m := range machines {
		if m.AssociatedIdentity == nil {
			t.Fatalf("missing identity on %s", m.Name)
		}
	}
	if *machines[0].AssociatedIdentity != pinned.String() || *machines[3].AssociatedIdentity != anyKey.String() {
		t.Fatal("agent key selection changed")
	}
	id := app.Identities.Peek()[5]
	if id.IsPrivate || !id.UsesAgent || id.AgentSocket == nil || *id.AgentSocket != "" || id.PublicKey != keys[1] || id.HasPrivateKey || *machines[1].AssociatedIdentity != id.ID.String() || *machines[2].AssociatedIdentity != id.ID.String() {
		t.Fatal("new public key must use a distinct shared identity, reused across matching hosts")
	}
}

func TestSSHImportReplacesOnlyConfirmedServerAndKeepsIdentityByUUID(t *testing.T) {
	app := newTestApp(t)
	ctrl := newController(app)
	for range 2 {
		id := domain.Identity{ID: uuid.New(), Password: "test-only"}
		id.SetName("same")
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
	}
	target := app.Identities.Peek()[1].ID.String()
	ctrl.importText.Set("Host web\n HostName old.test\n User admin\n IdentityFile /not/a/key\n ProxyJump jump")
	ctrl.parseImportPreview()
	cand := ctrl.importCandidates.Peek()[0]
	cand.Credential.Set("id:" + target)
	ctrl.commitImport()
	if len(app.Machines.Peek()) != 0 || ctrl.importErr.Peek() == "" {
		t.Fatal("proxy must require explicit trust")
	}
	cand.TrustProxy.Set(true)
	ctrl.commitImport()
	if len(app.Machines.Peek()) != 1 {
		t.Fatalf("initial import: %s", ctrl.importErr.Peek())
	}
	old := app.Machines.Peek()[0]
	old.Name = "Renamed"
	old.Group = "Primary"
	old.Comment = "Keep"
	old.SetTags([]string{"tag"})
	if err := app.SaveMachine(old); err != nil {
		t.Fatal(err)
	}
	ctrl.importText.Set("Host web\n HostName new.test\n User operator\n Port 2222")
	ctrl.parseImportPreview()
	cand = ctrl.importCandidates.Peek()[0]
	if cand.Selected.Peek() || cand.Existing == nil || cand.Credential.Peek() != "keep" {
		t.Fatal("expected a skipped replacement")
	}
	cand.Selected.Set(true)
	ctrl.commitImport()
	if ctrl.importErr.Peek() == "" || app.Machines.Peek()[0].RemoteAddress != "old.test" {
		t.Fatal("replacement must be separately confirmed")
	}
	cand.Replace.Set(true)
	ctrl.commitImport()
	got := app.Machines.Peek()[0]
	if len(app.Machines.Peek()) != 1 || got.ID != old.ID || got.Name != old.Name || got.Group != old.Group || got.Comment != old.Comment || len(got.Tags()) != 1 || got.RemoteAddress != "new.test" || got.RemotePort != "2222" || got.Username() != "operator" || got.ProxyCommand() != "" || got.Attachment[tssh.AttachmentKeyIdentityFile] != "" || got.AssociatedIdentity == nil || *got.AssociatedIdentity != target {
		t.Fatal("replacement changed unrelated state or retained stale config")
	}
}

func TestSSHImportRejectsStalePreviewAndDefaultsToDraft(t *testing.T) {
	app := newTestApp(t)
	ctrl := newController(app)
	file := filepath.Join(t.TempDir(), "id")
	raw, _, err := app.GenerateEd25519Key("test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	ctrl.importText.Set("Host test\n IdentityFile \"" + file + "\"")
	ctrl.parseImportPreview()
	ctrl.importText.Set(ctrl.importText.Peek() + "\n User changed")
	ctrl.commitImport()
	if len(app.Machines.Peek()) > 0 || ctrl.importErr.Peek() == "" {
		t.Fatal("text edit must invalidate preview")
	}
	ctrl.parseImportPreview()
	if err := app.SaveIdentity(domain.Identity{ID: uuid.New(), Password: "test-only"}); err != nil {
		t.Fatal(err)
	}
	ctrl.commitImport()
	if len(app.Machines.Peek()) > 0 || ctrl.importErr.Peek() == "" {
		t.Fatal("vault edit must invalidate preview")
	}
	ctrl.parseImportPreview()
	ctrl.commitImport()
	if len(app.Machines.Peek()) != 1 || app.Machines.Peek()[0].AssociatedIdentity != nil || len(app.Identities.Peek()) != 1 {
		t.Fatal("default import must never copy a readable key")
	}
}

func TestSSHImportKeyReadLimits(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "key")
	if err := os.WriteFile(file, []byte(strings.Repeat("x", (1<<20)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{dir, file, "relative.key"} {
		if _, err := readLocalSSHKeyFile(p); err == nil {
			t.Fatal("accepted oversized, non-regular or relative key path")
		}
	}
}

func TestSSHImportPartialPreviewSkipsOnlyUnsupportedHosts(t *testing.T) {
	app := newTestApp(t)
	ctrl := newController(app)
	ctrl.importText.Set("Host ready\n HostName app.test\nHost blocked\n ProxyCommand ssh -W %h:%p %r@jump\nHost other\n IdentityFile ~/.ssh/%C")
	ctrl.parseImportPreview()
	cands := ctrl.importCandidates.Peek()
	if len(cands) != 1 || !cands[0].Selected.Peek() || !strings.Contains(ctrl.importErr.Peek(), "blocked") || !strings.Contains(ctrl.importErr.Peek(), "other") {
		t.Fatalf("unexpected preview: %s", ctrl.importErr.Peek())
	}
	ctrl.commitImport()
	if got := app.Machines.Peek(); len(got) != 1 || got[0].RemoteAddress != "app.test" {
		t.Fatal("invalid hosts must never be imported with defaults")
	}
}

func TestSSHImportGlobalPastedIncludeNeedsExplicitConfirmation(t *testing.T) {
	app := newTestApp(t)
	ctrl := newController(app)
	ctrl.importText.Set("Include config.d/*\nHost ready\n HostName app.test")
	ctrl.parseImportPreview()
	cands := ctrl.importCandidates.Peek()
	if len(cands) != 1 || cands[0].ConfirmWithoutInclude == nil || !strings.Contains(ctrl.importErr.Peek(), "Include") {
		t.Fatalf("missing Include warning: %s", ctrl.importErr.Peek())
	}
	ctrl.commitImport()
	if len(app.Machines.Peek()) != 0 {
		t.Fatal("must not silently drop included configuration")
	}
	cands[0].ConfirmWithoutInclude.Set(true)
	ctrl.commitImport()
	if len(app.Machines.Peek()) != 1 {
		t.Fatalf("expected confirmed pasted configuration: %s", ctrl.importErr.Peek())
	}
}
