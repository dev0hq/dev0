//go:build !windows

package ssh

import (
	"fmt"
	"net"
	"os"
	"strings"
)

func dialSSHAgent() (net.Conn, error) {
	sock := strings.TrimSpace(os.Getenv("SSH_AUTH_SOCK"))
	if sock == "" {
		return nil, fmt.Errorf("SSH_AUTH_SOCK is not set")
	}
	return net.Dial("unix", sock)
}
