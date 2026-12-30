package state

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/delete-cloud/tamigo/internal/backup"
	"github.com/delete-cloud/tamigo/internal/crypto"
	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/mcp"
	tssh "github.com/delete-cloud/tamigo/internal/ssh"
	"github.com/delete-cloud/tamigo/internal/store"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	"github.com/google/uuid"
	xssh "golang.org/x/crypto/ssh"
)

func newTestAppState(t *testing.T, openStore OpenStoreFunc) *AppState {
	t.Helper()
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	cat, err := i18n.NewCatalog()
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	st, err := NewAppState(Options{
		Vault:           vault,
		Catalog:         cat,
		OpenStore:       openStore,
		Debounce:        25 * time.Millisecond,
		ApprovalTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestAppStateCRUDRedactionAndNavigation(t *testing.T) {
	st := newTestAppState(t, nil)

	// Generate Ed25519 key & save Identity — UI signal MUST stay strictly redacted.
	privPEM, pubAuth, err := st.GenerateEd25519Key("ops@tamio")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	const rawPass = "top-secret-ssh-pass-777"
	ident := domain.Identity{
		ID:         uuid.New(),
		Username:   "ops",
		Password:   rawPass,
		PrivateKey: privPEM,
		PublicKey:  pubAuth,
	}
	ident.SetName("Prod Key")
	if err := st.SaveIdentity(ident); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}

	redactedList := st.Identities.Peek()
	if len(redactedList) != 1 || !redactedList[0].HasPrivateKey || !redactedList[0].HasPassword || redactedList[0].KeyAlgorithm != "ed25519" {
		t.Fatalf("unexpected Identities signal: %+v", redactedList)
	}
	rawJSON, err := json.Marshal(redactedList)
	if err != nil {
		t.Fatalf("marshal RedactedIdentity: %v", err)
	}
	if strings.Contains(string(rawJSON), rawPass) || strings.Contains(string(rawJSON), "PRIVATE KEY") {
		t.Fatalf("Identities signal leaked secret: %s", rawJSON)
	}

	// Machine CRUD & launch hooks.
	identIDStr := ident.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               "tokyo-edge-01",
		RemoteAddress:      "203.0.113.5",
		RemotePort:         "22",
		AssociatedIdentity: &identIDStr,
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}
	if got := st.Machines.Peek(); len(got) != 1 || got[0].Name != "tokyo-edge-01" {
		t.Fatalf("Machines signal = %+v", got)
	}

	st.OpenTerminalForMachine(m.ID)
	if st.ActiveRoute.Peek() != RouteTerminal {
		t.Fatalf("ActiveRoute = %q, want terminal", st.ActiveRoute.Peek())
	}
	termReqs := st.ConsumeTerminalRequests()
	if len(termReqs) != 1 || termReqs[0].MachineID != m.ID || len(st.TerminalRequests.Peek()) != 0 {
		t.Fatalf("unexpected TerminalRequests lifecycle: %+v", termReqs)
	}

	st.OpenSFTPAtPath(m.ID, "/var/log")
	if st.ActiveRoute.Peek() != RouteFiles {
		t.Fatalf("ActiveRoute = %q, want files", st.ActiveRoute.Peek())
	}
	sftpReqs := st.ConsumeSFTPRequests()
	if len(sftpReqs) != 1 || sftpReqs[0].InitialPath != "/var/log" {
		t.Fatalf("unexpected SFTPRequests: %+v", sftpReqs)
	}

	// Snippet & PortForward CRUD.
	sn := domain.Snippet{ID: uuid.New(), Name: "Disk", Code: "df -h"}
	if err := st.SaveSnippet(sn); err != nil {
		t.Fatalf("SaveSnippet: %v", err)
	}
	if len(st.Snippets.Peek()) != 1 {
		t.Fatalf("Snippets signal len = %d, want 1", len(st.Snippets.Peek()))
	}

	pf := domain.PortForward{
		ID:                 uuid.New(),
		ForwardOrientation: domain.ForwardLocal,
		BindPort:           5432,
		TargetHost:         "127.0.0.1",
		TargetPort:         5432,
		UsingMachine:       &m.ID,
	}
	if err := st.SavePortForward(pf); err != nil {
		t.Fatalf("SavePortForward: %v", err)
	}
	if len(st.PortForwards.Peek()) != 1 {
		t.Fatalf("PortForwards signal len = %d, want 1", len(st.PortForwards.Peek()))
	}

	// Preferences, Locale & Toast.
	if err := st.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale: %v", err)
	}
	if st.Locale.Peek() != i18n.LocaleZHCN || st.Preferences.Peek().Locale != "zh-CN" {
		t.Fatalf("locale not persisted: signal=%q prefs=%q", st.Locale.Peek(), st.Preferences.Peek().Locale)
	}
	st.ShowToast("Saved", theme.ToneOK)
	if st.Toast.Peek() == nil || st.Toast.Peek().Text != "Saved" {
		t.Fatalf("Toast signal = %+v", st.Toast.Peek())
	}
	st.DismissToast()
	if st.Toast.Peek() != nil {
		t.Fatal("Toast should be nil after DismissToast")
	}

	// Delete cleanup.
	if err := st.DeletePortForward(pf.ID); err != nil {
		t.Fatalf("DeletePortForward: %v", err)
	}
	if err := st.DeleteSnippet(sn.ID); err != nil {
		t.Fatalf("DeleteSnippet: %v", err)
	}
	if err := st.DeleteMachine(m.ID); err != nil {
		t.Fatalf("DeleteMachine: %v", err)
	}
	if err := st.DeleteIdentity(ident.ID); err != nil {
		t.Fatalf("DeleteIdentity: %v", err)
	}
	if len(st.Machines.Peek()) != 0 || len(st.Identities.Peek()) != 0 {
		t.Fatal("expected empty machines and identities after deletes")
	}
}

// nonClosingStore wraps a shared MemStore so Engine/TestBackupProfile Close()
// calls don't close the shared test backing store between devices.
type nonClosingStore struct{ backup.ObjectStore }

func (nonClosingStore) Close() error { return nil }

func TestAppStateOpenDALSyncAndLegacyV2Import(t *testing.T) {
	sharedMem := backup.NewMemStore()
	openFn := func(profile domain.BackupProfile, secret domain.BackupSecret) (backup.ObjectStore, error) {
		if _, _, err := backup.BuildOperatorConfig(profile, secret); err != nil {
			return nil, err
		}
		return nonClosingStore{sharedMem}, nil
	}

	devA := newTestAppState(t, openFn)
	devB := newTestAppState(t, openFn)

	profileID := uuid.New()
	prof := domain.BackupProfile{
		ID:          profileID,
		Name:        "Test S3",
		Scheme:      "s3",
		Bucket:      "tamio-test",
		Endpoint:    "https://s3.example.com",
		Region:      "auto",
		AccessKeyID: "AKIA_TEST",
	}
	sec := domain.BackupSecret{
		ProfileID:       profileID,
		SecretAccessKey: "SUPER_SECRET_S3_KEY_999",
	}

	// TestBackupProfile succeeds and scrubs secrets on errors.
	if err := devA.TestBackupProfile(context.Background(), prof, sec); err != nil {
		t.Fatalf("TestBackupProfile: %v", err)
	}
	sharedMem.FaultHook = func(_ context.Context, op, _ string) error {
		if op == "check" {
			return errors.New("denied for key SUPER_SECRET_S3_KEY_999")
		}
		return nil
	}
	testErr := devA.TestBackupProfile(context.Background(), prof, sec)
	sharedMem.FaultHook = nil
	if testErr == nil || strings.Contains(testErr.Error(), sec.SecretAccessKey) {
		t.Fatalf("TestBackupProfile error leaked secret or was nil: %v", testErr)
	}

	// Device A configures profile + passphrase, adds machine + snippet, syncs.
	if err := devA.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile A: %v", err)
	}
	redSec, ok := devA.BackupSecretStatus(profileID)
	if !ok || !redSec.HasSecretAccessKey {
		t.Fatalf("BackupSecretStatus = (%+v, %t)", redSec, ok)
	}

	pass, err := devA.GenerateSyncPassphrase()
	if err != nil {
		t.Fatalf("GenerateSyncPassphrase: %v", err)
	}
	if err := devA.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("SetSyncPassphrase A: %v", err)
	}

	mA := domain.Machine{ID: uuid.New(), Name: "prod-eu-01", RemoteAddress: "198.51.100.11", RemotePort: "22"}
	if err := devA.SaveMachine(mA); err != nil {
		t.Fatalf("SaveMachine A: %v", err)
	}
	resA, err := devA.TriggerSync(context.Background())
	if err != nil || !resA.Published {
		t.Fatalf("TriggerSync A = (%+v, %v)", resA, err)
	}
	if devA.SyncStatus.Peek().Status != domain.BackupStatusSynced {
		t.Fatalf("devA SyncStatus = %q, want synced", devA.SyncStatus.Peek().Status)
	}

	// Device B with wrong passphrase must report BackupStatusLocked.
	if err := devB.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile B: %v", err)
	}
	if err := devB.SetSyncPassphrase("wrong-passphrase-value"); err != nil {
		t.Fatalf("SetSyncPassphrase B wrong: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err == nil {
		t.Fatal("expected TriggerSync with wrong passphrase to fail")
	}
	if devB.SyncStatus.Peek().Status != domain.BackupStatusLocked {
		t.Fatalf("devB SyncStatus after wrong passphrase = %q, want locked", devB.SyncStatus.Peek().Status)
	}

	// Device B with correct passphrase syncs and receives mA.
	if err := devB.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("SetSyncPassphrase B correct: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync B: %v", err)
	}
	gotB := devB.Machines.Peek()
	if len(gotB) != 1 || gotB[0].ID != mA.ID || gotB[0].Name != "prod-eu-01" {
		t.Fatalf("devB machines after sync = %+v, want prod-eu-01", gotB)
	}

	// Legacy Tamio v2 import into Device B preserves mA and adds legacy server.
	legacyID := uuid.New()
	plainV2 := `{"machines":{"` + legacyID.String() + `":{"modified":787406400,"value":{"id":"` + legacyID.String() + `","remoteAddress":"192.0.2.55","remotePort":"22","name":"legacy-mac","group":"Imported","lastConnection":0,"lastBanner":"","comment":"","attachment":{}}}},"identities":{},"snippets":{},"portForwards":{},"knownHosts":{},"preferences":{},"activity":[]}`
	salt := []byte("0123456789abcdef")
	rawV2, err := crypto.SealV2RawJSONForTest("legacy-pass-1234", salt, 100_000, []byte(plainV2))
	if err != nil {
		t.Fatalf("SealV2RawJSONForTest: %v", err)
	}
	if _, err := devB.ImportLegacyV2(context.Background(), "legacy-pass-1234", rawV2); err != nil {
		t.Fatalf("ImportLegacyV2: %v", err)
	}
	if len(devB.Machines.Peek()) != 2 {
		t.Fatalf("devB machines after legacy v2 import = %d, want 2", len(devB.Machines.Peek()))
	}
}

