package mcp

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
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
	// approvalTokenBindingSep separates a persisted client name from its SHA-256 token hash.
	approvalTokenBindingSep = "#token-sha256:"
)

// ApprovalManager enforces device-local per-action user approvals (once, hour, always).
// Approvals are strictly device-local and never synced across devices.
//
// Security model:
//   - Local transport peer authentication (same-UID LOCAL_PEERCRED/SO_PEERCRED on Unix;
//     owner-only NTFS DACL + random bearer token on Windows) authenticates the OS user.
//   - The default/fallback client name ("Agent") is never allowed to persist "hour" or "always"
//     approvals.
//   - "hour" approvals are bound strictly to the approved connection's Session.ID(), so a
//     second connection claiming the same self-declared clientInfo.name cannot reuse them.
//   - "always" approvals support per-client verification token binding (via initialize
//     clientInfo.token / _meta.clientToken). When a client grants "always" with a token,
//     subsequent connections must present the matching token; when RequireClientTokenForAlways
//     is enabled, "always" cannot be persisted or reused without a token. Without a token,
//     "always" relies on the local same-OS-user transport trust boundary for standard MCP
//     clients (such as Claude Code and Codex) that only send clientInfo.name.
type ApprovalManager struct {
	mu                    sync.RWMutex
	approver              Approver
	store                 ApprovalStore
	timeout               time.Duration
	now                   func() time.Time
	records               []domain.MCPApproval
	hourSessions          map[uuid.UUID]uuid.UUID
	alwaysTokens          map[string][32]byte
	recordTokens          map[uuid.UUID][32]byte
	requireTokenForAlways bool
}

func isReservedDefaultClient(client string) bool {
	trimmed := strings.TrimSpace(client)
	return trimmed == "" || strings.EqualFold(trimmed, DefaultClientName)
}

func isInvalidApprovalClient(client string) bool {
	trimmed := strings.TrimSpace(client)
	return isReservedDefaultClient(trimmed) || strings.Contains(trimmed, approvalTokenBindingSep)
}

func encodePersistedClient(client string, tokHash [32]byte, hasTok bool) string {
	if !hasTok {
		return client
	}
	return client + approvalTokenBindingSep + hex.EncodeToString(tokHash[:])
}

func decodePersistedClient(raw string) (client string, tokHash [32]byte, hasTok bool, err error) {
	idx := strings.Index(raw, approvalTokenBindingSep)
	if idx < 0 {
		return strings.TrimSpace(raw), [32]byte{}, false, nil
	}
	name := strings.TrimSpace(raw[:idx])
	hexPart := strings.TrimSpace(raw[idx+len(approvalTokenBindingSep):])
	if name == "" || strings.Contains(name, approvalTokenBindingSep) {
		return "", [32]byte{}, false, fmt.Errorf("malformed token-bound client name %q", raw)
	}
	if len(hexPart) != 64 {
		return "", [32]byte{}, false, fmt.Errorf("malformed token binding hash length for client %q", name)
	}
	decoded, err := hex.DecodeString(hexPart)
	if err != nil || len(decoded) != 32 {
		return "", [32]byte{}, false, fmt.Errorf("malformed token binding hex for client %q", name)
	}
	copy(tokHash[:], decoded)
	return name, tokHash, true, nil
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
		approver:     approver,
		store:        store,
		timeout:      timeout,
		now:          now,
		hourSessions: make(map[uuid.UUID]uuid.UUID),
		alwaysTokens: make(map[string][32]byte),
		recordTokens: make(map[uuid.UUID][32]byte),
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
			client, tokHash, hasTok, err := decodePersistedClient(rec.Client)
			if err != nil {
				return nil, fmt.Errorf("invalid persisted mcp approval binding: %w", err)
			}
			// Never activate legacy/tampered approvals for the default fallback "Agent" name.
			if isReservedDefaultClient(client) {
				continue
			}
			rec.Client = client
			m.records = append(m.records, rec)
			if hasTok && rec.Scope == domain.ApprovalAlways && !rec.Revoked {
				m.recordTokens[rec.ID] = tokHash
				m.alwaysTokens[client] = tokHash
			}
		}
	}
	return m, nil
}

// SetRequireClientTokenForAlways configures whether "always" approvals require an explicit
// per-client verification token from initialize before they can be persisted or reused.
func (m *ApprovalManager) SetRequireClientTokenForAlways(required bool) {
	m.mu.Lock()
	m.requireTokenForAlways = required
	m.mu.Unlock()
}

