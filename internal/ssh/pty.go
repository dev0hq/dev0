package ssh

import (
	"fmt"
	"io"
	"sync"

	xssh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type ptySession struct {
	id        string
	hostID    string
	session   *xssh.Session
	stdin     io.WriteCloser
	writeMu   sync.Mutex
	closeOnce sync.Once
}

func clampPTYDimensions(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	} else if cols < 20 {
		cols = 20
	} else if cols > 500 {
		cols = 500
	}
	if rows <= 0 {
		rows = 28
	} else if rows < 5 {
		rows = 5
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}

func (ps *ptySession) close() {
	ps.closeOnce.Do(func() {
		if ps.stdin != nil {
			_ = ps.stdin.Close()
		}
		if ps.session != nil {
			_ = ps.session.Close()
		}
	})
}

// StartPTY opens an interactive SSH shell with PTY allocation and streams output via onData.
func (m *Manager) StartPTY(sessionID, hostID string, cols, rows int, onData func(string), onExit func(error)) error {
	cols, rows = clampPTYDimensions(cols, rows)
	m.ptyMu.Lock()
	if m.ptySessions == nil {
		m.ptySessions = make(map[string]*ptySession)
	}
	_, replacing := m.ptySessions[sessionID]
	if !replacing && len(m.ptySessions) >= maxSSHPtySessions {
		m.ptyMu.Unlock()
		return fmt.Errorf("maximum active SSH PTY sessions (%d) reached", maxSSHPtySessions)
	}
	m.ptyMu.Unlock()

	entry, err := m.connectEntry(hostID, make(map[string]bool))
	if err != nil {
		return err
	}
	sess, err := entry.client.NewSession()
	if err != nil {
		return err
	}
	if entry.forwardAgent {
		if ferr := agent.RequestAgentForwarding(sess); ferr != nil {
			_ = sess.Close()
			return fmt.Errorf("request SSH agent forwarding: %w", ferr)
		}
	}
	modes := xssh.TerminalModes{
		xssh.ECHO:          1,
		xssh.TTY_OP_ISPEED: 14400,
		xssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		_ = sess.Close()
		return err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		_ = sess.Close()
		return err
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = sess.Close()
		return err
	}
	if err := sess.Shell(); err != nil {
		_ = stdin.Close()
		_ = sess.Close()
		return err
	}

	ps := &ptySession{id: sessionID, hostID: hostID, session: sess, stdin: stdin}
	m.ptyMu.Lock()
	if m.ptySessions == nil {
		m.ptySessions = make(map[string]*ptySession)
	}
	old := m.ptySessions[sessionID]
	m.ptySessions[sessionID] = ps
	m.ptyMu.Unlock()
	if old != nil {
		old.close()
	}

	pipeReader := func(r io.Reader) {
		buf := make([]byte, 4096)
		for {
			n, rerr := r.Read(buf)
			if n > 0 && onData != nil {
				onData(string(buf[:n]))
			}
			if rerr != nil {
				return
			}
		}
	}
	go pipeReader(stdout)
	go pipeReader(stderr)
	go func() {
		waitErr := sess.Wait()
		ps.close()
		m.ptyMu.Lock()
		if m.ptySessions[sessionID] == ps {
			delete(m.ptySessions, sessionID)
		}
		m.ptyMu.Unlock()
		if onExit != nil {
			onExit(waitErr)
		}
	}()
	return nil
}

// WritePTY sends keystrokes or pasted text to an active SSH PTY session.
func (m *Manager) WritePTY(sessionID, data string) error {
	m.ptyMu.Lock()
	ps := m.ptySessions[sessionID]
	m.ptyMu.Unlock()
	if ps == nil {
		return fmt.Errorf("SSH PTY session %q not active", sessionID)
	}
	ps.writeMu.Lock()
	defer ps.writeMu.Unlock()
	_, err := ps.stdin.Write([]byte(data))
	return err
}

// ResizePTY updates the remote terminal dimensions.
func (m *Manager) ResizePTY(sessionID string, cols, rows int) error {
	m.ptyMu.Lock()
	ps := m.ptySessions[sessionID]
	m.ptyMu.Unlock()
	if ps == nil {
		return nil
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cols, rows = clampPTYDimensions(cols, rows)
	ps.writeMu.Lock()
	defer ps.writeMu.Unlock()
	return ps.session.WindowChange(rows, cols)
}

// ClosePTY closes an active SSH PTY session.
func (m *Manager) ClosePTY(sessionID string) {
	m.ptyMu.Lock()
	ps := m.ptySessions[sessionID]
	delete(m.ptySessions, sessionID)
	m.ptyMu.Unlock()
	if ps != nil {
		ps.close()
	}
}

func (m *Manager) closePTYsForHost(hostID string) {
	m.ptyMu.Lock()
	var list []*ptySession
	for id, ps := range m.ptySessions {
		if ps.hostID == hostID {
			list = append(list, ps)
			delete(m.ptySessions, id)
		}
	}
	m.ptyMu.Unlock()
	for _, ps := range list {
		ps.close()
	}
}

func (m *Manager) closeAllPTYs() {
	m.ptyMu.Lock()
	list := make([]*ptySession, 0, len(m.ptySessions))
	for id, ps := range m.ptySessions {
		list = append(list, ps)
		delete(m.ptySessions, id)
	}
	m.ptyMu.Unlock()
	for _, ps := range list {
		ps.close()
	}
}
