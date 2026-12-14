package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
	"github.com/google/uuid"
)

const (
	// DefaultApprovalTimeout is how long the MCP server waits for a user approval prompt.
	DefaultApprovalTimeout = 5 * time.Minute
	// ApprovalHourDuration is the lifetime of an "hour" scope approval.
	ApprovalHourDuration = time.Hour
)

// ApprovalManager enforces device-local per-action user approvals (once, hour, always).
// Approvals are strictly device-local and never synced across devices.
type ApprovalManager struct {
	mu       sync.RWMutex
	approver Approver
	store    ApprovalStore
	timeout  time.Duration
	now      func() time.Time
	records  []domain.MCPApproval
}

// NewApprovalManager creates an ApprovalManager and loads persisted approvals when store is non-nil.
func NewApprovalManager(approver Approver, store ApprovalStore, timeout time.Duration, now func() time.Time) (*ApprovalManager, error) {
	if timeout <= 0 {
		timeout = DefaultApprovalTimeout
	}
	if now == nil {
		now = time.Now
	}
	m := &ApprovalManager{
		approver: approver,
		store:    store,
		timeout:  timeout,
		now:      now,
	}
	if store != nil {
		loaded, err := store.LoadApprovals(context.Background())
		if err != nil {
			return nil, fmt.Errorf("load mcp approvals: %w", err)
		}
		for _, rec := range loaded {
			if err := rec.Validate(); err != nil {
				return nil, fmt.Errorf("invalid persisted mcp approval: %w", err)
			}
			m.records = append(m.records, rec)
		}
	}
	return m, nil
}

// IsAllowed reports whether client currently has an active non-revoked approval.
func (m *ApprovalManager) IsAllowed(client string) bool {
	client = strings.TrimSpace(client)
	if client == "" {
		return false
	}
	now := m.now().UTC()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rec := range m.records {
		if rec.Client == client && rec.IsActive(now) {
			return true
		}
	}
	return false
}

// Require checks whether client is already approved; otherwise prompts the user via Approver.
func (m *ApprovalManager) Require(ctx context.Context, req domain.MCPApprovalRequest) error {
	if req.ID == uuid.Nil {
		req.ID = uuid.New()
	}
	req.Client = strings.TrimSpace(req.Client)
	if req.Client == "" {
		return fmt.Errorf("%w: approval request client must not be empty", ErrInvalidArguments)
	}
	if strings.TrimSpace(req.Tool) == "" {
		return fmt.Errorf("%w: approval request tool must not be empty", ErrInvalidArguments)
	}
	if req.CreatedAt.IsZero() {
		req.CreatedAt = m.now().UTC()
	}

	if m.IsAllowed(req.Client) {
		return nil
	}

	m.mu.RLock()
	approver := m.approver
	timeout := m.timeout
	m.mu.RUnlock()

	if approver == nil {
		return ErrApprovalRequired
	}

	promptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	decision, err := approver.Approve(promptCtx, req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(promptCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: %s", ErrApprovalTimeout, req.Summary)
		}
		return fmt.Errorf("approval prompt failed: %w", err)
	}
	if decision.RequestID != uuid.Nil && decision.RequestID != req.ID {
		return fmt.Errorf("approval decision requestId %s does not match request %s", decision.RequestID, req.ID)
	}
	if !decision.Approved {
		return fmt.Errorf("%w: %s", ErrApprovalDenied, req.Summary)
	}

	scope := decision.Scope
	if scope == "" {
		scope = domain.ApprovalOnce
	}
	switch scope {
	case domain.ApprovalOnce:
		return nil
	case domain.ApprovalHour:
		_, err := m.AllowForAnHour(req.Client)
		return err
	case domain.ApprovalAlways:
		_, err := m.AllowAlways(ctx, req.Client)
		return err
	default:
		return fmt.Errorf("%w: invalid approval scope %q", ErrInvalidArguments, scope)
	}
}

// AllowForAnHour grants client a 1-hour approval window on this device.
func (m *ApprovalManager) AllowForAnHour(client string) (domain.MCPApproval, error) {
	client = strings.TrimSpace(client)
	if client == "" {
		return domain.MCPApproval{}, fmt.Errorf("%w: client must not be empty", ErrInvalidArguments)
	}
	now := m.now().UTC()
	exp := now.Add(ApprovalHourDuration)
	rec := domain.MCPApproval{
		ID:        uuid.New(),
		Client:    client,
		Scope:     domain.ApprovalHour,
		GrantedAt: now,
		ExpiresAt: &exp,
	}
	if err := rec.Validate(); err != nil {
		return domain.MCPApproval{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, rec)
	return rec, nil
}

// AllowAlways grants client a persistent device-local approval until revoked.
func (m *ApprovalManager) AllowAlways(ctx context.Context, client string) (domain.MCPApproval, error) {
	client = strings.TrimSpace(client)
	if client == "" {
		return domain.MCPApproval{}, fmt.Errorf("%w: client must not be empty", ErrInvalidArguments)
	}
	now := m.now().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, existing := range m.records {
		if existing.Client == client && existing.Scope == domain.ApprovalAlways && !existing.Revoked {
			return existing, nil
		}
	}

	rec := domain.MCPApproval{
		ID:        uuid.New(),
		Client:    client,
		Scope:     domain.ApprovalAlways,
		GrantedAt: now,
	}
	if err := rec.Validate(); err != nil {
		return domain.MCPApproval{}, err
	}

	next := append(append([]domain.MCPApproval(nil), m.records...), rec)
	if m.store != nil {
		if err := m.store.SaveApprovals(ctx, persistentApprovals(next)); err != nil {
			return domain.MCPApproval{}, fmt.Errorf("persist always approval: %w", err)
		}
	}
	m.records = next
	return rec, nil
}

// Revoke revokes all active approvals (both always and hour) for client.
func (m *ApprovalManager) Revoke(ctx context.Context, client string) error {
	client = strings.TrimSpace(client)
	if client == "" {
		return fmt.Errorf("%w: client must not be empty", ErrInvalidArguments)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	next := make([]domain.MCPApproval, len(m.records))
	copy(next, m.records)
	for i := range next {
		if next[i].Client == client {
			next[i].Revoked = true
		}
	}
	if m.store != nil {
		if err := m.store.SaveApprovals(ctx, persistentApprovals(next)); err != nil {
			return fmt.Errorf("persist revoked approvals: %w", err)
		}
	}
	m.records = next
	return nil
}

// AlwaysAllowedClients returns sorted client names with active "always" approvals.
func (m *ApprovalManager) AlwaysAllowedClients() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[string]struct{})
	for _, rec := range m.records {
		if rec.Scope == domain.ApprovalAlways && !rec.Revoked {
			seen[rec.Client] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// ListApprovals returns a snapshot copy of all recorded approvals.
func (m *ApprovalManager) ListApprovals() []domain.MCPApproval {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]domain.MCPApproval, len(m.records))
	for i, rec := range m.records {
		cp := rec
		if rec.ExpiresAt != nil {
			t := *rec.ExpiresAt
			cp.ExpiresAt = &t
		}
		out[i] = cp
	}
	return out
}

// persistentApprovals filters non-revoked "always" approvals for durable storage.
func persistentApprovals(all []domain.MCPApproval) []domain.MCPApproval {
	out := make([]domain.MCPApproval, 0, len(all))
	for _, rec := range all {
		if rec.Scope == domain.ApprovalAlways && !rec.Revoked {
			out = append(out, rec)
		}
	}
	return out
}