// IsAllowed reports whether client currently has an active non-revoked unbound approval.
// Session-bound "hour" approvals and token-bound "always" approvals are only matched via
// IsAllowedForSession.
func (m *ApprovalManager) IsAllowed(client string) bool {
	client = strings.TrimSpace(client)
	if isInvalidApprovalClient(client) {
		return false
	}
	now := m.now().UTC()
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rec := range m.records {
		if rec.Client != client || !rec.IsActive(now) {
			continue
		}
		switch rec.Scope {
		case domain.ApprovalHour:
			// Only match hour records not bound to a specific connection session.
			if m.hourSessions[rec.ID] == uuid.Nil {
				return true
			}
		case domain.ApprovalAlways:
			if m.requireTokenForAlways {
				continue
			}
			if _, bound := m.recordTokens[rec.ID]; bound {
				continue
			}
			if _, bound := m.alwaysTokens[client]; bound {
				continue
			}
			return true
		}
	}
	return false
}

// IsAllowedForSession reports whether session currently has an active approval for client.
// "hour" approvals only match the exact Session.ID() that was approved; token-bound "always"
// approvals only match sessions presenting the matching per-client token.
func (m *ApprovalManager) IsAllowedForSession(session *Session, client string) bool {
	client = strings.TrimSpace(client)
	if isInvalidApprovalClient(client) || session == nil || !session.IsInitialized() {
		return false
	}
	sessionID := session.ID()
	tokHash, hasTok := session.ClientTokenHash()
	now := m.now().UTC()

	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rec := range m.records {
		if rec.Client != client || !rec.IsActive(now) {
			continue
		}
		switch rec.Scope {
		case domain.ApprovalHour:
			if sessionID != uuid.Nil && m.hourSessions[rec.ID] == sessionID {
				return true
			}
		case domain.ApprovalAlways:
			if expectedHash, bound := m.recordTokens[rec.ID]; bound {
				if hasTok && subtle.ConstantTimeCompare(tokHash[:], expectedHash[:]) == 1 {
					return true
				}
				continue
			}
			if expectedHash, bound := m.alwaysTokens[client]; bound {
				if hasTok && subtle.ConstantTimeCompare(tokHash[:], expectedHash[:]) == 1 {
					return true
				}
				continue
			}
			if m.requireTokenForAlways {
				continue
			}
			return true
		}
	}
	return false
}

// Require checks whether client is already approved; otherwise prompts the user via Approver.
func (m *ApprovalManager) Require(ctx context.Context, req domain.MCPApprovalRequest) error {
	return m.require(ctx, nil, req)
}

// RequireForSession checks whether session is already approved; otherwise prompts the user via Approver
// and binds any resulting "hour" approval strictly to session.ID() (and any "always" approval to
// session's per-client token when provided).
func (m *ApprovalManager) RequireForSession(ctx context.Context, session *Session, req domain.MCPApprovalRequest) error {
	return m.require(ctx, session, req)
}

func (m *ApprovalManager) require(ctx context.Context, session *Session, req domain.MCPApprovalRequest) error {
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

	if session != nil {
		if m.IsAllowedForSession(session, req.Client) {
			return nil
		}
	} else if m.IsAllowed(req.Client) {
		return nil
	}

	m.mu.RLock()
	approver := m.approver
	timeout := m.timeout
	requireTok := m.requireTokenForAlways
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
		// Never store or cache "hour" approvals for the default/fallback "Agent" name or forged markers.
		if isInvalidApprovalClient(req.Client) {
			return nil
		}
		sessionID := uuid.Nil
		if session != nil {
			sessionID = session.ID()
		}
		_, err := m.allowForAnHourSession(sessionID, req.Client)
		return err
	case domain.ApprovalAlways:
		// Never persist "always" approvals for the default/fallback "Agent" name or forged markers.
		if isInvalidApprovalClient(req.Client) {
			return nil
		}
		var tokHash [32]byte
		var hasTok bool
		if session != nil {
			tokHash, hasTok = session.ClientTokenHash()
		}
		if requireTok && !hasTok {
			// Strict token mode: approve this single call without persisting an unbound always grant.
			return nil
		}
		_, err := m.allowAlwaysWithToken(ctx, req.Client, tokHash, hasTok)
		return err
	default:
		return fmt.Errorf("%w: invalid approval scope %q", ErrInvalidArguments, scope)
	}
}

// AllowForAnHour grants client an unbound 1-hour approval window on this device.
// Refuses empty or default ("Agent") client names.
func (m *ApprovalManager) AllowForAnHour(client string) (domain.MCPApproval, error) {
	return m.allowForAnHourSession(uuid.Nil, client)
}

