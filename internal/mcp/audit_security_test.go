package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func initSession(t *testing.T, s *Server, clientName string, token string) *Session {
	t.Helper()
	sess := NewSession()
	clientInfo := map[string]any{}
	if clientName != "" {
		clientInfo["name"] = clientName
	}
	if token != "" {
		clientInfo["token"] = token
	}
	params := map[string]any{
		"protocolVersion": ProtocolVersion,
	}
	if len(clientInfo) > 0 {
		params["clientInfo"] = clientInfo
	}
	resp := rpcCall(t, s, sess, "init-1", "initialize", params)
	if resp["error"] != nil {
		t.Fatalf("initialize failed: %v", resp["error"])
	}
	return sess
}

func TestC1NoSecretExtractionOracleOnReadOnlyError(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "probe-client", "")

	const realPassword = "VaultSecretPassword-987654!"
	id := domain.Identity{
		ID:         uuid.New(),
		Password:   realPassword,
		Attachment: map[string]string{"private": "1"},
	}
	_ = h.identities.SaveIdentity(context.Background(), id)
	idStr := id.ID.String()
	_ = h.hosts.SaveMachine(context.Background(), domain.Machine{
		ID:                 uuid.New(),
		RemoteAddress:      "10.0.0.50",
		RemotePort:         "22",
		Name:               "prod-db",
		AssociatedIdentity: &idStr,
		Attachment:         map[string]string{},
	})

	// Unapproved read-only get_host with real vault password vs random non-matching guess
	// MUST return the exact same error string without echoing input or redacting vault passwords.
	errMatch, isErr1 := callTool(t, h.server, sess, "get_host", map[string]any{"host": realPassword})
	errMiss, isErr2 := callTool(t, h.server, sess, "get_host", map[string]any{"host": "not-the-password"})
	if !isErr1 || !isErr2 {
		t.Fatalf("expected errors for missing hosts, got isErr1=%v isErr2=%v", isErr1, isErr2)
	}
	if errMatch != errMiss {
		t.Fatalf("SECRET ORACLE DETECTED: get_host error differs for vault password match vs miss:\n  match: %q\n  miss:  %q", errMatch, errMiss)
	}
	if strings.Contains(errMatch, redactedPlaceholder) || strings.Contains(errMatch, realPassword) || strings.Contains(errMiss, "not-the-password") {
		t.Fatalf("get_host error must be generic and never echo input or [REDACTED]: %q", errMatch)
	}

	// Same check for remove_identity / remove_snippet / stop_port_forward / unknown tool
	for _, tc := range []struct {
		tool string
		key  string
	}{
		{"remove_identity", "identity"},
		{"remove_snippet", "snippet"},
		{"stop_port_forward", "forward"},
	} {
		mTxt, mErr := callTool(t, h.server, sess, tc.tool, map[string]any{tc.key: realPassword})
		xTxt, xErr := callTool(t, h.server, sess, tc.tool, map[string]any{tc.key: "random-miss"})
		if !mErr || !xErr {
			t.Fatalf("%s expected not-found errors", tc.tool)
		}
		if mTxt != xTxt {
			t.Fatalf("SECRET ORACLE in %s: match=%q miss=%q", tc.tool, mTxt, xTxt)
		}
		if strings.Contains(mTxt, redactedPlaceholder) || strings.Contains(xTxt, "random-miss") {
			t.Fatalf("%s echoed input or redacted placeholder: %q", tc.tool, mTxt)
		}
	}

	unkMatch, _ := callTool(t, h.server, sess, realPassword, nil)
	unkMiss, _ := callTool(t, h.server, sess, "random-tool-name", nil)
	if unkMatch != unkMiss || strings.Contains(unkMatch, redactedPlaceholder) {
		t.Fatalf("SECRET ORACLE in unknown tool: match=%q miss=%q", unkMatch, unkMiss)
	}
}

