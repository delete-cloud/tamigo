//go:build ios || android

package ssh

import (
	"context"
	"net"
)

// ValidateProxyCommand returns ErrProxyUnsupported on mobile platforms.
func ValidateProxyCommand(_, _ string) error {
	return ErrProxyUnsupported
}

// ExpandProxyCommand returns ErrProxyUnsupported on mobile platforms.
func ExpandProxyCommand(_, _ string, _ int) (string, error) {
	return "", ErrProxyUnsupported
}

func dialProxyCommand(_ context.Context, _, _ string, _ int) (net.Conn, error) {
	return nil, ErrProxyUnsupported
}
