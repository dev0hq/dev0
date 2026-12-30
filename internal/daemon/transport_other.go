//go:build !windows

package daemon

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	unixMaxSocketPathLen = 104
	staleProbeTimeout    = 100 * time.Millisecond
)

// DefaultEndpoint returns the per-user Unix domain socket path under XDG_RUNTIME_DIR
// (when owned by the current UID) or os.TempDir()/dev0-<uid>/dev0d.sock.
func DefaultEndpoint() (string, error) {
	uid := os.Getuid()
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" && filepath.IsAbs(xdg) {
		if info, err := os.Lstat(filepath.Clean(xdg)); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 { // #nosec G703 -- XDG_RUNTIME_DIR is a standard OS env var checked for abs path, real dir, owner UID, and 0700 perms.
			if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid && info.Mode().Perm()&0o077 == 0 {
				cand := filepath.Join(xdg, "dev0", "dev0d.sock")
				if len(cand) <= unixMaxSocketPathLen {
					return cand, nil
				}
			}
		}
	}
	cand := filepath.Join(os.TempDir(), fmt.Sprintf("dev0-%d", uid), "dev0d.sock")
	if err := ValidateEndpoint(cand); err != nil {
		return "", err
	}
	return cand, nil
}

// ValidateEndpoint checks that endpoint is a safe, absolute Unix domain socket path.
func ValidateEndpoint(endpoint string) error {
	if endpoint == "" || hasControlChars(endpoint) {
		return fmt.Errorf("%w: empty path or control chars", ErrEndpointInvalid)
	}
	if len(endpoint) > unixMaxSocketPathLen {
		return fmt.Errorf("%w: socket path exceeds %d bytes", ErrEndpointInvalid, unixMaxSocketPathLen)
	}
	if !filepath.IsAbs(endpoint) {
		return fmt.Errorf("%w: socket path must be absolute", ErrEndpointInvalid)
	}
	for _, seg := range strings.Split(filepath.ToSlash(endpoint), "/") {
		if seg == ".." {
			return fmt.Errorf("%w: socket path must not contain traversal segments", ErrEndpointInvalid)
		}
	}
	clean := filepath.Clean(endpoint)
	if clean == "/" || clean == "." {
		return fmt.Errorf("%w: invalid socket path %q", ErrEndpointInvalid, endpoint)
	}
	return nil
}

// Listen creates a per-user Unix domain socket (mode 0600) inside a 0700 directory
// owned by the current UID, safely removing stale sockets after a liveness probe.
func Listen(endpoint string) (net.Listener, error) {
	if err := ValidateEndpoint(endpoint); err != nil {
		return nil, err
	}
	clean := filepath.Clean(endpoint)
	dir := filepath.Dir(clean)
	if err := ensurePrivateDir(dir); err != nil {
		return nil, err
	}

	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%w: refusing to replace non-socket path %s", ErrEndpointInvalid, clean)
		}
		if err := verifyFileOwnerAndMode(info, 0o077, "socket"); err != nil {
			return nil, err
		}
		// Probe whether another live daemon is accepting on the socket before unlinking.
		d := net.Dialer{Timeout: staleProbeTimeout}
		if conn, dErr := d.DialContext(context.Background(), "unix", clean); dErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: %s", ErrEndpointInUse, clean)
		}
		if rmErr := os.Remove(clean); rmErr != nil && !os.IsNotExist(rmErr) {
			return nil, fmt.Errorf("remove stale socket: %w", rmErr)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", clean)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(clean, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(clean)
		return nil, fmt.Errorf("chmod socket 0600: %w", err)
	}
	return &peerVerifyListener{Listener: ln}, nil
}

type peerVerifyListener struct {
	net.Listener
}

func (l *peerVerifyListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if pErr := verifyUnixPeerUID(conn); pErr != nil {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

// Dial connects to a per-user Unix domain socket after verifying directory and socket ownership.
func Dial(ctx context.Context, endpoint string) (net.Conn, error) {
	if err := ValidateEndpoint(endpoint); err != nil {
		return nil, err
	}
	clean := filepath.Clean(endpoint)
	dir := filepath.Dir(clean)
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: socket parent is not a real directory", ErrUnauthorizedPeer)
	}
	if err := verifyFileOwnerAndMode(dirInfo, 0o077, "socket directory"); err != nil {
		return nil, err
	}
	sockInfo, err := os.Lstat(clean)
	if err != nil {
		return nil, err
	}
	if sockInfo.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("%w: target is not a unix socket", ErrEndpointInvalid)
	}
	if err := verifyFileOwnerAndMode(sockInfo, 0o077, "socket"); err != nil {
		return nil, err
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", clean)
	if err != nil {
		return nil, err
	}
	if pErr := verifyUnixPeerUID(conn); pErr != nil {
		_ = conn.Close()
		return nil, pErr
	}
	return conn, nil
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: socket directory %s is not a real directory", ErrEndpointInvalid, dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("%w: socket directory owned by uid %d (want %d)", ErrUnauthorizedPeer, st.Uid, os.Getuid())
	}
	if err := os.Chmod(dir, 0o700); err != nil { // #nosec G302 -- dir is a real directory requiring execute bit (0700) for per-user Unix socket access.
		return err
	}
	return nil
}

func verifyFileOwnerAndMode(info os.FileInfo, forbidMask os.FileMode, label string) error {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Getuid() {
			return fmt.Errorf("%w: %s owned by uid %d (want %d)", ErrUnauthorizedPeer, label, st.Uid, os.Getuid())
		}
	}
	if perm := info.Mode().Perm(); perm&forbidMask != 0 {
		return fmt.Errorf("%w: %s has overly permissive mode %04o", ErrUnauthorizedPeer, label, perm)
	}
	return nil
}