func TestAppStateMCPBackendRedactionAndApprovals(t *testing.T) {
	st := newTestAppState(t, nil)

	const secretPassword = "ultra-secret-mcp-password"
	ident := domain.Identity{
		ID:       uuid.New(),
		Username: "root",
		Password: secretPassword,
	}
	ident.SetName("Root Password")
	if err := st.SaveIdentity(ident); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	idStr := ident.ID.String()
	m := domain.Machine{
		ID:                 uuid.New(),
		Name:               "app-01",
		RemoteAddress:      "10.10.0.5",
		RemotePort:         "22",
		AssociatedIdentity: &idStr,
	}
	if err := st.SaveMachine(m); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	sess := mcp.NewSession()
	// Initialize MCP session.
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"claude-code","version":"1.0"}}}`
	resp, ok := st.MCPServer().HandleLine(context.Background(), initReq, sess)
	if !ok || !strings.Contains(resp, `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("MCP initialize failed: %s", resp)
	}

	// Read-only list_hosts & list_identities MUST NOT leak secretPassword.
	for _, tool := range []string{"list_hosts", "list_identities"} {
		req := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + tool + `","arguments":{}}}`
		out, _ := st.MCPServer().HandleLine(context.Background(), req, sess)
		if strings.Contains(out, secretPassword) {
			t.Fatalf("MCP tool %s leaked password: %s", tool, out)
		}
		if !strings.Contains(out, `"result"`) {
			t.Fatalf("MCP tool %s unexpected response: %s", tool, out)
		}
	}

	// Guarded tool (add_host) blocks on PendingApproval until UI resolves it.
	addReq := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"add_host","arguments":{"name":"mcp-added","address":"10.20.0.1","port":22,"username":"ubuntu"}}}`
	doneCh := make(chan string, 1)
	go func() {
		out, _ := st.MCPServer().HandleLine(context.Background(), addReq, sess)
		doneCh <- out
	}()

	// Wait for PendingApproval signal to populate, then approve Always.
	deadline := time.Now().Add(2 * time.Second)
	var pending *domain.MCPApprovalRequest
	for time.Now().Before(deadline) {
		if p := st.CurrentPendingApproval(); p != nil {
			pending = p
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pending == nil {
		t.Fatal("expected PendingApproval signal to be set for guarded MCP tool")
	}
	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: pending.ID,
		Approved:  true,
		Scope:     domain.ApprovalAlways,
	}); err != nil {
		t.Fatalf("ResolveMCPApproval: %v", err)
	}

	addResp := <-doneCh
	if !strings.Contains(addResp, "mcp-added") {
		t.Fatalf("add_host response = %s", addResp)
	}
	if len(st.Machines.Peek()) != 2 {
		t.Fatalf("Machines signal len after MCP add_host = %d, want 2", len(st.Machines.Peek()))
	}
	if approvals := st.MCPApprovals(); len(approvals) != 1 || approvals[0].Client != "claude-code" {
		t.Fatalf("MCPApprovals = %+v, want claude-code always approval", approvals)
	}
	if err := st.RevokeMCPApproval("claude-code"); err != nil {
		t.Fatalf("RevokeMCPApproval: %v", err)
	}
	if len(st.MCPApprovals()) != 0 {
		t.Fatalf("expected 0 approvals after revoke, got %+v", st.MCPApprovals())
	}
}

func TestLiveMonitorPollerLifecycleAndSkipsUnauthenticated(t *testing.T) {
	dialDone := make(chan string, 4)

	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := NewAppState(Options{
		Vault: vault,
		Dial: func(ctx context.Context, opts tssh.DialOptions) (*tssh.Client, error) {
			select {
			case dialDone <- opts.Machine.RemoteAddress:
			default:
			}
			return nil, errors.New("mock unreachable")
		},
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer st.Close()

	// Machine A has no credentials and SignsInWithoutCredentials == false -> must be skipped.
	mNoAuth := domain.Machine{ID: uuid.New(), Name: "no-auth", RemoteAddress: "10.0.0.1", RemotePort: "22"}
	if err := st.SaveMachine(mNoAuth); err != nil {
		t.Fatalf("SaveMachine no-auth: %v", err)
	}

	// Machine B has an associated identity -> must be polled.
	ident := domain.Identity{ID: uuid.New(), Username: "ops", Password: "pw"}
	if err := st.SaveIdentity(ident); err != nil {
		t.Fatalf("SaveIdentity: %v", err)
	}
	idStr := ident.ID.String()
	mWithAuth := domain.Machine{
		ID:                 uuid.New(),
		Name:               "with-auth",
		RemoteAddress:      "10.0.0.2",
		RemotePort:         "22",
		AssociatedIdentity: &idStr,
	}
	if err := st.SaveMachine(mWithAuth); err != nil {
		t.Fatalf("SaveMachine with-auth: %v", err)
	}

	if err := st.UpdatePreferences(func(p *domain.Preferences) {
		p.LiveMonitorEnabled = true
		p.MonitorIntervalSeconds = 5
	}); err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}

	st.StartLiveMonitor()
	var dialed []string
	select {
	case host := <-dialDone:
		dialed = append(dialed, host)
	case <-time.After(2 * time.Second):
		t.Fatal("expected live monitor poller to dial authenticated machine")
	}
	if len(dialed) != 1 || dialed[0] != mWithAuth.RemoteAddress {
		t.Fatalf("dialed = %v, want only %s (must skip unauthenticated %s)", dialed, mWithAuth.RemoteAddress, mNoAuth.RemoteAddress)
	}
	st.StopLiveMonitor()
}

func TestMCPApprovalQueueFIFO(t *testing.T) {
	st := newTestAppState(t, nil)
	sess1 := mcp.NewSession()
	sess2 := mcp.NewSession()
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"agent-a","version":"1.0"}}}`
	initReq2 := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"agent-b","version":"1.0"}}}`
	_, _ = st.MCPServer().HandleLine(context.Background(), initReq, sess1)
	_, _ = st.MCPServer().HandleLine(context.Background(), initReq2, sess2)

	addReq1 := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_host","arguments":{"name":"fifo-1","address":"10.0.1.1","port":22,"username":"ops"}}}`
	addReq2 := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_host","arguments":{"name":"fifo-2","address":"10.0.1.2","port":22,"username":"ops"}}}`

	res1 := make(chan string, 1)
	res2 := make(chan string, 1)
	go func() {
		out, _ := st.MCPServer().HandleLine(context.Background(), addReq1, sess1)
		res1 <- out
	}()

	// Wait until first request is queued.
	deadline := time.Now().Add(2 * time.Second)
	var first *domain.MCPApprovalRequest
	for time.Now().Before(deadline) {
		if p := st.CurrentPendingApproval(); p != nil {
			first = p
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if first == nil {
		t.Fatal("first MCP request did not arrive")
	}

	// Enqueue second request while first is still pending: must NOT overwrite first!
	go func() {
		out, _ := st.MCPServer().HandleLine(context.Background(), addReq2, sess2)
		res2 <- out
	}()
	time.Sleep(50 * time.Millisecond)
	if head := st.CurrentPendingApproval(); head == nil || head.ID != first.ID {
		t.Fatalf("second concurrent request overwrote queue head: got %+v, want %s", head, first.ID)
	}

	// Approve first -> second must be promoted automatically.
	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: first.ID,
		Approved:  true,
		Scope:     domain.ApprovalOnce,
	}); err != nil {
		t.Fatalf("Resolve first: %v", err)
	}
	if out := <-res1; !strings.Contains(out, "fifo-1") {
		t.Fatalf("first response unexpected: %s", out)
	}

	var second *domain.MCPApprovalRequest
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := st.CurrentPendingApproval(); p != nil && p.ID != first.ID {
			second = p
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if second == nil {
		t.Fatal("second queued MCP request was dropped instead of promoted")
	}
	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: second.ID,
		Approved:  true,
		Scope:     domain.ApprovalOnce,
	}); err != nil {
		t.Fatalf("Resolve second: %v", err)
	}
	if out := <-res2; !strings.Contains(out, "fifo-2") {
		t.Fatalf("second response unexpected: %s", out)
	}
}

