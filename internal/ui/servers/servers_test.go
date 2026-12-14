package servers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/delete-cloud/tamio-mygo/internal/i18n"
	"github.com/delete-cloud/tamio-mygo/internal/store"
	"github.com/delete-cloud/tamio-mygo/internal/ui/state"
	"github.com/delete-cloud/tamio-mygo/internal/ui/theme"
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

func TestServersPageCRUDValidationLaunchAndResponsive(t *testing.T) {
	app := newTestApp(t)

	// Seed one identity & one snippet so editor pickers are populated.
	privPEM, pubAuth, err := app.GenerateEd25519Key("ops@tamio")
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

	view := func() {
		app.SetPostFn(ui.Current().Post)
		ui.Themed(theme.Dark()).Style(theme.PageStyle).Children(func() {
			Page(app)
		})
	}

	tt := ui.NewTester(view, 1200, 800)
	defer tt.Close()
	tt.Frame()

	// Empty state renders cleanly.
	if !tt.HasText("No servers yet") {
		t.Fatalf("expected empty state message, got texts: %v", tt.Texts())
	}

	// Open Add Server editor and verify fail-fast validation rejects empty host.
	if err := tt.Click("Add Server"); err != nil {
		t.Fatalf("Click(Add Server): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Add SSH Server") {
		t.Fatalf("editor panel did not open: %v", tt.Texts())
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save): %v", err)
	}
	tt.Frame()
	if !tt.HasText("remoteAddress must not be empty") {
		t.Fatalf("expected validation error for empty host, got: %v", tt.Texts())
	}
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("invalid server must not be persisted, got %d", len(app.Machines.Peek()))
	}

	// Fill valid fields and save (clicking a ui.Field label focuses its input control).
	if err := tt.Click("Label / Name"); err != nil {
		t.Fatalf("Click(Label / Name): %v", err)
	}
	tt.Type("prod-tokyo-01")
	if err := tt.Click("Host / Address"); err != nil {
		t.Fatalf("Click(Host / Address): %v", err)
	}
	tt.Type("203.0.113.10")
	if err := tt.Click("Group"); err != nil {
		t.Fatalf("Click(Group): %v", err)
	}
	tt.Type("Production")
	if err := tt.Click("Tags (comma-separated)"); err != nil {
		t.Fatalf("Click(Tags): %v", err)
	}
	tt.Type("web, tokyo")
	if err := tt.Click("SFTP Start Directory"); err != nil {
		t.Fatalf("Click(SFTP Start Directory): %v", err)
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
	if m.Name != "prod-tokyo-01" || m.RemoteAddress != "203.0.113.10" || m.RemotePort != "22" || m.Group != "Production" {
		t.Fatalf("unexpected saved machine: %+v", m)
	}
	if m.FileTransferLoginPath() != "/var/www" {
		t.Fatalf("FileTransferLoginPath = %q, want /var/www", m.FileTransferLoginPath())
	}
	if !slices.Equal(m.Tags(), []string{"web", "tokyo"}) {
		t.Fatalf("Tags = %v, want [web tokyo]", m.Tags())
	}

	// Verify desktop table row shows machine + group filter pill + endpoint.
	for _, want := range []string{"prod-tokyo-01", "root@203.0.113.10", "Production", "web"} {
		if !tt.HasText(want) {
			t.Fatalf("expected desktop table to contain %q, got %v", want, tt.Texts())
		}
	}

	// Quick launch Terminal & SFTP buttons.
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

	if err := tt.Click("SFTP"); err != nil {
		t.Fatalf("Click(SFTP): %v", err)
	}
	tt.Frame()
	if app.ActiveRoute.Peek() != state.RouteFiles {
		t.Fatalf("ActiveRoute = %q, want files", app.ActiveRoute.Peek())
	}
	sftpReqs := app.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].MachineID != m.ID || sftpReqs[0].InitialPath != "/var/www" {
		t.Fatalf("unexpected SFTPRequests: %+v", sftpReqs)
	}

	// Switch to mobile compact width (390x844) and verify compact cards render cleanly.
	tt.Resize(390, 844)
	tt.Frame()
	if !tt.HasText("prod-tokyo-01") || !tt.HasText("root@203.0.113.10") {
		t.Fatalf("compact mobile layout missing server card: %v", tt.Texts())
	}
	// Desktop table header "SERVER" must not appear in compact card layout.
	if tt.HasExactText("ENDPOINT") {
		t.Fatalf("desktop table header should be hidden on compact width")
	}

	// Edit existing server and verify changes persist.
	tt.Resize(1200, 800)
	tt.Frame()
	if err := tt.Click("Edit"); err != nil {
		t.Fatalf("Click(Edit): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Edit SSH Server") {
		t.Fatalf("Edit panel did not open: %v", tt.Texts())
	}
	if err := tt.Click("ProxyCommand"); err != nil {
		t.Fatalf("Click(ProxyCommand): %v", err)
	}
	tt.Type("cloudflared access ssh --hostname %h")
	if err := tt.Click("Save"); err != nil {
		t.Fatalf("Click(Save edit): %v", err)
	}
	tt.Frame()
	updated, ok := app.MachineByID(m.ID)
	if !ok || updated.ProxyCommand() != "cloudflared access ssh --hostname %h" {
		t.Fatalf("ProxyCommand not updated: %+v", updated)
	}

	// Delete server.
	if err := tt.Click("Delete"); err != nil {
		t.Fatalf("Click(Delete): %v", err)
	}
	tt.Frame()
	if len(app.Machines.Peek()) != 0 {
		t.Fatalf("machine should be deleted, got %d", len(app.Machines.Peek()))
	}

	assertHealthy(t, tt)
}

