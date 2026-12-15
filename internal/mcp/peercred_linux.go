//go:build linux && !android

package mcp

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyPeerUID checks the Unix domain socket peer's UID using SO_PEERCRED on Linux
// and rejects any process not owned by the current effective UID.
func verifyPeerUID(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("%w: syscall conn: %w", ErrUnauthorizedPeer, err)
	}
	var (
		cred    *unix.Ucred
		sockErr error
	)
	if ctrlErr := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); ctrlErr != nil {
		return fmt.Errorf("%w: control: %w", ErrUnauthorizedPeer, ctrlErr)
	}
	if sockErr != nil {
		return fmt.Errorf("%w: SO_PEERCRED: %w", ErrUnauthorizedPeer, sockErr)
	}
	if cred == nil {
		return fmt.Errorf("%w: empty SO_PEERCRED response", ErrUnauthorizedPeer)
	}
	if cred.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%w: peer uid %d does not match process euid %d", ErrUnauthorizedPeer, cred.Uid, os.Geteuid())
	}
	return nil
}