func TestSyncPreferencesAcrossDevicesAndLocalFlagsPersist(t *testing.T) {
	sharedMem := backup.NewMemStore()
	openFn := func(profile domain.BackupProfile, secret domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{sharedMem}, nil
	}

	// Verify local flags persist across vault reopen (and do NOT sync across devices).
	dirA := t.TempDir()
	ksA := store.NewMemoryKeyStore()
	vaultA1, err := store.OpenVault(dirA, ksA, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault A1: %v", err)
	}
	stA1, err := NewAppState(Options{Vault: vaultA1, OpenStore: openFn})
	if err != nil {
		t.Fatalf("NewAppState A1: %v", err)
	}
	if stA1.MCPEnabled() {
		t.Fatal("MCPEnabled should default to false (opt-in) on fresh vault")
	}
	if err := stA1.SetMobileGlass(false); err != nil {
		t.Fatal(err)
	}
	if err := stA1.SetMCPEnabled(true); err != nil {
		t.Fatalf("SetMCPEnabled(true): %v", err)
	}
	if err := stA1.SetBiometricLockEnabled(true); err != nil {
		t.Fatalf("SetBiometricLockEnabled: %v", err)
	}
	if err := stA1.SetLocale(i18n.LocaleZHCN); err != nil {
		t.Fatalf("SetLocale: %v", err)
	}
	if err := stA1.UpdatePreferences(func(p *domain.Preferences) {
		p.TerminalFontSize = 16
		p.ShowHiddenFiles = true
	}); err != nil {
		t.Fatalf("UpdatePreferences: %v", err)
	}

	prof := domain.BackupProfile{ID: uuid.New(), Name: "Shared", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
	if err := stA1.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := stA1.SetSyncPassphrase("sync-pass-123456"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}
	if _, err := stA1.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync A1: %v", err)
	}
	_ = stA1.Close()

	// Reopen Device A: local flags & active backup profile must persist.
	vaultA2, err := store.OpenVault(dirA, ksA, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault A2: %v", err)
	}
	stA2, err := NewAppState(Options{Vault: vaultA2, OpenStore: openFn})
	if err != nil {
		t.Fatalf("NewAppState A2: %v", err)
	}
	defer stA2.Close()
	if !stA2.Preferences.Peek().MobileGlassDisabled {
		t.Fatal("mobile material preference did not persist across restart")
	}
	if !stA2.MCPEnabled() {
		t.Fatal("MCPEnabled=true did not persist across restart")
	}
	if err := stA2.SetMCPEnabled(false); err != nil {
		t.Fatalf("SetMCPEnabled(false): %v", err)
	}
	if stA2.MCPEnabled() {
		t.Fatal("MCPEnabled should be false after disabling")
	}
	if !stA2.BiometricLockEnabled() {
		t.Fatal("BiometricLockEnabled=true did not persist across restart")
	}
	activeID := stA2.SyncStatus.Peek().ActiveProfileID
	if activeID == nil || *activeID != prof.ID {
		t.Fatalf("ActiveProfileID = %v, want %s", activeID, prof.ID)
	}

	// Device B syncs: receives synced Preferences (zh-CN, fontSize 16, showHidden), NOT device-local flags.
	devB := newTestAppState(t, openFn)
	if err := devB.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile B: %v", err)
	}
	if err := devB.SetSyncPassphrase("sync-pass-123456"); err != nil {
		t.Fatalf("SetSyncPassphrase B: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync B: %v", err)
	}
	gotPrefs := devB.Preferences.Peek()
	if gotPrefs.Locale != "zh-CN" || devB.Locale.Peek() != i18n.LocaleZHCN {
		t.Fatalf("synced locale not applied on Device B: prefs=%q signal=%q", gotPrefs.Locale, devB.Locale.Peek())
	}
	if gotPrefs.TerminalFontSize != 16 || !gotPrefs.ShowHiddenFiles {
		t.Fatalf("synced preferences not applied on Device B: %+v", gotPrefs)
	}
	if gotPrefs.MobileGlassDisabled {
		t.Fatal("mobile glass preference must stay local")
	}
	if devB.BiometricLockEnabled() {
		t.Fatal("device-local BiometricLock must not leak across devices via sync")
	}
	if devB.MCPEnabled() {
		t.Fatal("device-local MCPEnabled must not leak across devices via sync")
	}
}

type hookListStore struct {
	backup.ObjectStore
	once   sync.Once
	onList func()
}

func (h *hookListStore) List(ctx context.Context, prefix string) ([]backup.ObjectMeta, error) {
	if h.onList != nil {
		h.once.Do(h.onList)
	}
	return h.ObjectStore.List(ctx, prefix)
}

func TestTriggerSyncCASRetriesOnConcurrentLocalMutation(t *testing.T) {
	sharedMem := backup.NewMemStore()
	prof := domain.BackupProfile{ID: uuid.New(), Name: "CAS", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}

	// Seed a remote machine from Device B.
	devB := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{sharedMem}, nil
	})
	remoteMachine := domain.Machine{ID: uuid.New(), Name: "Remote-B", RemoteAddress: "10.0.0.2", RemotePort: "22"}
	if err := devB.SaveMachine(remoteMachine); err != nil {
		t.Fatalf("SaveMachine B: %v", err)
	}
	if err := devB.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile B: %v", err)
	}
	if err := devB.SetSyncPassphrase("cas-sync-passphrase-123"); err != nil {
		t.Fatalf("SetSyncPassphrase B: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync B: %v", err)
	}

	// Device A triggers sync while a concurrent local mutation lands mid-sync (during List).
	var devA *AppState
	localConcurrent := domain.Machine{ID: uuid.New(), Name: "Local-Concurrent", RemoteAddress: "10.0.0.9", RemotePort: "22"}
	devA = newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookListStore{
			ObjectStore: nonClosingStore{sharedMem},
			onList: func() {
				_ = devA.SaveMachine(localConcurrent)
			},
		}, nil
	})
	if err := devA.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile A: %v", err)
	}
	if err := devA.SetSyncPassphrase("cas-sync-passphrase-123"); err != nil {
		t.Fatalf("SetSyncPassphrase A: %v", err)
	}
	if _, err := devA.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync A (with CAS retry): %v", err)
	}

	if _, ok := devA.MachineByID(remoteMachine.ID); !ok {
		t.Fatal("remote machine missing after CAS retry sync")
	}
	if _, ok := devA.MachineByID(localConcurrent.ID); !ok {
		t.Fatal("concurrent local machine was clobbered during sync")
	}
}

func TestDefaultOpenStoreScrubsInlineSFTPPEMFromErrors(t *testing.T) {
	privPEM, _, err := tssh.GenerateEd25519Key("test@sftp")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	prof := domain.BackupProfile{
		ID:       uuid.New(),
		Name:     "Bad SFTP",
		Scheme:   "sftp",
		Host:     "127.0.0.1",
		Port:     1,
		Username: "ops",
	}
	sec := domain.BackupSecret{
		ProfileID:  prof.ID,
		PrivateKey: privPEM,
		Password:   "both-not-allowed",
	}
	_, openErr := DefaultOpenStore(prof, sec)
	if openErr == nil {
		t.Fatal("expected error for invalid SFTP profile with both key and password")
	}
	if strings.Contains(openErr.Error(), "BEGIN OPENSSH PRIVATE KEY") || strings.Contains(openErr.Error(), "both-not-allowed") {
		t.Fatalf("DefaultOpenStore leaked secret into error: %v", openErr)
	}
}

func startUnknownHostSSHServer(t *testing.T) (host, port string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ed25519.GenerateKey: %v", err)
	}
	signer, err := xssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("NewSignerFromKey: %v", err)
	}
	sc := &xssh.ServerConfig{NoClientAuth: true}
	sc.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				sConn, chans, reqs, err := xssh.NewServerConn(conn, sc)
				if err != nil {
					return
				}
				defer sConn.Close()
				go xssh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(xssh.Prohibited, "test only")
				}
			}(c)
		}
	}()
	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort: %v", err)
	}
	return h, p
}

func TestBackgroundMonitorNeverAutoTrustsHostKeysOrExecutesProxyCommand(t *testing.T) {
	host, port := startUnknownHostSSHServer(t)

	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := NewAppState(Options{Vault: vault})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer st.Close()

	// 1. Unknown host key machine: background poll must NEVER auto-trust or save the host key!
	mUnknown := domain.Machine{
		ID:            uuid.New(),
		Name:          "unknown-host-bg",
		RemoteAddress: host,
		RemotePort:    port,
	}
	mUnknown.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(mUnknown); err != nil {
		t.Fatalf("SaveMachine unknown: %v", err)
	}

	// 2. Machine with ProxyCommand: background poll must NEVER execute the local ProxyCommand!
	markerFile := filepath.Join(t.TempDir(), "proxy-executed.marker")
	mProxy := domain.Machine{
		ID:            uuid.New(),
		Name:          "proxy-host-bg",
		RemoteAddress: "127.0.0.1",
		RemotePort:    "22",
	}
	mProxy.SetSignsInWithoutCredentials(true)
	mProxy.SetProxyCommand("touch " + markerFile)
	if err := st.SaveMachine(mProxy); err != nil {
		t.Fatalf("SaveMachine proxy: %v", err)
	}

	st.pollAllMachinesOnce(context.Background())

	if khs := st.vault.KnownHosts(); len(khs) != 0 {
		t.Fatalf("background monitor auto-trusted unknown host key! knownHosts=%+v", khs)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("background monitor executed untrusted ProxyCommand (marker file %s exists!)", markerFile)
	}

	// Direct DialMachineBackground calls must also return ErrHostKeyUnknown and ErrBackgroundProxyCommandRefused.
	if _, err := st.DialMachineBackground(context.Background(), mUnknown.ID); !errors.Is(err, tssh.ErrHostKeyUnknown) {
		t.Fatalf("DialMachineBackground(unknown host) = %v, want ErrHostKeyUnknown", err)
	}
	if khs := st.vault.KnownHosts(); len(khs) != 0 {
		t.Fatalf("DialMachineBackground saved unknown host key: %+v", khs)
	}
	if _, err := st.DialMachineBackground(context.Background(), mProxy.ID); !errors.Is(err, ErrBackgroundProxyCommandRefused) {
		t.Fatalf("DialMachineBackground(proxy host) = %v, want ErrBackgroundProxyCommandRefused", err)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("DialMachineBackground executed ProxyCommand (marker file %s exists!)", markerFile)
	}
}

