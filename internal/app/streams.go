package app

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/ssh"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	streamFrameData byte = 0x00
	streamFrameCtrl byte = 0x01
)

type ptyControlMsg struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId,omitempty"`
	WorkDir   string `json:"workDir,omitempty"`
	ShellID   string `json:"shellId,omitempty"`
	HostID    string `json:"hostId,omitempty"`
	Cols      int    `json:"cols,omitempty"`
	Rows      int    `json:"rows,omitempty"`
	Code      uint32 `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
}

func sendStreamCtrl(conn *application.StreamConn, msg ptyControlMsg) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	frame := make([]byte, 1+len(raw))
	frame[0] = streamFrameCtrl
	copy(frame[1:], raw)
	_ = conn.Send(frame)
}

func sendStreamData(conn *application.StreamConn, chunk []byte) error {
	if len(chunk) == 0 {
		return nil
	}
	// StreamConn.Send queues without copying and requires an exclusively owned slice.
	frame := make([]byte, 1+len(chunk))
	frame[0] = streamFrameData
	copy(frame[1:], chunk)
	return conn.Send(frame)
}

// RegisterStreams attaches Wails v3 binary/JSON streaming endpoints for ConPTY, SSH PTY, and live logs.
func (a *App) RegisterStreams(w *application.App) {
	if w == nil {
		return
	}
	w.HandleStream("pty:local", a.handleLocalPTYStream)
	w.HandleStream("pty:ssh", a.handleSSHPTYStream)
	w.HandleStream("logs:live", a.handleLogsStream)
	w.HandleStream("redis:pubsub", a.handleRedisPubSubStream)
	w.HandleStream("http:ws", a.handleHTTPWebSocketStream)
	w.HandleStream("http:sse", a.handleHTTPSSEStream)
}

func (a *App) handleLocalPTYStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()

	raw, err := conn.Receive()
	if err != nil || len(raw) < 2 || raw[0] != streamFrameCtrl {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "expected open control frame"})
		return
	}
	var openMsg ptyControlMsg
	if err := json.Unmarshal(raw[1:], &openMsg); err != nil || openMsg.Type != "open" || openMsg.SessionID == "" {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "invalid open request"})
		return
	}

	modAny, ok := a.host.Get("terminal")
	if !ok {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: moduleDisabledError("terminal").Error()})
		return
	}
	tm, ok := modAny.(*TerminalModule)
	if !ok {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "terminal module unavailable"})
		return
	}
	_, stream, deps, err := tm.state()
	if err != nil {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: err.Error()})
		return
	}

	var binDirs []string
	if deps.RuntimeBinDirs != nil {
		binDirs = deps.RuntimeBinDirs()
	}
	env := editors.MergePathEnv(os.Environ(), binDirs)

	sessionID := openMsg.SessionID
	var closeOnce sync.Once
	stopPTY := func() {
		closeOnce.Do(func() {
			stream.Close(sessionID)
		})
	}
	defer stopPTY()

	var writeMu sync.Mutex
	err = stream.StartWithShellBytes(
		sessionID,
		openMsg.WorkDir,
		openMsg.ShellID,
		env,
		openMsg.Cols,
		openMsg.Rows,
		func(chunk []byte) {
			writeMu.Lock()
			_ = sendStreamData(conn, chunk)
			writeMu.Unlock()
		},
		func(code uint32, exitErr error) {
			writeMu.Lock()
			sendStreamCtrl(conn, ptyControlMsg{
				Type:    "exit",
				Code:    code,
				Message: errString(exitErr),
			})
			writeMu.Unlock()
			_ = conn.Close()
		},
	)
	if err != nil {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: err.Error()})
		return
	}

	writeMu.Lock()
	sendStreamCtrl(conn, ptyControlMsg{Type: "ready", SessionID: sessionID})
	writeMu.Unlock()

	for {
		frame, rerr := conn.Receive()
		if rerr != nil || len(frame) == 0 {
			return
		}
		switch frame[0] {
		case streamFrameData:
			if len(frame) > 1 {
				_ = stream.Write(sessionID, string(frame[1:]))
			}
		case streamFrameCtrl:
			var ctrl ptyControlMsg
			if json.Unmarshal(frame[1:], &ctrl) != nil {
				continue
			}
			switch ctrl.Type {
			case "resize":
				_ = stream.Resize(sessionID, ctrl.Cols, ctrl.Rows)
			case "close":
				return
			}
		}
	}
}

func (a *App) handleSSHPTYStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()

	raw, err := conn.Receive()
	if err != nil || len(raw) < 2 || raw[0] != streamFrameCtrl {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "expected open control frame"})
		return
	}
	var openMsg ptyControlMsg
	if err := json.Unmarshal(raw[1:], &openMsg); err != nil || openMsg.Type != "open" || openMsg.SessionID == "" || openMsg.HostID == "" {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "invalid SSH open request"})
		return
	}

	modAny, ok := a.host.Get("ssh")
	if !ok {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: moduleDisabledError("ssh").Error()})
		return
	}
	sm, ok := modAny.(*SSHModule)
	if !ok {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: "ssh module unavailable"})
		return
	}
	mgr, _, err := sm.state()
	if err != nil {
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: err.Error()})
		return
	}

	sessionID := openMsg.SessionID
	var closeOnce sync.Once
	stopPTY := func() {
		closeOnce.Do(func() {
			mgr.ClosePTY(sessionID)
		})
	}
	defer stopPTY()

	var writeMu sync.Mutex
	err = mgr.StartPTY(
		sessionID,
		openMsg.HostID,
		openMsg.Cols,
		openMsg.Rows,
		func(chunk string) {
			writeMu.Lock()
			_ = sendStreamData(conn, []byte(chunk))
			writeMu.Unlock()
		},
		func(exitErr error) {
			writeMu.Lock()
			sendStreamCtrl(conn, ptyControlMsg{
				Type:    "exit",
				Message: errString(exitErr),
			})
			writeMu.Unlock()
			_ = conn.Close()
		},
	)
	if err != nil {
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			err = encodeTOFUError(unk)
		}
		sendStreamCtrl(conn, ptyControlMsg{Type: "error", Message: err.Error()})
		return
	}

	writeMu.Lock()
	sendStreamCtrl(conn, ptyControlMsg{Type: "ready", SessionID: sessionID})
	writeMu.Unlock()

	for {
		frame, rerr := conn.Receive()
		if rerr != nil || len(frame) == 0 {
			return
		}
		switch frame[0] {
		case streamFrameData:
			if len(frame) > 1 {
				_ = mgr.WritePTY(sessionID, string(frame[1:]))
			}
		case streamFrameCtrl:
			var ctrl ptyControlMsg
			if json.Unmarshal(frame[1:], &ctrl) != nil {
				continue
			}
			switch ctrl.Type {
			case "resize":
				_ = mgr.ResizePTY(sessionID, ctrl.Cols, ctrl.Rows)
			case "close":
				return
			}
		}
	}
}

func (a *App) handleLogsStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()

	if a.logBuf == nil {
		return
	}

	ch := make(chan logs.Entry, 128)
	unsub := a.logBuf.Subscribe(func(e logs.Entry) {
		select {
		case ch <- e:
		default:
			// Drop under sustained flood so Append never blocks.
		}
	})
	defer unsub()

	ctx := conn.Context()
	timer := time.NewTimer(80 * time.Millisecond)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timerActive := false
	stopTimer := func() {
		if !timerActive {
			return
		}
		timerActive = false
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}
	defer stopTimer()

	batch := make([]logs.Entry, 0, 32)
	flush := func() bool {
		stopTimer()
		if len(batch) == 0 {
			return true
		}
		if err := conn.SendJSON(batch); err != nil {
			return false
		}
		batch = batch[:0]
		return true
	}

	var timerCh <-chan time.Time
	for {
		if timerActive {
			timerCh = timer.C
		} else {
			timerCh = nil
		}
		select {
		case <-ctx.Done():
			return
		case entry := <-ch:
			wasEmpty := len(batch) == 0
			batch = append(batch, entry)
			if len(batch) >= 32 {
				if !flush() {
					return
				}
			} else if wasEmpty {
				timer.Reset(80 * time.Millisecond)
				timerActive = true
			}
		case <-timerCh:
			timerActive = false
			if !flush() {
				return
			}
		}
	}
}