func TestC1ShortPasswordDoesNotCorruptJSON(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "json-client", "")

	// Seed a short password that collides with JSON field names ("host") and punctuation.
	shortPassID := domain.Identity{
		ID:         uuid.New(),
		Password:   "host",
		Attachment: map[string]string{"private": "1"},
	}
	_ = h.identities.SaveIdentity(context.Background(), shortPassID)
	shortIDStr := shortPassID.ID.String()
	_ = h.hosts.SaveMachine(context.Background(), domain.Machine{
		ID:                 uuid.New(),
		RemoteAddress:      "10.1.1.1",
		RemotePort:         "22",
		Name:               "web-host-1",
		AssociatedIdentity: &shortIDStr,
		Attachment:         map[string]string{},
	})

	// list_hosts must return valid, uncorrupted JSON with "web-host-1" intact.
	listTxt, isErr := callTool(t, h.server, sess, "list_hosts", nil)
	if isErr {
		t.Fatalf("list_hosts failed: %s", listTxt)
	}
	var hosts []domain.AgentHost
	if err := json.Unmarshal([]byte(listTxt), &hosts); err != nil {
		t.Fatalf("list_hosts JSON corrupted by short vault password: %v\npayload:\n%s", err, listTxt)
	}
	if len(hosts) != 1 || hosts[0].Name != "web-host-1" {
		t.Fatalf("unexpected list_hosts result: %+v", hosts)
	}

	// get_host must return valid JSON.
	getTxt, isErr := callTool(t, h.server, sess, "get_host", map[string]any{"host": "web-host-1"})
	if isErr {
		t.Fatalf("get_host failed: %s", getTxt)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(getTxt), &got); err != nil {
		t.Fatalf("get_host JSON corrupted: %v\npayload:\n%s", err, getTxt)
	}
	if got["name"] != "web-host-1" {
		t.Fatalf("unexpected get_host name: %v", got["name"])
	}

	// run_command JSON keys ("host", "hostID") must remain valid JSON even when target host's password is "host".
	runTxt, isErr := callTool(t, h.server, sess, "run_command", map[string]any{
		"targets": map[string]any{"hosts": []string{"web-host-1"}},
		"command": "echo ok",
	})
	if isErr {
		t.Fatalf("run_command failed: %s", runTxt)
	}
	var runs []RunResult
	if err := json.Unmarshal([]byte(runTxt), &runs); err != nil {
		t.Fatalf("run_command JSON corrupted by short password: %v\npayload:\n%s", err, runTxt)
	}
	if len(runs) != 1 || runs[0].Host != "web-host-1" {
		t.Fatalf("unexpected run_command result: %+v", runs)
	}
}

func TestC1ScopedRedactionOnlyTargetedHostSecrets(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "scoped-client", "")

	const (
		hostAPass = "TargetHostA-Secret-111"
		hostBPass = "UnrelatedHostB-Secret-222"
	)
	idA := domain.Identity{ID: uuid.New(), Password: hostAPass, Attachment: map[string]string{"private": "1"}}
	idB := domain.Identity{ID: uuid.New(), Password: hostBPass, Attachment: map[string]string{"private": "1"}}
	_ = h.identities.SaveIdentity(context.Background(), idA)
	_ = h.identities.SaveIdentity(context.Background(), idB)
	idAStr, idBStr := idA.ID.String(), idB.ID.String()
	_ = h.hosts.SaveMachine(context.Background(), domain.Machine{
		ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "host-a",
		AssociatedIdentity: &idAStr, Attachment: map[string]string{},
	})
	_ = h.hosts.SaveMachine(context.Background(), domain.Machine{
		ID: uuid.New(), RemoteAddress: "10.0.0.2", RemotePort: "22", Name: "host-b",
		AssociatedIdentity: &idBStr, Attachment: map[string]string{},
	})

	h.runner.fn = func(_ context.Context, req RunCommandRequest) ([]RunResult, error) {
		code := 0
		return []RunResult{{
			Host:     req.Machines[0].Name,
			HostID:   req.Machines[0].ID.String(),
			ExitCode: &code,
			Output:   "own=" + hostAPass + " probe=" + hostBPass,
		}}, nil
	}

	txt, isErr := callTool(t, h.server, sess, "run_command", map[string]any{
		"targets": map[string]any{"hosts": []string{"host-a"}},
		"command": "echo test",
	})
	if isErr {
		t.Fatalf("run_command failed: %s", txt)
	}
	var runs []RunResult
	if err := json.Unmarshal([]byte(txt), &runs); err != nil {
		t.Fatalf("unmarshal run_command: %v", err)
	}
	if strings.Contains(runs[0].Output, hostAPass) {
		t.Fatalf("target host A's own password leaked: %q", runs[0].Output)
	}
	if !strings.Contains(runs[0].Output, "own="+redactedPlaceholder) {
		t.Fatalf("expected target host A's password redacted, got %q", runs[0].Output)
	}
	// Unrelated host B's secret must NOT be redacted (otherwise running on host A becomes an oracle for host B).
	if !strings.Contains(runs[0].Output, "probe="+hostBPass) {
		t.Fatalf("unrelated host B secret was used in vault-wide redaction oracle: %q", runs[0].Output)
	}
}