func TestMCPApprovalQueuePostCallbackReReadsLiveHeadUnderRace(t *testing.T) {
	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}

	var (
		postMu    sync.Mutex
		queuedFns []func()
	)
	st, err := NewAppState(Options{
		Vault: vault,
		PostFn: func(fn func()) {
			postMu.Lock()
			queuedFns = append(queuedFns, fn)
			postMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer st.Close()

	drainPostsReverse := func() {
		// Deliberately execute posted callbacks in reverse order to simulate
		// a stale pre-resolve Post callback running AFTER a newer resolve/cancel Post callback.
		postMu.Lock()
		fns := append([]func(){}, queuedFns...)
		queuedFns = nil
		postMu.Unlock()
		for i := len(fns) - 1; i >= 0; i-- {
			fns[i]()
		}
	}

	req1 := domain.MCPApprovalRequest{ID: uuid.New(), Client: "agent-1", Tool: "add_host"}
	req2 := domain.MCPApprovalRequest{ID: uuid.New(), Client: "agent-2", Tool: "add_host"}

	done1 := make(chan domain.MCPApprovalDecision, 1)
	go func() {
		dec, _ := st.MCPBackend().Approver.Approve(context.Background(), req1)
		done1 <- dec
	}()

	// Wait until req1 is enqueued.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p := st.CurrentPendingApproval(); p != nil && p.ID == req1.ID {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Enqueue req2 concurrently, then immediately resolve req1 BEFORE the earlier Post callbacks execute!
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() {
		_, err := st.MCPBackend().Approver.Approve(ctx2, req2)
		done2 <- err
	}()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st.pendingMu.Lock()
		n := len(st.pendingQueue)
		st.pendingMu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if err := st.ResolveMCPApproval(domain.MCPApprovalDecision{
		RequestID: req1.ID,
		Approved:  true,
		Scope:     domain.ApprovalOnce,
	}); err != nil {
		t.Fatalf("ResolveMCPApproval(req1): %v", err)
	}
	<-done1

	// Now run queued Post callbacks in reverse order (stale req1 callback runs last!).
	// Because each Post callback must re-read the live queue head under pendingMu,
	// PendingApproval MUST reflect req2 (the live head), NOT stale req1!
	drainPostsReverse()
	if got := st.PendingApproval.Peek(); got == nil || got.ID != req2.ID {
		t.Fatalf("PendingApproval = %+v, want live head req2 (%s)", got, req2.ID)
	}

	// Cancel req2 and drain posts in reverse order -> PendingApproval MUST become nil.
	cancel2()
	<-done2
	drainPostsReverse()
	if got := st.PendingApproval.Peek(); got != nil {
		t.Fatalf("PendingApproval = %+v, want nil after queue empty", got)
	}
}

func TestTriggerSyncErrorScrubsSecretsWithoutWrappingRawError(t *testing.T) {
	privPEM, _, err := tssh.GenerateEd25519Key("sync-leak-test@tamigo")
	if err != nil {
		t.Fatalf("GenerateEd25519Key: %v", err)
	}
	const rawSecretKey = "SUPER_RAW_S3_SECRET_KEY_LEAK_TEST"
	const rawPassword = "SUPER_RAW_PASSWORD_LEAK_TEST"

	mem := backup.NewMemStore()
	mem.FaultHook = func(_ context.Context, op, _ string) error {
		if op == "read" || op == "list" || op == "write" {
			return errors.New("backend auth failed with key=" + rawSecretKey + " pass=" + rawPassword + " pem=" + privPEM)
		}
		return nil
	}

	st := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{mem}, nil
	})

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "Leak Check S3",
		Scheme:      "s3",
		Bucket:      "b",
		Endpoint:    "https://s3.example.com",
		Region:      "auto",
		AccessKeyID: "AKIA_LEAK",
	}
	sec := domain.BackupSecret{
		ProfileID:       prof.ID,
		SecretAccessKey: rawSecretKey,
		Password:        rawPassword,
		PrivateKey:      privPEM,
	}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := st.SetSyncPassphrase("sync-pass-scrub-12345"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	_, syncErr := st.TriggerSync(context.Background())
	if syncErr == nil {
		t.Fatal("expected TriggerSync to fail under FaultHook")
	}
	for _, needle := range []string{rawSecretKey, rawPassword, "BEGIN OPENSSH PRIVATE KEY", privPEM} {
		if strings.Contains(syncErr.Error(), needle) {
			t.Fatalf("TriggerSync returned error leaked secret %q: %s", needle, syncErr.Error())
		}
		if strings.Contains(st.SyncStatus.Peek().Message, needle) {
			t.Fatalf("SyncStatus.Message leaked secret %q: %s", needle, st.SyncStatus.Peek().Message)
		}
		if unwrapped := errors.Unwrap(syncErr); unwrapped != nil && strings.Contains(unwrapped.Error(), needle) {
			t.Fatalf("TriggerSync unwrapped error leaked secret %q: %s", needle, unwrapped.Error())
		}
	}
}

func TestImportLegacyV2SerializedWithSyncAndAppliesPreferencesAtomically(t *testing.T) {
	sharedMem := backup.NewMemStore()
	st := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{sharedMem}, nil
	})

	prof := domain.BackupProfile{ID: uuid.New(), Name: "S3", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := st.SetSyncPassphrase("sync-pass-v2-concurrent"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	legacyID := uuid.New()
	nowApple := time.Now().UTC().Sub(time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)).Seconds()
	prefFontSize := 17
	prefItem := domain.NewPreferenceItem(domain.PrefKeyTerminalFontSize, domain.PreferenceValue{
		Kind: domain.PrefKindInt,
		Int:  &prefFontSize,
	})
	rawDoc, err := json.Marshal(map[string]any{
		"machines": map[string]any{
			legacyID.String(): map[string]any{
				"modified": nowApple,
				"value": map[string]any{
					"id":            legacyID.String(),
					"remoteAddress": "192.0.2.88",
					"remotePort":    "22",
					"name":          "legacy-cas-box",
					"group":         "Migrated",
				},
			},
		},
		"preferences": map[string]any{
			prefItem.ID.String(): map[string]any{
				"modified": nowApple,
				"value":    prefItem,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal legacy doc: %v", err)
	}
	rawV2, err := crypto.SealV2RawJSONForTest("legacy-cas-pass-123", []byte("0123456789abcdef"), 100_000, rawDoc)
	if err != nil {
		t.Fatalf("SealV2RawJSONForTest: %v", err)
	}

	// Run TriggerSync and ImportLegacyV2 concurrently under -race: both must succeed cleanly.
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := st.TriggerSync(context.Background())
		errCh <- err
	}()
	go func() {
		defer wg.Done()
		_, err := st.ImportLegacyV2(context.Background(), "legacy-cas-pass-123", rawV2)
		errCh <- err
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent TriggerSync / ImportLegacyV2 failed: %v", err)
		}
	}

	if _, ok := st.MachineByID(legacyID); !ok {
		t.Fatal("legacy machine missing after concurrent ImportLegacyV2")
	}
	if got := st.Preferences.Peek().TerminalFontSize; got != 17 {
		t.Fatalf("TerminalFontSize = %d, want 17 from legacy v2 import", got)
	}
}

type hookObjectStore struct {
	backup.ObjectStore
	onList    func(prefix string)
	onListErr func(prefix string) error
	onWrite   func(path string)
}

func (h *hookObjectStore) List(ctx context.Context, prefix string) ([]backup.ObjectMeta, error) {
	if h.onList != nil {
		h.onList(prefix)
	}
	if h.onListErr != nil {
		if err := h.onListErr(prefix); err != nil {
			return nil, err
		}
	}
	return h.ObjectStore.List(ctx, prefix)
}

func (h *hookObjectStore) Write(ctx context.Context, objectPath string, data []byte) error {
	err := h.ObjectStore.Write(ctx, objectPath, data)
	if err == nil && h.onWrite != nil {
		h.onWrite(objectPath)
	}
	return err
}

func (h *hookObjectStore) Close() error { return nil }

func TestC2TriggerSyncConcurrentEditSameNewMachineUUIDNeverClobbered(t *testing.T) {
	for _, tc := range []struct {
		name        string
		editOnFetch bool
		editedName  string
	}{
		{name: "edit_during_fetch_aborted_by_BeforePublish", editOnFetch: true, editedName: "prod-v2-during-fetch"},
		{name: "edit_during_publish_preserved_by_PriorPublishedState", editOnFetch: false, editedName: "prod-v2-during-publish"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sharedMem := backup.NewMemStore()
			var (
				st          *AppState
				machineID   = uuid.New()
				editOnce    sync.Once
				writeCounts int
				mu          sync.Mutex
			)

			openHooked := func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
				return &hookObjectStore{
					ObjectStore: nonClosingStore{sharedMem},
					onList: func(prefix string) {
						if !tc.editOnFetch || !strings.HasSuffix(prefix, "heads/") {
							return
						}
						editOnce.Do(func() {
							m, ok := st.MachineByID(machineID)
							if !ok {
								return
							}
							m.Name = tc.editedName
							_ = st.SaveMachine(m)
						})
					},
					onWrite: func(objectPath string) {
						if strings.Contains(objectPath, "heads/") {
							mu.Lock()
							writeCounts++
							mu.Unlock()
							if !tc.editOnFetch {
								editOnce.Do(func() {
									m, ok := st.MachineByID(machineID)
									if !ok {
										return
									}
									m.Name = tc.editedName
									_ = st.SaveMachine(m)
								})
							}
						}
					},
				}, nil
			}

			st = newTestAppState(t, openHooked)
			prof := domain.BackupProfile{ID: uuid.New(), Name: "S3", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
			sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
			if err := st.SaveBackupProfile(prof, sec); err != nil {
				t.Fatalf("SaveBackupProfile: %v", err)
			}
			const pass = "sync-c2-live-passphrase-123"
			if err := st.SetSyncPassphrase(pass); err != nil {
				t.Fatalf("SetSyncPassphrase: %v", err)
			}

			// Brand-new machine UUID with NO prior SyncStamp in VaultStore.
			if err := st.SaveMachine(domain.Machine{
				ID:            machineID,
				Name:          "prod-v1-initial",
				RemoteAddress: "10.0.0.99",
				RemotePort:    "22",
			}); err != nil {
				t.Fatalf("SaveMachine: %v", err)
			}

			if _, err := st.TriggerSync(context.Background()); err != nil {
				t.Fatalf("TriggerSync: %v", err)
			}

			gotLocal, ok := st.MachineByID(machineID)
			if !ok {
				t.Fatal("machine missing locally after TriggerSync")
			}
			if gotLocal.Name != tc.editedName {
				t.Fatalf("local machine Name = %q, want %q (concurrent edit was clobbered!)", gotLocal.Name, tc.editedName)
			}

			if tc.editOnFetch {
				mu.Lock()
				wc := writeCounts
				mu.Unlock()
				if wc != 1 {
					t.Fatalf("expected BeforePublish to prevent stale head publish (want 1 head write, got %d)", wc)
				}
			}

			// Verify a second device syncing from the same remote store also converges to the edited name.
			devB := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
				return nonClosingStore{sharedMem}, nil
			})
			if err := devB.SaveBackupProfile(prof, sec); err != nil {
				t.Fatalf("devB SaveBackupProfile: %v", err)
			}
			if err := devB.SetSyncPassphrase(pass); err != nil {
				t.Fatalf("devB SetSyncPassphrase: %v", err)
			}
			if _, err := devB.TriggerSync(context.Background()); err != nil {
				t.Fatalf("devB TriggerSync: %v", err)
			}
			gotRemote, ok := devB.MachineByID(machineID)
			if !ok {
				t.Fatal("machine missing on devB after sync")
			}
			if gotRemote.Name != tc.editedName {
				t.Fatalf("remote machine Name on devB = %q, want %q", gotRemote.Name, tc.editedName)
			}
		})
	}
}

