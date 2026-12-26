package servers

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

func newTestApp(t *testing.T) *state.AppState {
	t.Helper()
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	app, err := state.NewAppState(state.Options{
		Vault:   vault,
		Catalog: cat,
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

func mountServersWithHost(app *state.AppState) func() {
	return func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.ZStack().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				Page(app)
				EditorHost(app)
			})
		})
	}
}

func TestServersPageEditorHostCRUDValidationLaunchAndResponsive(t *testing.T) {
	app := newTestApp(t)

	// Seed one identity & one snippet so editor pickers are populated.
	privPEM, pubAuth, err := app.GenerateEd25519Key("ops@tamigo")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	ident := domain.Identity{
		ID:         uuid.New(),
		Username:   "deploy",
		PrivateKey: privPEM,
		PublicKey:  pubAuth,
	}
	ident.SetName("Deploy Key")
	if err := app.SaveIdentity(ident); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	if err := app.SaveSnippet(domain.Snippet{
		ID:   uuid.New(),
		Name: "Check Uptime",
		Code: "uptime",
	}); err != nil {
		t.Fatalf("SaveSnippet: %v", err)
	}

	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()

	// Empty state renders cleanly.
	if !tt.HasText("No servers yet") {
		t.Fatalf("expected empty state message, got texts: %v", tt.Texts())
	}

	// Open New Server via ToolbarPrimary -> EditorHost dialog opens; empty address fails fast.
	if err := tt.Click("New Server"); err != nil {
		t.Fatalf("Click(New Server): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Enter address to save") {
		t.Fatalf("editor dialog did not open: %v", tt.Texts())
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save empty): %v", err)
	}
	tt.Frame()
	if !tt.HasText("remoteAddress must not be empty") {
		t.Fatalf("expected validation error for empty host, got: %v", tt.Texts())
	}
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("invalid server must not be persisted, got %d", len(app.Machines.Peek()))
	}

	// Fill valid fields including Advanced SFTP folder and save.
	if err := tt.Focus("Address"); err != nil {
		t.Fatalf("Focus(Address): %v", err)
	}
	tt.Type("203.0.113.10")
	if err := tt.Focus("Server label"); err != nil {
		t.Fatalf("Focus(Server label): %v", err)
	}
	tt.Type("JP prod-tokyo-01")
	if err := tt.Focus("Server group"); err != nil {
		t.Fatalf("Focus(Server group): %v", err)
	}
	tt.Type("Production")
	if err := tt.Focus("Server tags"); err != nil {
		t.Fatalf("Focus(Server tags): %v", err)
	}
	tt.Type("web, tokyo")
	if err := tt.Click("Advanced"); err != nil {
		t.Fatalf("Click(Advanced): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("SFTP Start Directory"); err != nil {
		t.Fatalf("Focus(SFTP Start Directory): %v", err)
	}
	tt.Type("/var/www")
	tt.Frame()

	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save valid): %v", err)
	}
	tt.Frame()

	machines := app.Machines.Peek()
	if len(machines) != 1 {
		t.Fatalf("Machines len = %d, want 1 (texts: %v)", len(machines), tt.Texts())
	}
	m := machines[0]
	if m.Name != "JP prod-tokyo-01" || m.RemoteAddress != "203.0.113.10" || m.RemotePort != "22" || m.Group != "Production" {
		t.Fatalf("unexpected saved machine: %+v", m)
	}
	if m.FileTransferLoginPath() != "/var/www" {
		t.Fatalf("FileTransferLoginPath = %q, want /var/www", m.FileTransferLoginPath())
	}
	if !slices.Equal(m.Tags(), []string{"web", "tokyo"}) {
		t.Fatalf("Tags = %v, want [web tokyo]", m.Tags())
	}

	// Feed live metrics and verify desktop table renders flag, endpoint, tags, and live CPU/Mem/Disk %.
	app.MetricsByMachine.Set(map[uuid.UUID]*domain.ServerStatusInfo{
		m.ID: {
			Processor: domain.ProcessorInfo{Summary: domain.CorePercentInfo{SumUsed: 42}},
			Memory:    domain.MemoryInfo{MemTotal: 1000, PhyUsed: 780},
			FileSystem: domain.FileSystemInfo{
				Mounts: []domain.FileSystemMount{{MountPoint: "/", Percent: 91}},
			},
		},
	})
	tt.Frame()

	for _, want := range []string{"🇯🇵", "JP prod-tokyo-01", "203.0.113.10", "Production", "42%", "78%", "91%"} {
		if !tt.HasText(want) {
			t.Fatalf("expected desktop table to contain %q, got %v", want, tt.Texts())
		}
	}
	for _, hdr := range []string{"Name", "Address", "Net ↑ ↓"} {
		if !tt.HasExactText(hdr) {
			t.Fatalf("missing header %q", hdr)
		}
	}
	if tt.HasExactText("Actions") || tt.HasExactText("ADDRESS") {
		t.Fatal("old headers present")
	}

	// Quick launch Terminal, SFTP, and Monitor icon buttons.
	if err := tt.Click("Terminal"); err != nil {
		t.Fatalf("Click(Terminal): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteTerminal {
		t.Fatalf("ActiveRoute = %q, want terminal", app.ActiveRoute.Peek())
	}
	termReqs := app.ConsumeTerminalRequests()
	if len(termReqs) != 1 || termReqs[0].MachineID != m.ID {
		t.Fatalf("unexpected TerminalRequests: %+v", termReqs)
	}

	if err := tt.Click("Files"); err != nil {
		t.Fatalf("Click(Files): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("ActiveRoute = %q, want files", app.ActiveRoute.Peek())
	}
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != m.ID || sftpReqs[0].InitialPath != "/var/www" {
		t.Fatalf("unexpected SFTPRequests: %+v", sftpReqs)
	}

	if err := tt.Click("Monitor"); err != nil {
		t.Fatalf("Click(Monitor): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteMonitor {
		t.Fatalf("ActiveRoute = %q, want monitor", app.ActiveRoute.Peek())
	}

	// Switch to mobile compact width (390x844) and verify compact list hides desktop table header.
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("JP prod-tokyo-01") || !tt.HasText("root@203.0.113.10") {
		t.Fatalf("compact mobile layout missing server row: %v", tt.Texts())
	}
	if tt.HasExactText("ADDRESS") {
		t.Fatalf("desktop table header ADDRESS should be hidden on compact width")
	}

	// Back to desktop, open Edit via EditorHost, verify dirty-close guard, then save ProxyCommand.
	tt.Resize(1280, 820)
	tt.Frame()
	tt.SetSystemMenus(true)
	if err := tt.RightClick("JP prod-tokyo-01"); err != nil {
		t.Fatalf("RightClick(JP prod-tokyo-01): %v", err)
	}
	if err := tt.ChooseMenuItem("Edit…"); err != nil {
		t.Fatalf("ChooseMenuItem(Edit…): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Edit Server") {
		t.Fatalf("Edit Server dialog did not open: %v", tt.Texts())
	}
	if err := tt.Focus("ProxyCommand"); err != nil {
		t.Fatalf("Focus(ProxyCommand): %v", err)
	}
	tt.Type("cloudflared access ssh --hostname %h")
	tt.Frame()

	// Closing with unsaved edits prompts for discard confirmation.
	if err := tt.Click("Close"); err != nil {
		t.Fatalf("Click(Close dirty): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Discard unsaved changes?") {
		t.Fatalf("expected discard confirmation banner, got: %v", tt.Texts())
	}
	if err := tt.Click("Keep Editing"); err != nil {
		t.Fatalf("Click(Keep Editing): %v", err)
	}
	tt.Frame()

	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save edit): %v", err)
	}
	tt.Frame()
	updated, ok := app.MachineByID(m.ID)
	if !ok || updated.ProxyCommand() != "cloudflared access ssh --hostname %h" {
		t.Fatalf("ProxyCommand not updated: %+v", updated)
	}

	// Delete server.
	if err := tt.RightClick("JP prod-tokyo-01"); err != nil {
		t.Fatalf("RightClick for delete: %v", err)
	}
	if err := tt.ChooseMenuItem("Delete…"); err != nil {
		t.Fatalf("ChooseMenuItem(Delete…): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 1 || !tt.HasText("Delete JP prod-tokyo-01?") {
		t.Fatalf("expected single delete confirmation, texts=%v", tt.Texts())
	}
	if err := tt.Click("Delete"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("machine should be deleted, got %d", len(app.Machines.Peek()))
	}

	assertHealthy(t, tt)
}

func TestServersEditorWriteOnlyPasswordNeverLeaks(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()

	const secretPassword = "server-private-secret-991122"

	OpenEditor(app, nil)
	tt.Frame()

	if err := tt.Focus("Address"); err != nil {
		t.Fatalf("Focus(Address): %v", err)
	}
	tt.Type("198.51.100.42")
	if err := tt.Focus("Server label"); err != nil {
		t.Fatalf("Focus(Server label): %v", err)
	}
	tt.Type("pw-box")
	if err := tt.Click("Password"); err != nil {
		t.Fatalf("Click(Password segment): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("Server password"); err != nil {
		t.Fatalf("Focus(Server password): %v", err)
	}
	tt.Type(secretPassword)
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save): %v", err)
	}
	tt.Frame()

	machines := app.Machines.Peek()
	if len(machines) != 1 {
		t.Fatalf("expected 1 machine, got %d", len(machines))
	}
	id, ok, err := machines[0].AssociatedIdentityID()
	if err != nil || !ok {
		t.Fatalf("expected private identity attached, got ok=%v err=%v", ok, err)
	}
	stored, err := app.Vault().Identity(id)
	if err != nil || !stored.IsPrivate() || stored.Password != secretPassword {
		t.Fatalf("vault did not persist private password identity properly: err=%v private=%v", err, stored.IsPrivate())
	}

	// Re-open Edit Server and verify secret password NEVER leaks into rendered UI text.
	OpenEditor(app, &machines[0].ID)
	tt.Frame()
	if !tt.HasText("Password stored (leave blank to keep)") {
		t.Fatalf("expected stored-password indicator, got: %v", tt.Texts())
	}
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, secretPassword) {
		t.Fatalf("server editor leaked private password into UI tree!")
	}

	assertHealthy(t, tt)
}

func TestServersSearchGroupFilterAndSSHConfigImport(t *testing.T) {
	app := newTestApp(t)

	m1 := domain.Machine{ID: uuid.New(), Name: "api-prod", RemoteAddress: "10.0.1.10", RemotePort: "22", Group: "Prod"}
	m2 := domain.Machine{ID: uuid.New(), Name: "db-staging", RemoteAddress: "10.0.2.20", RemotePort: "2222", Group: "Staging"}
	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine(m1): %v", err)
	}
	if err := app.SaveMachine(m2); err != nil {
		t.Fatalf("SaveMachine(m2): %v", err)
	}

	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()

	// Filter by group "Staging".
	if err := tt.Click("Staging"); err != nil {
		t.Fatalf("Click(Staging): %v", err)
	}
	tt.Frame()
	if !tt.HasText("db-staging") || tt.HasText("api-prod") {
		t.Fatalf("group filter Staging failed; texts=%v", tt.Texts())
	}

	// Back to "All".
	if err := tt.Click("All"); err != nil {
		t.Fatalf("Click(All): %v", err)
	}
	tt.Frame()
	if !tt.HasText("api-prod") || !tt.HasText("db-staging") {
		t.Fatalf("All group filter should show both servers; texts=%v", tt.Texts())
	}

	// Search by hostname substring.
	if err := tt.Focus("Search servers"); err != nil {
		t.Fatalf("Focus(Search servers): %v", err)
	}
	tt.Type("10.0.1.10")
	tt.Frame()
	if !tt.HasText("api-prod") || tt.HasText("db-staging") {
		t.Fatalf("search filter failed; texts=%v", tt.Texts())
	}

	// Open ~/.ssh/config import sheet and verify preview checklist & import.
	if err := tt.Click("Import SSH Config"); err != nil {
		t.Fatalf("Click(Import SSH Config): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Import from SSH Config") {
		t.Fatalf("import sheet did not open; texts=%v", tt.Texts())
	}

	if err := tt.Click("Preview"); err != nil {
		t.Fatalf("Click(Preview empty): %v", err)
	}
	tt.Frame()
	if !tt.HasText("SSH config text is empty") {
		t.Fatalf("expected empty ssh config error, got: %v", tt.Texts())
	}

	if err := tt.Focus("SSH Config"); err != nil {
		t.Fatalf("Focus(SSH Config): %v", err)
	}
	tt.Type("Host *\n  ServerAliveInterval 30\nHost edge-lon\n  HostName 198.51.100.7\n  User ubuntu\n  Port 2200\nHost bastion-nyc\n  HostName 198.51.100.8\n  User ops\n  ProxyCommand ssh -W %h:%p jump\n")
	tt.Frame()

	if err := tt.Click("Preview"); err != nil {
		t.Fatalf("Click(Preview): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Parsed 2 host(s) · 2 selected") || !tt.HasText("edge-lon") || !tt.HasText("bastion-nyc") {
		t.Fatalf("expected 2 parsed hosts in preview, got: %v", tt.Texts())
	}

	// Font metrics can put the second host's consent below the scroll viewport.
	// Scroll from the preview action, leaving the actual checkbox click intact.
	const consent = "Allow this command when connecting"
	preview, ok := tt.Find("Preview")
	if !ok {
		t.Fatal("missing preview action")
	}
	checkbox, ok := tt.Find(consent)
	if !ok {
		t.Fatal("missing proxy consent")
	}
	tt.Scroll(preview.Center(), 0, checkbox.Center().Y-preview.Center().Y)
	if err := tt.Click(consent); err != nil {
		t.Fatalf("confirm proxy: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Import Selected"); err != nil {
		t.Fatalf("Click(Import Selected): %v", err)
	}
	tt.Frame()

	all := app.Machines.Peek()
	if len(all) != 4 {
		t.Fatalf("expected 4 total machines after import, got %d", len(all))
	}
	foundEdge := false
	foundBastion := false
	for _, m := range all {
		switch m.Name {
		case "edge-lon":
			foundEdge = m.RemoteAddress == "198.51.100.7" && m.RemotePort == "2200" && m.Username() == "ubuntu"
		case "bastion-nyc":
			foundBastion = m.RemoteAddress == "198.51.100.8" && strings.Contains(m.ProxyCommand(), "jump")
		}
	}
	if !foundEdge || !foundBastion {
		t.Fatalf("imported machines missing expected attributes: %+v", all)
	}

	assertHealthy(t, tt)
}

func TestSSHImportLinksAuthAndEditorDoesNotLeakOrphanedIdentityOnInvalidSave(t *testing.T) {
	app := newTestApp(t)

	// Generate a real temporary key file on disk for desktop IdentityFile import.
	privPEM, _, err := app.GenerateEd25519Key("import@test")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	keyPath := filepath.Join(t.TempDir(), "id_test_ed25519")
	if err := os.WriteFile(keyPath, []byte(privPEM), 0o600); err != nil {
		t.Fatalf("WriteFile key: %v", err)
	}

	mKey := domain.Machine{
		ID:            uuid.New(),
		Name:          "host-with-key",
		RemoteAddress: "198.51.100.30",
		RemotePort:    "22",
		Attachment: map[string]string{
			"username":              "deploy",
			"openssh.identity_file": keyPath,
		},
	}
	mAgent := domain.Machine{
		ID:            uuid.New(),
		Name:          "host-with-agent",
		RemoteAddress: "198.51.100.31",
		RemotePort:    "22",
		Attachment: map[string]string{
			"username":               "ops",
			"openssh.identity_agent": "/tmp/test-agent.sock",
		},
	}
	ctrl := newController(app)
	ctrl.populateImportCandidates([]domain.Machine{mKey, mAgent}, nil)
	cands := ctrl.importCandidates.Peek()
	cands[0].Credential.Set("file:" + keyPath)
	cands[0].CopyKey.Set(true)
	cands[1].Credential.Set("agent:")
	ctrl.commitImport()
	imported := app.Machines.Peek()
	if len(imported) != 2 {
		t.Fatalf("import failed: %s", ctrl.importErr.Peek())
	}
	mKey, mAgent = imported[0], imported[1]
	if mKey.AssociatedIdentity == nil || *mKey.AssociatedIdentity == "" {
		t.Fatal("SSH import did not create & link Identity for readable IdentityFile")
	}
	if mAgent.AssociatedIdentity == nil || *mAgent.AssociatedIdentity == "" {
		t.Fatal("SSH import did not create & link Identity for IdentityAgent")
	}
	if len(app.Identities.Peek()) != 2 {
		t.Fatalf("expected 2 linked identities, got %d", len(app.Identities.Peek()))
	}

	// Verify Server Editor does NOT persist an orphaned private password identity when address is invalid.
	tt := ui.NewTester(mountServersWithHost(app), 1280, 820)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("New Server"); err != nil {
		t.Fatalf("Click(New Server): %v", err)
	}
	tt.Frame()
	if err := tt.Click("Password"); err != nil {
		t.Fatalf("Click(Password): %v", err)
	}
	tt.Frame()
	if err := tt.Focus("Server password"); err != nil {
		t.Fatalf("Focus(Server password): %v", err)
	}
	tt.Type("secret-that-should-not-orphan")
	tt.Frame()
	// Leave Address blank and click Save -> must fail validation without creating identity #3.
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save invalid): %v", err)
	}
	tt.Frame()
	if len(app.Identities.Peek()) != 2 {
		t.Fatalf("invalid server save leaked orphaned private identity: identities=%d, want 2", len(app.Identities.Peek()))
	}
	assertHealthy(t, tt)
}

func TestSSHImportExpandsIncludeIteratesCandidateKeysRejectsGarbageAndNotesEncrypted(t *testing.T) {
	app := newTestApp(t)
	tmp := t.TempDir()

	// Create 3 key files: garbage, passphrase-encrypted, and valid unencrypted.
	garbageKey := filepath.Join(tmp, "id_garbage")
	if err := os.WriteFile(garbageKey, []byte("THIS IS NOT A PEM KEY AT ALL"), 0o600); err != nil {
		t.Fatalf("write garbageKey: %v", err)
	}
	encPEM, _, err := app.GenerateEd25519KeyWithPassphrase("enc@test", "secret-passphrase")
	if err != nil {
		t.Fatalf("GenerateEd25519KeyWithPassphrase: %v", err)
	}
	encKey := filepath.Join(tmp, "id_encrypted")
	if err := os.WriteFile(encKey, []byte(encPEM), 0o600); err != nil {
		t.Fatalf("write encKey: %v", err)
	}
	plainPEM, _, err := app.GenerateEd25519Key("plain@test")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	plainKey := filepath.Join(tmp, "id_plain")
	if err := os.WriteFile(plainKey, []byte(plainPEM), 0o600); err != nil {
		t.Fatalf("write plainKey: %v", err)
	}

	// Build ~/.ssh/config with an Include directive pointing to conf.d/*.conf.
	confDir := filepath.Join(tmp, "conf.d")
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		t.Fatalf("mkdir conf.d: %v", err)
	}
	includedCfg := "" +
		"Host inc-fallback\n" +
		"  HostName 198.51.100.51\n" +
		"  User ops\n" +
		"  IdentityFile " + filepath.Join(tmp, "does_not_exist") + "\n" +
		"  IdentityFile " + garbageKey + "\n" +
		"  IdentityFile " + plainKey + "\n" +
		"\n" +
		"Host inc-encrypted\n" +
		"  HostName 198.51.100.52\n" +
		"  User ops\n" +
		"  IdentityFile " + encKey + "\n" +
		"\n" +
		"Host inc-garbage\n" +
		"  HostName 198.51.100.53\n" +
		"  User ops\n" +
		"  IdentityFile " + garbageKey + "\n"
	if err := os.WriteFile(filepath.Join(confDir, "fleet.conf"), []byte(includedCfg), 0o600); err != nil {
		t.Fatalf("write included config: %v", err)
	}
	mainCfgPath := filepath.Join(tmp, "config")
	if err := os.WriteFile(mainCfgPath, []byte("Include conf.d/*.conf\n"), 0o600); err != nil {
		t.Fatalf("write main config: %v", err)
	}

	ctrl := newController(app)
	ctrl.loadSSHConfigFile(mainCfgPath)

	if errMsg := ctrl.importErr.Peek(); errMsg != "" {
		t.Fatalf("loadSSHConfigFile error: %s", errMsg)
	}
	cands := ctrl.importCandidates.Peek()
	if len(cands) != 3 {
		t.Fatalf("expected 3 hosts expanded from Include, got %d", len(cands))
	}

	// The preview lists every file without inspecting or copying private keys.
	for _, cand := range cands {
		if cand.Credential.Peek() != "" || cand.CopyKey.Peek() {
			t.Fatal("key copy must be opt-in")
		}
	}
	if len(candidateIdentityFiles(cands[0].Machine)) != 3 {
		t.Fatal("expected all candidate paths")
	}
	reject := func() {
		t.Helper()
		ctrl.commitImport()
		if ctrl.importErr.Peek() == "" || len(app.Vault().Machines()) != 0 || len(app.Vault().Identities()) != 0 {
			t.Fatal("invalid selection must leave the entire vault unchanged")
		}
	}
	cands[0].Credential.Set("file:" + plainKey)
	reject() // no consent
	cands[0].CopyKey.Set(true)
	cands[1].Credential.Set("file:" + encKey)
	cands[1].CopyKey.Set(true)
	reject() // missing passphrase
	cands[1].Passphrase.Set("wrong")
	reject()
	cands[1].Passphrase.Set("secret-passphrase")
	cands[2].Credential.Set("file:" + garbageKey)
	cands[2].CopyKey.Set(true)
	reject()
	cands[2].Credential.Set("")
	ctrl.commitImport()
	machines, idents := app.Machines.Peek(), app.Identities.Peek()
	if len(machines) != 3 || len(idents) != 2 || machines[2].AssociatedIdentity != nil {
		t.Fatalf("unexpected import result: %s", ctrl.importErr.Peek())
	}
	stored, err := app.Vault().Identity(idents[1].ID)
	if err != nil || stored.Password != "secret-passphrase" || strings.TrimSpace(encPEM) != stored.PrivateKey || cands[1].Passphrase.Peek() != "" {
		t.Fatal("encrypted key import or passphrase cleanup failed")
	}
	if idents[0].Name != "id_plain" || idents[0].HasPassword {
		t.Fatal("expected unencrypted key")
	}
}

