package ssh

import (
	"errors"
	"fmt"

	"github.com/delete-cloud/tamio-mygo/internal/domain"
)

var (
	// ErrHostKeyMismatch is returned when a server presents a host key that differs
	// from the previously trusted key for that [host]:port.
	ErrHostKeyMismatch = errors.New("ssh: host key mismatch")
	// ErrHostKeyUnknown is returned when a server presents an unseen host key and
	// TrustOnFirstUse is disabled.
	ErrHostKeyUnknown = errors.New("ssh: host key unknown")
	// ErrHostKeyCheckerRequired is returned when Dial is called without a HostKeyChecker.
	ErrHostKeyCheckerRequired = errors.New("ssh: host key checker is required")
	// ErrNoAuthMethods is returned when neither credentials nor "none" auth are configured.
	ErrNoAuthMethods = errors.New("ssh: no authentication methods configured")
	// ErrAgentUnsupported is returned on platforms where SSH agent sockets are unavailable.
	ErrAgentUnsupported = errors.New("ssh: SSH agent is not supported on this platform")
	// ErrProxyUnsupported is returned on platforms where local ProxyCommand execution is unavailable.
	ErrProxyUnsupported = errors.New("ssh: ProxyCommand is not supported on this platform")
	// ErrSessionClosed is returned when operating on a closed PTY or SSH session.
	ErrSessionClosed = errors.New("ssh: session closed")
)

// HostKeyError provides structured details for host-key verification failures.
type HostKeyError struct {
	Host    string
	Port    int
	Saved   *domain.HostKey
	Offered domain.HostKey
	Err     error
}

func (e *HostKeyError) Error() string {
	if errors.Is(e.Err, ErrHostKeyMismatch) {
		if e.Saved != nil {
			return fmt.Sprintf("ssh: host key mismatch for %s:%d (saved %s %s, offered %s %s)",
				e.Host, e.Port, e.Saved.Type, e.Saved.Fingerprint(), e.Offered.Type, e.Offered.Fingerprint())
		}
		return fmt.Sprintf("ssh: host key mismatch for %s:%d (offered %s %s)",
			e.Host, e.Port, e.Offered.Type, e.Offered.Fingerprint())
	}
	return fmt.Sprintf("ssh: host key verification failed for %s:%d (%s %s): %v",
		e.Host, e.Port, e.Offered.Type, e.Offered.Fingerprint(), e.Err)
}

func (e *HostKeyError) Unwrap() error {
	return e.Err
}