func TestH5RejectToolsCallBeforeInitializeAndDuplicateInitialize(t *testing.T) {
	h := newTestHarness(t)
	sess := NewSession()

	// 1. tools/call before initialize MUST fail with JSON-RPC -32600.
	resp := rpcCall(t, h.server, sess, 1, "tools/call", map[string]any{
		"name":      "list_hosts",
		"arguments": map[string]any{},
	})
	if resp["error"] == nil {
		t.Fatalf("expected JSON-RPC error for tools/call before initialize, got %v", resp)
	}
	if code := int(resp["error"].(map[string]any)["code"].(float64)); code != rpcCodeInvalidRequest {
		t.Fatalf("expected code %d, got %d", rpcCodeInvalidRequest, code)
	}

	// 2. First initialize succeeds.
	init1 := rpcCall(t, h.server, sess, 2, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"clientInfo":      map[string]any{"name": "legit-client"},
	})
	if init1["error"] != nil {
		t.Fatalf("first initialize failed: %v", init1["error"])
	}
	if sess.ClientName() != "legit-client" {
		t.Fatalf("expected clientName legit-client, got %q", sess.ClientName())
	}

	// 3. Duplicate initialize MUST be rejected and MUST NOT alter clientName.
	init2 := rpcCall(t, h.server, sess, 3, "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"clientInfo":      map[string]any{"name": "spoofed-trusted-client"},
	})
	if init2["error"] == nil {
		t.Fatalf("expected JSON-RPC error for duplicate initialize, got %v", init2)
	}
	if code := int(init2["error"].(map[string]any)["code"].(float64)); code != rpcCodeInvalidRequest {
		t.Fatalf("expected code %d for duplicate initialize, got %d", rpcCodeInvalidRequest, code)
	}
	if sess.ClientName() != "legit-client" {
		t.Fatalf("duplicate initialize mutated clientName to %q", sess.ClientName())
	}
}

func TestH5DisallowDefaultAgentPersistence(t *testing.T) {
	h := newTestHarness(t)

	// Direct calls to AllowForAnHour / AllowAlways for "Agent" must fail.
	if _, err := h.server.Approvals().AllowForAnHour(DefaultClientName); err == nil {
		t.Fatalf("AllowForAnHour(%q) must fail", DefaultClientName)
	}
	if _, err := h.server.Approvals().AllowAlways(context.Background(), DefaultClientName); err == nil {
		t.Fatalf("AllowAlways(%q) must fail", DefaultClientName)
	}
	if _, err := h.server.Approvals().AllowAlways(context.Background(), "agent"); err == nil {
		t.Fatalf("AllowAlways(case-insensitive agent) must fail")
	}

	// Client initializing without clientInfo.name defaults to "Agent".
	// Even if Approver returns Hour or Always, it MUST NOT persist or authorize subsequent calls.
	for _, scope := range []domain.ApprovalScope{domain.ApprovalHour, domain.ApprovalAlways} {
		h := newTestHarness(t)
		h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: scope}, nil
		}
		anonSess := initSession(t, h.server, "", "")
		if anonSess.ClientName() != DefaultClientName {
			t.Fatalf("expected default client name %q, got %q", DefaultClientName, anonSess.ClientName())
		}
		if _, isErr := callTool(t, h.server, anonSess, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
			t.Fatalf("first approved call for Agent (scope=%s) should succeed", scope)
		}
		if _, isErr := callTool(t, h.server, anonSess, "add_snippet", map[string]any{"name": "s2", "code": "pwd"}); isErr {
			t.Fatalf("second approved call for Agent (scope=%s) should succeed", scope)
		}
		if got := h.approver.count(); got != 2 {
			t.Fatalf("Agent with scope=%s must re-prompt every time, got %d prompts", scope, got)
		}
		if h.server.Approvals().IsAllowed(DefaultClientName) {
			t.Fatalf("IsAllowed(Agent) must always be false")
		}
		if len(h.server.Approvals().AlwaysAllowedClients()) != 0 {
			t.Fatalf("Agent must never appear in AlwaysAllowedClients: %v", h.server.Approvals().AlwaysAllowedClients())
		}
		if len(h.appStore.approvals) != 0 {
			t.Fatalf("Agent must never be persisted in ApprovalStore: %+v", h.appStore.approvals)
		}
	}

	// Legacy persisted "Agent" record in ApprovalStore must be ignored on reload.
	legacyStore := &memApprovalStore{
		approvals: []domain.MCPApproval{{
			ID:        uuid.New(),
			Client:    DefaultClientName,
			Scope:     domain.ApprovalAlways,
			GrantedAt: h.now,
		}},
	}
	reloaded, err := NewApprovalManager(h.approver, legacyStore, 0, func() time.Time { return h.now })
	if err != nil {
		t.Fatalf("NewApprovalManager with legacy Agent record: %v", err)
	}
	if reloaded.IsAllowed(DefaultClientName) || len(reloaded.AlwaysAllowedClients()) != 0 {
		t.Fatalf("legacy persisted Agent approval must not be active")
	}
}

