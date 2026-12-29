package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/mailpit"
	"github.com/dev0hq/dev0/internal/services"
)

const defaultSMTPFallbackPort = 1025

// DaemonMailWiring owns the persistent loopback SMTPFallbackServer inside dev0d.
type DaemonMailWiring struct {
	Server   *mailpit.SMTPFallbackServer
	bindHost func() string
	logFn    services.LogSink
	unregChg func()
}

func newDaemonMailWiring(host *daemonRuntimeHost, logFn services.LogSink) *DaemonMailWiring {
	bindHost := func() string {
		if host != nil {
			if cfg, err := config.Load(host.paths); err == nil {
				return cfg.BindAddress
			}
		}
		return "127.0.0.1"
	}
	return &DaemonMailWiring{
		Server:   mailpit.NewSMTPFallbackServer(),
		bindHost: bindHost,
		logFn:    logFn,
	}
}

func (w *DaemonMailWiring) resolveBindHost(requested string) string {
	h := strings.TrimSpace(requested)
	if h == "" && w.bindHost != nil {
		h = strings.TrimSpace(w.bindHost())
	}
	switch h {
	case "", "0.0.0.0", "::", "[::]":
		return "127.0.0.1"
	default:
		return h
	}
}

func decodeMailParams[T any](raw json.RawMessage) (T, error) {
	var out T
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

// Register attaches mail.fallback.* IPC handlers onto srv so fallback SMTP capture persists across CLI exits.
func (w *DaemonMailWiring) Register(srv *daemon.Server) error {
	if srv == nil || w.Server == nil {
		return nil
	}
	w.unregChg = w.Server.SetOnChange(func() {
		st := w.Server.Status()
		_ = srv.Publish("mail.fallback.changed", st)
	})
	if err := srv.Register("mail.fallback.start", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			Host string `json:"host,omitempty"`
			Port *int   `json:"port,omitempty"`
		}](raw)
		if err != nil {
			return nil, err
		}
		port := defaultSMTPFallbackPort
		if req.Port != nil {
			port = *req.Port
		}
		st, err := w.Server.Start(w.resolveBindHost(req.Host), port)
		if err != nil {
			return nil, err
		}
		if w.logFn != nil {
			w.logFn("mailpit", "ok", fmt.Sprintf("daemon SMTP fallback listening on %s", st.Addr))
		}
		return st, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		if err := w.Server.Stop(); err != nil {
			return nil, err
		}
		if w.logFn != nil {
			w.logFn("mailpit", "info", "stopped daemon SMTP fallback")
		}
		return map[string]bool{"stopped": true}, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return w.Server.Status(), nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.search", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			Query string `json:"query,omitempty"`
			Start int    `json:"start,omitempty"`
			Limit int    `json:"limit,omitempty"`
		}](raw)
		if err != nil {
			return nil, err
		}
		return w.Server.SearchMessages(req.Query, req.Start, req.Limit), nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.get", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			ID string `json:"id"`
		}](raw)
		if err != nil {
			return nil, err
		}
		return w.Server.GetMessage(strings.TrimSpace(req.ID))
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.headers", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			ID string `json:"id"`
		}](raw)
		if err != nil {
			return nil, err
		}
		return w.Server.GetHeaders(strings.TrimSpace(req.ID))
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.tags", func(_ context.Context, _ json.RawMessage) (any, error) {
		return w.Server.ListTags(), nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.mark_read", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			ID   string `json:"id"`
			Read bool   `json:"read"`
		}](raw)
		if err != nil {
			return nil, err
		}
		id := strings.TrimSpace(req.ID)
		if err := w.Server.MarkRead(id, req.Read); err != nil {
			return nil, err
		}
		return map[string]any{"id": id, "read": req.Read}, nil
	}); err != nil {
		return err
	}
	if err := srv.Register("mail.fallback.delete", func(_ context.Context, raw json.RawMessage) (any, error) {
		req, err := decodeMailParams[struct {
			ID string `json:"id"`
		}](raw)
		if err != nil {
			return nil, err
		}
		id := strings.TrimSpace(req.ID)
		if err := w.Server.Delete(id); err != nil {
			return nil, err
		}
		return map[string]any{"deleted": id}, nil
	}); err != nil {
		return err
	}
	return srv.Register("mail.fallback.clear", func(_ context.Context, _ json.RawMessage) (any, error) {
		w.Server.DeleteAll()
		return map[string]bool{"cleared": true}, nil
	})
}

// Close unregisters callbacks and stops the daemon-owned SMTP fallback listener.
func (w *DaemonMailWiring) Close() error {
	if w == nil {
		return nil
	}
	if w.unregChg != nil {
		w.unregChg()
		w.unregChg = nil
	}
	if w.Server != nil {
		return w.Server.Stop()
	}
	return nil
}
