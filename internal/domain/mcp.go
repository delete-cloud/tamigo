package domain

import (
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ApprovalScope controls how long a user's MCP tool approval remains valid.
// Approvals are strictly device-local and are NEVER synced across devices.
type ApprovalScope string

const (
	ApprovalOnce   ApprovalScope = "once"
	ApprovalHour   ApprovalScope = "hour"
	ApprovalAlways ApprovalScope = "always"
)

// MCPApproval represents a granted approval for an MCP client on this device.
type MCPApproval struct {
	ID        uuid.UUID     `json:"id"`
	Client    string        `json:"client"`
	Scope     ApprovalScope `json:"scope"`
	GrantedAt time.Time     `json:"grantedAt"`
	ExpiresAt *time.Time    `json:"expiresAt,omitempty"`
	Revoked   bool          `json:"revoked"`
}

// Validate checks MCPApproval invariants fail-fast.
func (a MCPApproval) Validate() error {
	if a.ID == uuid.Nil {
		return fmt.Errorf("%w: mcpApproval id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(a.Client) == "" {
		return fmt.Errorf("%w: mcpApproval %s client must not be empty", ErrValidation, a.ID)
	}
	switch a.Scope {
	case ApprovalOnce, ApprovalAlways:
	case ApprovalHour:
		if a.ExpiresAt == nil || a.ExpiresAt.IsZero() {
			return fmt.Errorf("%w: mcpApproval %s with hour scope requires expiresAt", ErrValidation, a.ID)
		}
	default:
		return fmt.Errorf("%w: mcpApproval %s invalid scope %q", ErrValidation, a.ID, a.Scope)
	}
	if a.GrantedAt.IsZero() {
		return fmt.Errorf("%w: mcpApproval %s grantedAt must not be zero", ErrValidation, a.ID)
	}
	return nil
}

// IsActive reports whether this approval currently authorizes requests at time now.
func (a MCPApproval) IsActive(now time.Time) bool {
	if a.Revoked {
		return false
	}
	switch a.Scope {
	case ApprovalAlways:
		return true
	case ApprovalHour:
		return a.ExpiresAt != nil && now.Before(*a.ExpiresAt)
	default:
		return false
	}
}

// MCPApprovalRequest is presented to the UI when an MCP client invokes a guarded tool.
type MCPApprovalRequest struct {
	ID        uuid.UUID `json:"id"`
	Client    string    `json:"client"`
	Tool      string    `json:"tool"`
	Summary   string    `json:"summary"`
	Detail    string    `json:"detail"`
	Hosts     []string  `json:"hosts,omitempty"`
	HostNames []string  `json:"hostNames,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// MCPApprovalDecision is the user's response to an MCPApprovalRequest.
type MCPApprovalDecision struct {
	RequestID uuid.UUID     `json:"requestId"`
	Approved  bool          `json:"approved"`
	Scope     ApprovalScope `json:"scope,omitempty"`
}