func TestIdentityPickerSummary(t *testing.T) {
	app := newTestApp(t)
	agent := domain.Identity{ID: uuid.New(), Username: "prod", PublicKey: "ssh-ed25519 public", Comment: "ops"}
	socket := domain.OnePasswordAgentSocket
	agent.SetAgentSocket(&socket)
	private := domain.Identity{ID: uuid.New(), Username: "hidden", Password: "private"}
	private.SetPrivate(true)
	for _, id := range []domain.Identity{agent, private} {
		if err := app.SaveIdentity(id); err != nil {
			t.Fatal(err)
		}
	}
	e := newEditorController(app)
	opts := e.sharedIdentityOptions()
	if len(opts) != 2 || opts[1].Label != "prod · 1Password · ed25519 · ops" || opts[1].Value != agent.ID.String() {
		t.Fatalf("options: %v", opts)
	}
}

func TestIdentityPickerAvoidsDuplicateMethod(t *testing.T) {
	app := newTestApp(t)
	id := domain.Identity{ID: uuid.New(), Username: "ops", Password: "fixture", Comment: "deploy"}
	id.SetName("Password")
	if err := app.SaveIdentity(id); err != nil {
		t.Fatal(err)
	}
	opts := newEditorController(app).sharedIdentityOptions()
	if label := opts[1].Label; label != "Password · deploy" {
		t.Fatalf("label = %q", label)
	}
}
