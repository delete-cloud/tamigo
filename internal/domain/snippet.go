package domain

import (
	"fmt"
	"maps"
	"strings"

	"github.com/google/uuid"
)

const defaultSnippetIcon = "terminal"

// Snippet represents a reusable shell command template (compatible with Tamio's RDSnippet).
type Snippet struct {
	ID         uuid.UUID         `json:"id"`
	Name       string            `json:"name"`
	Group      string            `json:"group"`
	Code       string            `json:"code"`
	Comment    string            `json:"comment"`
	Attachment map[string]string `json:"attachment"`
}

// Validate checks Snippet invariants fail-fast.
func (s Snippet) Validate() error {
	if s.ID == uuid.Nil {
		return fmt.Errorf("%w: snippet id must not be nil", ErrValidation)
	}
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("%w: snippet %s name must not be empty", ErrValidation, s.ID)
	}
	if strings.TrimSpace(s.Code) == "" {
		return fmt.Errorf("%w: snippet %s code must not be empty", ErrValidation, s.ID)
	}
	return nil
}

// Icon returns the snippet icon name (defaults to "terminal").
func (s Snippet) Icon() string {
	if v := strings.TrimSpace(s.Attachment["sfAvatar"]); v != "" {
		return v
	}
	return defaultSnippetIcon
}

// SetIcon sets or clears the snippet icon name.
func (s *Snippet) SetIcon(name string) {
	if s.Attachment == nil {
		s.Attachment = make(map[string]string)
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		delete(s.Attachment, "sfAvatar")
		return
	}
	s.Attachment["sfAvatar"] = trimmed
}

// MatchesSearch reports whether query matches Name, Group, Code, or Comment.
func (s Snippet) MatchesSearch(query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	for _, f := range []string{s.Name, s.Group, s.Code, s.Comment} {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

// SyncID implements SyncItem[Snippet].
func (s Snippet) SyncID() uuid.UUID { return s.ID }

// SyncContent returns a normalized copy for sync hashing.
func (s Snippet) SyncContent() Snippet {
	cp := s
	if s.Attachment != nil {
		cp.Attachment = maps.Clone(s.Attachment)
	}
	return cp
}

// ArrivingOver adopts a remote Snippet verbatim.
func (s Snippet) ArrivingOver(_ *Snippet) Snippet {
	return s.SyncContent()
}
