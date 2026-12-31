//go:build !windows

package ssh

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

func dialSSHAgent() (net.Conn, error) {
	sock := strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
	if sock == "" {
		return nil, fmt.Errorf("SSH_AUTH_SOCK is not set")
	}
	if !filepath.IsAbs(sock) {
		return nil, fmt.Errorf("SSH_AUTH_SOCK must be an absolute path")
	}
	clean := filepath.Clean(sock)
	var d net.Dialer
	return d.DialContext(context.Background(), "unix", clean) // #nosec G704 -- SSH_AUTH_SOCK is the local user's POSIX SSH agent Unix socket path.
}