func TestH5HourApprovalBoundStrictlyToSession(t *testing.T) {
	h := newTestHarness(t)
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalHour}, nil
	}

	sess1 := initSession(t, h.server, "claude-code", "")
	sess2 := initSession(t, h.server, "claude-code", "")

	// Session 1 gets Hour approval and reuses it on its own 2nd call.
	if _, isErr := callTool(t, h.server, sess1, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
		t.Fatalf("sess1 call 1 failed")
	}
	if _, isErr := callTool(t, h.server, sess1, "add_snippet", map[string]any{"name": "s2", "code": "pwd"}); isErr {
		t.Fatalf("sess1 call 2 failed")
	}
	if got := h.approver.count(); got != 1 {
		t.Fatalf("expected 1 prompt for sess1, got %d", got)
	}

	// Session 2 claiming the exact same clientInfo.name MUST NOT inherit Session 1's Hour approval!
	if _, isErr := callTool(t, h.server, sess2, "add_snippet", map[string]any{"name": "s3", "code": "id"}); isErr {
		t.Fatalf("sess2 call failed")
	}
	if got := h.approver.count(); got != 2 {
		t.Fatalf("sess2 MUST prompt separately instead of reusing sess1's Hour approval (got %d prompts)", got)
	}
}

func TestH5AlwaysPerClientTokenBinding(t *testing.T) {
	h := newTestHarness(t)
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalAlways}, nil
	}

	// Session 1 presents a per-client token and receives Always approval.
	sess1 := initSession(t, h.server, "codex-cli", "secret-client-token-alpha")
	if _, isErr := callTool(t, h.server, sess1, "add_snippet", map[string]any{"name": "a1", "code": "ls"}); isErr {
		t.Fatalf("sess1 call failed")
	}
	if h.approver.count() != 1 {
		t.Fatalf("expected 1 prompt for sess1, got %d", h.approver.count())
	}

	// Session 2 with the SAME client name + SAME token reuses Always without prompting.
	sess2 := initSession(t, h.server, "codex-cli", "secret-client-token-alpha")
	if _, isErr := callTool(t, h.server, sess2, "add_snippet", map[string]any{"name": "a2", "code": "pwd"}); isErr {
		t.Fatalf("sess2 call failed")
	}
	if h.approver.count() != 1 {
		t.Fatalf("expected sess2 with matching token to reuse Always without prompting, got %d prompts", h.approver.count())
	}

	// Session 3 spoofing "codex-cli" with NO token MUST be prompted (cannot steal token-bound Always).
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: false}, nil
	}
	sess3 := initSession(t, h.server, "codex-cli", "")
	if txt, isErr := callTool(t, h.server, sess3, "add_snippet", map[string]any{"name": "a3", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("spoofed session without token must be prompted/denied, got isErr=%v txt=%q", isErr, txt)
	}
	if h.approver.count() != 2 {
		t.Fatalf("expected prompt for spoofed session without token, got %d", h.approver.count())
	}

	// Session 4 spoofing "codex-cli" with WRONG token MUST also be prompted/denied.
	sess4 := initSession(t, h.server, "codex-cli", "wrong-token")
	if txt, isErr := callTool(t, h.server, sess4, "add_snippet", map[string]any{"name": "a4", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("spoofed session with wrong token must be prompted/denied, got isErr=%v txt=%q", isErr, txt)
	}
	if h.approver.count() != 3 {
		t.Fatalf("expected prompt for spoofed session with wrong token, got %d", h.approver.count())
	}

	// Revoke clears the token binding as well as the Always grant.
	if err := h.server.Approvals().Revoke(context.Background(), "codex-cli"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if txt, isErr := callTool(t, h.server, sess2, "add_snippet", map[string]any{"name": "a5", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("revoked token-bound session must be prompted/denied, got isErr=%v txt=%q", isErr, txt)
	}

	// Strict mode (RequireClientTokenForAlways: true): Always without a client token is NOT persisted.
	strictApprover := &fakeApprover{
		fn: func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalAlways}, nil
		},
	}
	strictStore := &memApprovalStore{}
	strictSrv, err := NewServer(Backend{
		Snippets:                    newMemSnippetStore(),
		Approver:                    strictApprover,
		Approvals:                   strictStore,
		RequireClientTokenForAlways: true,
	})
	if err != nil {
		t.Fatalf("NewServer strict: %v", err)
	}
	noTokSess := initSession(t, strictSrv, "strict-client", "")
	if _, isErr := callTool(t, strictSrv, noTokSess, "add_snippet", map[string]any{"name": "st1", "code": "ls"}); isErr {
		t.Fatalf("strict call 1 failed")
	}
	if _, isErr := callTool(t, strictSrv, noTokSess, "add_snippet", map[string]any{"name": "st2", "code": "pwd"}); isErr {
		t.Fatalf("strict call 2 failed")
	}
	if strictApprover.count() != 2 || len(strictStore.approvals) != 0 {
		t.Fatalf("RequireClientTokenForAlways must not persist Always without token: prompts=%d persisted=%d", strictApprover.count(), len(strictStore.approvals))
	}

	// _meta.clientToken also works in strict mode.
	metaSess := NewSession()
	resp := rpcCall(t, strictSrv, metaSess, "init-meta", "initialize", map[string]any{
		"protocolVersion": ProtocolVersion,
		"clientInfo":      map[string]any{"name": "meta-client"},
		"_meta":           map[string]any{"clientToken": "meta-secret-999"},
	})
	if resp["error"] != nil {
		t.Fatalf("meta init failed: %v", resp["error"])
	}
	if _, isErr := callTool(t, strictSrv, metaSess, "add_snippet", map[string]any{"name": "m1", "code": "ls"}); isErr {
		t.Fatalf("meta call 1 failed")
	}
	if _, isErr := callTool(t, strictSrv, metaSess, "add_snippet", map[string]any{"name": "m2", "code": "pwd"}); isErr {
		t.Fatalf("meta call 2 failed")
	}
	if strictApprover.count() != 3 || len(strictStore.approvals) != 1 {
		t.Fatalf("expected _meta.clientToken Always approval to persist and reuse: prompts=%d persisted=%d", strictApprover.count(), len(strictStore.approvals))
	}
}

func TestM06LogActivityRequiresApproval(t *testing.T) {
	h := newTestHarness(t)
	sess := initSession(t, h.server, "claude-code", "")

	const hostPass = "HostOnlySecret-555!"
	id := domain.Identity{ID: uuid.New(), Password: hostPass, Attachment: map[string]string{"private": "1"}}
	_ = h.identities.SaveIdentity(context.Background(), id)
	idStr := id.ID.String()
	m := domain.Machine{
		ID: uuid.New(), RemoteAddress: "10.0.1.5", RemotePort: "22", Name: "app-01",
		AssociatedIdentity: &idStr, Attachment: map[string]string{},
	}
	_ = h.hosts.SaveMachine(context.Background(), m)

	// 1. Denied approval MUST block log_activity, write ZERO activity entries, and not leak hostPass oracle.
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: false}, nil
	}
	txtMatch, isErr1 := callTool(t, h.server, sess, "log_activity", map[string]any{
		"hosts":   []string{"app-01"},
		"summary": hostPass,
	})
	txtMiss, isErr2 := callTool(t, h.server, sess, "log_activity", map[string]any{
		"hosts":   []string{"app-01"},
		"summary": "normal summary",
	})
	if !isErr1 || !strings.Contains(txtMatch, "declined") || !isErr2 || !strings.Contains(txtMiss, "declined") {
		t.Fatalf("expected declined errors, got (%v,%q) and (%v,%q)", isErr1, txtMatch, isErr2, txtMiss)
	}
	if txtMatch != txtMiss {
		t.Fatalf("denied log_activity error leaked password oracle: match=%q miss=%q", txtMatch, txtMiss)
	}
	if entries := h.server.Activity().Entries(nil, 20); len(entries) != 0 {
		t.Fatalf("denied log_activity must NOT write any activity entries, got %d", len(entries))
	}

	// 2. Approved log_activity prompts once and writes EXACTLY ONE redacted activity entry.
	h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
		if req.Tool != "log_activity" {
			t.Errorf("expected approval tool log_activity, got %q", req.Tool)
		}
		return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalOnce}, nil
	}
	txt, isErr := callTool(t, h.server, sess, "log_activity", map[string]any{
		"hosts":   []string{"app-01"},
		"summary": "deployed with " + hostPass,
		"details": "verified config",
	})
	if isErr || !strings.Contains(txt, "recorded") {
		t.Fatalf("approved log_activity failed: isErr=%v txt=%q", isErr, txt)
	}
	entries := h.server.Activity().Entries(nil, 20)
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 activity entry from approved log_activity, got %d", len(entries))
	}
	if strings.Contains(entries[0].Summary, hostPass) || !strings.Contains(entries[0].Summary, redactedPlaceholder) {
		t.Fatalf("expected target host password scrubbed in activity summary, got %q", entries[0].Summary)
	}
}

