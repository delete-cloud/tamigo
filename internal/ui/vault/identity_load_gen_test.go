package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func keyLoadGenKeyFile(t *testing.T, c *identitiesController) (string, string) {
	t.Helper()
	raw, _, err := c.app.GenerateEd25519Key("identity load gen fixture")
	if err != nil {
		t.Fatal(err)
	}
	raw = strings.TrimSpace(raw)
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, []byte(raw+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.openKeyFileDialog = func() ([]string, error) { return []string{path}, nil }
	return path, raw
}

func keyLoadGenPump(tt *ui.Tester, d time.Duration) {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	tt.Frame()
}

func keyLoadGenClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	keyLoadGenPump(tt, 30*time.Millisecond)
}

func keyLoadGenWait(t *testing.T, tt *ui.Tester, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if !cond() {
		t.Fatal(msg)
	}
	tt.Frame()
}

func keyLoadGenWaitClosed(ch <-chan struct{}, release chan struct{}) error {
	select {
	case <-ch:
		return nil
	case <-time.After(2 * time.Second):
		if release != nil {
			close(release)
		}
		return errors.New("file picker worker never started")
	}
}

func TestIdentityKeyFileLoadGenDropsLateResultAfterDetailSwitch(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	ids := []uuid.UUID{uuid.New(), uuid.New()}
	for i, name := range []string{"Load gen A", "Load gen B"} {
		id := domain.Identity{ID: ids[i], Password: "fixture-pass"}
		id.SetName(name)
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
	}
	_, raw := keyLoadGenKeyFile(t, c)
	pickNow := c.openKeyFileDialog
	started, release := make(chan struct{}), make(chan struct{})
	c.openKeyFileDialog = func() ([]string, error) {
		close(started)
		<-release
		return pickNow()
	}
	tt := identParityNewDesktopTester(t, c)
	defer tt.Close()
	if c.detailID.Peek() != ids[0] {
		t.Fatalf("initial detail = %v, want %v", c.detailID.Peek(), ids[0])
	}
	c.detailMode.Set(identModeKey)
	keyLoadGenPump(tt, 30*time.Millisecond)
	loadLabel := app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")
	keyLoadGenClick(t, tt, loadLabel)
	if err := keyLoadGenWaitClosed(started, release); err != nil {
		t.Fatal(err)
	}

	// Switch to a different identity before the picker/file read finishes.
	c.selectedID.Set(ids[1])
	keyLoadGenPump(tt, 60*time.Millisecond)
	if c.detailID.Peek() != ids[1] {
		t.Fatalf("detail did not switch to B: %v", c.detailID.Peek())
	}
	close(release)
	keyLoadGenPump(tt, 300*time.Millisecond)
	c.detailMode.Set(identModeKey)
	keyLoadGenPump(tt, 30*time.Millisecond)
	if c.detailLoadedKey.Peek() || c.detailPrivKey.Peek() != "" || c.detailErr.Peek() != "" {
		t.Fatal("late file-load result from identity A leaked into identity B draft")
	}

	// Positive control: a fresh load for B completes on the current draft and saves under B only.
	c.openKeyFileDialog = pickNow
	keyLoadGenClick(t, tt, loadLabel)
	keyLoadGenWait(t, tt, c.detailLoadedKey.Peek, "fresh file load on current detail did not apply")
	if c.detailPrivKey.Peek() != raw {
		t.Fatal("fresh load did not bind the selected key PEM to draft")
	}
	mswipeParityAssertClean(t, tt)
	keyLoadGenClick(t, tt, "Save")
	savedB, err := app.Vault().Identity(ids[1])
	if err != nil || strings.TrimSpace(savedB.PrivateKey) != raw {
		t.Fatalf("B did not save imported key: err=%v", err)
	}
	savedA, err := app.Vault().Identity(ids[0])
	if err != nil || strings.TrimSpace(savedA.PrivateKey) == raw {
		t.Fatal("A must not have received the imported key")
	}
	if c.detailLoadedKey.Peek() || c.detailPrivKey.Peek() != "" {
		t.Fatal("save did not scrub loaded draft state")
	}
}

