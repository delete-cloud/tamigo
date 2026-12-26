package vault

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func TestIdentityFileLoadedKeySealsAndReplaces(t *testing.T) {
	c := newIdentitiesController(newTestApp(t, nil))
	pemText, _, err := tssh.GenerateEd25519Key("file-seal-test")
	if err != nil {
		t.Fatal(err)
	}
	pemText = strings.TrimSpace(pemText)
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyPath, []byte(pemText), 0o600); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(pemText, "\n")
	marker := "BEGIN OPENSSH PRIVATE KEY"
	if len(lines) > 1 && len(lines[1]) >= 20 {
		marker = lines[1][:20]
	}

	refs := identParityFormRefs{
		name:         ui.NewSignal(""),
		username:     ui.NewSignal(""),
		group:        ui.NewSignal(""),
		comment:      ui.NewSignal(""),
		mode:         ui.NewSignal(identModeKey),
		password:     ui.NewSignal(""),
		privKey:      ui.NewSignal(""),
		pubKey:       ui.NewSignal(""),
		replacingKey: ui.NewSignal(false),
		hasGenKey:    ui.NewSignal(false),
		fileLoaded:   ui.NewSignal(false),
		err:          ui.NewSignal(""),
	}
	opts := identParityFormOpts{
		nameLabel:      "Identity Name",
		groupLabel:     "Identity Group",
		privAreaLabel:  "Private Key",
		passLabel:      "Passphrase",
		commentLabel:   "Comment",
		allowsPassword: true,
		isCompact:      false,
		authOptions:    identParityAuthOptions(i18n.LocaleEN, c.app, true),
		generateFn:     func() {},
	}
	tt := ui.NewTesterWith(func() {
		c.identParityFormFields(i18n.LocaleEN, opts, refs)
	}, 600, 1000, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	if _, ok := tt.AccessNamed("Private Key"); !ok {
		t.Fatal("initial empty key should show private key editor")
	}
	if tt.HasExactText("••••••") {
		t.Fatal("empty key should not show sealed dots")
	}

	c.openKeyFileDialog = func() ([]string, error) { return []string{keyPath}, nil }
	loadLabel := c.app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")
	if err := tt.Click(loadLabel); err != nil {
		t.Fatalf("click private key load button: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !tt.HasExactText("••••••") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if !tt.HasExactText("••••••") {
		t.Fatalf("file-loaded key did not seal into •••••• row: %v", tt.Texts())
	}
	if refs.privKey.Peek() != pemText {
		t.Fatal("sealed key signal must still hold loaded PEM for saving")
	}
	if refs.hasGenKey.Peek() {
		t.Fatal("file load must not mark hasGenKey (that reserves generatedPrivateKey)")
	}
	if strings.TrimSpace(refs.pubKey.Peek()) == "" {
		t.Fatal("loading unencrypted private key should derive public key")
	}
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Value, marker) || strings.Contains(a.Description, marker) {
			t.Fatal("loaded PEM leaked into accessibility value/description")
		}
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, marker) {
			t.Fatal("loaded PEM leaked into rendered text")
		}
	}

	if err := tt.Click(c.app.TPeek(i18n.KeyIdentitiesReplace)); err != nil {
		t.Fatalf("click Replace on loaded key: %v", err)
	}
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if refs.privKey.Peek() != "" {
		t.Fatal("Replace should clear loaded private key input")
	}
	if tt.HasExactText("••••••") {
		t.Fatal("Replace should unseal and open cleared editor")
	}
	if _, ok := tt.AccessNamed("Private Key"); !ok {
		t.Fatal("Replace should mount private key editor")
	}
	mswipeParityAssertClean(t, tt)
}

