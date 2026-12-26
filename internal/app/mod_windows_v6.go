package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

const maxWindowSyncPayloadLen = 64 << 10

// OpenWindowInfo describes a live dev0 window tracked for multi-window synchronization.
type OpenWindowInfo struct {
	WindowID        string `json:"windowId"`
	ModuleID        string `json:"moduleId,omitempty"`
	TargetID        string `json:"targetId,omitempty"`
	Title           string `json:"title,omitempty"`
	ActiveWorkspace string `json:"activeWorkspace,omitempty"`
	Focused         bool   `json:"focused,omitempty"`
	LastSeenAt      string `json:"lastSeenAt,omitempty"`
}

// WindowSyncBroadcastResult reports delivery details for BroadcastWindowSync.
type WindowSyncBroadcastResult struct {
	Topic        string `json:"topic"`
	SourceWindow string `json:"sourceWindow"`
	Delivered    int    `json:"delivered"`
	Seq          uint64 `json:"seq"`
	ViaDaemon    bool   `json:"viaDaemon"`
}

func (a *App) ensureWindowHub() *daemon.WindowSyncHub {
	a.ctxMu.Lock()
	defer a.ctxMu.Unlock()
	if a.winHub == nil {
		a.winHub = daemon.NewWindowSyncHub()
		_ = a.winHub.Register(daemon.WindowRecord{
			WindowID: "main",
			ModuleID: "shell",
			Title:    "dev0",
			Focused:  true,
		})
	}
	return a.winHub
}

func (a *App) registerOpenWindow(rec daemon.WindowRecord) {
	if a == nil {
		return
	}
	hub := a.ensureWindowHub()
	_ = hub.Register(rec)
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		c := daemon.NewClient("", daemon.DefaultDialTimeout)
		_ = c.Call(ctx, "window.register", rec, nil)
	}
}

// ListOpenWindows returns all open windows tracked in the local hub (and dev0d when active).
func (s *ShellAPI) ListOpenWindows() []OpenWindowInfo {
	if s == nil || s.a == nil {
		return []OpenWindowInfo{}
	}
	return s.a.ListOpenWindows()
}

// ListOpenWindows returns a redacted snapshot of open dev0 windows.
func (a *App) ListOpenWindows() []OpenWindowInfo {
	var recs []daemon.WindowRecord
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		c := daemon.NewClient("", daemon.DefaultDialTimeout)
		var daemonRecs []daemon.WindowRecord
		err := c.Call(ctx, "window.list", nil, &daemonRecs)
		cancel()
		if err == nil && len(daemonRecs) > 0 {
			recs = daemonRecs
		}
	}
	if len(recs) == 0 {
		recs = a.ensureWindowHub().List()
	}
	out := make([]OpenWindowInfo, 0, len(recs))
	for _, r := range recs {
		out = append(out, OpenWindowInfo{
			WindowID:        r.WindowID,
			ModuleID:        r.ModuleID,
			TargetID:        r.TargetID,
			Title:           store.Redact(r.Title),
			ActiveWorkspace: store.Redact(r.ActiveWorkspace),
			Focused:         r.Focused,
			LastSeenAt:      r.LastSeenAt.Format(time.RFC3339),
		})
	}
	return out
}

// BroadcastWindowSync broadcasts a redacted JSON/text sync payload across open windows
// and forwards it to dev0d IPC v5 when daemon mode is active and reachable.
func (s *ShellAPI) BroadcastWindowSync(topic, payload string) (WindowSyncBroadcastResult, error) {
	if s == nil || s.a == nil {
		return WindowSyncBroadcastResult{}, errors.New("shell unavailable")
	}
	return s.a.BroadcastWindowSync(topic, payload)
}

// BroadcastWindowSync broadcasts a bounded, secret-redacted state sync message.
func (a *App) BroadcastWindowSync(topic, payload string) (WindowSyncBroadcastResult, error) {
	cleanTopic := strings.TrimSpace(topic)
	if cleanTopic == "" {
		return WindowSyncBroadcastResult{}, errors.New("sync topic is required")
	}
	if len(payload) > maxWindowSyncPayloadLen {
		return WindowSyncBroadcastResult{}, fmt.Errorf("sync payload exceeds %d byte limit", maxWindowSyncPayloadLen)
	}
	redacted := store.Redact(payload)
	var raw json.RawMessage
	if strings.TrimSpace(redacted) != "" {
		if json.Valid([]byte(redacted)) {
			raw = json.RawMessage(redacted)
		} else {
			enc, _ := json.Marshal(map[string]string{"text": redacted})
			raw = enc
		}
	}

	hub := a.ensureWindowHub()
	msg, delivered, err := hub.Broadcast(daemon.WindowSyncMessage{
		Topic:        cleanTopic,
		SourceWindow: "main",
		Payload:      raw,
	})
	if err != nil {
		return WindowSyncBroadcastResult{}, err
	}

	a.emitEvent("shell:window-sync", msg)

	viaDaemon := false
	if a.IsDaemonModeActive() {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		defer cancel()
		c := daemon.NewClient("", daemon.DefaultDialTimeout)
		var ack struct {
			Delivered int    `json:"delivered"`
			Seq       uint64 `json:"seq"`
		}
		if callErr := c.Call(ctx, "window.broadcast", msg, &ack); callErr == nil {
			viaDaemon = true
			delivered += ack.Delivered
		}
	}

	return WindowSyncBroadcastResult{
		Topic:        msg.Topic,
		SourceWindow: msg.SourceWindow,
		Delivered:    delivered,
		Seq:          msg.Seq,
		ViaDaemon:    viaDaemon,
	}, nil
}
