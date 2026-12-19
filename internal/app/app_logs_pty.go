package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/pty"
	"github.com/dev0hq/dev0/internal/ssh"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) QueryLogs(source, level, search string, limit int) []logs.Entry {
	return a.logBuf.Query(source, level, search, limit)
}

func (a *App) ClearLogs() { a.logBuf.Clear() }

func (a *App) ListLogFiles() []string {
	entries, err := os.ReadDir(a.paths.LogsDir)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, filepath.Join(a.paths.LogsDir, e.Name()))
		}
	}
	return out
}

func (a *App) TailLogFile(path, parserName string, maxLines int) ([]logs.Entry, error) {
	clean, err := validateTailLogPath(path, a.paths.LogsDir, a.getConfig().WWWRoots)
	if err != nil {
		return nil, err
	}
	return logs.TailFile(clean, parserName, maxLines)
}

func (a *App) ListLogParsers() []string { return logs.RegisteredParsers() }

func (a *App) RunLocalCommand(workDir, command string) (pty.ExecResult, error) {
	return a.shell.Run(workDir, command)
}

func (a *App) LocalCommandHistory() []pty.ExecResult { return a.shell.HistorySummaries() }

// ptyBatchEmitter coalesces high-frequency PTY output chunks (~16 ms window) to prevent Wails IPC floods.
type ptyBatchEmitter struct {
	mu     sync.Mutex
	buf    strings.Builder
	timer  *time.Timer
	closed bool
	emit   func(string)
}

func newPTYBatchEmitter(emit func(string)) *ptyBatchEmitter {
	return &ptyBatchEmitter{emit: emit}
}

func (b *ptyBatchEmitter) Push(chunk string) {
	if chunk == "" {
		return
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.buf.WriteString(chunk)
	if b.buf.Len() >= 32*1024 {
		data := b.buf.String()
		b.buf.Reset()
		if b.timer != nil {
			b.timer.Stop()
			b.timer = nil
		}
		b.mu.Unlock()
		b.emit(data)
		return
	}
	if b.timer == nil {
		b.timer = time.AfterFunc(16*time.Millisecond, b.Flush)
	}
	b.mu.Unlock()
}

func (b *ptyBatchEmitter) Flush() {
	b.mu.Lock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	if b.buf.Len() == 0 {
		b.mu.Unlock()
		return
	}
	data := b.buf.String()
	b.buf.Reset()
	b.mu.Unlock()
	b.emit(data)
}

func (b *ptyBatchEmitter) Close() {
	b.mu.Lock()
	b.closed = true
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	data := b.buf.String()
	b.buf.Reset()
	b.mu.Unlock()
	if data != "" {
		b.emit(data)
	}
}

func (a *App) StartLocalPTY(sessionID, workDir string, cols, rows int) error {
	env := editors.MergePathEnv(os.Environ(), a.collectRuntimeBinDirs())
	batch := newPTYBatchEmitter(func(chunk string) {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "pty:data:"+sessionID, chunk)
		}
	})
	err := a.ptyStream.Start(
		sessionID,
		workDir,
		env,
		cols,
		rows,
		batch.Push,
		func(code uint32, err error) {
			batch.Close()
			if a.ctx != nil {
				wruntime.EventsEmit(a.ctx, "pty:exit:"+sessionID, map[string]any{"code": code, "err": errString(err)})
			}
		},
	)
	if err != nil {
		batch.Close()
	}
	return err
}

func (a *App) WriteLocalPTY(sessionID, data string) error {
	return a.ptyStream.Write(sessionID, data)
}

func (a *App) ResizeLocalPTY(sessionID string, cols, rows int) error {
	return a.ptyStream.Resize(sessionID, cols, rows)
}

func (a *App) CloseLocalPTY(sessionID string) { a.ptyStream.Close(sessionID) }

func (a *App) StartSSHPTY(sessionID, hostID string, cols, rows int) error {
	batch := newPTYBatchEmitter(func(chunk string) {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "sshpty:data:"+sessionID, chunk)
		}
	})
	err := a.sshMgr.StartPTY(
		sessionID,
		hostID,
		cols,
		rows,
		batch.Push,
		func(err error) {
			batch.Close()
			if a.ctx != nil {
				wruntime.EventsEmit(a.ctx, "sshpty:exit:"+sessionID, map[string]any{"err": errString(err)})
			}
		},
	)
	if err != nil {
		batch.Close()
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			return encodeTOFUError(unk)
		}
		return err
	}
	return nil
}

func (a *App) WriteSSHPTY(sessionID, data string) error {
	return a.sshMgr.WritePTY(sessionID, data)
}

func (a *App) ResizeSSHPTY(sessionID string, cols, rows int) error {
	return a.sshMgr.ResizePTY(sessionID, cols, rows)
}

func (a *App) CloseSSHPTY(sessionID string) { a.sshMgr.ClosePTY(sessionID) }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