func TestH1H2RecordMachineConnectionAtomicAndDoesNotBumpSyncGeneration(t *testing.T) {
	sharedMem := backup.NewMemStore()
	var (
		st          *AppState
		machineID   = uuid.New()
		listCalls   int
		recordOnce  sync.Once
		telemetryTS = time.Now().UTC().Truncate(time.Second)
	)

	st = newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookObjectStore{
			ObjectStore: nonClosingStore{sharedMem},
			onList: func(prefix string) {
				if strings.HasSuffix(prefix, "heads/") {
					listCalls++
					recordOnce.Do(func() {
						if err := st.recordMachineConnectionInVault(machineID, telemetryTS, "SSH-2.0-OpenSSH_9.9"); err != nil {
							t.Errorf("recordMachineConnectionInVault during sync: %v", err)
						}
					})
				}
			},
		}, nil
	})

	prof := domain.BackupProfile{ID: uuid.New(), Name: "S3", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := st.SetSyncPassphrase("sync-h1h2-passphrase-123"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}
	if err := st.SaveMachine(domain.Machine{
		ID:            machineID,
		Name:          "edge-telemetry",
		RemoteAddress: "10.20.30.40",
		RemotePort:    "22",
	}); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}

	syncGenBefore := st.vault.SyncGeneration()
	if _, err := st.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync: %v", err)
	}
	if listCalls != 2 {
		// 1 for loadVerifiedHeads + 1 for RunGC (ZERO CAS retries!)
		t.Fatalf("expected 2 heads/ list calls (1 sync + 1 GC, zero retries), got %d", listCalls)
	}
	if got, ok := st.MachineByID(machineID); !ok || !got.LastConnection.Equal(telemetryTS) || got.LastBanner != "SSH-2.0-OpenSSH_9.9" {
		t.Fatalf("telemetry lost during sync: ok=%v lastConn=%v banner=%q", ok, got.LastConnection, got.LastBanner)
	}

	syncGenAfterSync := st.vault.SyncGeneration()
	if syncGenAfterSync <= syncGenBefore {
		t.Fatalf("expected SyncGeneration to advance on sync commit: before=%d after=%d", syncGenBefore, syncGenAfterSync)
	}
	if err := st.recordMachineConnectionInVault(machineID, telemetryTS.Add(time.Minute), "SSH-2.0-OpenSSH_10.0"); err != nil {
		t.Fatalf("recordMachineConnectionInVault: %v", err)
	}
	if st.vault.SyncGeneration() != syncGenAfterSync {
		t.Fatalf("RecordMachineConnection bumped SyncGeneration from %d to %d", syncGenAfterSync, st.vault.SyncGeneration())
	}

	// Deleting the machine and recording telemetry afterward must NEVER resurrect it.
	if err := st.DeleteMachine(machineID); err != nil {
		t.Fatalf("DeleteMachine: %v", err)
	}
	if err := st.recordMachineConnectionInVault(machineID, telemetryTS.Add(2*time.Minute), "SSH-2.0-Ghost"); err != nil {
		t.Fatalf("recordMachineConnectionInVault on deleted machine returned error: %v", err)
	}
	if _, ok := st.MachineByID(machineID); ok {
		t.Fatal("deleted machine was resurrected by RecordMachineConnection")
	}
}

func TestH4BackupProfileAndSecretVersionBoundAtomically(t *testing.T) {
	st := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{backup.NewMemStore()}, nil
	})
	if err := st.SetSyncPassphrase("sync-h4-passphrase-123"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "Primary R2",
		Scheme:      "s3",
		Bucket:      "bucket-a",
		Endpoint:    "https://r2-a.example.com",
		Region:      "auto",
		AccessKeyID: "ak-a",
	}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk-a"}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile v1: %v", err)
	}

	gotProf, gotSec, ok, err := st.activeBackupProfileWithSecret()
	if err != nil || !ok {
		t.Fatalf("activeBackupProfileWithSecret v1: ok=%v err=%v", ok, err)
	}
	if gotProf.CredentialVersion == 0 || gotProf.CredentialVersion != gotSec.CredentialVersion {
		t.Fatalf("expected matching non-zero CredentialVersion, got prof=%d sec=%d", gotProf.CredentialVersion, gotSec.CredentialVersion)
	}
	v1 := gotProf.CredentialVersion

	// Update endpoint + secret atomically: CredentialVersion must advance identically.
	prof.Endpoint = "https://r2-b.example.com"
	sec.SecretAccessKey = "sk-b"
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile v2: %v", err)
	}
	gotProf2, gotSec2, err := st.BackupProfileWithSecret(prof.ID)
	if err != nil {
		t.Fatalf("BackupProfileWithSecret v2: %v", err)
	}
	if gotProf2.CredentialVersion != v1+1 || gotSec2.CredentialVersion != v1+1 {
		t.Fatalf("expected CredentialVersion=%d on both, got prof=%d sec=%d", v1+1, gotProf2.CredentialVersion, gotSec2.CredentialVersion)
	}

	// Simulate mismatched stored version: TriggerSync must fail fast instead of pairing mismatched credentials.
	mismatchSec := gotSec2
	mismatchSec.CredentialVersion = v1
	if err := st.vault.SetBackupSecret(mismatchSec); err != nil {
		t.Fatalf("SetBackupSecret mismatch: %v", err)
	}
	if _, err := st.TriggerSync(context.Background()); err == nil {
		t.Fatal("expected TriggerSync to fail on BackupProfile/BackupSecret CredentialVersion mismatch")
	}
}