func TestIdentityKeyFileLoadGenDropsLateResultAfterSheetCloseAndReopen(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	keyPath, raw := keyLoadGenKeyFile(t, c)
	pickNow := c.openKeyFileDialog
	started, release := make(chan struct{}), make(chan struct{})
	c.openKeyFileDialog = func() ([]string, error) {
		close(started)
		<-release
		return pickNow()
	}
	tt := identParityNewDesktopTester(t, c)
	defer tt.Close()

	c.openCreate()
	c.name.Set("First draft")
	keyLoadGenPump(tt, 30*time.Millisecond)
	loadLabel := app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")
	keyLoadGenClick(t, tt, loadLabel)
	if err := keyLoadGenWaitClosed(started, release); err != nil {
		t.Fatal(err)
	}

	keyLoadGenClick(t, tt, "Cancel")
	if c.editorOpen.Peek() || c.privateKeyInput.Peek() != "" {
		t.Fatal("sheet close precondition failed")
	}

	// Reopen a brand-new sheet before the old picker returns.
	c.openCreate()
	c.name.Set("Second draft")
	keyLoadGenPump(tt, 30*time.Millisecond)
	close(release)
	keyLoadGenPump(tt, 300*time.Millisecond)
	if c.privateKeyInput.Peek() != "" || c.editorLoadedKey.Peek() || c.editorErr.Peek() != "" {
		t.Fatal("late file-load callback repopulated a reopened create sheet")
	}

	// Stale picker errors must also be dropped after closing the sheet.
	errStarted, errRelease := make(chan struct{}), make(chan struct{})
	c.openKeyFileDialog = func() ([]string, error) {
		close(errStarted)
		<-errRelease
		return nil, errors.New("fixture picker failure")
	}
	c.editorOpen.Set(false)
	keyLoadGenPump(tt, 30*time.Millisecond)
	c.openCreate()
	keyLoadGenPump(tt, 30*time.Millisecond)
	keyLoadGenClick(t, tt, loadLabel)
	if err := keyLoadGenWaitClosed(errStarted, errRelease); err != nil {
		t.Fatal(err)
	}
	c.editorOpen.Set(false)
	keyLoadGenPump(tt, 30*time.Millisecond)
	close(errRelease)
	keyLoadGenPump(tt, 250*time.Millisecond)
	if c.editorErr.Peek() != "" || c.privateKeyInput.Peek() != "" {
		t.Fatalf("stale picker error leaked into closed/new draft: %q", c.editorErr.Peek())
	}

	// Positive control + non-invalidation across auth-mode/locale switches within same draft.
	c.openKeyFileDialog = func() ([]string, error) { return []string{keyPath}, nil }
	c.openCreate()
	c.name.Set("Fresh draft")
	keyLoadGenPump(tt, 30*time.Millisecond)
	keyLoadGenClick(t, tt, loadLabel)
	keyLoadGenWait(t, tt, c.editorLoadedKey.Peek, "fresh sheet load did not apply after stale drops")
	if c.privateKeyInput.Peek() != raw || !tt.HasExactText("••••••") {
		t.Fatal("fresh sheet load did not bind sealed key")
	}
	mswipeParityAssertClean(t, tt)
}

func TestIdentityPublicKeyFileLoadGenBinding(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	tt := identParityNewDesktopTester(t, c)
	defer tt.Close()

	const pub1 = "ssh-ed25519 SYNTHETICPUBKEYONE"
	const pub2 = "ssh-ed25519 SYNTHETICPUBKEYTWO"

	pubSig := c.publicKeyView
	errSig := c.editorErr
	errSig.Set("prior error")
	gen1 := c.bumpKeyFileGen(pubSig)
	identParityPubKeyFileResult(c, pubSig, errSig, gen1, pub1, "")()
	if pubSig.Peek() != pub1 || errSig.Peek() != "" {
		t.Fatalf("current public key load did not apply: pub=%q err=%q", pubSig.Peek(), errSig.Peek())
	}

	// A second pick on the same draft supersedes the first pick's completion.
	staleGen := c.bumpKeyFileGen(pubSig)
	c.bumpKeyFileGen(pubSig)
	identParityPubKeyFileResult(c, pubSig, errSig, staleGen, pub2, "")()
	identParityPubKeyFileResult(c, pubSig, errSig, staleGen, "", "Read key file failed: synthetic stale")()
	if pubSig.Peek() != pub1 || errSig.Peek() != "" {
		t.Fatalf("stale public key load overwrote newer state: pub=%q err=%q", pubSig.Peek(), errSig.Peek())
	}

	// Draft lifecycle transitions invalidate in-flight editor public-key loads.
	c.openCreate()
	for _, step := range []struct {
		name string
		fn   func()
	}{
		{"openCreate", c.openCreate},
		{"openEdit", func() { c.openEdit(domain.RedactedIdentity{ID: uuid.New(), Name: "Draft B"}) }},
		{"closeEditor", func() { c.editorOpen.Set(false) }},
	} {
		pubSig.Set("")
		g := c.bumpKeyFileGen(pubSig)
		step.fn()
		tt.Frame()
		keyLoadGenPump(tt, 20*time.Millisecond)
		identParityPubKeyFileResult(c, pubSig, errSig, g, pub2, "")()
		identParityPubKeyFileResult(c, pubSig, errSig, g, "", "Read key file failed: synthetic late")()
		if pubSig.Peek() != "" || errSig.Peek() != "" {
			t.Fatalf("%s did not invalidate in-flight public-key load: pub=%q err=%q", step.name, pubSig.Peek(), errSig.Peek())
		}
	}

	// Detail pane public-key loads use detailPublicKey and invalidate on detail switch.
	dPub, dErr := c.detailPublicKey, c.detailErr
	dg := c.bumpKeyFileGen(dPub)
	c.loadDetail(domain.RedactedIdentity{ID: uuid.New(), Name: "Detail B"})
	identParityPubKeyFileResult(c, dPub, dErr, dg, pub2, "")()
	if dPub.Peek() == pub2 {
		t.Fatal("detail switch did not invalidate late detail public-key load")
	}

	// Fresh load on the current draft still applies.
	freshGen := c.bumpKeyFileGen(pubSig)
	identParityPubKeyFileResult(c, pubSig, errSig, freshGen, pub2, "")()
	if pubSig.Peek() != pub2 {
		t.Fatalf("fresh public-key load on current draft dropped: %q", pubSig.Peek())
	}
	mswipeParityAssertClean(t, tt)
}

