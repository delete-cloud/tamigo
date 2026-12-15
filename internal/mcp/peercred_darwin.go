//go:build darwin && !ios

package mcp

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// darwinXucredVersion matches XUCRED_VERSION (0) from Darwin <sys/ucred.h>.
const darwinXucredVersion uint32 = 0

// verifyPeerUID checks the Unix domain socket peer's effective UID using LOCAL_PEERCRED
// (the Darwin kernel mechanism underlying getpeereid), verifying XUCRED_VERSION and
// rejecting any other user (including root).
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
	return validateDarwinXucred(cred, uint32(os.Geteuid()))
}

func validateDarwinXucred(cred *unix.Xucred, expectedUID uint32) error {
	if cred == nil {
		return fmt.Errorf("%w: empty LOCAL_PEERCRED response", ErrUnauthorizedPeer)
	}
	if cred.Version != darwinXucredVersion {
		return fmt.Errorf("%w: unexpected XUCRED_VERSION %d (want %d)", ErrUnauthorizedPeer, cred.Version, darwinXucredVersion)
	}
	if cred.Uid != expectedUID {
		return fmt.Errorf("%w: peer uid %d does not match process euid %d", ErrUnauthorizedPeer, cred.Uid, expectedUID)
	}
	return nil
}
