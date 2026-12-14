package domain

import (
	"fmt"
	"maps"
	"strings"

	"github.com/google/uuid"
)

// ForwardOrientation defines SSH tunnel direction (matches RDPortForward.ForwardOrientation).
type ForwardOrientation string

const (
	ForwardLocal  ForwardOrientation = "Local"
	ForwardRemote ForwardOrientation = "Remote"
)

// PortForward represents an SSH local (-L) or remote (-R) port forwarding rule.
type PortForward struct {
	ID                 uuid.UUID          `json:"id"`
	ForwardOrientation ForwardOrientation `json:"forwardOrientation"`
	BindPort           int                `json:"bindPort"`
	TargetHost         string             `json:"targetHost"`
	TargetPort         int                `json:"targetPort"`
	UsingMachine       *uuid.UUID         `json:"usingMachine,omitempty"`
	Attachment         map[string]string  `json:"attachment"`
}

// Validate checks PortForward invariants fail-fast.
func (p PortForward) Validate() error {
	if p.ID == uuid.Nil {
		return fmt.Errorf("%w: portForward id must not be nil", ErrValidation)
	}
	if p.ForwardOrientation != ForwardLocal && p.ForwardOrientation != ForwardRemote {
		return fmt.Errorf("%w: portForward %s invalid orientation %q", ErrValidation, p.ID, p.ForwardOrientation)
	}
	if p.BindPort < 1 || p.BindPort > 65535 {
		return fmt.Errorf("%w: portForward %s bindPort %d out of range [1, 65535]", ErrValidation, p.ID, p.BindPort)
	}
	if strings.TrimSpace(p.TargetHost) == "" {
		return fmt.Errorf("%w: portForward %s targetHost must not be empty", ErrValidation, p.ID)
	}
	if p.TargetPort < 1 || p.TargetPort > 65535 {
		return fmt.Errorf("%w: portForward %s targetPort %d out of range [1, 65535]", ErrValidation, p.ID, p.TargetPort)
	}
	if p.UsingMachine == nil || *p.UsingMachine == uuid.Nil {
		return fmt.Errorf("%w: portForward %s usingMachine must be set", ErrValidation, p.ID)
	}
	return nil
}

// ShortDescription formats a concise route summary.
func (p PortForward) ShortDescription(machineName string) string {
	name := strings.TrimSpace(machineName)
	if name == "" {
		name = "Unknown"
	}
	switch p.ForwardOrientation {
	case ForwardLocal:
		return fmt.Sprintf("localhost:%d -%s-> %s:%d", p.BindPort, name, p.TargetHost, p.TargetPort)
	case ForwardRemote:
		return fmt.Sprintf("%s:%d -localhost-> %s:%d", name, p.BindPort, p.TargetHost, p.TargetPort)
	default:
		return fmt.Sprintf("invalid(%s)", p.ForwardOrientation)
	}
}

// SyncID implements SyncItem[PortForward].
func (p PortForward) SyncID() uuid.UUID { return p.ID }

// SyncContent returns a normalized copy for sync hashing.
func (p PortForward) SyncContent() PortForward {
	cp := p
	if p.Attachment != nil {
		cp.Attachment = maps.Clone(p.Attachment)
	}
	return cp
}

// ArrivingOver adopts a remote PortForward verbatim.
func (p PortForward) ArrivingOver(_ *PortForward) PortForward {
	return p.SyncContent()
}
