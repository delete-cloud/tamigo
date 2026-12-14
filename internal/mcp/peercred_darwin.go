//go:build darwin && !ios

package mcp

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyPeerUID checks the Unix domain socket peer's effective UID using LOCAL_PEERCRED
// (the Darwin kernel mechanism underlying getpeereid) and rejects any other user (including root).
func verifyPeerUID(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("%w: syscall conn: %w", ErrUnauthorizedPeer, err)
	}
	var (
		cred    *unix.Xucred
		sockErr error
	)
	if ctrlErr := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); ctrlErr != nil {
		return fmt.Errorf("%w: control: %w", ErrUnauthorizedPeer, ctrlErr)
	}
	if sockErr != nil {
		return fmt.Errorf("%w: getpeereid/LOCAL_PEERCRED: %w", ErrUnauthorizedPeer, sockErr)
	}
	if cred.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%w: peer uid %d does not match process euid %d", ErrUnauthorizedPeer, cred.Uid, os.Geteuid())
	}
	return nil
}
