package state

import (
	"context"
	"errors"
	"net"
	"slices"
	"time"

	tssh "github.com/delete-cloud/tamigo/internal/ssh"
)

const diagnosticLimit = 200

// recordDiagnostic may be called from a dial worker. Use only constant event
// names and internal status enums here. Raw errors can contain credentials,
// proxy commands, hostnames, and paths. This log never enters the vault.
func (s *AppState) recordDiagnostic(component, event string) {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	old := s.diagnostics
	lines := make([]string, min(len(old)+1, diagnosticLimit))
	lines[0] = time.Now().UTC().Format("2006-01-02 15:04:05.000Z") + "  " + component + "  " + event
	copy(lines[1:], old)
	s.diagnostics = lines
}

func (s *AppState) recordConnection(component string, err error) {
	s.recordDiagnostic(component, connectionResult(err))
}

// Diagnostics returns a snapshot ordered newest first.
func (s *AppState) Diagnostics() []string {
	s.diagnosticMu.Lock()
	defer s.diagnosticMu.Unlock()
	return slices.Clone(s.diagnostics)
}

func connectionResult(err error) string {
	var dns *net.DNSError
	var network net.Error
	switch {
	case err == nil:
		return "connected"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, tssh.ErrHostKeyMismatch):
		return "host key mismatch"
	case errors.Is(err, tssh.ErrHostKeyUnknown):
		return "unknown host key"
	case errors.Is(err, tssh.ErrNoAuthMethods):
		return "missing credentials"
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.As(err, &dns):
		return "name lookup failed"
	case network != nil:
		return "network error"
	default:
		return "connection failed"
	}
}