func TestC2ExhaustedCASBudgetPreservesConcurrentEditAndDeleteOnNextSync(t *testing.T) {
	sharedMem := backup.NewMemStore()
	var (
		st            *AppState
		editMachineID = uuid.New()
		delMachineID  = uuid.New()
		headWrites    atomic.Int32
		mutateOnWrite atomic.Bool
	)
	mutateOnWrite.Store(true)

	openHooked := func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookObjectStore{
			ObjectStore: nonClosingStore{sharedMem},
			onWrite: func(objectPath string) {
				if !mutateOnWrite.Load() || !strings.Contains(objectPath, "heads/") {
					return
				}
				n := headWrites.Add(1)
				// Mutate local vault after EVERY publish during the 3-attempt CAS budget
				// so all 3 attempts publish a snapshot and fail ApplySyncBatchCAS!
				if m, ok := st.MachineByID(editMachineID); ok {
					m.Name = fmt.Sprintf("prod-edited-attempt-%d", n)
					_ = st.SaveMachine(m)
				}
				if n == 3 {
					// On the 3rd (final) attempt, user also deletes delMachineID concurrently.
					_ = st.DeleteMachine(delMachineID)
				}
			},
		}, nil
	}

	st = newTestAppState(t, openHooked)
	prof := domain.BackupProfile{ID: uuid.New(), Name: "S3", Scheme: "s3", Bucket: "b", Endpoint: "https://s3.example.com", Region: "auto", AccessKeyID: "ak"}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	const pass = "sync-c2-exhausted-cas-pass-123"
	if err := st.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	// Brand-new machines with NO prior SyncStamp in VaultStore.
	if err := st.SaveMachine(domain.Machine{
		ID: editMachineID, Name: "prod-v1", RemoteAddress: "10.0.0.10", RemotePort: "22",
	}); err != nil {
		t.Fatalf("SaveMachine edit: %v", err)
	}
	if err := st.SaveMachine(domain.Machine{
		ID: delMachineID, Name: "ephemeral-to-delete", RemoteAddress: "10.0.0.11", RemotePort: "22",
	}); err != nil {
		t.Fatalf("SaveMachine delete: %v", err)
	}

	// 1st TriggerSync publishes 3 times and exhausts the 3-attempt CAS budget.
	if _, err := st.TriggerSync(context.Background()); err == nil {
		t.Fatal("expected 1st TriggerSync to fail after exhausting 3-attempt CAS budget")
	}
	if got := headWrites.Load(); got != 3 {
		t.Fatalf("expected 3 head publishes during exhausted CAS budget, got %d", got)
	}

	// Stop mutating and run a 2nd TriggerSync.
	// Pending published stamps MUST ensure the user's edit ("prod-edited-attempt-3")
	// and concurrent deletion (delMachineID) are preserved rather than clobbered/resurrected!
	mutateOnWrite.Store(false)
	if _, err := st.TriggerSync(context.Background()); err != nil {
		t.Fatalf("2nd TriggerSync failed: %v", err)
	}

	gotEdit, ok := st.MachineByID(editMachineID)
	if !ok {
		t.Fatal("edited machine missing locally after 2nd TriggerSync")
	}
	if gotEdit.Name != "prod-edited-attempt-3" {
		t.Fatalf("local edited machine Name = %q, want %q (clobbered by stale published snapshot!)", gotEdit.Name, "prod-edited-attempt-3")
	}
	if _, stillExists := st.MachineByID(delMachineID); stillExists {
		t.Fatal("concurrently deleted machine was resurrected by stale published snapshot on 2nd TriggerSync!")
	}

	// Verify a second device converges to the exact same final state.
	devB := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{sharedMem}, nil
	})
	if err := devB.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("devB SaveBackupProfile: %v", err)
	}
	if err := devB.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("devB SetSyncPassphrase: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err != nil {
		t.Fatalf("devB TriggerSync: %v", err)
	}
	gotRemote, ok := devB.MachineByID(editMachineID)
	if !ok || gotRemote.Name != "prod-edited-attempt-3" {
		t.Fatalf("devB edited machine = (%+v, %v), want Name=%q", gotRemote, ok, "prod-edited-attempt-3")
	}
	if _, resurrected := devB.MachineByID(delMachineID); resurrected {
		t.Fatal("devB resurrected concurrently deleted machine!")
	}
}

func TestC2ExhaustedCASBudgetPersistsPendingStampsAcrossRestart(t *testing.T) {
	sharedMem := backup.NewMemStore()
	dataDir := t.TempDir()
	ks := store.NewMemoryKeyStore()

	var (
		st1           *AppState
		editMachineID = uuid.New()
		delMachineID  = uuid.New()
		headWrites    atomic.Int32
	)

	openHooked1 := func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookObjectStore{
			ObjectStore: nonClosingStore{sharedMem},
			onWrite: func(objectPath string) {
				if !strings.Contains(objectPath, "heads/") {
					return
				}
				n := headWrites.Add(1)
				if m, ok := st1.MachineByID(editMachineID); ok {
					m.Name = fmt.Sprintf("restart-edited-attempt-%d", n)
					_ = st1.SaveMachine(m)
				}
				if n == 3 {
					_ = st1.DeleteMachine(delMachineID)
				}
			},
		}, nil
	}

	v1, err := store.OpenVault(dataDir, ks, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault #1: %v", err)
	}
	st1, err = NewAppState(Options{
		Vault:           v1,
		OpenStore:       openHooked1,
		Debounce:        25 * time.Millisecond,
		ApprovalTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewAppState #1: %v", err)
	}

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "S3-Restart",
		Scheme:      "s3",
		Bucket:      "b-restart",
		Endpoint:    "https://s3.example.com",
		Region:      "auto",
		AccessKeyID: "ak",
	}
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: "sk"}
	if err := st1.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	const pass = "sync-c2-restart-passphrase-123"
	if err := st1.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	// Brand-new machines with NO prior SyncStamp in VaultStore.
	if err := st1.SaveMachine(domain.Machine{
		ID: editMachineID, Name: "restart-v1", RemoteAddress: "10.0.1.10", RemotePort: "22",
	}); err != nil {
		t.Fatalf("SaveMachine edit: %v", err)
	}
	if err := st1.SaveMachine(domain.Machine{
		ID: delMachineID, Name: "restart-to-delete", RemoteAddress: "10.0.1.11", RemotePort: "22",
	}); err != nil {
		t.Fatalf("SaveMachine delete: %v", err)
	}

	// 1st TriggerSync exhausts the 3-attempt CAS budget on AppState #1.
	if _, err := st1.TriggerSync(context.Background()); err == nil {
		t.Fatal("expected 1st TriggerSync to fail after exhausting 3-attempt CAS budget")
	}
	if got := headWrites.Load(); got != 3 {
		t.Fatalf("expected 3 head publishes during exhausted CAS budget, got %d", got)
	}

	// Simulate full process restart: close AppState #1 (and VaultStore #1) completely,
	// then reopen VaultStore #2 and AppState #2 from the same encrypted vault.enc!
	if err := st1.Close(); err != nil {
		t.Fatalf("st1.Close: %v", err)
	}

	v2, err := store.OpenVault(dataDir, ks, store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault #2: %v", err)
	}
	scopeKey := pendingPublishedScopeKey(prof)
	if pending, ok := v2.PendingPublishedSyncState(scopeKey); !ok || len(pending.Machines) == 0 {
		t.Fatalf("expected persisted PendingPublishedSyncState on reopened VaultStore, got ok=%v pending=%+v", ok, pending)
	}
	syncGenBeforePendingWrite := v2.SyncGeneration()
	if err := v2.SetPendingPublishedSyncState(scopeKey, func() domain.SyncState {
		p, _ := v2.PendingPublishedSyncState(scopeKey)
		return p
	}()); err != nil {
		t.Fatalf("SetPendingPublishedSyncState: %v", err)
	}
	if v2.SyncGeneration() != syncGenBeforePendingWrite {
		t.Fatalf("SetPendingPublishedSyncState bumped SyncGeneration from %d to %d", syncGenBeforePendingWrite, v2.SyncGeneration())
	}

	st2, err := NewAppState(Options{
		Vault: v2,
		OpenStore: func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
			return nonClosingStore{sharedMem}, nil
		},
		Debounce:        25 * time.Millisecond,
		ApprovalTimeout: 2 * time.Second,
	})
	if err != nil {
		_ = v2.Close()
		t.Fatalf("NewAppState #2: %v", err)
	}
	defer func() { _ = st2.Close() }()

	// Run TriggerSync on the restarted AppState #2.
	if _, err := st2.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync on restarted AppState #2 failed: %v", err)
	}
	if _, stillPending := v2.PendingPublishedSyncState(scopeKey); stillPending {
		t.Fatal("expected PendingPublishedSyncState to be atomically cleared inside ApplySyncBatchCAS after sync commit")
	}

	// Verify concurrent edit AND concurrent deletion STILL survive across restart!
	gotEdit, ok := st2.MachineByID(editMachineID)
	if !ok {
		t.Fatal("edited machine missing locally after restart TriggerSync")
	}
	if gotEdit.Name != "restart-edited-attempt-3" {
		t.Fatalf("local edited machine Name after restart = %q, want %q (clobbered by stale published snapshot!)", gotEdit.Name, "restart-edited-attempt-3")
	}
	if _, stillExists := st2.MachineByID(delMachineID); stillExists {
		t.Fatal("concurrently deleted machine was resurrected after restart TriggerSync!")
	}

	// Verify a second device syncing from the same remote store converges to the exact same state.
	devB := newTestAppState(t, func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return nonClosingStore{sharedMem}, nil
	})
	if err := devB.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("devB SaveBackupProfile: %v", err)
	}
	if err := devB.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("devB SetSyncPassphrase: %v", err)
	}
	if _, err := devB.TriggerSync(context.Background()); err != nil {
		t.Fatalf("devB TriggerSync: %v", err)
	}
	gotRemote, ok := devB.MachineByID(editMachineID)
	if !ok || gotRemote.Name != "restart-edited-attempt-3" {
		t.Fatalf("devB edited machine = (%+v, %v), want Name=%q", gotRemote, ok, "restart-edited-attempt-3")
	}
	if _, resurrected := devB.MachineByID(delMachineID); resurrected {
		t.Fatal("devB resurrected concurrently deleted machine after restart!")
	}
}