func TestServersSearchGroupFilterAndSSHConfigImport(t *testing.T) {
	app := newTestApp(t)

	// Seed two machines in distinct groups.
	m1 := domain.Machine{ID: uuid.New(), Name: "api-prod", RemoteAddress: "10.0.1.10", RemotePort: "22", Group: "Prod"}
	m2 := domain.Machine{ID: uuid.New(), Name: "db-staging", RemoteAddress: "10.0.2.20", RemotePort: "2222", Group: "Staging"}
	if err := app.SaveMachine(m1); err != nil {
		t.Fatalf("SaveMachine(m1): %v", err)
	}
	if err := app.SaveMachine(m2); err != nil {
		t.Fatalf("SaveMachine(m2): %v", err)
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

	// Open ~/.ssh/config import panel and import pasted hosts (ignoring wildcard Host *).
	if err := tt.Click("Import SSH Config"); err != nil {
		t.Fatalf("Click(Import SSH Config): %v", err)
	}
	tt.Frame()

	// Empty preview fails fast with a clear message.
	if err := tt.Click("Preview Hosts"); err != nil {
		t.Fatalf("Click(Preview Hosts empty): %v", err)
	}
	tt.Frame()
	if !tt.HasText("SSH config text is empty") {
		t.Fatalf("expected empty ssh config error, got: %v", tt.Texts())
	}

	// Paste OpenSSH config text and preview.
	if err := tt.Focus("SSH Config"); err != nil {
		t.Fatalf("Focus(SSH Config): %v", err)
	}
	tt.Type("Host *\n  ServerAliveInterval 30\nHost edge-lon\n  HostName 198.51.100.7\n  User ubuntu\n  Port 2200\nHost bastion-nyc\n  HostName 198.51.100.8\n  User ops\n  ProxyCommand ssh -W %h:%p jump\n")
	tt.Frame()

	if err := tt.Click("Preview Hosts"); err != nil {
		t.Fatalf("Click(Preview Hosts): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Parsed 2 host(s)") || !tt.HasText("edge-lon") || !tt.HasText("bastion-nyc") {
		t.Fatalf("expected 2 parsed hosts in preview, got: %v", tt.Texts())
	}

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
