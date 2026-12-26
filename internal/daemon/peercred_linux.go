//go:build linux

package daemon

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyUnixPeerUID validates the connected Unix socket peer's UID matches os.Getuid()
// via SO_PEERCRED on Linux.
func verifyUnixPeerUID(conn net.Conn) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return fmt.Errorf("%w: inspect unix peer fd: %v", ErrUnauthorizedPeer, err)
	}
	var (
		cred    *unix.Ucred
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return fmt.Errorf("%w: unix peer control: %v", ErrUnauthorizedPeer, err)
	}
	if sockErr != nil {
		return fmt.Errorf("%w: SO_PEERCRED failed: %v", ErrUnauthorizedPeer, sockErr)
	}
	if cred == nil || int(cred.Uid) != os.Getuid() {
		uid := -1
		if cred != nil {
			uid = int(cred.Uid)
		}
		return fmt.Errorf("%w: peer uid %d != current uid %d", ErrUnauthorizedPeer, uid, os.Getuid())
	}
	return nil
}
