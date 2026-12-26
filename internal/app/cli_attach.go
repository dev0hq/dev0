package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"golang.org/x/term"
)

// AttachSummary reports the result of a `dev0 --cli attach <session>` invocation.
type AttachSummary struct {
	SessionID       string `json:"sessionId"`
	ClientID        string `json:"clientId,omitempty"`
	Detached        bool   `json:"detached"`
	Exited          bool   `json:"exited,omitempty"`
	ExitCode        uint32 `json:"exitCode,omitempty"`
	ScrollbackBytes int    `json:"scrollbackBytes"`
}

func (a *App) runCLIAttach(args []string) (any, error) {
	if a.IsInProcessMode() {
		return nil, errors.New("attach requires dev0d daemon mode (cannot run with --in-process)")
	}
	var (
		endpoint  string
		listOnly  bool
		createNew bool
		killID    string
		shell     string
		workDir   string
		sessionID string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--list" || arg == "-l":
			listOnly = true
		case arg == "--create":
			createNew = true
		case arg == "--socket" && i+1 < len(args):
			i++
			endpoint = strings.TrimSpace(args[i])
		case arg == "--kill" && i+1 < len(args):
			i++
			killID = strings.TrimSpace(args[i])
		case arg == "--shell" && i+1 < len(args):
			i++
			shell = strings.TrimSpace(args[i])
		case arg == "--dir" && i+1 < len(args):
			i++
			workDir = strings.TrimSpace(args[i])
		case !strings.HasPrefix(arg, "-") && sessionID == "":
			sessionID = arg
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := daemon.NewClient(endpoint, daemon.DefaultDialTimeout)
	if listOnly {
		return client.ListPTYs(ctx)
	}
	if killID != "" {
		if err := client.KillPTY(ctx, killID); err != nil {
			return nil, err
		}
		return map[string]any{"killed": true, "id": killID}, nil
	}
	if createNew {
		info, err := client.CreatePTY(ctx, daemon.PTYCreateParams{
			ID:      sessionID,
			Shell:   shell,
			WorkDir: workDir,
		})
		if err != nil {
			return nil, err
		}
		return info, nil
	}
	if sessionID == "" {
		return nil, errors.New("usage: dev0 --cli attach <session> | --list | --create [id] | --kill <session>")
	}
	return AttachPTYSession(ctx, endpoint, sessionID, os.Stdin, os.Stdout)
}

// AttachPTYSession attaches to a detachable dev0d PTY session over multiplexed IPC `pty.stream`,
// replays its 64 KiB scrollback ring to stdout, enables raw mode and resize/SIGWINCH forwarding
// when stdin is an interactive terminal, forwards stdin until EOF or context cancellation,
// and cleanly detaches without terminating the underlying PTY process.
func AttachPTYSession(ctx context.Context, endpoint, sessionID string, stdin io.Reader, stdout io.Writer) (AttachSummary, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return AttachSummary{}, errors.New("pty session id is required")
	}
	client := daemon.NewClient(endpoint, daemon.DefaultDialTimeout)
	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()

	muxConn, err := client.DialMux(subCtx)
	if err != nil {
		return AttachSummary{}, err
	}
	defer func() { _ = muxConn.Close() }()

	var att daemon.PTYAttachResult
	if err := muxConn.Call(subCtx, "pty.attach", daemon.PTYAttachParams{ID: id}, &att); err != nil {
		return AttachSummary{}, err
	}
	summary := AttachSummary{
		SessionID:       id,
		ClientID:        att.ClientID,
		ScrollbackBytes: att.Session.ScrollbackBytes,
	}

	defer func() {
		dCtx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		_ = muxConn.Call(dCtx, "pty.detach", daemon.PTYAttachParams{ID: id, ClientID: att.ClientID}, nil)
	}()

	// Open pty.stream before spawning stdin forwarding so the initial scrollback snapshot
	// is queued cleanly with zero duplicate replay and zero gap.
	stream, err := muxConn.OpenStream(subCtx, "pty.stream", daemon.PTYAttachParams{ID: id})
	if err != nil {
		return summary, err
	}
	defer stream.Close()

	if f, ok := stdin.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			if oldState, rErr := term.MakeRaw(fd); rErr == nil {
				defer func() { _ = term.Restore(fd, oldState) }()
			}
			stopResize := watchTerminalResize(subCtx, fd, func(cols, rows int) {
				rCtx, rCancel := context.WithTimeout(subCtx, daemonMutateTimeout)
				_ = muxConn.Call(rCtx, "pty.resize", daemon.PTYResizeParams{ID: id, Cols: cols, Rows: rows}, nil)
				rCancel()
			})
			defer stopResize()
		}
	}

	writeFrame := func(f daemon.Frame) bool {
		if len(f.Params) > 0 && stdout != nil {
			var ev daemon.PTYDataEvent
			if json.Unmarshal(f.Params, &ev) == nil && ev.DataBase64 != "" {
				if raw, dErr := base64.StdEncoding.DecodeString(ev.DataBase64); dErr == nil && len(raw) > 0 {
					_, _ = stdout.Write(raw)
					return true
				}
			}
		}
		return false
	}

	drainAndFinish := func(ch <-chan daemon.Frame, waitFirst bool) {
		if waitFirst && summary.ScrollbackBytes > 0 {
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case f, ok := <-ch:
				timer.Stop()
				if ok {
					writeFrame(f)
					if f.EOF {
						summary.Exited = true
						return
					}
				}
			case <-timer.C:
			}
		}
		for {
			select {
			case f, ok := <-ch:
				if !ok {
					return
				}
				writeFrame(f)
				if f.EOF {
					summary.Exited = true
					return
				}
			default:
				return
			}
		}
	}

	stdinDone := make(chan struct{})
	if stdin != nil {
		go func() {
			defer close(stdinDone)
			buf := make([]byte, 1024)
			for {
				n, rErr := stdin.Read(buf)
				if n > 0 {
					wCtx, wCancel := context.WithTimeout(subCtx, daemonMutateTimeout)
					_ = muxConn.Call(wCtx, "pty.write", daemon.PTYWriteParams{
						ID:         id,
						DataBase64: base64.StdEncoding.EncodeToString(buf[:n]),
					}, nil)
					wCancel()
				}
				if rErr != nil {
					return
				}
			}
		}()
	} else {
		close(stdinDone)
	}

	gotData := false
	chunks := stream.Chunks()
	for {
		select {
		case <-ctx.Done():
			summary.Detached = true
			return summary, nil
		case <-stdinDone:
			drainAndFinish(chunks, !gotData)
			if !summary.Exited {
				summary.Detached = true
			}
			return summary, nil
		case f, ok := <-chunks:
			if !ok {
				summary.Detached = true
				return summary, nil
			}
			if writeFrame(f) {
				gotData = true
			}
			if f.EOF {
				summary.Exited = true
				qCtx, qCancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
				var list []daemon.PTYSessionInfo
				if muxConn.Call(qCtx, "pty.list", nil, &list) == nil {
					for _, s := range list {
						if s.ID == id {
							summary.ExitCode = s.ExitCode
							break
						}
					}
				}
				qCancel()
				return summary, nil
			}
		}
	}
}