func TestC4MCPPrepareMetricsUsesRestrictedBackgroundDialer(t *testing.T) {
	host, port := startUnknownHostSSHServer(t)

	vault, err := store.OpenVault(t.TempDir(), store.NewMemoryKeyStore(), store.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	st, err := NewAppState(Options{Vault: vault})
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer st.Close()

	mUnknown := domain.Machine{
		ID:            uuid.New(),
		Name:          "mcp-unknown-host",
		RemoteAddress: host,
		RemotePort:    port,
	}
	mUnknown.SetSignsInWithoutCredentials(true)
	if err := st.SaveMachine(mUnknown); err != nil {
		t.Fatalf("SaveMachine unknown: %v", err)
	}

	markerFile := filepath.Join(t.TempDir(), "mcp-proxy-executed.marker")
	mProxy := domain.Machine{
		ID:            uuid.New(),
		Name:          "mcp-proxy-host",
		RemoteAddress: "127.0.0.1",
		RemotePort:    "22",
	}
	mProxy.SetSignsInWithoutCredentials(true)
	mProxy.SetProxyCommand("touch " + markerFile)
	if err := st.SaveMachine(mProxy); err != nil {
		t.Fatalf("SaveMachine proxy: %v", err)
	}

	adapter := &mcpAdapter{state: st}
	if err := adapter.PrepareMetrics(context.Background(), []uuid.UUID{mUnknown.ID, mProxy.ID}); err != nil {
		t.Fatalf("PrepareMetrics: %v", err)
	}

	if khs := st.vault.KnownHosts(); len(khs) != 0 {
		t.Fatalf("MCP PrepareMetrics auto-trusted unknown host key! knownHosts=%+v", khs)
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("MCP PrepareMetrics executed untrusted ProxyCommand (marker file %s exists!)", markerFile)
	}
}

func TestH5TriggerSyncScrubsSecretBearingGCErr(t *testing.T) {
	sharedMem := backup.NewMemStore()
	const (
		secretKey  = "SUPER-SECRET-AWS-KEY-XYZ-999"
		passphrase = "sync-h5-secret-passphrase-777"
	)

	var headWritten atomic.Bool
	openHooked := func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookObjectStore{
			ObjectStore: nonClosingStore{sharedMem},
			onWrite: func(objectPath string) {
				if strings.Contains(objectPath, "heads/") {
					headWritten.Store(true)
				}
			},
			onListErr: func(prefix string) error {
				if headWritten.Load() && strings.Contains(prefix, "snapshots/") {
					return fmt.Errorf("s3 list failed auth=%s pass=%s", secretKey, passphrase)
				}
				return nil
			},
		}, nil
	}

	st := newTestAppState(t, openHooked)
	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "S3-H5",
		Scheme:      "s3",
		Bucket:      "b",
		Endpoint:    "https://s3.example.com",
		Region:      "auto",
		AccessKeyID: "ak",
	}
	sec := domain.BackupSecret{
		ProfileID:       prof.ID,
		SecretAccessKey: secretKey,
	}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := st.SetSyncPassphrase(passphrase); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	res, err := st.TriggerSync(context.Background())
	if err != nil {
		t.Fatalf("TriggerSync unexpected error (GC failure should be non-fatal): %v", err)
	}
	if res.GCErr == nil {
		t.Fatal("expected non-nil res.GCErr from injected GC list failure")
	}
	msg := res.GCErr.Error()
	if strings.Contains(msg, secretKey) {
		t.Fatalf("res.GCErr leaked BackupSecret: %q", msg)
	}
	if strings.Contains(msg, passphrase) {
		t.Fatalf("res.GCErr leaked sync passphrase: %q", msg)
	}
	if !strings.Contains(msg, "[REDACTED]") {
		t.Fatalf("expected res.GCErr to contain [REDACTED], got %q", msg)
	}
}

