//go:build !((darwin && !ios) || (linux && !android) || freebsd || openbsd || netbsd)

package ssh

import "net"

func dialAgent(_ string) (net.Conn, error) {
	return nil, ErrAgentUnsupported
}
