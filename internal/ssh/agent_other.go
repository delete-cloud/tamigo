//go:build ios || android || windows

package ssh

import (
	"io"

	"golang.org/x/crypto/ssh"
)

func connectAgent(_ string) (ssh.AuthMethod, io.Closer, error) {
	return nil, nil, ErrAgentUnsupported
}