func TestIdentityKeyFileLoadGenSurvivesSameDraftModeAndLocaleSwitch(t *testing.T) {
	app := newTestApp(t, nil)
	c := newIdentitiesController(app)
	keyPath, raw := keyLoadGenKeyFile(t, c)
	started, release := make(chan struct{}), make(chan struct{})
	c.openKeyFileDialog = func() ([]string, error) {
		close(started)
		<-release
		return []string{keyPath}, nil
	}
	tt := identParityNewDesktopTester(t, c)
	defer tt.Close()

	c.openCreate()
	c.name.Set("Same draft")
	keyLoadGenPump(tt, 30*time.Millisecond)
	loadLabel := app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")
	keyLoadGenClick(t, tt, loadLabel)
	if err := keyLoadGenWaitClosed(started, release); err != nil {
		t.Fatal(err)
	}

	// Auth-mode DynamicOn and locale changes rebuild the view for the SAME draft.
	c.authMode.Set(identModePassword)
	keyLoadGenPump(tt, 40*time.Millisecond)
	c.authMode.Set(identModeKey)
	app.Locale.Set(i18n.LocaleZHCN)
	keyLoadGenPump(tt, 40*time.Millisecond)
	app.Locale.Set(i18n.LocaleEN)
	keyLoadGenPump(tt, 40*time.Millisecond)
	close(release)

	keyLoadGenWait(t, tt, c.editorLoadedKey.Peek, "same-draft auth-mode/locale switch cancelled in-flight file load")
	if c.privateKeyInput.Peek() != raw || !tt.HasExactText("••••••") {
		t.Fatal("in-flight file load did not seal after same-draft mode/locale switch")
	}
	mswipeParityAssertClean(t, tt)
}

func TestLatePublicImportCannotSplitNewKeyPair(t *testing.T) {
	for _, surface := range []string{"editor", "detail"} {
		for _, source := range []string{"generate", "load-private"} {
			t.Run(surface+"/"+source, func(t *testing.T) {
				app := newTestApp(t, nil)
				c := newIdentitiesController(app)
				tt := identParityNewDesktopTester(t, c)
				defer tt.Close()
				old := domain.Identity{ID: uuid.New(), Password: "synthetic"}
				old.SetName("Synthetic key pair")
				if err := app.SaveIdentity(old); err != nil {
					t.Fatal(err)
				}
				red, ok := app.IdentityByID(old.ID)
				if !ok {
					t.Fatal("missing fixture")
				}
				c.openEdit(red)
				c.loadDetail(red)
				c.authMode.Set(identModeKey)
				c.detailMode.Set(identModeKey)
				tt.Frame()
				pub, priv, pass, feedback := c.publicKeyView, c.privateKeyInput, c.passwordInput, c.editorErr
				generate, save := c.generateEd25519InEditor, c.saveEditor
				if surface == "detail" {
					pub, priv, pass, feedback = c.detailPublicKey, c.detailPrivKey, c.detailPassword, c.detailErr
					generate, save = c.generateDetailEd25519, c.saveDetail
				}
				gen := c.bumpKeyFileGen(pub)
				if source == "generate" {
					generate()
				} else {
					raw, _, err := app.GenerateEd25519Key("synthetic key file")
					if err != nil {
						t.Fatal(err)
					}
					c.applyLoadedKeyFile(raw, priv, pub, pass, feedback, nil, nil)
				}
				want := pub.Peek()
				if want == "" {
					t.Fatal("new public key missing")
				}
				identParityPubKeyFileResult(c, pub, feedback, gen, "stale public key", "")()
				identParityPubKeyFileResult(c, pub, feedback, gen, "", "stale read error")()
				if feedback.Peek() != "" {
					t.Fatal("stale read error reached draft")
				}
				save()
				saved, err := app.Vault().Identity(old.ID)
				if err != nil || saved.PrivateKey == "" || saved.PublicKey != want {
					t.Fatal("saved key pair changed after a late public-key import")
				}
			})
		}
	}
}
