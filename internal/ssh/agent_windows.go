//go:build windows

package ssh

import (
	"fmt"
	"net"
	"os"
	"time"
)

type pipeConn struct {
	*os.File
}

func (p *pipeConn) LocalAddr() net.Addr                { return pipeAddr("local") }
func (p *pipeConn) RemoteAddr() net.Addr               { return pipeAddr("openssh-ssh-agent") }
func (p *pipeConn) SetDeadline(_ time.Time) error      { return nil }
func (p *pipeConn) SetReadDeadline(_ time.Time) error  { return nil }
func (p *pipeConn) SetWriteDeadline(_ time.Time) error { return nil }

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

func dialSSHAgent() (net.Conn, error) {
	pipePath := `\\.\pipe\openssh-ssh-agent`
	f, err := os.OpenFile(pipePath, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("connect Windows OpenSSH agent (%s): %w", pipePath, err)
	}
	return &pipeConn{File: f}, nil
}
