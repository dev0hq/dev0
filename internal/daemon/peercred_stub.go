//go:build !windows && !linux && !darwin && !freebsd && !dragonfly

package daemon

import "net"

// verifyUnixPeerUID is a no-op on Unix platforms without SO_PEERCRED / LOCAL_PEERCRED;
// transport_other.go still enforces 0700 directory and 0600 socket ownership checks.
func verifyUnixPeerUID(_ net.Conn) error {
	return nil
}