func (m *ApprovalManager) allowForAnHourSession(sessionID uuid.UUID, client string) (domain.MCPApproval, error) {
	client = strings.TrimSpace(client)
	if isInvalidApprovalClient(client) {
		return domain.MCPApproval{}, fmt.Errorf("%w: client %q cannot be granted hour approval", ErrInvalidArguments, client)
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
	if sessionID != uuid.Nil {
		m.hourSessions[rec.ID] = sessionID
	}
	return rec, nil
}

// AllowAlways grants client a persistent device-local approval until revoked.
// Refuses empty or default ("Agent") client names.
func (m *ApprovalManager) AllowAlways(ctx context.Context, client string) (domain.MCPApproval, error) {
	return m.allowAlwaysWithToken(ctx, client, [32]byte{}, false)
}

func (m *ApprovalManager) allowAlwaysWithToken(ctx context.Context, client string, tokenHash [32]byte, hasToken bool) (domain.MCPApproval, error) {
	client = strings.TrimSpace(client)
	if isInvalidApprovalClient(client) {
		return domain.MCPApproval{}, fmt.Errorf("%w: client %q cannot be granted always approval", ErrInvalidArguments, client)
	}
	now := m.now().UTC()

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, existing := range m.records {
		if existing.Client == client && existing.Scope == domain.ApprovalAlways && !existing.Revoked {
			if hasToken {
				nextRecTokens := maps.Clone(m.recordTokens)
				nextAlwaysTokens := maps.Clone(m.alwaysTokens)
				nextRecTokens[existing.ID] = tokenHash
				nextAlwaysTokens[client] = tokenHash
				if m.store != nil {
					if err := m.store.SaveApprovals(ctx, persistentApprovals(m.records, nextRecTokens, nextAlwaysTokens)); err != nil {
						return domain.MCPApproval{}, fmt.Errorf("persist always approval token binding: %w", err)
					}
				}
				m.recordTokens = nextRecTokens
				m.alwaysTokens = nextAlwaysTokens
			}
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
	nextRecTokens := maps.Clone(m.recordTokens)
	nextAlwaysTokens := maps.Clone(m.alwaysTokens)
	if hasToken {
		nextRecTokens[rec.ID] = tokenHash
		nextAlwaysTokens[client] = tokenHash
	}
	if m.store != nil {
		if err := m.store.SaveApprovals(ctx, persistentApprovals(next, nextRecTokens, nextAlwaysTokens)); err != nil {
			return domain.MCPApproval{}, fmt.Errorf("persist always approval: %w", err)
		}
	}
	m.records = next
	m.recordTokens = nextRecTokens
	m.alwaysTokens = nextAlwaysTokens
	return rec, nil
}

// Revoke revokes all active approvals (both always and hour) for client.
func (m *ApprovalManager) Revoke(ctx context.Context, client string) error {
	client = strings.TrimSpace(client)
	if client == "" {
		return fmt.Errorf("%w: client must not be empty", ErrInvalidArguments)
	}
	if decoded, _, hasTok, err := decodePersistedClient(client); err == nil && hasTok {
		client = decoded
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	next := make([]domain.MCPApproval, len(m.records))
	copy(next, m.records)
	nextRecTokens := maps.Clone(m.recordTokens)
	nextAlwaysTokens := maps.Clone(m.alwaysTokens)
	for i := range next {
		if next[i].Client == client {
			next[i].Revoked = true
			delete(nextRecTokens, next[i].ID)
		}
	}
	delete(nextAlwaysTokens, client)
	if m.store != nil {
		if err := m.store.SaveApprovals(ctx, persistentApprovals(next, nextRecTokens, nextAlwaysTokens)); err != nil {
			return fmt.Errorf("persist revoked approvals: %w", err)
		}
	}
	for _, rec := range next {
		if rec.Client == client {
			delete(m.hourSessions, rec.ID)
		}
	}
	m.recordTokens = nextRecTokens
	m.alwaysTokens = nextAlwaysTokens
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

// persistentApprovals filters non-revoked "always" approvals for durable storage,
// preserving any per-client token binding hash so restarts never downgrade token-bound approvals.
func persistentApprovals(all []domain.MCPApproval, recordTokens map[uuid.UUID][32]byte, alwaysTokens map[string][32]byte) []domain.MCPApproval {
	out := make([]domain.MCPApproval, 0, len(all))
	for _, rec := range all {
		if rec.Scope == domain.ApprovalAlways && !rec.Revoked {
			cp := rec
			if tokHash, ok := recordTokens[rec.ID]; ok {
				cp.Client = encodePersistedClient(rec.Client, tokHash, true)
			} else if tokHash, ok := alwaysTokens[rec.Client]; ok {
				cp.Client = encodePersistedClient(rec.Client, tokHash, true)
			}
			out = append(out, cp)
		}
	}
	return out
}
