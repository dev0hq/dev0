package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/pty"
)

type daemonPTYAttach struct {
	client   *daemon.Client
	clientID string
	conn     *daemon.MuxConn
	stream   *daemon.MuxStream
	cancel   context.CancelFunc
	batch    *ptyBatchEmitter
}

func (m *TerminalModule) resolveDaemonPTYClient(deps Deps) (*daemon.Client, bool) {
	m.mu.RLock()
	ep := strings.TrimSpace(m.daemonEndpoint)
	force := m.daemonPTYForce
	m.mu.RUnlock()
	enabled := DaemonOwnPTY(deps.GetConfig().Daemon)
	if force != nil {
		enabled = *force
	}
	if !enabled {
		return nil, false
	}
	if ep == "" {
		resolved, err := daemon.DefaultEndpoint()
		if err != nil {
			return nil, false
		}
		ep = resolved
	}
	return daemon.NewClient(ep, daemon.DefaultDialTimeout), true
}

func (m *TerminalModule) getRemotePTY(id string) *daemonPTYAttach {
	m.mu.RLock()
	r := m.remotePTYs[id]
	m.mu.RUnlock()
	return r
}

func detachDaemonPTYHandle(id string, r *daemonPTYAttach) {
	if r == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.stream != nil {
		r.stream.Close()
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
	if r.batch != nil {
		r.batch.Close()
	}
	if r.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = r.client.DetachPTY(ctx, daemon.PTYAttachParams{ID: id, ClientID: r.clientID})
		cancel()
	}
}

func attachDaemonPTY(m *TerminalModule, client *daemon.Client, deps Deps, sessionID, workDir, shell string, env []string, cols, rows int, batch *ptyBatchEmitter) error {
	ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
	defer cancel()
	att, err := client.AttachPTY(ctx, daemon.PTYAttachParams{ID: sessionID, Cols: cols, Rows: rows})
	if err != nil {
		cfg := deps.GetConfig()
		_, cErr := client.CreatePTY(ctx, daemon.PTYCreateParams{
			ID:       sessionID,
			Shell:    shell,
			WorkDir:  workDir,
			Overlay:  strings.TrimSpace(cfg.ActiveOverlay),
			SafeMode: cfg.SafeModeDefault,
			Cols:     cols,
			Rows:     rows,
			Env:      env,
		})
		if cErr != nil {
			return cErr
		}
		att, err = client.AttachPTY(ctx, daemon.PTYAttachParams{ID: sessionID, Cols: cols, Rows: rows})
		if err != nil {
			_ = client.KillPTY(ctx, sessionID)
			return err
		}
	}
	clientID := strings.TrimSpace(att.ClientID)
	sCtx, sCancel := context.WithCancel(context.Background())
	muxConn, muxStream, err := client.StreamPTY(sCtx, daemon.PTYAttachParams{ID: sessionID, ClientID: clientID, Cols: cols, Rows: rows})
	if err != nil {
		sCancel()
		dCtx, dCancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = client.DetachPTY(dCtx, daemon.PTYAttachParams{ID: sessionID, ClientID: clientID})
		dCancel()
		return err
	}
	m.mu.Lock()
	prev := m.remotePTYs[sessionID]
	if m.remotePTYs == nil {
		m.remotePTYs = make(map[string]*daemonPTYAttach)
	}
	m.remotePTYs[sessionID] = &daemonPTYAttach{
		client:   client,
		clientID: clientID,
		conn:     muxConn,
		stream:   muxStream,
		cancel:   sCancel,
		batch:    batch,
	}
	m.mu.Unlock()
	if prev != nil {
		detachDaemonPTYHandle(sessionID, prev)
	}
	go func() {
		defer batch.Close()
		const refillBatch = daemon.DefaultStreamInitialCredits / 2
		pendingCredits := 0
		for fr := range muxStream.Chunks() {
			if fr.EOF {
				if deps.EventsEmit != nil {
					ev := daemon.DecodePTYExitEvent(fr.Params, sessionID)
					deps.EventsEmit("pty:exit:"+sessionID, map[string]any{"code": ev.ExitCode, "err": ev.Error})
				}
				continue
			}
			if len(fr.Params) > 0 {
				var ev daemon.PTYDataEvent
				if json.Unmarshal(fr.Params, &ev) == nil && ev.DataBase64 != "" {
					if raw, dErr := base64.StdEncoding.DecodeString(ev.DataBase64); dErr == nil {
						batch.PushBytes(raw)
					}
				}
			}
			pendingCredits++
			if pendingCredits >= refillBatch {
				gCtx, gCancel := context.WithTimeout(sCtx, daemon.DefaultDialTimeout)
				_, gErr := muxStream.GrantCredits(gCtx, pendingCredits)
				gCancel()
				if gErr == nil {
					pendingCredits = 0
				}
			}
		}
	}()
	return nil
}

func writeLocalOrDaemonPTY(m *TerminalModule, stream *pty.StreamManager, sessionID, data string) error {
	if r := m.getRemotePTY(sessionID); r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.WritePTY(ctx, sessionID, []byte(data))
	}
	return stream.Write(sessionID, data)
}

func resizeLocalOrDaemonPTY(m *TerminalModule, stream *pty.StreamManager, sessionID string, cols, rows int) error {
	if r := m.getRemotePTY(sessionID); r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.ResizePTY(ctx, sessionID, cols, rows)
	}
	return stream.Resize(sessionID, cols, rows)
}

func closeLocalOrDetachDaemonPTY(m *TerminalModule, sessionID string) {
	m.mu.Lock()
	r := m.remotePTYs[sessionID]
	delete(m.remotePTYs, sessionID)
	m.mu.Unlock()
	if r != nil {
		// Detach only so daemon-owned PTY tabs survive GUI close/reload/window swaps.
		detachDaemonPTYHandle(sessionID, r)
		return
	}
	if _, stream, _, err := m.state(); err == nil {
		stream.Close(sessionID)
	}
}

func killLocalOrDaemonPTY(m *TerminalModule, sessionID string) error {
	_, stream, deps, err := m.state()
	if err != nil {
		return err
	}
	m.mu.Lock()
	r := m.remotePTYs[sessionID]
	delete(m.remotePTYs, sessionID)
	m.mu.Unlock()
	if r != nil {
		detachDaemonPTYHandle(sessionID, r)
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.KillPTY(ctx, sessionID)
	}
	if client, ok := m.resolveDaemonPTYClient(deps); ok {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		kErr := client.KillPTY(ctx, sessionID)
		cancel()
		if kErr == nil {
			return nil
		}
	}
	stream.Close(sessionID)
	return nil
}

func listDaemonPTYsForModule(m *TerminalModule) ([]daemon.PTYSessionInfo, error) {
	_, _, deps, err := m.state()
	if err != nil {
		return nil, err
	}
	client, ok := m.resolveDaemonPTYClient(deps)
	if !ok {
		return []daemon.PTYSessionInfo{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	return client.ListPTYs(ctx)
}
