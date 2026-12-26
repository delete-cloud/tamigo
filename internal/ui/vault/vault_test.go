package vault

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/tunnel"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
	gossh "golang.org/x/crypto/ssh"
)

func newTestApp(t *testing.T, dial state.DialFunc) *state.AppState {
	t.Helper()
	vaultStore, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	app, err := state.NewAppState(state.Options{
		Vault:   vaultStore,
		Catalog: cat,
		Dial:    dial,
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	return app
}

func assertHealthy(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func assertNoSecretInTexts(t *testing.T, tt *ui.Tester, secrets ...string) {
	t.Helper()
	joined := strings.Join(tt.Texts(), "\n")
	for _, secret := range secrets {
		if secret != "" && strings.Contains(joined, secret) {
			t.Fatalf("UI tree leaked secret substring %q!\nrendered texts: %v", secret, tt.Texts())
		}
	}
}

func mountPage(app *state.AppState, build func(*state.AppState) ui.Element) func() {
	return func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			build(app)
		})
	}
}

func TestIdentitiesPageMasterDetailRedactionKeygenAndMobile(t *testing.T) {
	app := newTestApp(t, nil)

	const (
		rawPassword = "super-secret-password-98765"
		rawKeyBody  = "FAKE-PRIVATE-KEY-SECRET-BODY-424242"
	)
	existing := domain.Identity{
		ID:         uuid.New(),
		Username:   "ops",
		Password:   rawPassword,
		PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\n" + rawKeyBody + "\n-----END OPENSSH PRIVATE KEY-----",
		PublicKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestPublicKey ops@prod",
		Comment:    "Primary prod credential",
	}
	existing.SetName("Prod Root Key")
	if err := app.SaveIdentity(existing); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	tt := ui.NewTester(mountPage(app, IdentitiesPage), 1280, 820)
	defer tt.Close()
	tt.SetSystemMenus(true)
	tt.Frame()

	// Master-detail renders inline form and sealed private key row; secrets NEVER appear.
	for _, want := range []string{"Prod Root Key", "ED25519 · Primary prod credential", "Ed25519", "Replace…", "Not used by any server", "PRIVATE KEY", "PUBLIC KEY", "PASSPHRASE"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected identity text %q in %v", want, tt.Texts())
		}
	}
	assertNoSecretInTexts(t, tt, rawPassword, rawKeyBody, "BEGIN OPENSSH PRIVATE KEY")

	// Open Edit sheet and verify write-only non-leakage.
	if err := tt.Click("More"); err != nil {
		t.Fatalf("Click(More): %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Edit in Sheet"); err != nil {
		t.Fatalf("ChooseMenuItem(Edit in Sheet): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Edit Identity") {
		t.Fatalf("expected Edit Identity sheet, got: %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, rawPassword, rawKeyBody, "BEGIN OPENSSH PRIVATE KEY")

	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("Click(Cancel): %v", err)
	}
	tt.Frame()

	// Dedicated Generate Ed25519 Key sheet: public key shown & copyable, private key strictly NEVER rendered.
	if err := tt.Click("More"); err != nil {
		t.Fatalf("Click(More) for keygen: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("Generate Ed25519"); err != nil {
		t.Fatalf("ChooseMenuItem(Generate Ed25519): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Private key sealed (write-only)") || !tt.HasText("ssh-ed25519 ") {
		t.Fatalf("expected sealed Ed25519 keygen sheet with public key, got: %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, "BEGIN OPENSSH PRIVATE KEY", "END OPENSSH PRIVATE KEY")

	if err := tt.Click("Save to Identities"); err != nil {
		t.Fatalf("Click(Save to Identities): %v", err)
	}
	tt.Frame()

	reds := app.Identities.Peek()
	if len(reds) != 2 {
		t.Fatalf("Identities len = %d, want 2", len(reds))
	}
	var genRed domain.RedactedIdentity
	for _, r := range reds {
		if r.Name == "Ed25519 Key" {
			genRed = r
		}
	}
	if genRed.ID == uuid.Nil || !genRed.HasPrivateKey || genRed.KeyAlgorithm != "ed25519" {
		t.Fatalf("unexpected generated identity metadata: %+v", genRed)
	}
	stored, err := app.Vault().Identity(genRed.ID)
	if err != nil {
		t.Fatalf("Vault.Identity: %v", err)
	}
	if !strings.Contains(stored.PrivateKey, "BEGIN OPENSSH PRIVATE KEY") || !strings.HasPrefix(stored.PublicKey, "ssh-ed25519 ") {
		t.Fatalf("vault did not persist generated key pair properly")
	}
	assertNoSecretInTexts(t, tt, stored.PrivateKey, "BEGIN OPENSSH PRIVATE KEY")

	// Also verify New Key sheet + Generate Ed25519 Key inline flow.
	if err := tt.Click("New Key"); err != nil {
		t.Fatalf("Click(New Key): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("Sheet Identity Name"); err != nil {
		t.Fatalf("Focus(Sheet Identity Name): %v", err)
	}
	tt.Type("CI Deploy Key")
	if err := tt.Click("Generate Ed25519 Key"); err != nil {
		t.Fatalf("Click(Generate Ed25519 Key): %v", err)
	}
	tt.Frame()
	assertNoSecretInTexts(t, tt, "BEGIN OPENSSH PRIVATE KEY", "END OPENSSH PRIVATE KEY")
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save new key): %v", err)
	}
	tt.Frame()
	if len(app.Identities.Peek()) != 3 {
		t.Fatalf("expected 3 identities after New Key save, got %d", len(app.Identities.Peek()))
	}

	// Verify Mobile (390x844) compact list renders cleanly without leaking secrets.
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("Prod Root Key") || !tt.HasText("CI Deploy Key") || !tt.HasText("Key pair · ed25519 · Primary prod credential") {
		t.Fatalf("mobile identities list missing items: %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, rawPassword, rawKeyBody, stored.PrivateKey, "BEGIN OPENSSH PRIVATE KEY")

	assertHealthy(t, tt)
}

func startMockSSHExecServer(t *testing.T, handler func(cmd string) (stdout, stderr string, exitCode uint32)) (host, port string, signer gossh.Signer) {
	t.Helper()
	return startMockSSHStreamServer(t, func(_ gossh.Channel, cmd string) (string, string, uint32) { return handler(cmd) })
}

func startMockSSHStreamServer(t *testing.T, handler func(ch gossh.Channel, cmd string) (stdout, stderr string, exitCode uint32)) (host, port string, signer gossh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	hostSigner, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}

	cfg := &gossh.ServerConfig{
		NoClientAuth: true,
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, chans, reqs, err := gossh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go gossh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(gossh.UnknownChannelType, "unknown")
						continue
					}
					ch, chReqs, err := newChan.Accept()
					if err != nil {
						return
					}
					go func(ch gossh.Channel, in <-chan *gossh.Request) {
						defer ch.Close()
						for req := range in {
							if req.Type != "exec" {
								if req.WantReply {
									_ = req.Reply(false, nil)
								}
								continue
							}
							var payload struct{ Command string }
							if err := gossh.Unmarshal(req.Payload, &payload); err != nil {
								_ = req.Reply(false, nil)
								return
							}
							_ = req.Reply(true, nil)
							out, errOut, code := handler(ch, payload.Command)
							if out != "" {
								_, _ = io.WriteString(ch, out)
							}
							if errOut != "" {
								_, _ = io.WriteString(ch.Stderr(), errOut)
							}
							var status [4]byte
							binary.BigEndian.PutUint32(status[:], code)
							_, _ = ch.SendRequest("exit-status", false, status[:])
							return
						}
					}(ch, chReqs)
				}
			}(conn)
		}
	}()

	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	return h, p, hostSigner
}

func TestSnippetsPageGridGroupFilterBatchRunAndMobile(t *testing.T) {
	host, port, _ := startMockSSHExecServer(t, func(cmd string) (string, string, uint32) {
		return "BATCH-OUT:" + strings.TrimSpace(cmd) + "\n", "", 0
	})

	app := newTestApp(t, nil)

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "batch-node-01",
		RemoteAddress: host,
		RemotePort:    port,
	}
	m.SetSignsInWithoutCredentials(true)
	if err := app.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	tt := ui.NewTester(mountPage(app, SnippetsPage), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("No snippets yet") {
		t.Fatalf("expected empty snippets state, got: %v", tt.Texts())
	}

	// Create snippet via New Snippet sheet.
	if err := tt.Click("New Snippet"); err != nil {
		t.Fatalf("Click(New Snippet): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("Snippet name"); err != nil {
		t.Fatalf("Focus(Snippet name): %v", err)
	}
	tt.Type("Kernel Info")
	if err := tt.Focus("Snippet group"); err != nil {
		t.Fatalf("Focus(Snippet group): %v", err)
	}
	tt.Type("Ops")
	if err := tt.Focus("Snippet command"); err != nil {
		t.Fatalf("Focus(Snippet command): %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Type("uname -r")
	if err := tt.Click("Create"); err != nil {
		t.Fatalf("Click(Create snippet): %v", err)
	}
	tt.Frame()

	if len(app.Snippets.Peek()) != 1 || app.Snippets.Peek()[0].Name != "Kernel Info" {
		t.Fatalf("snippet not persisted: %+v", app.Snippets.Peek())
	}

	// Run in Terminal queues a TerminalRequest with snippet code.
	if err := tt.Click("Run in Terminal"); err != nil {
		t.Fatalf("Click(Run in Terminal): %v", err)
	}
	tt.Frame()
	reqs := app.ConsumeTerminalRequests()
	if len(reqs) != 1 || reqs[0].MachineID != m.ID || reqs[0].SnippetCode != "uname -r" {
		t.Fatalf("unexpected TerminalRequests: %+v", reqs)
	}

	// Open Batch Run sheet and execute against loopback SSH server.
	if err := tt.Click("Batch Run"); err != nil {
		t.Fatalf("Click(Batch Run): %v", err)
	}
	tt.Frame()
	if !tt.HasText("0 selected") {
		t.Fatalf("batch must start empty: %v", tt.Texts())
	}
	if err := tt.Click("batch-node-01"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Execute Batch"); err != nil {
		t.Fatalf("Click(Execute Batch): %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText("BATCH-OUT:uname -r") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !tt.HasText("BATCH-OUT:uname -r") || !tt.HasText("Exit 0") || !tt.HasText("1 of 1 succeeded") {
		t.Fatalf("batch output did not appear in UI; texts=%v", tt.Texts())
	}
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("Click(Close batch): %v", err)
	}
	tt.Frame()

	// Verify Mobile layout (390x844) renders snippet tile cleanly.
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("Kernel Info") || !tt.HasText("uname -r") {
		t.Fatalf("mobile snippets view missing tile: %v", tt.Texts())
	}

	assertHealthy(t, tt)
}

func TestForwardsPageCRUDLiveStatsAndMobile(t *testing.T) {
	app := newTestApp(t, nil)

	m := domain.Machine{
		ID:            uuid.New(),
		Name:          "pg-bastion",
		RemoteAddress: "10.10.0.5",
		RemotePort:    "22",
	}
	if err := app.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	tt := ui.NewTester(mountPage(app, ForwardsPage), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("No port forwards") {
		t.Fatalf("expected empty port forwards state, got: %v", tt.Texts())
	}

	// Create Local (-L) port forward via sheet and verify live equivalent command preview.
	if err := tt.Click("New Port Forward"); err != nil {
		t.Fatalf("Click(New Port Forward): %v", err)
	}
	tt.Frame()
	if !tt.HasText("This Mac :port → server → target") || tt.HasText("ssh -L 8080") {
		t.Fatalf("expected Local lead and empty initial command preview, got: %v", tt.Texts())
	}
	tt.SetSystemMenus(true)
	choose(t, tt, "Choose a server", "pg-bastion")
	if err := tt.Focus("Bind Port"); err != nil {
		t.Fatal(err)
	}
	tt.Type("8080")
	if err := tt.Focus("Target Port"); err != nil {
		t.Fatal(err)
	}
	tt.Type("80")
	tt.Frame()
	if !tt.HasText("ssh -L 8080:127.0.0.1:80") {
		t.Fatalf("expected live ssh command preview without -N, got: %v", tt.Texts())
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save forward): %v", err)
	}
	tt.Frame()

	rules := app.PortForwards.Peek()
	if len(rules) != 1 {
		t.Fatalf("PortForwards len = %d, want 1 (texts: %v)", len(rules), tt.Texts())
	}
	rule := rules[0]
	if rule.BindPort != 8080 || rule.TargetPort != 80 || rule.TargetHost != "127.0.0.1" {
		t.Fatalf("unexpected port forward rule: %+v", rule)
	}
	for _, want := range []string{"Local", ":8080", "pg-bastion", "127.0.0.1:80", "Off", "Direction"} {
		if !tt.HasText(want) {
			t.Fatalf("desktop table missing %q: %v", want, tt.Texts())
		}
	}

	// Simulate tunnel becoming Active and verify live tabular stats + Stop toggle.
	app.ForwardStatuses.Set(map[uuid.UUID]tunnel.TunnelStatus{
		rule.ID: {
			ID:          rule.ID,
			State:       tunnel.StateActive,
			ListenAddr:  "127.0.0.1:8080",
			ActiveConns: 2,
			BytesIn:     1024,
			BytesOut:    2048,
		},
	})
	tt.Frame()
	if !tt.HasText("Active") || tt.HasText("Off") {
		t.Fatalf("expected Active status and no Off label on desktop row, got: %v", tt.Texts())
	}

	// Verify Mobile compact layout renders cleanly.
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("→ pg-bastion → 127.0.0.1:80") || !tt.HasExactText("Stop") {
		t.Fatalf("mobile port forward card missing route or Stop button: %v", tt.Texts())
	}
	if tt.HasExactText("DIRECTION") {
		t.Fatalf("desktop table header DIRECTION should be hidden on compact width")
	}

	// Delete rule: on a phone from the card's menu, and only once confirmed.
	tt.SetSystemMenus(true)
	choose(t, tt, "More actions for :8080", "Delete")
	if len(app.PortForwards.Peek()) != 1 || !tt.HasText("The running tunnel is stopped.") {
		t.Fatalf("delete must ask first: %v", tt.Texts())
	}
	tap(t, tt, "Cancel")
	if len(app.PortForwards.Peek()) != 1 || app.ForwardStatuses.Peek()[rule.ID].State != tunnel.StateActive {
		t.Fatal("cancelling deletion must preserve the rule and its running state")
	}
	choose(t, tt, "More actions for :8080", "Delete")
	tap(t, tt, "Delete")
	if len(app.PortForwards.Peek()) != 0 {
		t.Fatalf("expected port forward to be deleted")
	}

	assertHealthy(t, tt)
}

func TestVaultLegacyPageBackwardCompat(t *testing.T) {
	app := newTestApp(t, nil)
	tt := ui.NewTester(mountPage(app, Page), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("No identities yet") {
		t.Fatalf("expected Identities tab by default, got: %v", tt.Texts())
	}
	if err := tt.Click("Snippets"); err != nil {
		t.Fatalf("Click(Snippets tab): %v", err)
	}
	tt.Frame()
	if !tt.HasText("No snippets yet") {
		t.Fatalf("expected Snippets tab content, got: %v", tt.Texts())
	}
	if err := tt.Click("Port Forwards"); err != nil {
		t.Fatalf("Click(Port Forwards tab): %v", err)
	}
	tt.Frame()
	if !tt.HasText("No port forwards") {
		t.Fatalf("expected Port Forwards tab content, got: %v", tt.Texts())
	}

	assertHealthy(t, tt)
}

func TestKeygenEncryptsWithPassphraseAndRejectsInvalidPEM(t *testing.T) {
	app := newTestApp(t, nil)
	rawPEM, rawPub, err := app.GenerateEd25519Key("initial@test")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	privPEM, err := encryptPEMWithPassphrase(rawPEM, "alice@prod", "my-passphrase-123")
	if err != nil {
		t.Fatalf("encryptPEMWithPassphrase: %v", err)
	}
	pubAuth := formatPublicKeyWithComment(rawPub, "alice@prod")
	if !strings.Contains(pubAuth, "alice@prod") {
		t.Fatalf("public key did not honor comment: %q", pubAuth)
	}
	// Parsing without passphrase MUST fail with PassphraseMissingError.
	if _, err := gossh.ParsePrivateKey([]byte(privPEM)); err == nil {
		t.Fatal("expected ParsePrivateKey without passphrase to fail on encrypted PEM")
	} else {
		var missing *gossh.PassphraseMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("expected PassphraseMissingError, got %T: %v", err, err)
		}
	}
	// Parsing with the configured passphrase MUST succeed.
	if _, err := gossh.ParsePrivateKeyWithPassphrase([]byte(privPEM), []byte("my-passphrase-123")); err != nil {
		t.Fatalf("ParsePrivateKeyWithPassphrase failed: %v", err)
	}

	// Verify Identity Editor rejects invalid PEM material before saving.
	tt := ui.NewTester(mountPage(app, IdentitiesPage), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("New Key"); err != nil {
		t.Fatalf("Click(New Key): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("Sheet Identity Name"); err != nil {
		t.Fatalf("Focus(Sheet Identity Name): %v", err)
	}
	tt.Type("Broken Key")
	if err := tt.Focus("Private Key"); err != nil {
		t.Fatalf("Focus(Private Key): %v", err)
	}
	tt.Type("not-a-valid-pem-key")
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save invalid PEM): %v", err)
	}
	tt.Frame()
	if len(app.Identities.Peek()) != 0 {
		t.Fatalf("invalid PEM must not be saved, got %d identities", len(app.Identities.Peek()))
	}
	assertHealthy(t, tt)
}

func assertPEMEncryptedWithPassphrase(t *testing.T, label, pemText, passphrase string) {
	t.Helper()
	if _, err := gossh.ParsePrivateKey([]byte(pemText)); err == nil {
		t.Fatalf("%s: stored PEM is UNENCRYPTED despite passphrase %q!", label, passphrase)
	} else {
		var missing *gossh.PassphraseMissingError
		if !errors.As(err, &missing) {
			t.Fatalf("%s: expected PassphraseMissingError without passphrase, got %T: %v", label, err, err)
		}
	}
	if _, err := gossh.ParsePrivateKeyWithPassphrase([]byte(pemText), []byte(passphrase)); err != nil {
		t.Fatalf("%s: ParsePrivateKeyWithPassphrase failed: %v", label, err)
	}
}

func TestAllThreeEd25519KeygenPathsEncryptWithPassphrase(t *testing.T) {
	app := newTestApp(t, nil)
	ctrl := newIdentitiesController(app)

	// Path 1: Standalone Keygen Dialog (passphrase typed before keygen AND updated before save).
	ctrl.openKeygen()
	ctrl.keygenName.Set("Standalone Pass Key")
	ctrl.keygenComment.Set("standalone@tamigo")
	ctrl.keygenPassphrase.Set("standalone-pass-1")
	ctrl.runKeygen()
	assertPEMEncryptedWithPassphrase(t, "standalone/runKeygen", ctrl.keygenPrivatePEM, "standalone-pass-1")
	// Change passphrase before saving -> saveKeygen must re-encrypt with the latest passphrase.
	ctrl.keygenPassphrase.Set("standalone-pass-2")
	ctrl.saveKeygen()
	if ctrl.keygenErr.Peek() != "" {
		t.Fatalf("standalone saveKeygen error: %s", ctrl.keygenErr.Peek())
	}
	standaloneID := ctrl.selectedID.Peek()
	standaloneStored, err := app.Vault().Identity(standaloneID)
	if err != nil {
		t.Fatalf("Vault.Identity(standalone): %v", err)
	}
	assertPEMEncryptedWithPassphrase(t, "standalone/saved", standaloneStored.PrivateKey, "standalone-pass-2")
	if standaloneStored.Password != "standalone-pass-2" {
		t.Fatalf("standalone Password = %q, want standalone-pass-2", standaloneStored.Password)
	}

	// Path 2: Editor Dialog (generateEd25519InEditor + saveEditor).
	ctrl.openCreate()
	ctrl.name.Set("Editor Pass Key")
	ctrl.username.Set("deploy")
	ctrl.passwordInput.Set("editor-pass-1")
	ctrl.generateEd25519InEditor()
	if ctrl.editorErr.Peek() != "" {
		t.Fatalf("generateEd25519InEditor error: %s", ctrl.editorErr.Peek())
	}
	assertPEMEncryptedWithPassphrase(t, "editor/generate", ctrl.generatedPrivateKey, "editor-pass-1")
	// Update passphrase after generating and before saving -> must re-encrypt!
	ctrl.passwordInput.Set("editor-pass-2")
	ctrl.saveEditor()
	if ctrl.editorErr.Peek() != "" {
		t.Fatalf("saveEditor error: %s", ctrl.editorErr.Peek())
	}
	editorID := ctrl.selectedID.Peek()
	editorStored, err := app.Vault().Identity(editorID)
	if err != nil {
		t.Fatalf("Vault.Identity(editor): %v", err)
	}
	assertPEMEncryptedWithPassphrase(t, "editor/saved", editorStored.PrivateKey, "editor-pass-2")
	if editorStored.Password != "editor-pass-2" {
		t.Fatalf("editor Password = %q, want editor-pass-2", editorStored.Password)
	}

	// Path 3: Inline Detail View (generateDetailEd25519 + saveDetail).
	red, ok := app.IdentityByID(editorID)
	if !ok {
		t.Fatalf("IdentityByID(%s) not found", editorID)
	}
	ctrl.loadDetail(red)
	ctrl.detailReplacingKey.Set(true)
	ctrl.detailPassword.Set("detail-pass-1")
	ctrl.generateDetailEd25519()
	if ctrl.detailErr.Peek() != "" {
		t.Fatalf("generateDetailEd25519 error: %s", ctrl.detailErr.Peek())
	}
	assertPEMEncryptedWithPassphrase(t, "detail/generate", ctrl.detailGenPrivKey, "detail-pass-1")
	// Update passphrase after generating and before saving -> must re-encrypt!
	ctrl.detailPassword.Set("detail-pass-2")
	ctrl.saveDetail()
	if ctrl.detailErr.Peek() != "" {
		t.Fatalf("saveDetail error: %s", ctrl.detailErr.Peek())
	}
	detailStored, err := app.Vault().Identity(editorID)
	if err != nil {
		t.Fatalf("Vault.Identity(detail): %v", err)
	}
	assertPEMEncryptedWithPassphrase(t, "detail/saved", detailStored.PrivateKey, "detail-pass-2")
	if detailStored.Password != "detail-pass-2" {
		t.Fatalf("detail Password = %q, want detail-pass-2", detailStored.Password)
	}

	// Verification guard: persistIdentity MUST refuse to save an unencrypted generated PEM when a passphrase is provided.
	unencPEM, unencPub, err := app.GenerateEd25519Key("unenc@test")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	if err := ctrl.persistIdentity(
		uuid.New(),
		"Mismatched Key",
		"ops",
		"",
		"",
		identModeKey,
		"required-passphrase",
		"",
		unencPEM,
		unencPub,
	); err == nil {
		t.Fatal("persistIdentity must reject unencrypted generated PEM when passphrase is provided")
	}
}
