package vault

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/tunnel"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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

func TestVaultIdentitiesRedactionAndEd25519Keygen(t *testing.T) {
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

	view := func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(theme.PageStyle).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1200, 800)
	defer tt.Close()
	tt.Frame()

	// Redacted badges and metadata must appear; secrets MUST NEVER appear.
	for _, want := range []string{"Prod Root Key", "user: ops", "Password Stored", "Primary prod credential"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected identity text %q in %v", want, tt.Texts())
		}
	}
	assertNoSecretInTexts(t, tt, rawPassword, rawKeyBody, "BEGIN OPENSSH PRIVATE KEY")

	// Opening Edit on existing identity MUST NOT populate or leak secrets into the UI tree.
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click(Edit): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Edit Identity (Secrets Write-Only)") {
		t.Fatalf("expected Edit Identity panel, got: %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, rawPassword, rawKeyBody, "BEGIN OPENSSH PRIVATE KEY")

	if err := tt.Click("Close"); err != nil {
		t.Fatalf("Click(Close): %v", err)
	}
	tt.Frame()

	// Generate Ed25519 key pair in New Identity form: public key shown & copyable, private key write-only.
	if err := tt.Click("Add Identity"); err != nil {
		t.Fatalf("Click(Add Identity): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Name"); err != nil {
		t.Fatalf("Click(Name): %v", err)
	}
	tt.Type("CI Ed25519 Key")
	if err := tt.Click("Generate Ed25519 Key"); err != nil {
		t.Fatalf("Click(Generate Ed25519 Key): %v", err)
	}
	tt.Frame()

	if !tt.HasText("ssh-ed25519 ") {
		t.Fatalf("expected generated ssh-ed25519 public key in UI, got: %v", tt.Texts())
	}
	assertNoSecretInTexts(t, tt, "BEGIN OPENSSH PRIVATE KEY", "END OPENSSH PRIVATE KEY")

	// Save generated identity and verify private key is persisted in encrypted vault while never rendered.
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save generated): %v", err)
	}
	tt.Frame()

	reds := app.Identities.Peek()
	if len(reds) != 2 {
		t.Fatalf("Identities len = %d, want 2", len(reds))
	}
	var genRed domain.RedactedIdentity
	for _, r := range reds {
		if r.Name == "CI Ed25519 Key" {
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

	assertHealthy(t, tt)
}

func startMockSSHExecServer(t *testing.T, handler func(cmd string) (stdout, stderr string, exitCode uint32)) (host, port string, signer gossh.Signer) {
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
							out, errOut, code := handler(payload.Command)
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

func TestVaultSnippetsCRUDAndBatchRun(t *testing.T) {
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

	view := func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(theme.PageStyle).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1200, 800)
	defer tt.Close()
	tt.Frame()

	// Switch to Snippets tab.
	if err := tt.Click("Snippets"); err != nil {
		t.Fatalf("Click(Snippets): %v", err)
	}
	tt.Frame()

	// Create snippet via editor.
	if err := tt.Click("Add Snippet"); err != nil {
		t.Fatalf("Click(Add Snippet): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Name"); err != nil {
		t.Fatalf("Click(Name): %v", err)
	}
	tt.Type("Kernel Info")
	if err := tt.Click("Group"); err != nil {
		t.Fatalf("Click(Group): %v", err)
	}
	tt.Type("Ops")
	if err := tt.Click("Command"); err != nil {
		t.Fatalf("Click(Command): %v", err)
	}
	tt.Type("uname -r")
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save snippet): %v", err)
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

	// Open Batch Run and execute against loopback SSH server.
	if err := tt.Click("Batch Run"); err != nil {
		t.Fatalf("Click(Batch Run): %v", err)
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
	if !tt.HasText("BATCH-OUT:uname -r") || !tt.HasText("Exit 0") {
		t.Fatalf("batch output did not appear in UI; texts=%v", tt.Texts())
	}

	assertHealthy(t, tt)
}

func TestVaultPortForwardsCRUDAndLiveStatus(t *testing.T) {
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

	view := func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(theme.PageStyle).Children(func() {
			Page(app)
		})
	}
	tt := ui.NewTester(view, 1200, 800)
	defer tt.Close()
	tt.Frame()

	// Switch to Port Forwards tab.
	if err := tt.Click("Port Forwards"); err != nil {
		t.Fatalf("Click(Port Forwards): %v", err)
	}
	tt.Frame()
	if !tt.HasText("No port forwards yet") {
		t.Fatalf("expected empty port forwards state, got: %v", tt.Texts())
	}

	// Create a Local (-L) port forward rule using default prefilled ports/host.
	if err := tt.Click("Add Port Forward"); err != nil {
		t.Fatalf("Click(Add Port Forward): %v", err)
	}
	tt.Frame()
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
	if !tt.HasText("Stopped") || !tt.HasExactText("Start") {
		t.Fatalf("expected Stopped status and Start button, got: %v", tt.Texts())
	}

	// Simulate tunnel becoming Active and assert reactive UI updates button to Stop + shows telemetry.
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
	wantStats := fmt.Sprintf("Active (127.0.0.1:8080) · 2 active conns · 1024 B in / 2048 B out")
	if !tt.HasText(wantStats) || !tt.HasExactText("Stop") {
		t.Fatalf("expected active tunnel stats and Stop button, got: %v", tt.Texts())
	}

	// Delete the rule.
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("Click(Delete forward): %v", err)
	}
	tt.Frame()
	if len(app.PortForwards.Peek()) != 0 {
		t.Fatalf("expected port forward to be deleted")
	}

	assertHealthy(t, tt)
}
