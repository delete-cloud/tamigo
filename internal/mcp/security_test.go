package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func TestStrictWriteOnlySecretInvariant(t *testing.T) {
	h := newTestHarness(t)

	const (
		hostPassword   = "hunter2-SECRET-password-991"
		keyPassphrase  = "SECRET-passphrase-882"
		importedPass   = "IMPORTED-passphrase-773"
		addHostPass    = "WRITEONLY-new-host-pass-664"
	)

	privPEM, pubAuth, err := (DefaultKeyGenerator{}).GenerateEd25519("agent-security-test")
	if err != nil {
		t.Fatalf("GenerateEd25519: %v", err)
	}
	importedPrivPEM, importedPubAuth, err := (DefaultKeyGenerator{}).GenerateEd25519("imported-key")
	if err != nil {
		t.Fatalf("GenerateEd25519 imported: %v", err)
	}

	extractBody := func(pemStr string) string {
		lines := strings.Split(strings.TrimSpace(pemStr), "\n")
		if len(lines) <= 2 {
			return ""
		}
		return strings.Join(lines[1:len(lines)-1], "")
	}
	privBody := extractBody(privPEM)
	importedBody := extractBody(importedPrivPEM)

	// Seed shared key identity (with private key + passphrase) and private password identity
	keyID := domain.Identity{
		ID:         uuid.New(),
		PrivateKey: privPEM,
		PublicKey:  pubAuth,
		Password:   keyPassphrase,
		Attachment: map[string]string{"name": "Prod Ed25519"},
	}
	ownPassID := domain.Identity{
		ID:         uuid.New(),
		Password:   hostPassword,
		Attachment: map[string]string{"private": "1"},
	}
	_ = h.identities.SaveIdentity(context.Background(), keyID)
	_ = h.identities.SaveIdentity(context.Background(), ownPassID)

	keyIDStr := keyID.ID.String()
	ownIDStr := ownPassID.ID.String()
	m1 := domain.Machine{
		ID:                 uuid.New(),
		RemoteAddress:      "10.9.8.7",
		RemotePort:         "2222",
		Name:               "sec-key-host",
		AssociatedIdentity: &keyIDStr,
		Attachment:         map[string]string{"username": "deploy", "proxy.command": "cloudflared access ssh --hostname %h"},
	}
	m2 := domain.Machine{
		ID:                 uuid.New(),
		RemoteAddress:      "10.9.8.6",
		RemotePort:         "22",
		Name:               "sec-pass-host",
		Group:              "Secrets",
		AssociatedIdentity: &ownIDStr,
		Attachment:         map[string]string{},
	}
	_ = h.hosts.SaveMachine(context.Background(), m1)
	_ = h.hosts.SaveMachine(context.Background(), m2)

	forbidden := []string{
		hostPassword,
		keyPassphrase,
		importedPass,
		addHostPass,
		privPEM,
		privBody,
		importedPrivPEM,
		importedBody,
		"PRIVATE KEY",
	}
	// Also include individual non-header lines of both private keys
	for _, pemBlock := range []string{privPEM, importedPrivPEM} {
		for _, line := range strings.Split(pemBlock, "\n") {
			trimmed := strings.TrimSpace(line)
			if len(trimmed) >= 24 && !strings.HasPrefix(trimmed, "-----") {
				forbidden = append(forbidden, trimmed)
			}
		}
	}

	assertNoSecret := func(label, payload string) {
		t.Helper()
		for _, secret := range forbidden {
			if secret != "" && strings.Contains(payload, secret) {
				t.Fatalf("SECRET LEAK in %s: found %q", label, secret[:min(20, len(secret))])
			}
		}
	}

	// 1. Every read tool, resources/read, and tools/list
	readCalls := []struct {
		tool string
		args map[string]any
	}{
		{"list_hosts", nil},
		{"get_host", map[string]any{"host": "sec-key-host"}},
		{"get_host", map[string]any{"host": "sec-pass-host"}},
		{"get_metrics", nil},
		{"export_ssh_config", nil},
		{"list_identities", nil},
		{"list_snippets", nil},
		{"list_port_forwards", nil},
		{"get_activity", nil},
	}
	for _, tc := range readCalls {
		txt, isErr := callTool(t, h.server, h.session, tc.tool, tc.args)
		if isErr {
			t.Fatalf("read tool %s returned unexpected error: %s", tc.tool, txt)
		}
		assertNoSecret("tool:"+tc.tool, txt)
	}
	// Verify public key IS returned by list_identities while private key is NEVER returned
	idsText, _ := callTool(t, h.server, h.session, "list_identities", nil)
	pubParts := strings.Fields(pubAuth)
	if len(pubParts) < 2 || !strings.Contains(idsText, pubParts[1]) {
		t.Fatalf("expected public key material in list_identities output")
	}

	resReply, _ := h.server.HandleLine(context.Background(), `{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"tamigo://hosts"}}`, h.session)
	assertNoSecret("resources/read", resReply)

	legacyResReply, _ := h.server.HandleLine(context.Background(), `{"jsonrpc":"2.0","id":101,"method":"resources/read","params":{"uri":"tamio://hosts"}}`, h.session)
	assertNoSecret("resources/read legacy alias", legacyResReply)

	toolsReply, _ := h.server.HandleLine(context.Background(), `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, h.session)
	assertNoSecret("tools/list", toolsReply)

	// 2. Write tools that accept write-only secrets (add_host with password, add_identity with private_key+passphrase, add_identity generate:true)
	addHostTxt, isErr := callTool(t, h.server, h.session, "add_host", map[string]any{
		"address":  "10.9.8.9",
		"name":     "sec-new-pass-host",
		"password": addHostPass,
	})
	if isErr {
		t.Fatalf("add_host failed: %s", addHostTxt)
	}
	assertNoSecret("add_host response", addHostTxt)

	addIDTxt, isErr := callTool(t, h.server, h.session, "add_identity", map[string]any{
		"name":        "Imported Secret Key",
		"private_key": importedPrivPEM,
		"public_key":  importedPubAuth,
		"passphrase":  importedPass,
	})
	if isErr {
		t.Fatalf("add_identity import failed: %s", addIDTxt)
	}
	assertNoSecret("add_identity import response", addIDTxt)

	genIDTxt, isErr := callTool(t, h.server, h.session, "add_identity", map[string]any{
		"name":     "Generated Secret Key",
		"generate": true,
	})
	if isErr {
		t.Fatalf("add_identity generate failed: %s", genIDTxt)
	}
	assertNoSecret("add_identity generate response", genIDTxt)

	// Verify generated key's actual private key in store is not in genIDTxt either
	allIDs, _ := h.identities.ListIdentities(context.Background())
	for _, id := range allIDs {
		if id.Name() == "Generated Secret Key" {
			if id.PrivateKey == "" {
				t.Fatalf("expected generated private key to be persisted in store")
			}
			if strings.Contains(genIDTxt, id.PrivateKey) || strings.Contains(genIDTxt, extractBody(id.PrivateKey)) {
				t.Fatalf("SECRET LEAK: generated private key leaked in add_identity response")
			}
		}
	}

	// 3. Verify NO secret leaked into any MCPApprovalRequest sent to Approver
	for i, req := range h.approver.requests {
		rawReq, _ := json.Marshal(req)
		assertNoSecret(fmt.Sprintf("approval_request[%d]", i), string(rawReq))
	}

	// 4. Verify defense-in-depth scrubbing when downstream backend errors or runner outputs contain raw secrets!
	h.hosts.saveErr = fmt.Errorf("vault write failed for password=%s key=%s", addHostPass, privPEM)
	errTxt, isErr := callTool(t, h.server, h.session, "add_host", map[string]any{
		"address":  "10.9.8.99",
		"password": addHostPass,
	})
	if !isErr {
		t.Fatalf("expected error from failing host store")
	}
	assertNoSecret("backend error response", errTxt)
	if !strings.Contains(errTxt, redactedPlaceholder) {
		t.Fatalf("expected [REDACTED] marker in scrubbed error, got %q", errTxt)
	}
	h.hosts.saveErr = nil

	// Runner error and output containing leaked secrets must also be scrubbed
	h.runner.fn = func(_ context.Context, _ RunCommandRequest) ([]RunResult, error) {
		return nil, errors.New("ssh auth failed using passphrase " + keyPassphrase + " and " + privPEM)
	}
	runErrTxt, isErr := callTool(t, h.server, h.session, "run_command", map[string]any{
		"targets": map[string]any{"hosts": []string{"sec-key-host"}},
		"command": "whoami",
	})
	if !isErr {
		t.Fatalf("expected runner error")
	}
	assertNoSecret("runner error response", runErrTxt)

	// 5. Verify NO secret exists anywhere in ActivityLog entries!
	allActivity := h.server.Activity().Entries(nil, 100)
	rawAct, _ := json.Marshal(allActivity)
	assertNoSecret("activity log", string(rawAct))
}
