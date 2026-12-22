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

	"github.com/dev0hq/dev0/internal/daemon"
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

// AttachPTYSession attaches to a detachable dev0d PTY session over IPC v4, replays its
// 64 KiB scrollback ring to stdout, forwards stdin until EOF or context cancellation,
// and cleanly detaches without terminating the underlying PTY process.
func AttachPTYSession(ctx context.Context, endpoint, sessionID string, stdin io.Reader, stdout io.Writer) (AttachSummary, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return AttachSummary{}, errors.New("pty session id is required")
	}
	client := daemon.NewClient(endpoint, daemon.DefaultDialTimeout)
	att, err := client.AttachPTY(ctx, daemon.PTYAttachParams{ID: id})
	if err != nil {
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
		_, _ = client.DetachPTY(dCtx, daemon.PTYAttachParams{ID: id, ClientID: att.ClientID})
	}()

	if att.ScrollbackBase64 != "" && stdout != nil {
		if raw, dErr := base64.StdEncoding.DecodeString(att.ScrollbackBase64); dErr == nil && len(raw) > 0 {
			_, _ = stdout.Write(raw)
		}
	}

	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()
	dataTopic := daemon.EventPTYData + ":" + id
	exitTopic := daemon.EventPTYExit + ":" + id
	sub, err := client.Subscribe(subCtx, []string{dataTopic, exitTopic})
	if err != nil {
		return summary, err
	}
	defer func() { _ = sub.Close() }()

	stdinDone := make(chan struct{})
	if stdin != nil {
		go func() {
			defer close(stdinDone)
			buf := make([]byte, 1024)
			for {
				n, rErr := stdin.Read(buf)
				if n > 0 {
					wCtx, wCancel := context.WithTimeout(subCtx, daemonMutateTimeout)
					_ = client.WritePTY(wCtx, id, buf[:n])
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

	for {
		select {
		case <-ctx.Done():
			summary.Detached = true
			return summary, nil
		case <-stdinDone:
			summary.Detached = true
			return summary, nil
		case f, ok := <-sub.Events():
			if !ok {
				summary.Detached = true
				return summary, nil
			}
			switch f.Event {
			case dataTopic:
				var ev daemon.PTYDataEvent
				if json.Unmarshal(f.Params, &ev) == nil && ev.DataBase64 != "" && stdout != nil {
					if raw, dErr := base64.StdEncoding.DecodeString(ev.DataBase64); dErr == nil && len(raw) > 0 {
						_, _ = stdout.Write(raw)
					}
				}
			case exitTopic:
				var ev daemon.PTYExitEvent
				if json.Unmarshal(f.Params, &ev) == nil {
					summary.Exited = true
					summary.ExitCode = ev.ExitCode
				}
				return summary, nil
			}
		}
	}
}
