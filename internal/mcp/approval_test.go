package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

func TestApprovalScopesOnceHourAlwaysDenyTimeout(t *testing.T) {
	t.Run("once prompts every time", func(t *testing.T) {
		h := newTestHarness(t)
		h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalOnce}, nil
		}
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
			t.Fatalf("first add_snippet should succeed")
		}
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s2", "code": "pwd"}); isErr {
			t.Fatalf("second add_snippet should succeed")
		}
		if got := h.approver.count(); got != 2 {
			t.Fatalf("expected 2 prompts for once scope, got %d", got)
		}
	})

	t.Run("hour authorizes within window and expires after 1 hour", func(t *testing.T) {
		h := newTestHarness(t)
		h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalHour}, nil
		}
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
			t.Fatalf("first call failed")
		}
		h.now = h.now.Add(59 * time.Minute)
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s2", "code": "pwd"}); isErr {
			t.Fatalf("call within 1 hour failed")
		}
		if got := h.approver.count(); got != 1 {
			t.Fatalf("expected only 1 prompt within 1-hour window, got %d", got)
		}

		// Advance past 1-hour expiry -> must prompt again!
		h.now = h.now.Add(2 * time.Minute)
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s3", "code": "id"}); isErr {
			t.Fatalf("call after expiry failed")
		}
		if got := h.approver.count(); got != 2 {
			t.Fatalf("expected 2nd prompt after 1-hour expiry, got %d", got)
		}
	})

	t.Run("always persists across restarts and respects revoke", func(t *testing.T) {
		h := newTestHarness(t)
		h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: true, Scope: domain.ApprovalAlways}, nil
		}
		if _, isErr := callTool(t, h.server, h.session, "add_snippet", map[string]any{"name": "s1", "code": "ls"}); isErr {
			t.Fatalf("first call failed")
		}
		if got := h.server.Approvals().AlwaysAllowedClients(); len(got) != 1 || got[0] != "claude-code" {
			t.Fatalf("unexpected AlwaysAllowedClients: %v", got)
		}

		// Reload ApprovalManager from persisted ApprovalStore
		reloaded, err := NewApprovalManager(h.approver, h.appStore, time.Second, func() time.Time { return h.now.Add(48 * time.Hour) })
		if err != nil {
			t.Fatalf("reload ApprovalManager: %v", err)
		}
		if !reloaded.IsAllowed("claude-code") {
			t.Fatalf("expected persisted always approval to survive reload")
		}
		if err := reloaded.Revoke(context.Background(), "claude-code"); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
		if reloaded.IsAllowed("claude-code") {
			t.Fatalf("client must not be allowed after Revoke")
		}
		if len(reloaded.AlwaysAllowedClients()) != 0 {
			t.Fatalf("expected empty AlwaysAllowedClients after Revoke")
		}
	})

	t.Run("user denial blocks mutation and records declined activity", func(t *testing.T) {
		h := newTestHarness(t)
		m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.1", RemotePort: "22", Name: "prod-1", Attachment: map[string]string{}}
		_ = h.hosts.SaveMachine(context.Background(), m)

		h.approver.fn = func(_ context.Context, req domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
			return domain.MCPApprovalDecision{RequestID: req.ID, Approved: false}, nil
		}
		txt, isErr := callTool(t, h.server, h.session, "remove_host", map[string]any{"host": "prod-1"})
		if !isErr || !strings.Contains(txt, "declined") {
			t.Fatalf("expected declined error, got isErr=%v txt=%q", isErr, txt)
		}
		if _, ok, _ := h.hosts.GetMachine(context.Background(), m.ID); !ok {
			t.Fatalf("denied remove_host must NOT delete machine")
		}
		entries := h.server.Activity().Entries(&m.ID, 10)
		if len(entries) != 1 || !strings.Contains(entries[0].Outcome, "declined") {
			t.Fatalf("expected declined activity entry, got %+v", entries)
		}
	})

	t.Run("missing approver fails fast without mutating", func(t *testing.T) {
		hosts := newMemHostStore()
		m := domain.Machine{ID: uuid.New(), RemoteAddress: "10.0.0.2", RemotePort: "22", Name: "safe-host", Attachment: map[string]string{}}
		_ = hosts.SaveMachine(context.Background(), m)

		srv, err := NewServer(Backend{Hosts: hosts})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		sess := NewSession()
		sess.TryInitialize("claude-code", "")
		txt, isErr := callTool(t, srv, sess, "remove_host", map[string]any{"host": "safe-host"})
		if !isErr || !strings.Contains(txt, "not ready") {
			t.Fatalf("expected not ready error, got isErr=%v txt=%q", isErr, txt)
		}
		if _, ok, _ := hosts.GetMachine(context.Background(), m.ID); !ok {
			t.Fatalf("machine must not be removed without approver")
		}
	})

	t.Run("approval timeout cancels cleanly", func(t *testing.T) {
		h := newTestHarness(t)
		mgr, err := NewApprovalManager(&fakeApprover{
			fn: func(ctx context.Context, _ domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
				<-ctx.Done()
				return domain.MCPApprovalDecision{}, ctx.Err()
			},
		}, nil, 40*time.Millisecond, func() time.Time { return h.now })
		if err != nil {
			t.Fatalf("NewApprovalManager: %v", err)
		}
		err = mgr.Require(context.Background(), domain.MCPApprovalRequest{
			ID:      uuid.New(),
			Client:  "claude-code",
			Tool:    "run_command",
			Summary: "Run on 1 server",
		})
		if !errors.Is(err, ErrApprovalTimeout) {
			t.Fatalf("expected ErrApprovalTimeout, got %v", err)
		}
	})

	t.Run("mismatched decision requestId fails fast", func(t *testing.T) {
		mgr, err := NewApprovalManager(&fakeApprover{
			fn: func(_ context.Context, _ domain.MCPApprovalRequest) (domain.MCPApprovalDecision, error) {
				return domain.MCPApprovalDecision{
					RequestID: uuid.New(), // mismatch!
					Approved:  true,
					Scope:     domain.ApprovalOnce,
				}, nil
			},
		}, nil, time.Second, nil)
		if err != nil {
			t.Fatalf("NewApprovalManager: %v", err)
		}
		err = mgr.Require(context.Background(), domain.MCPApprovalRequest{
			ID:      uuid.New(),
			Client:  "claude-code",
			Tool:    "remove_host",
			Summary: "Remove server",
		})
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("expected requestId mismatch error, got %v", err)
		}
	})
}
