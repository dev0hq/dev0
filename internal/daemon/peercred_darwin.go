//go:build darwin || freebsd || dragonfly

package daemon

import (
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// verifyUnixPeerUID validates the connected Unix socket peer's UID matches os.Getuid()
// via LOCAL_PEERCRED on macOS and BSD.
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
		cred    *unix.Xucred
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return fmt.Errorf("%w: unix peer control: %v", ErrUnauthorizedPeer, err)
	}
	if sockErr != nil {
		return fmt.Errorf("%w: LOCAL_PEERCRED failed: %v", ErrUnauthorizedPeer, sockErr)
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
