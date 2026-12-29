package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/mailpit"
)

const daemonMailCallTimeout = 3 * time.Second

func mailFallbackDaemonEnabled(deps Deps) bool {
	return !deps.InProcess && deps.Config != nil && deps.Config().Daemon.Enabled
}

func shouldFallbackMailDaemonErr(err error) bool {
	if err == nil {
		return false
	}
	var ipcErr *daemon.IPCError
	if errors.As(err, &ipcErr) {
		return ipcErr.Code == daemon.ErrCodeMethodNotFound || ipcErr.Code == daemon.ErrCodeShutdown
	}
	// Dial / transport errors fall back cleanly to in-process execution.
	// Application errors (invalid port, non-loopback bind, port busy, message not found) surface directly.
	return !strings.Contains(err.Error(), "loopback") &&
		!strings.Contains(err.Error(), "invalid SMTP fallback port") &&
		!strings.Contains(err.Error(), "not found")
}

func mailFallbackCtx(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, daemonMailCallTimeout)
}

func normalizeLoopbackMailHost(host string) string {
	h := strings.TrimSpace(host)
	switch h {
	case "", "0.0.0.0", "::", "[::]":
		return "127.0.0.1"
	default:
		return h
	}
}

func callDaemonMail[T any](deps Deps, endpoint, method string, params any) (T, bool, error) {
	var zero T
	if !mailFallbackDaemonEnabled(deps) {
		return zero, false, nil
	}
	ctx, cancel := mailFallbackCtx(deps.StopCtx)
	defer cancel()
	out, err := daemonCall[T](ctx, endpoint, method, params)
	if err != nil {
		if shouldFallbackMailDaemonErr(err) {
			return zero, false, nil
		}
		return zero, true, err
	}
	return out, true, nil
}

func startSMTPFallbackPreferDaemon(deps Deps, endpoint, host string, port int) (mailpit.SMTPFallbackStatus, bool, error) {
	return callDaemonMail[mailpit.SMTPFallbackStatus](deps, endpoint, "mail.fallback.start", map[string]any{
		"host": normalizeLoopbackMailHost(host),
		"port": port,
	})
}

func stopSMTPFallbackPreferDaemon(deps Deps, endpoint string) (bool, error) {
	_, used, err := callDaemonMail[map[string]any](deps, endpoint, "mail.fallback.stop", nil)
	return used, err
}

func statusSMTPFallbackPreferDaemon(deps Deps, endpoint string) (mailpit.SMTPFallbackStatus, bool, error) {
	return callDaemonMail[mailpit.SMTPFallbackStatus](deps, endpoint, "mail.fallback.status", nil)
}

func searchSMTPFallbackPreferDaemon(deps Deps, endpoint, query string, start, limit int) (mailpit.MessagePage, bool, error) {
	return callDaemonMail[mailpit.MessagePage](deps, endpoint, "mail.fallback.search", map[string]any{
		"query": query,
		"start": start,
		"limit": limit,
	})
}

func getSMTPFallbackMessagePreferDaemon(deps Deps, endpoint, id string) (mailpit.MessageDetail, bool, error) {
	return callDaemonMail[mailpit.MessageDetail](deps, endpoint, "mail.fallback.get", map[string]string{
		"id": strings.TrimSpace(id),
	})
}

func getSMTPFallbackHeadersPreferDaemon(deps Deps, endpoint, id string) (map[string][]string, bool, error) {
	return callDaemonMail[map[string][]string](deps, endpoint, "mail.fallback.headers", map[string]string{
		"id": strings.TrimSpace(id),
	})
}

func listSMTPFallbackTagsPreferDaemon(deps Deps, endpoint string) ([]string, bool, error) {
	return callDaemonMail[[]string](deps, endpoint, "mail.fallback.tags", nil)
}

func markReadSMTPFallbackPreferDaemon(deps Deps, endpoint, id string, read bool) (bool, error) {
	_, used, err := callDaemonMail[map[string]any](deps, endpoint, "mail.fallback.mark_read", map[string]any{
		"id":   strings.TrimSpace(id),
		"read": read,
	})
	return used, err
}

func deleteSMTPFallbackPreferDaemon(deps Deps, endpoint, id string) (bool, error) {
	_, used, err := callDaemonMail[map[string]any](deps, endpoint, "mail.fallback.delete", map[string]string{
		"id": strings.TrimSpace(id),
	})
	return used, err
}

func clearSMTPFallbackPreferDaemon(deps Deps, endpoint string) (bool, error) {
	_, used, err := callDaemonMail[map[string]any](deps, endpoint, "mail.fallback.clear", nil)
	return used, err
}

func daemonMailFallbackRunning(deps Deps, endpoint string) (mailpit.SMTPFallbackStatus, bool) {
	st, used, err := statusSMTPFallbackPreferDaemon(deps, endpoint)
	if !used || err != nil || !st.Running {
		return mailpit.SMTPFallbackStatus{}, false
	}
	return st, true
}