func TestC2aTriggerSyncFlushFailureReturnsScrubbedErrorAndRearmsRetry(t *testing.T) {
	parent := t.TempDir()
	dataDir := filepath.Join(parent, "vault-data")
	movedDir := filepath.Join(parent, "vault-data-away")
	ks := store.NewMemoryKeyStore()

	v, err := store.OpenVault(dataDir, ks, store.WithDebounce(40*time.Millisecond))
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}

	sharedMem := backup.NewMemStore()
	var (
		st          *AppState
		machineID   = uuid.New()
		headWrites  atomic.Int32
		faultInject sync.Once
		movedAway   atomic.Bool
	)
	defer func() {
		if movedAway.CompareAndSwap(true, false) {
			_ = os.Rename(movedDir, dataDir)
		}
	}()

	openHooked := func(domain.BackupProfile, domain.BackupSecret) (backup.ObjectStore, error) {
		return &hookObjectStore{
			ObjectStore: nonClosingStore{sharedMem},
			onWrite: func(objectPath string) {
				if !strings.Contains(objectPath, "heads/") {
					return
				}
				headWrites.Add(1)
				faultInject.Do(func() {
					// 1. Trigger a concurrent local edit so ApplySyncBatchCAS fails with generation mismatch.
					if m, ok := st.MachineByID(machineID); ok {
						m.Name = "concurrent-edit-during-flush-fault"
						_ = st.SaveMachine(m)
					}
					// 2. Move dataDir away so the immediate s.vault.Flush() after SetPendingPublishedSyncState fails!
					if err := os.Rename(dataDir, movedDir); err == nil {
						movedAway.Store(true)
					}
				})
			},
		}, nil
	}

	st, err = NewAppState(Options{
		Vault:           v,
		OpenStore:       openHooked,
		Debounce:        25 * time.Millisecond,
		ApprovalTimeout: 2 * time.Second,
	})
	if err != nil {
		_ = v.Close()
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = st.Close() }()

	prof := domain.BackupProfile{
		ID:          uuid.New(),
		Name:        "S3-C2a",
		Scheme:      "s3",
		Bucket:      "b-c2a",
		Endpoint:    "https://s3.example.com",
		Region:      "auto",
		AccessKeyID: "ak",
	}
	const secretKey = "C2A-SECRET-KEY-SHOULD-BE-SCRUBBED"
	const pass = "sync-c2a-flush-fault-passphrase-123"
	sec := domain.BackupSecret{ProfileID: prof.ID, SecretAccessKey: secretKey}
	if err := st.SaveBackupProfile(prof, sec); err != nil {
		t.Fatalf("SaveBackupProfile: %v", err)
	}
	if err := st.SetSyncPassphrase(pass); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}
	if err := st.SaveMachine(domain.Machine{
		ID: machineID, Name: "c2a-initial", RemoteAddress: "10.0.2.10", RemotePort: "22",
	}); err != nil {
		t.Fatalf("SaveMachine: %v", err)
	}
	if err := v.Flush(); err != nil {
		t.Fatalf("initial Flush: %v", err)
	}

	// TriggerSync must FAIL immediately on attempt 1 when s.vault.Flush() fails after CAS mismatch
	// instead of discarding the Flush error and retrying!
	_, syncErr := st.TriggerSync(context.Background())
	if syncErr == nil {
		t.Fatal("expected TriggerSync to return an error when s.vault.Flush() fails after SetPendingPublishedSyncState")
	}
	if got := headWrites.Load(); got != 1 {
		t.Fatalf("expected TriggerSync to stop after 1st failed Flush (want 1 head write, got %d)", got)
	}
	if !strings.Contains(syncErr.Error(), "write vault") {
		t.Fatalf("expected TriggerSync error to wrap vault write/flush failure, got %q", syncErr.Error())
	}
	if strings.Contains(syncErr.Error(), secretKey) || strings.Contains(syncErr.Error(), pass) {
		t.Fatalf("TriggerSync flush error leaked secret/passphrase: %q", syncErr.Error())
	}
	if st.SyncStatus.Peek().Status != domain.BackupStatusFailed {
		t.Fatalf("SyncStatus = %s, want BackupStatusFailed", st.SyncStatus.Peek().Status)
	}
	if v.LastAsyncFlushError() == nil {
		t.Fatal("expected VaultStore.LastAsyncFlushError() to be set after failed Flush()")
	}

	// Restore dataDir WITHOUT issuing any further mutation.
	// The re-armed VaultStore backoff retry timer MUST flush pending published stamps to vault.enc!
	if movedAway.CompareAndSwap(true, false) {
		if err := os.Rename(movedDir, dataDir); err != nil {
			t.Fatalf("restore dataDir: %v", err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if v.LastAsyncFlushError() == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err := v.LastAsyncFlushError(); err != nil {
		t.Fatalf("VaultStore retry timer did not flush pending published state after dataDir restored: lastErr=%v", err)
	}

	// Reopen a fresh VaultStore directly from disk without closing v first to prove disk already has the pending stamps.
	vReopen, err := store.OpenVault(dataDir, ks)
	if err != nil {
		t.Fatalf("reopen VaultStore: %v", err)
	}
	defer vReopen.Close()
	scopeKey := pendingPublishedScopeKey(prof)
	if pending, ok := vReopen.PendingPublishedSyncState(scopeKey); !ok || len(pending.Machines) == 0 {
		t.Fatalf("expected pending published stamps persisted on disk by re-armed retry timer, got ok=%v pending=%+v", ok, pending)
	}
}

func TestC2bPendingPublishedScopeIsolatesSFTPUsernameAndOptions(t *testing.T) {
	profID := uuid.New()
	aliceProf := domain.BackupProfile{
		ID:       profID,
		Name:     "Team SFTP",
		Scheme:   "sftp",
		Host:     "sftp.example.com",
		Port:     22,
		Root:     "tamio-sync",
		Username: "alice",
		Options:  map[string]string{"known_hosts_strategy": "accept", "extra_ns": "ns-a"},
	}
	bobProf := aliceProf
	bobProf.Username = "bob"

	keyAlice := pendingPublishedScopeKey(aliceProf)
	keyBob := pendingPublishedScopeKey(bobProf)
	if keyAlice == keyBob {
		t.Fatalf("expected distinct scope keys when SFTP Username changes on same profile ID: both=%q", keyAlice)
	}
	if !strings.HasPrefix(keyAlice, profID.String()+"|") || !strings.HasPrefix(keyBob, profID.String()+"|") {
		t.Fatalf("scope keys must keep profile ID prefix for DeleteBackupProfile cleanup: alice=%q bob=%q", keyAlice, keyBob)
	}

	// Changing Region or non-secret Options must also produce distinct scope keys;
	// non-target metadata (Name/AutoSync/RetentionCount) must keep the same scope key.
	diffOpt := aliceProf
	diffOpt.Options = map[string]string{"known_hosts_strategy": "accept", "extra_ns": "ns-b"}
	if pendingPublishedScopeKey(diffOpt) == keyAlice {
		t.Fatal("expected distinct scope key when non-secret Options change")
	}
	diffRegion := aliceProf
	diffRegion.Region = "eu-central-1"
	if pendingPublishedScopeKey(diffRegion) == keyAlice {
		t.Fatal("expected distinct scope key when Region changes")
	}
	metaOnly := aliceProf
	metaOnly.Name = "Renamed SFTP"
	metaOnly.AutoSync = true
	metaOnly.RetentionCount = 25
	metaOnly.Options = map[string]string{"extra_ns": "ns-a", "known_hosts_strategy": "accept"}
	if got := pendingPublishedScopeKey(metaOnly); got != keyAlice {
		t.Fatalf("metadata-only/option-order change altered scope key:\ngot:  %q\nwant: %q", got, keyAlice)
	}

	// End-to-end isolation: switching SFTP Username on the same profile ID MUST NOT reuse
	// or clear Alice's pending published stamps when syncing Bob's repository.
	memAlice := backup.NewMemStore()
	memBob := backup.NewMemStore()
	st := newTestAppState(t, func(p domain.BackupProfile, _ domain.BackupSecret) (backup.ObjectStore, error) {
		if p.Username == "alice" {
			return nonClosingStore{memAlice}, nil
		}
		return nonClosingStore{memBob}, nil
	})

	aliceSec := domain.BackupSecret{ProfileID: profID, Password: "alice-password"}
	if err := st.SaveBackupProfile(aliceProf, aliceSec); err != nil {
		t.Fatalf("SaveBackupProfile(alice): %v", err)
	}
	if err := st.SetSyncPassphrase("sync-c2b-sftp-scope-pass-123"); err != nil {
		t.Fatalf("SetSyncPassphrase: %v", err)
	}

	// Seed pending published stamps scoped to Alice's SFTP account.
	aliceStampDigest := "alice-published-digest"
	alicePending := domain.NewSyncState()
	alicePending.Machines[uuid.NewString()] = domain.SyncStamp{
		Digest:   &aliceStampDigest,
		Modified: time.Now().UTC(),
	}
	if err := st.vault.SetPendingPublishedSyncState(keyAlice, alicePending); err != nil {
		t.Fatalf("SetPendingPublishedSyncState(alice): %v", err)
	}

	// Switch the SAME profile ID to Bob's SFTP username.
	bobSec := domain.BackupSecret{ProfileID: profID, Password: "bob-password"}
	if err := st.SaveBackupProfile(bobProf, bobSec); err != nil {
		t.Fatalf("SaveBackupProfile(bob): %v", err)
	}

	// Bob MUST NOT see Alice's pending published stamps!
	if gotBobPending := st.pendingPublishedState(keyBob); gotBobPending != nil {
		t.Fatalf("switching SFTP Username to bob leaked alice's pending stamps: %+v", gotBobPending)
	}
	// Syncing Bob must succeed against Bob's repository and leave Alice's pending scope isolated.
	if _, err := st.TriggerSync(context.Background()); err != nil {
		t.Fatalf("TriggerSync(bob): %v", err)
	}
	if _, stillAlice := st.vault.PendingPublishedSyncState(keyAlice); !stillAlice {
		t.Fatal("syncing bob unexpectedly cleared alice's isolated pending published scope")
	}

	// Deleting the profile ID cleans up all pending scopes belonging to that profile ID.
	if err := st.DeleteBackupProfile(profID); err != nil {
		t.Fatalf("DeleteBackupProfile: %v", err)
	}
	if _, stillAlice := st.vault.PendingPublishedSyncState(keyAlice); stillAlice {
		t.Fatal("DeleteBackupProfile did not purge pending published scope with matching profile ID prefix")
	}
}

func TestC2bPendingPublishedScopePreservesRawWhitespace(t *testing.T) {
	profID := uuid.New()
	base := domain.BackupProfile{
		ID:          profID,
		Name:        "Raw Scope",
		Scheme:      "webdav",
		Endpoint:    "https://dav.example.com",
		Bucket:      "team-bucket",
		Region:      "us-east-1",
		Host:        "sftp.example.com",
		Port:        22,
		Root:        "tamio-sync",
		Username:    "alice",
		AccessKeyID: "AKIAEXAMPLE",
		ClientID:    "client-1",
		Options: map[string]string{
			"extra_ns": "ns-a",
			"prefix":   "v1",
		},
	}
	baseKey := pendingPublishedScopeKey(base)
	if !strings.HasPrefix(baseKey, profID.String()+"|") {
		t.Fatalf("scope key missing profile ID prefix: %q", baseKey)
	}

	variants := []struct {
		name   string
		mutate func(*domain.BackupProfile)
	}{
		{
			name: "leading whitespace in Root",
			mutate: func(p *domain.BackupProfile) {
				p.Root = " tamio-sync"
			},
		},
		{
			name: "trailing whitespace in Root",
			mutate: func(p *domain.BackupProfile) {
				p.Root = "tamio-sync "
			},
		},
		{
			name: "leading whitespace in Username",
			mutate: func(p *domain.BackupProfile) {
				p.Username = " alice"
			},
		},
		{
			name: "trailing whitespace in Username",
			mutate: func(p *domain.BackupProfile) {
				p.Username = "alice "
			},
		},
		{
			name: "whitespace in Options value",
			mutate: func(p *domain.BackupProfile) {
				p.Options = map[string]string{
					"extra_ns": "ns-a ",
					"prefix":   "v1",
				}
			},
		},
		{
			name: "whitespace in Options key",
			mutate: func(p *domain.BackupProfile) {
				p.Options = map[string]string{
					" extra_ns ": "ns-a",
					"prefix":     "v1",
				}
			},
		},
		{
			name: "whitespace in Endpoint",
			mutate: func(p *domain.BackupProfile) {
				p.Endpoint = " https://dav.example.com "
			},
		},
		{
			name: "whitespace in Bucket",
			mutate: func(p *domain.BackupProfile) {
				p.Bucket = "team-bucket "
			},
		},
		{
			name: "whitespace in Region",
			mutate: func(p *domain.BackupProfile) {
				p.Region = " us-east-1"
			},
		},
		{
			name: "whitespace in Host",
			mutate: func(p *domain.BackupProfile) {
				p.Host = "sftp.example.com "
			},
		},
		{
			name: "whitespace in AccessKeyID",
			mutate: func(p *domain.BackupProfile) {
				p.AccessKeyID = " AKIAEXAMPLE"
			},
		},
		{
			name: "whitespace in ClientID",
			mutate: func(p *domain.BackupProfile) {
				p.ClientID = "client-1 "
			},
		},
		{
			name: "whitespace and casing in Scheme",
			mutate: func(p *domain.BackupProfile) {
				p.Scheme = " WebDAV "
			},
		},
	}

	seen := map[string]string{baseKey: "base"}
	for _, tc := range variants {
		p := base
		tc.mutate(&p)
		got := pendingPublishedScopeKey(p)
		if prev, dup := seen[got]; dup {
			t.Errorf("%s collided with %s on scope key %q", tc.name, prev, got)
		}
		seen[got] = tc.name
	}

	// Forbidden secret option keys (even with surrounding whitespace/mixed case)
	// MUST still be filtered out and never leak into the scope key.
	withSecrets := base
	withSecrets.Options = map[string]string{
		"extra_ns":            "ns-a",
		"prefix":              "v1",
		" password ":          "top-secret-password",
		" SECRET_ACCESS_KEY ": "top-secret-key",
	}
	secretKey := pendingPublishedScopeKey(withSecrets)
	if secretKey != baseKey {
		t.Fatalf("forbidden secret options altered scope key:\ngot:  %q\nwant: %q", secretKey, baseKey)
	}
	if strings.Contains(secretKey, "top-secret") {
		t.Fatalf("scope key leaked secret option value: %q", secretKey)
	}
}

func TestInspectorActionSnapshotBeforeDial(t *testing.T) {
	st := newTestAppState(t, nil)
	var dials []string
	st.dialFn = func(_ context.Context, o tssh.DialOptions) (*tssh.Client, error) {
		dials = append(dials, o.Machine.RemoteAddress)
		return nil, errors.New("offline dial")
	}
	m := domain.Machine{ID: uuid.New(), Name: "redirect", RemoteAddress: "one.example", RemotePort: "22"}
	save := func(address string) domain.Machine {
		t.Helper()
		m.RemoteAddress = address
		if err := st.SaveMachine(m); err != nil {
			t.Fatal(err)
		}
		got, _ := st.MachineByID(m.ID)
		return got
	}
	a := save("one.example")
	b := save("two.example")
	probe := func(target domain.Machine) {
		_, _ = st.FetchProcesses(t.Context(), target)
		_, _, _ = st.FetchContainers(t.Context(), target)
		_, _, _, _ = st.RunCommandSnapshot(t.Context(), target, "fixture")
	}
	probe(a)
	if len(dials) != 0 {
		t.Fatal("stale snapshot dialed", dials)
	}
	probe(b)
	if len(dials) != 3 {
		t.Fatal("live snapshot did not reach dialer", dials)
	}
	for _, addr := range dials {
		if addr != b.RemoteAddress {
			t.Fatal("wrong address", addr)
		}
	}
	save(a.RemoteAddress)
	probe(b)
	if len(dials) != 3 {
		t.Fatal("stale action followed redirect back to original host", dials)
	}
}