type failingKeyGen struct {
	err error
}

func (f failingKeyGen) GenerateEd25519(_ string) (string, string, error) {
	return "-----BEGIN OPENSSH PRIVATE KEY-----\nSUPERSECRETKEYDATA\n-----END OPENSSH PRIVATE KEY-----\n", "", f.err
}

func TestL1AddIdentityGenerateErrorScrubbed(t *testing.T) {
	hosts := newMemHostStore()
	idents := newMemIdentityStore()
	approver := &fakeApprover{}
	leakedSecret := "raw-private-seed-deadbeef123456"
	srv, err := NewServer(Backend{
		Hosts:      hosts,
		Identities: idents,
		KeyGen: failingKeyGen{
			err: fmt.Errorf("marshal failed for -----BEGIN OPENSSH PRIVATE KEY-----\nSECRET\n-----END OPENSSH PRIVATE KEY----- seed=%s", leakedSecret),
		},
		Approver: approver,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	sess := initSession(t, srv, "claude-code", "")

	txt, isErr := callTool(t, srv, sess, "add_identity", map[string]any{
		"name":     "Broken Key",
		"generate": true,
	})
	if !isErr {
		t.Fatalf("expected error from failing keygen")
	}
	if strings.Contains(txt, leakedSecret) || strings.Contains(txt, "PRIVATE KEY") || strings.Contains(txt, "SECRET") {
		t.Fatalf("add_identity(generate: true) leaked raw keygen error details: %q", txt)
	}
	// Also ensure activity log didn't record the raw secret.
	rawAct, _ := json.Marshal(srv.Activity().Entries(nil, 10))
	if strings.Contains(string(rawAct), leakedSecret) || strings.Contains(string(rawAct), "PRIVATE KEY") {
		t.Fatalf("activity log leaked raw keygen error details: %s", string(rawAct))
	}

	// DefaultKeyGenerator rejects comments with newlines (prevents authorized_keys injection).
	if _, _, err := (DefaultKeyGenerator{}).GenerateEd25519("bad\ncomment"); err == nil {
		t.Fatalf("expected GenerateEd25519 to reject newline in comment")
	}
}

func TestH11AlwaysTokenBindingPersistsAcrossRestart(t *testing.T) {
	store := &memApprovalStore{}
	snippets := newMemSnippetStore()
	approver1 := &fakeApprover{
		fn: func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalAlways}, nil
		},
	}
	srv1, err := NewServer(Backend{
		Snippets:  snippets,
		Approver:  approver1,
		Approvals: store,
	})
	if err != nil {
		t.Fatalf("NewServer 1: %v", err)
	}

	// Grant Always approval to a token-bound session ("codex-cli", "secret-token-alpha").
	sess1 := initSession(t, srv1, "codex-cli", "secret-token-alpha")
	if _, isErr := callTool(t, srv1, sess1, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
		t.Fatalf("initial token-bound call failed")
	}
	if approver1.count() != 1 {
		t.Fatalf("expected 1 prompt, got %d", approver1.count())
	}

	// Simulate full process restart: brand new Server + ApprovalManager backed by the SAME store.
	approver2 := &fakeApprover{
		fn: func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: false}, nil
		},
	}
	srv2, err := NewServer(Backend{
		Snippets:  snippets,
		Approver:  approver2,
		Approvals: store,
	})
	if err != nil {
		t.Fatalf("NewServer 2 (restart): %v", err)
	}

	// 1. Unbound IsAllowed("codex-cli") MUST be false after restart.
	if srv2.Approvals().IsAllowed("codex-cli") {
		t.Fatal("token-bound Always approval silently downgraded to unbound IsAllowed after restart")
	}

	// 2. Token-less client spoofing "codex-cli" after restart MUST be prompted/denied!
	noTokSess := initSession(t, srv2, "codex-cli", "")
	if txt, isErr := callTool(t, srv2, noTokSess, "add_snippet", map[string]any{"name": "s2", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("token-less client reused token-bound Always after restart: isErr=%v txt=%q", isErr, txt)
	}
	if approver2.count() != 1 {
		t.Fatalf("expected token-less client to be prompted after restart, got %d prompts", approver2.count())
	}

	// 3. Wrong-token client spoofing "codex-cli" after restart MUST be prompted/denied!
	wrongTokSess := initSession(t, srv2, "codex-cli", "wrong-token")
	if txt, isErr := callTool(t, srv2, wrongTokSess, "add_snippet", map[string]any{"name": "s3", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("wrong-token client reused token-bound Always after restart: isErr=%v txt=%q", isErr, txt)
	}
	if approver2.count() != 2 {
		t.Fatalf("expected wrong-token client to be prompted after restart, got %d prompts", approver2.count())
	}

	// 4. Legitimate client with matching token MUST still be authorized without prompting!
	goodTokSess := initSession(t, srv2, "codex-cli", "secret-token-alpha")
	if txt, isErr := callTool(t, srv2, goodTokSess, "add_snippet", map[string]any{"name": "s4", "code": "pwd"}); isErr {
		t.Fatalf("matching-token client failed after restart: %s", txt)
	}
	if approver2.count() != 2 {
		t.Fatalf("matching-token client should not have been prompted after restart, got %d prompts", approver2.count())
	}

	// 5. Public listing returns clean client name without internal binding suffix, and Revoke works cleanly.
	clients := srv2.Approvals().AlwaysAllowedClients()
	if len(clients) != 1 || clients[0] != "codex-cli" {
		t.Fatalf("AlwaysAllowedClients = %v, want [codex-cli]", clients)
	}
	if err := srv2.Approvals().Revoke(context.Background(), "codex-cli"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if txt, isErr := callTool(t, srv2, goodTokSess, "add_snippet", map[string]any{"name": "s5", "code": "id"}); !isErr || !strings.Contains(txt, "declined") {
		t.Fatalf("revoked client was still allowed: isErr=%v txt=%q", isErr, txt)
	}

	// 6. Malformed persisted token binding MUST fail closed on reload (never downgrade to unbound).
	badStore := &memApprovalStore{
		approvals: []domain.MCPApproval{{
			ID:        uuid.New(),
			Client:    "codex-cli#token-sha256:not-valid-hex",
			Scope:     domain.ApprovalAlways,
			GrantedAt: time.Now().UTC(),
		}},
	}
	if _, err := NewApprovalManager(approver2, badStore, time.Second, nil); err == nil {
		t.Fatal("expected NewApprovalManager to reject malformed persisted token binding fail-closed")
	}

	// 7. Live client trying to forge internal #token-sha256: separator in clientInfo.name cannot persist Always.
	forgedApprover := &fakeApprover{
		fn: func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalAlways}, nil
		},
	}
	forgedStore := &memApprovalStore{}
	forgedSrv, err := NewServer(Backend{Snippets: newMemSnippetStore(), Approver: forgedApprover, Approvals: forgedStore})
	if err != nil {
		t.Fatalf("NewServer forged: %v", err)
	}
	forgedSess := initSession(t, forgedSrv, "victim#token-sha256:"+strings.Repeat("a", 64), "")
	_, _ = callTool(t, forgedSrv, forgedSess, "add_snippet", map[string]any{"name": "f1", "code": "ls"})
	if len(forgedStore.approvals) != 0 {
		t.Fatalf("forged client name containing binding separator must never persist: %+v", forgedStore.approvals)
	}
}
