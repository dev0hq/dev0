package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func redactWebhookEvent(ev httpclient.WebhookEvent) httpclient.WebhookEvent {
	out := ev
	out.Path = store.Redact(ev.Path)
	out.Body = store.Redact(ev.Body)
	if len(ev.Headers) > 0 {
		hdrs := make(map[string]string, len(ev.Headers))
		for k, v := range ev.Headers {
			low := strings.ToLower(strings.TrimSpace(k))
			if low == "authorization" || low == "proxy-authorization" || low == "cookie" || low == "set-cookie" ||
				low == "private-token" || low == "x-api-key" || low == "api-key" || low == "apikey" ||
				strings.Contains(low, "secret") || strings.Contains(low, "token") || strings.Contains(low, "password") {
				hdrs[k] = "[REDACTED]"
			} else {
				hdrs[k] = store.Redact(v)
			}
		}
		out.Headers = hdrs
	}
	return out
}

func (api *HTTPAPI) StartWebhookCatcher(port int) error {
	wh, deps, err := api.m.server()
	if err != nil {
		return err
	}
	err = wh.Start(port)
	if err == nil {
		deps.Log("webhooks", "ok", fmt.Sprintf("listening on http://127.0.0.1:%d", port))
	}
	return err
}

func (api *HTTPAPI) StopWebhookCatcher() {
	wh, deps, err := api.m.server()
	if err != nil {
		return
	}
	wh.Stop()
	deps.Log("webhooks", "info", "stopped webhook catcher")
}

func (api *HTTPAPI) SetWebhookMock(mock httpclient.WebhookMock) error {
	wh, _, err := api.m.server()
	if err != nil {
		return err
	}
	wh.SetMock(mock)
	return nil
}

func (api *HTTPAPI) GetWebhookMock() httpclient.WebhookMock {
	wh, _, err := api.m.server()
	if err != nil {
		return httpclient.WebhookMock{}
	}
	m := wh.GetMock()
	m.HMACSecret = ""
	return m
}

func (api *HTTPAPI) WebhookStatus() WebhookSnapshot {
	wh, _, err := api.m.server()
	if err != nil {
		return WebhookSnapshot{}
	}
	running, port, events := wh.Status()
	return WebhookSnapshot{Running: running, Port: port, Events: events}
}

func (api *HTTPAPI) WebhookSummaries() WebhookSnapshot {
	wh, _, err := api.m.server()
	if err != nil {
		return WebhookSnapshot{}
	}
	running, port, _ := wh.Status()
	return WebhookSnapshot{Running: running, Port: port, Events: wh.ListSummaries()}
}

func (api *HTTPAPI) GetWebhookEvent(eventID string) (httpclient.WebhookEvent, error) {
	wh, _, err := api.m.server()
	if err != nil {
		return httpclient.WebhookEvent{}, err
	}
	ev, ok := wh.GetEvent(eventID)
	if !ok {
		return httpclient.WebhookEvent{}, fmt.Errorf("webhook event %q not found", eventID)
	}
	return ev, nil
}

func (api *HTTPAPI) DeleteWebhookEvent(eventID string) error {
	wh, deps, err := api.m.server()
	if err != nil {
		return err
	}
	wh.DeleteEvent(eventID)
	if deps.DB != nil && deps.DB.SQL() != nil {
		_, _ = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_webhooks WHERE id = ?`, eventID)
	}
	return nil
}

func (api *HTTPAPI) ClearWebhooks() {
	if wh, deps, err := api.m.server(); err == nil {
		wh.Clear()
		if deps.DB != nil && deps.DB.SQL() != nil {
			_, _ = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_webhooks`)
		}
	}
}

func (api *HTTPAPI) ReplayWebhook(eventID, targetURL string) (httpclient.Response, error) {
	wh, _, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	return wh.Replay(eventID, targetURL)
}
