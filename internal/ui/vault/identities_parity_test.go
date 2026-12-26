package vault

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func identParityNewDesktopTester(t *testing.T, c *identitiesController) *ui.Tester {
	t.Helper()
	tt := ui.NewTesterWith(func() {
		c.app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Light()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			c.page()
		})
	}, 1280, 820, ui.TesterOptions{Dark: false})
	tt.SetSystemMenus(true)
	tt.Frame()
	t.Cleanup(tt.Close)
	return tt
}

func TestIdentitiesParityToolbarCapsuleAndNewKeySheet(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		app := newTestApp(t, nil)
		c := newIdentitiesController(app)
		tt := identParityNewDesktopTester(t, c)

		if !tt.HasExactText("New") {
			t.Fatalf("expected visible New capsule text, got %v", tt.Texts())
		}
		if err := tt.Click("New Key"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		if !c.editorOpen.Peek() {
			t.Fatal("expected editorOpen after New Key click")
		}
		if !tt.HasExactText("New SSH Key") || !tt.HasExactText("SSH key") || !tt.HasExactText("SSH agent") {
			t.Fatalf("expected New SSH Key sheet and two auth tabs, got %v", tt.Texts())
		}
		if tt.HasExactText("Password") {
			t.Fatalf("openCreate must not include Password tab: %v", tt.Texts())
		}

		if err := tt.Click("SSH agent"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if c.authMode.Peek() != identModeSSHAgent {
			t.Fatalf("authMode = %v, want agent", c.authMode.Peek())
		}
		if err := tt.Click("SSH key"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if c.authMode.Peek() != identModeKey {
			t.Fatalf("authMode = %v, want key", c.authMode.Peek())
		}

		nameRect, okN := tt.Find("Sheet Identity Name")
		groupRect, okG := tt.Find("Sheet Identity Group")
		titleRect, okT := tt.Find("New SSH Key")
		saveRect, okS := tt.Find("Save")
		if !okN || !okG || !okT || !okS {
			t.Fatalf("missing rects: name=%v group=%v title=%v save=%v", okN, okG, okT, okS)
		}
		dy := nameRect.Y - groupRect.Y
		if dy < 0 {
			dy = -dy
		}
		if dy > 1.5 || groupRect.X <= nameRect.X {
			t.Fatalf("expected side-by-side Name/Group, name=%+v group=%+v", nameRect, groupRect)
		}
		if nameRect.W < 230 || nameRect.W > 252 || groupRect.W < 230 || groupRect.W > 252 {
			t.Fatalf("expected ~242pt columns, name.W=%v group.W=%v", nameRect.W, groupRect.W)
		}
		dw := nameRect.W - groupRect.W
		if dw < 0 {
			dw = -dw
		}
		if dw > 2 {
			t.Fatalf("expected equal column widths, dw=%v", dw)
		}
		if saveRect.Y <= titleRect.Y+450 || saveRect.H < 28 {
			t.Fatalf("expected sheet footer near bottom of 600pt panel, save=%+v title=%+v", saveRect, titleRect)
		}

		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if c.editorOpen.Peek() {
			t.Fatal("expected editorOpen false after Cancel")
		}
		assertHealthy(t, tt)
	})

	t.Run("one-key", func(t *testing.T) {
		app := newTestApp(t, nil)
		pemText, pubText, err := app.GenerateEd25519Key("one@ctx")
		if err != nil {
			t.Fatal(err)
		}
		id := domain.Identity{ID: uuid.New(), PrivateKey: pemText, PublicKey: strings.TrimSpace(pubText)}
		id.SetName("One Key")
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		c := newIdentitiesController(app)
		tt := identParityNewDesktopTester(t, c)
		tt.Frame()
		if c.selectedID.Peek() != id.ID {
			t.Fatalf("expected initial selection %v, got %v", id.ID, c.selectedID.Peek())
		}
		if !tt.HasExactText("New") {
			t.Fatal("expected visible New capsule text")
		}
		if err := tt.Click("New Key"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !c.editorOpen.Peek() {
			t.Fatal("expected editorOpen true")
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if c.editorOpen.Peek() {
			t.Fatal("expected editorOpen false after Cancel")
		}
		assertHealthy(t, tt)
	})
}

func TestIdentitiesParityGroupingSearchAndSelection(t *testing.T) {
	app := newTestApp(t, nil)
	seedPW := func(name, user, group, comment, pw string, isPriv bool) domain.Identity {
		id := domain.Identity{ID: uuid.New(), Username: user, Group: group, Comment: comment, Password: pw}
		id.SetName(name)
		id.SetPrivate(isPriv)
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	alpha := seedPW("alpha", "secretloginname", "Work", "alpha note", "pw-alpha-secret", false)
	beta := seedPW("beta", "deploy", "Work", "", "pw-beta-secret", false)
	_ = seedPW("solo", "deploy", "", "", "pw-solo-secret", false)
	zeta := seedPW("zeta", "deploy", "AAA Ops", "", "pw-zeta-secret", false)
	_ = seedPW("server-only-secret", "root", "AAA Ops", "", "pw-priv-secret", true)

	c := newIdentitiesController(app)
	tt := identParityNewDesktopTester(t, c)
	tt.Frame()
	tt.Frame()
	tt.Advance(time.Millisecond)
	tt.Frame()

	if !tt.HasExactText("AAA OPS") || !tt.HasExactText("WORK") || tt.HasExactText("DEFAULT") {
		t.Fatalf("unexpected group headers: %v", tt.Texts())
	}
	rAlpha, okA := tt.Find("alpha")
	rBeta, okB := tt.Find("beta")
	rSolo, okS := tt.Find("solo")
	rZeta, okZ := tt.Find("zeta")
	rG1, okG1 := tt.Find("AAA OPS")
	rG2, okG2 := tt.Find("WORK")
	if !okA || !okB || !okS || !okZ || !okG1 || !okG2 {
		t.Fatalf("missing row/header rects: %v %v %v %v %v %v", okA, okB, okS, okZ, okG1, okG2)
	}
	if !(rG1.Y < rZeta.Y && rZeta.Y < rG2.Y && rG2.Y < rAlpha.Y && rAlpha.Y < rBeta.Y && rBeta.Y < rSolo.Y) {
		t.Fatalf("unexpected group/row order: g1=%v zeta=%v g2=%v alpha=%v beta=%v solo=%v",
			rG1.Y, rZeta.Y, rG2.Y, rAlpha.Y, rBeta.Y, rSolo.Y)
	}
	if tt.HasText("server-only-secret") {
		t.Fatal("server-private identity must be excluded from list")
	}
	if c.selectedID.Peek() != zeta.ID || c.detailID.Peek() != zeta.ID || c.detailName.Peek() != "zeta" {
		t.Fatalf("initial selection mismatch: sel=%v detail=%v name=%q", c.selectedID.Peek(), c.detailID.Peek(), c.detailName.Peek())
	}

	if err := tt.Click("beta"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.selectedID.Peek() != beta.ID || c.detailID.Peek() != beta.ID || c.detailName.Peek() != "beta" || c.editorOpen.Peek() {
		t.Fatalf("single-click beta state mismatch: sel=%v detail=%v name=%q editor=%v",
			c.selectedID.Peek(), c.detailID.Peek(), c.detailName.Peek(), c.editorOpen.Peek())
	}

	c.detailName.Set("Uncommitted Beta Name")
	p := rBeta.Center()
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.PressButton(p, 0, 2)
	tt.ReleaseButton(p, 0)
	tt.Frame()
	if c.editorOpen.Peek() || c.detailName.Peek() != "Uncommitted Beta Name" {
		t.Fatalf("double-click on selected row clobbered edit or opened sheet: editor=%v name=%q",
			c.editorOpen.Peek(), c.detailName.Peek())
	}

	c.detailName.Set("Committed Beta")
	if err := tt.Click("alpha"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.selectedID.Peek() != alpha.ID {
		t.Fatalf("expected selection switched to alpha, got %v", c.selectedID.Peek())
	}
	storedBeta, err := app.Vault().Identity(beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedBeta.Name() != "Committed Beta" {
		t.Fatalf("expected auto-commit of beta name, got %q", storedBeta.Name())
	}

	c.query.Set("secretloginname")
	tt.Frame()
	if _, foundAlpha := tt.Find("alpha"); foundAlpha {
		t.Fatal("username must not be matched by desktop search")
	}
	c.query.Set("work")
	tt.Frame()
	if _, ok1 := tt.Find("alpha"); !ok1 {
		t.Fatal("expected alpha matched by group query")
	}
	if _, ok2 := tt.Find("Committed Beta"); !ok2 {
		t.Fatal("expected beta matched by group query")
	}
	c.query.Set("")
	tt.Frame()
	if err := tt.Click("Committed Beta"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	c.query.Set("solo")
	tt.Frame()
	if c.selectedID.Peek() != beta.ID || c.detailID.Peek() != beta.ID {
		t.Fatalf("selection must stay on filtered-out beta: sel=%v detail=%v", c.selectedID.Peek(), c.detailID.Peek())
	}
	assertHealthy(t, tt)
}

func TestIdentitiesParityRowLabelsAndContextMenuExactOrder(t *testing.T) {
	app := newTestApp(t, nil)
	rawPriv, rawPub, err := app.GenerateEd25519Key("ctx@test")
	if err != nil {
		t.Fatal(err)
	}
	keyIdent := domain.Identity{ID: uuid.New(), Username: "deploy", PrivateKey: rawPriv, PublicKey: strings.TrimSpace(rawPub), Comment: "prod"}
	keyIdent.SetName("Key One")
	if err := app.SaveIdentity(keyIdent); err != nil {
		t.Fatal(err)
	}
	redKey, okR := app.IdentityByID(keyIdent.ID)
	if !okR {
		t.Fatal("expected redKey")
	}
	sock := domain.OnePasswordAgentSocket
	agentIdent := domain.Identity{ID: uuid.New(), PublicKey: strings.TrimSpace(rawPub)}
	agentIdent.SetAgentSocket(&sock)
	agentIdent.SetName("Agent One")
	if err := app.SaveIdentity(agentIdent); err != nil {
		t.Fatal(err)
	}
	pwIdent := domain.Identity{ID: uuid.New(), Password: "plain-pw-secret"}
	pwIdent.SetName("Plain PW")
	if err := app.SaveIdentity(pwIdent); err != nil {
		t.Fatal(err)
	}

	c := newIdentitiesController(app)
	tt := identParityNewDesktopTester(t, c)
	tt.Frame()
	tt.Frame()

	if !tt.HasExactText("ED25519 · prod") || !tt.HasExactText("1Password") {
		t.Fatalf("missing expected row labels: %v", tt.Texts())
	}
	title, sub := identParityRowLabels(i18n.LocaleEN, app, redKey)
	if title != "Key One" || sub != "ED25519 · prod" {
		t.Fatalf("identParityRowLabels = %q, %q", title, sub)
	}

	r, ok := tt.Find("Key One")
	if !ok {
		t.Fatal("Key One not found")
	}
	tt.RightClickAt(r.Center())
	tt.Frame()
	wantMenu := []string{"Duplicate", "Copy Public Key", "-", "Delete…"}
	if !slices.Equal(tt.Menu(), wantMenu) {
		t.Fatalf("menu=%v", tt.Menu())
	}
	sm := tt.SystemMenu()
	if sm == nil || len(sm.Items) != 4 {
		t.Fatalf("expected 4 system menu entries (3 items + separator), got %+v", sm)
	}
	if !sm.Items[0].Enabled || !sm.Items[1].Enabled || !sm.Items[3].Enabled {
		t.Fatalf("expected enabled context menu items: %+v", sm.Items)
	}
	if err := tt.ChooseMenuItem("Copy Public Key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := tt.Clipboard()
	if got != redKey.PublicKey || got == "" || strings.Contains(got, "PRIVATE KEY") || got == rawPriv {
		t.Fatalf("unexpected clipboard public key")
	}

	rPW, okPW := tt.Find("Plain PW")
	if !okPW {
		t.Fatal("Plain PW not found")
	}
	tt.RightClickAt(rPW.Center())
	tt.Frame()
	if !slices.Equal(tt.Menu(), wantMenu) {
		t.Fatalf("password row menu=%v", tt.Menu())
	}
	if sm := tt.SystemMenu(); sm == nil || sm.Items[1].Enabled {
		t.Fatal("Copy Public Key must be disabled for password identity without public key")
	}
	prevClip := tt.Clipboard()
	if err := tt.ChooseMenuItem("Copy Public Key"); err == nil {
		t.Fatal("disabled item must not be choosable")
	}
	tt.CloseMenu()
	tt.Frame()
	if tt.Clipboard() != prevClip {
		t.Fatal("clipboard must not change when disabled Copy Public Key attempted")
	}
	assertHealthy(t, tt)
}

func TestIdentitiesParityDuplicateAndDeleteConfirm(t *testing.T) {
	t.Run("two-users-and-duplicate", func(t *testing.T) {
		app := newTestApp(t, nil)
		origPriv, rawPub, err := app.GenerateEd25519Key("dup@ctx")
		if err != nil {
			t.Fatal(err)
		}
		origPass := "dup-orig-pass-44"
		keyIdent := domain.Identity{ID: uuid.New(), PrivateKey: origPriv, PublicKey: strings.TrimSpace(rawPub), Password: origPass}
		keyIdent.SetName("Dup Source")
		if err := app.SaveIdentity(keyIdent); err != nil {
			t.Fatal(err)
		}
		idStr := keyIdent.ID.String()
		for i, name := range []string{"web-01", "web-02"} {
			addr := "203.0.113.10"
			if i == 1 {
				addr = "203.0.113.11"
			}
			m := domain.Machine{ID: uuid.New(), Name: name, RemoteAddress: addr, RemotePort: "22", AssociatedIdentity: &idStr}
			if err := app.SaveMachine(m); err != nil {
				t.Fatal(err)
			}
		}

		c := newIdentitiesController(app)
		tt := identParityNewDesktopTester(t, c)
		tt.Frame()
		tt.Frame()

		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		wantMore := []string{"Duplicate", "-", "Delete…", "-", "Edit in Sheet", "Generate Ed25519"}
		if !slices.Equal(tt.Menu(), wantMore) {
			t.Fatalf("More menu = %v, want %v", tt.Menu(), wantMore)
		}
		tt.CloseMenu()
		tt.Frame()

		r, ok := tt.Find("Dup Source")
		if !ok {
			t.Fatal("Dup Source row not found")
		}
		tt.RightClickAt(r.Center())
		tt.Frame()
		if err := tt.ChooseMenuItem("Duplicate"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if len(app.Identities.Peek()) != 2 {
			t.Fatalf("expected 2 identities after duplicate, got %d", len(app.Identities.Peek()))
		}
		var newID uuid.UUID
		foundCopy := false
		for _, red := range app.Identities.Peek() {
			if red.ID != keyIdent.ID {
				newID = red.ID
				if red.Name == "Dup Source copy" {
					foundCopy = true
				}
			}
		}
		if !foundCopy || newID == uuid.Nil || !tt.HasText("Dup Source copy") {
			t.Fatalf("expected Dup Source copy present, foundCopy=%v texts=%v", foundCopy, tt.Texts())
		}
		copyFull, err := app.Vault().Identity(newID)
		if err != nil {
			t.Fatal(err)
		}
		if copyFull.PrivateKey != origPriv || copyFull.Password != origPass {
			t.Fatal("duplicate did not preserve stored secrets in vault")
		}
		assertNoSecretInTexts(t, tt, origPass, origPriv, "BEGIN OPENSSH PRIVATE KEY")

		r2, ok2 := tt.Find("Dup Source")
		if !ok2 {
			t.Fatal("original Dup Source still in list")
		}
		tt.RightClickAt(r2.Center())
		tt.Frame()
		if err := tt.ChooseMenuItem("Delete…"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasExactText("Delete identity Dup Source?") || !tt.HasExactText("2 servers use it and will try automatic identities instead.") {
			t.Fatalf("expected 2-server delete confirm text, got %v", tt.Texts())
		}
		for _, sTxt := range tt.Texts() {
			if strings.Contains(sTxt, "Tamio") {
				t.Fatalf("forbidden brand string in UI: %q", sTxt)
			}
		}
		if _, ok := app.IdentityByID(keyIdent.ID); !ok {
			t.Fatal("deleted before confirm")
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := app.IdentityByID(keyIdent.ID); !ok {
			t.Fatal("cancel must keep identity")
		}

		r3, ok3 := tt.Find("Dup Source")
		if !ok3 {
			t.Fatal("Dup Source row not found after cancel")
		}
		tt.RightClickAt(r3.Center())
		tt.Frame()
		if err := tt.ChooseMenuItem("Delete…"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("Delete"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, ok := app.IdentityByID(keyIdent.ID); ok {
			t.Fatal("identity still present after confirmed Delete")
		}
		if len(app.Identities.Peek()) != 1 {
			t.Fatalf("expected 1 remaining duplicate, got %d", len(app.Identities.Peek()))
		}
		assertHealthy(t, tt)
	})

	t.Run("zero-users", func(t *testing.T) {
		app := newTestApp(t, nil)
		id := domain.Identity{ID: uuid.New(), Password: "pw-zero"}
		id.SetName("Unused Key")
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		c := newIdentitiesController(app)
		tt := identParityNewDesktopTester(t, c)
		tt.Frame()
		if err := tt.Click("More"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.ChooseMenuItem("Delete…"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasExactText("Its password and keys are removed from Tamigo.") {
			t.Fatalf("expected unused delete text, got %v", tt.Texts())
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		assertHealthy(t, tt)
	})

	t.Run("one-user-zh", func(t *testing.T) {
		app := newTestApp(t, nil)
		id := domain.Identity{ID: uuid.New(), Password: "pw-zh"}
		id.SetName("zh-key")
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
		idStr := id.ID.String()
		m := domain.Machine{ID: uuid.New(), Name: "alpha", RemoteAddress: "203.0.113.20", RemotePort: "22", AssociatedIdentity: &idStr}
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
		c := newIdentitiesController(app)
		tt := identParityNewDesktopTester(t, c)
		app.Locale.Set(i18n.LocaleZHCN)
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find("zh-key")
		if !ok {
			t.Fatal("zh-key row not found")
		}
		tt.RightClickAt(r.Center())
		tt.Frame()
		if err := tt.ChooseMenuItem("删除…"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !tt.HasExactText("要删除身份凭证“zh-key”吗？") || !tt.HasExactText("有 1 台服务器正在使用此凭证，删除后将尝试自动匹配凭证。") {
			t.Fatalf("expected zh delete confirm strings, got %v", tt.Texts())
		}
		if err := tt.Click("删除"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if _, okDel := app.IdentityByID(id.ID); okDel {
			t.Fatal("expected zh-key deleted after confirm")
		}
		assertHealthy(t, tt)
	})
}

func TestIdentitiesParityInlineSaveKeepsBlankSecretsAndWriteOnly(t *testing.T) {
	app := newTestApp(t, nil)
	origPEM, origPub, err := app.GenerateEd25519Key("sealed@ctx")
	if err != nil {
		t.Fatal(err)
	}
	origPass := "vault-password-7788"
	id := domain.Identity{ID: uuid.New(), PrivateKey: origPEM, PublicKey: strings.TrimSpace(origPub), Password: origPass, Comment: "keep"}
	id.SetName("WriteOnly User")
	if err := app.SaveIdentity(id); err != nil {
		t.Fatal(err)
	}

	c := newIdentitiesController(app)
	tt := identParityNewDesktopTester(t, c)
	tt.Frame()
	tt.Frame()

	if c.detailID.Peek() != id.ID {
		t.Fatalf("expected detail loaded for seeded id, got %v", c.detailID.Peek())
	}
	if !tt.HasExactText("Ed25519") || !tt.HasExactText("Replace…") || !tt.HasExactText("••••••") ||
		!tt.HasExactText("PRIVATE KEY") || !tt.HasExactText("PUBLIC KEY") || !tt.HasExactText("PASSPHRASE") {
		t.Fatalf("expected sealed row and key labels, got %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, origPass, origPEM, "BEGIN OPENSSH PRIVATE KEY")
	if tt.HasExactText("Password Stored") || tt.HasText("user: ") {
		t.Fatal("legacy badges must not render on desktop detail")
	}
	if _, okU := tt.Find("Default Username"); okU {
		t.Fatal("Default Username field must not render on desktop detail")
	}

	c.detailName.Set("Renamed Inline")
	c.detailComment.Set("changed note")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	stored, err := app.Vault().Identity(id.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Password != origPass || stored.PrivateKey != origPEM || stored.Name() != "Renamed Inline" || stored.Comment != "changed note" {
		t.Fatalf("unexpected stored identity after inline save: name=%q comment=%q passKept=%v keyKept=%v",
			stored.Name(), stored.Comment, stored.Password == origPass, stored.PrivateKey == origPEM)
	}
	if c.detailPassword.Peek() != "" || c.detailPrivKey.Peek() != "" {
		t.Fatal("write-only buffers must be empty after save")
	}
	assertNoSecretInTexts(t, tt, origPass, origPEM, "BEGIN OPENSSH PRIVATE KEY")

	if err := tt.Click("Replace…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("Replace this private key?") ||
		!tt.HasExactText("The saved key is discarded when you save. Servers that trust it will not accept a new key until its public key is added.") {
		t.Fatalf("expected Replace confirm strings, got %v", tt.Texts())
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasExactText("Replace…") || c.detailReplacingKey.Peek() {
		t.Fatal("cancel on Replace confirm must keep sealed key")
	}

	if err := tt.Click("Replace…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Replace"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !c.detailReplacingKey.Peek() {
		t.Fatal("expected detailReplacingKey true after Replace confirm")
	}
	if _, okTA := tt.Find("Detail Private Key"); !okTA {
		t.Fatal("expected editable Detail Private Key TextArea after Replace")
	}

	c.detailPrivKey.Set("not-a-pem-key")
	tt.Frame()
	if !tt.HasExactText("This does not look like a private key: it starts with -----BEGIN … PRIVATE KEY-----.") {
		t.Fatalf("expected err_bad_key label, got %v", tt.Texts())
	}
	c.detailPrivKey.Set("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest")
	tt.Frame()
	if !tt.HasExactText("That is a public key. The private key starts with -----BEGIN … PRIVATE KEY-----.") {
		t.Fatalf("expected err_public_key label, got %v", tt.Texts())
	}
	c.detailPrivKey.Set("-----BEGIN OPENSSH PRIVATE KEY-----\ninvalid\n-----END OPENSSH PRIVATE KEY-----")
	tt.Frame()
	tt.Scroll(ui.Point{X: 1000, Y: 500}, 0, 10000)
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.detailErr.Peek() == "" {
		t.Fatal("expected detailErr for invalid PEM on Save")
	}
	stored2, err := app.Vault().Identity(id.ID)
	if err != nil || stored2.PrivateKey != origPEM {
		t.Fatal("invalid PEM save must not overwrite stored private key")
	}

	if err := tt.Click("Revert"); err != nil {
		rr, okR := tt.Find("Revert")
		sr, okS := tt.Find("Save")
		t.Fatalf("%v (revert=%+v ok=%v save=%+v ok=%v)", err, rr, okR, sr, okS)
	}
	tt.Frame()
	if c.detailReplacingKey.Peek() || c.detailErr.Peek() != "" {
		t.Fatalf("Revert must reset replacingKey and detailErr: replacing=%v err=%q", c.detailReplacingKey.Peek(), c.detailErr.Peek())
	}
	if _, okTA2 := tt.Find("Detail Private Key"); okTA2 {
		t.Fatal("Revert must restore sealed row (hide private key TextArea)")
	}
	if !tt.HasExactText("Replace…") {
		t.Fatal("expected Replace… button visible after Revert")
	}
	assertNoSecretInTexts(t, tt, origPass, origPEM, "BEGIN OPENSSH PRIVATE KEY")
	assertHealthy(t, tt)
}

func TestIdentitiesParityKeygenMenuPathEncryptionAndNonLeak(t *testing.T) {
	app := newTestApp(t, nil)
	seed := domain.Identity{ID: uuid.New(), Password: "seed-pw-1"}
	seed.SetName("Seed PW")
	if err := app.SaveIdentity(seed); err != nil {
		t.Fatal(err)
	}

	c := newIdentitiesController(app)
	tt := identParityNewDesktopTester(t, c)
	tt.Frame()
	tt.Frame()

	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Generate Ed25519"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !c.keygenOpen.Peek() || !c.keygenHasKey.Peek() {
		t.Fatalf("expected keygen sheet open with generated key, open=%v hasKey=%v", c.keygenOpen.Peek(), c.keygenHasKey.Peek())
	}
	if err := tt.Focus("Key Passphrase"); err != nil {
		t.Fatal(err)
	}
	tt.Type("kg-pass-9922")
	tt.Frame()
	if c.keygenPassphrase.Peek() != "kg-pass-9922" {
		t.Fatalf("keygenPassphrase signal = %q", c.keygenPassphrase.Peek())
	}
	if err := tt.Click("Regenerate"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !c.keygenHasKey.Peek() {
		t.Fatal("expected keygenHasKey true after Regenerate")
	}
	if !tt.HasExactText("Private key sealed (write-only)") || !tt.HasText("ssh-ed25519 ") {
		t.Fatal("expected sealed tag and public key text in keygen sheet")
	}
	assertNoSecretInTexts(t, tt, c.keygenPrivatePEM, "BEGIN OPENSSH PRIVATE KEY", "BEGIN PRIVATE KEY", "kg-pass-9922")

	if err := tt.Click("Save to Identities"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.keygenOpen.Peek() || len(app.Identities.Peek()) != 2 {
		t.Fatalf("expected keygen closed and 2 identities, open=%v count=%d", c.keygenOpen.Peek(), len(app.Identities.Peek()))
	}
	var newID uuid.UUID
	for _, r := range app.Identities.Peek() {
		if r.ID != seed.ID {
			newID = r.ID
		}
	}
	if newID == uuid.Nil {
		t.Fatal("new keygen identity not found")
	}
	full, err := app.Vault().Identity(newID)
	if err != nil {
		t.Fatal(err)
	}
	assertPEMEncryptedWithPassphrase(t, "keygen-menu", full.PrivateKey, "kg-pass-9922")
	assertNoSecretInTexts(t, tt, full.PrivateKey, "kg-pass-9922")

	if err := tt.Click("New Key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Focus("Sheet Identity Name"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Inline Enc Key")
	if err := tt.Focus("Sheet Password"); err != nil {
		t.Fatal(err)
	}
	tt.Type("inline-pass-77")
	tt.Frame()
	if err := tt.Click("Generate Ed25519 Key"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !c.hasGeneratedKey.Peek() {
		t.Fatal("expected hasGeneratedKey true after inline Generate")
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if c.editorOpen.Peek() {
		t.Fatal("expected editor sheet closed after Save")
	}
	var sheetID uuid.UUID
	for _, r := range app.Identities.Peek() {
		if r.Name == "Inline Enc Key" {
			sheetID = r.ID
		}
	}
	if sheetID == uuid.Nil {
		t.Fatal("Inline Enc Key identity not found")
	}
	full2, err := app.Vault().Identity(sheetID)
	if err != nil {
		t.Fatal(err)
	}
	assertPEMEncryptedWithPassphrase(t, "inline-sheet", full2.PrivateKey, "inline-pass-77")
	assertNoSecretInTexts(t, tt, full2.PrivateKey, "inline-pass-77", "kg-pass-9922")
	assertHealthy(t, tt)
}

func TestIdentitiesParityThemesLocalesAndNoReactiveLeaks(t *testing.T) {
	app := newTestApp(t, nil)
	if got := identParityUsageText(i18n.LocaleEN, app, nil); got != "Not used by any server" {
		t.Fatalf("usage(0) = %q", got)
	}
	if got := identParityUsageText(i18n.LocaleEN, app, []string{"web-01"}); got != "Used by web-01" {
		t.Fatalf("usage(1) = %q", got)
	}
	if got := identParityUsageText(i18n.LocaleEN, app, []string{"a", "b", "c", "d"}); got != "Used by a, b, c, d" {
		t.Fatalf("usage(4) = %q", got)
	}
	if got := identParityUsageText(i18n.LocaleEN, app, []string{"a", "b", "c", "d", "e"}); got != "Used by a, b, c, d and 1 more" {
		t.Fatalf("usage(5) = %q", got)
	}
	if got := identParityUsageText(i18n.LocaleZHCN, app, []string{"a", "b", "c", "d", "e"}); got != "被 a, b, c, d 使用 等另外 1 台" {
		t.Fatalf("usage zh(5) = %q", got)
	}

	keyPEM, keyPub, err := app.GenerateEd25519Key("usage@ctx")
	if err != nil {
		t.Fatal(err)
	}
	keyIdent := domain.Identity{ID: uuid.New(), PrivateKey: keyPEM, PublicKey: strings.TrimSpace(keyPub), Password: "pw-real-1"}
	keyIdent.SetName("Parity Key")
	if err := app.SaveIdentity(keyIdent); err != nil {
		t.Fatal(err)
	}
	pwIdent := domain.Identity{ID: uuid.New(), Password: "pw-real-2"}
	pwIdent.SetName("Parity PW")
	if err := app.SaveIdentity(pwIdent); err != nil {
		t.Fatal(err)
	}
	sock := domain.OnePasswordAgentSocket
	agentIdent := domain.Identity{ID: uuid.New()}
	agentIdent.SetAgentSocket(&sock)
	agentIdent.SetName("Parity Agent")
	if err := app.SaveIdentity(agentIdent); err != nil {
		t.Fatal(err)
	}
	keyIDStr := keyIdent.ID.String()
	addrs := []string{"203.0.113.10", "203.0.113.11", "203.0.113.12", "203.0.113.13", "203.0.113.14"}
	machineNames := []string{"web-01", "web-02", "web-03", "web-04", "web-05"}
	for i := 0; i < 5; i++ {
		m := domain.Machine{ID: uuid.New(), Name: machineNames[i], RemoteAddress: addrs[i], RemotePort: "22", AssociatedIdentity: &keyIDStr}
		if err := app.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
	}

	for _, dark := range []bool{false, true} {
		for _, loc := range []i18n.Locale{i18n.LocaleEN, i18n.LocaleZHCN} {
			name := "light-en"
			if dark && loc == i18n.LocaleEN {
				name = "dark-en"
			} else if !dark && loc == i18n.LocaleZHCN {
				name = "light-zh"
			} else if dark && loc == i18n.LocaleZHCN {
				name = "dark-zh"
			}
			t.Run(name, func(t *testing.T) {
				th := theme.Light()
				if dark {
					th = theme.Dark()
				}
				app.Locale.Set(loc)
				c := newIdentitiesController(app)
				tt := ui.NewTesterWith(func() {
					app.SetPostFn(ui.Current().Post)
					ui.Themed(th).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { c.page() })
				}, 1280, 820, ui.TesterOptions{Dark: dark})
				tt.SetSystemMenus(true)
				tt.Frame()
				tt.Frame()
				tt.Advance(time.Millisecond)
				tt.Frame()
				if err := tt.Click("Parity Key"); err != nil {
					t.Fatalf("select Parity Key: %v", err)
				}
				tt.Frame()

				if len(tt.Untracked()) != 0 {
					t.Fatalf("untracked: %v", tt.Untracked())
				}
				if len(tt.StaticEffects()) != 0 {
					t.Fatalf("static effects: %v", tt.StaticEffects())
				}
				assertHealthy(t, tt)
				assertNoSecretInTexts(t, tt, "pw-real-1", "pw-real-2", keyPEM, "BEGIN OPENSSH PRIVATE KEY")

				names := c.machinesUsingIdentity(keyIdent.ID)
				if len(names) != 5 {
					t.Fatalf("expected 5 machines using keyIdent, got %d", len(names))
				}
				if !tt.HasText(identParityUsageText(loc, app, names)) {
					t.Fatalf("usage label missing %q in %v", identParityUsageText(loc, app, names), tt.Texts())
				}
				if loc == i18n.LocaleEN {
					if !tt.HasText("and 1 more") {
						t.Fatal("expected EN and 1 more usage text")
					}
					if !tt.HasExactText("Identities") || !tt.HasExactText("SSH key") || !tt.HasExactText("SSH agent") ||
						!tt.HasExactText("Revert") || !tt.HasExactText("Save") {
						t.Fatalf("missing EN strings: %v", tt.Texts())
					}
				} else {
					if !tt.HasExactText("身份凭证") || !tt.HasExactText("SSH 密钥") || !tt.HasExactText("SSH 代理") ||
						!tt.HasExactText("还原") || !tt.HasExactText("保存") {
						t.Fatalf("missing zh strings: %v", tt.Texts())
					}
				}
				tt.Close()
			})
		}
	}
}