func TestIdentityControllerLoadedSealLifecycle(t *testing.T) {
	c := newIdentitiesController(newTestApp(t, nil))
	c.openCreate()
	pemText, _, err := tssh.GenerateEd25519Key("file-seal-lifecycle")
	if err != nil {
		t.Fatal(err)
	}
	pemText = strings.TrimSpace(pemText)
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyPath, []byte(pemText), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := strings.Split(pemText, "\n")[1][:20]

	refs := identParityFormRefs{
		name: c.name, username: c.username, group: c.group, comment: c.comment,
		mode: c.authMode, password: c.passwordInput, privKey: c.privateKeyInput, pubKey: c.publicKeyView,
		replacingKey: c.editorReplacingKey, hasGenKey: c.hasGeneratedKey, fileLoaded: c.editorLoadedKey,
		agent: c.editorAgent, agentSource: c.editorAgentSource, err: c.editorErr,
	}
	opts := identParityFormOpts{
		nameLabel: "Identity Name", groupLabel: "Identity Group", privAreaLabel: "Private Key",
		passLabel: "Passphrase", commentLabel: "Comment", allowsPassword: true,
		authOptions: identParityAuthOptions(i18n.LocaleEN, c.app, true),
		generateFn:  c.generateEd25519InEditor,
	}
	tt := ui.NewTesterWith(func() {
		c.identParityFormFields(i18n.LocaleEN, opts, refs)
	}, 600, 1000, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	c.openKeyFileDialog = func() ([]string, error) { return []string{keyPath}, nil }
	if err := tt.Click(c.app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !tt.HasExactText("••••••") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	if !c.editorLoadedKey.Peek() || !tt.HasExactText("••••••") {
		t.Fatal("file load should set editorLoadedKey and seal row")
	}

	for _, label := range []string{"SSH agent", "SSH key"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("switch auth mode %q: %v", label, err)
		}
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if !tt.HasExactText("••••••") {
		t.Fatalf("loaded key lost seal after auth-mode round trip: %v", tt.Texts())
	}
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Value, marker) || strings.Contains(a.Description, marker) {
			t.Fatal("PEM leaked into accessibility after auth-mode round trip")
		}
	}

	c.openEdit(domain.RedactedIdentity{ID: uuid.New(), Name: "other", Username: "root", AuthKind: domain.IdentityAuthKey, HasPrivateKey: true})
	if c.editorLoadedKey.Peek() || c.privateKeyInput.Peek() != "" {
		t.Fatal("openEdit must reset editor file-load provenance and draft key")
	}
	c.openCreate()
	if c.editorLoadedKey.Peek() {
		t.Fatal("openCreate must reset editorLoadedKey")
	}
	mswipeParityAssertClean(t, tt)
}

func TestIdentityLoadedSealedLabelUsesLoadedAlgorithm(t *testing.T) {
	pemText, pubText, err := tssh.GenerateEd25519Key("label-alg")
	if err != nil {
		t.Fatal(err)
	}
	pemText = strings.TrimSpace(pemText)
	app := newTestApp(t, nil)
	if got := identParityLoadedKeyLabel(i18n.LocaleEN, app, "rsa", pubText, pemText); got != "Ed25519" {
		t.Fatalf("loaded Ed25519 label with stored rsa = %q, want Ed25519", got)
	}
	// Without derived pubkey (e.g. passphrase-protected key before passphrase entry),
	// OpenSSH base64 body still carries ssh-ed25519 in cleartext.
	if got := identParityLoadedKeyLabel(i18n.LocaleEN, app, "rsa", "", pemText); got != "Ed25519" {
		t.Fatalf("base64-derived Ed25519 label = %q, want Ed25519", got)
	}
	if got := identParityDraftKeyAlg("", "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n"); got != "rsa" {
		t.Fatalf("RSA PEM header alg = %q, want rsa", got)
	}
}

func TestIdentityFormOuterRemountKeepsLoadedSeal(t *testing.T) {
	c := newIdentitiesController(newTestApp(t, nil))
	c.openCreate()
	pemText, _, err := tssh.GenerateEd25519Key("outer-remount-seal")
	if err != nil {
		t.Fatal(err)
	}
	pemText = strings.TrimSpace(pemText)
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyPath, []byte(pemText), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := strings.Split(pemText, "\n")[1][:20]

	refs := identParityFormRefs{
		name: c.name, username: c.username, group: c.group, comment: c.comment,
		mode: c.authMode, password: c.passwordInput, privKey: c.privateKeyInput, pubKey: c.publicKeyView,
		replacingKey: c.editorReplacingKey, hasGenKey: c.hasGeneratedKey, fileLoaded: c.editorLoadedKey,
		agent: c.editorAgent, agentSource: c.editorAgentSource, err: c.editorErr,
	}
	compact := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		ui.DynamicOn(compact.Get, func(comp bool) {
			o := identParityFormOpts{
				nameLabel: "Identity Name", groupLabel: "Identity Group", privAreaLabel: "Private Key",
				passLabel: "Passphrase", commentLabel: "Comment", allowsPassword: true, isCompact: comp,
				authOptions: identParityAuthOptions(i18n.LocaleEN, c.app, true),
				generateFn:  c.generateEd25519InEditor,
			}
			c.identParityFormFields(i18n.LocaleEN, o, refs)
		})
	}, 600, 1000, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	c.openKeyFileDialog = func() ([]string, error) { return []string{keyPath}, nil }
	if err := tt.Click(c.app.TLoc(i18n.LocaleEN, "identities.parity.load_from_file")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !tt.HasExactText("••••••") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		tt.Frame()
	}
	compact.Set(false)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	if !tt.HasExactText("••••••") {
		t.Fatal("loaded key lost seal after compact→desktop form remount")
	}
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Value, marker) || strings.Contains(a.Description, marker) {
			t.Fatal("PEM leaked into accessibility after outer remount")
		}
	}
	mswipeParityAssertClean(t, tt)
}
