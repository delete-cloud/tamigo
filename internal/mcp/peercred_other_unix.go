//go:build unix && !darwin && !linux && !ios && !android

package mcp

import (
	"fmt"
	"net"
)

func verifyPeerUID(_ *net.UnixConn) error {
	return fmt.Errorf("%w: peer UID verification is not supported on this Unix platform", ErrUnauthorizedPeer)
}
