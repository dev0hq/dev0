package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/httpclient"
)

// WebhookSnapshot represents the live state of the local webhook catcher.
type WebhookSnapshot struct {
	Running bool                      `json:"running"`
	Port    int                       `json:"port"`
	Events  []httpclient.WebhookEvent `json:"events"`
}

func (a *App) SendHTTPRequest(req httpclient.Request) (httpclient.Response, error) {
	return httpclient.Send(req)
}

func (a *App) StartWebhookCatcher(port int) error {
	err := a.webhooks.Start(port)
	if err == nil {
		a.logBuf.Append("webhooks", "ok", fmt.Sprintf("listening on http://127.0.0.1:%d", port))
	}
	return err
}

func (a *App) StopWebhookCatcher() {
	a.webhooks.Stop()
	a.logBuf.Append("webhooks", "info", "stopped webhook catcher")
}

func (a *App) WebhookStatus() WebhookSnapshot {
	running, port, events := a.webhooks.Status()
	return WebhookSnapshot{Running: running, Port: port, Events: events}
}

func (a *App) WebhookSummaries() WebhookSnapshot {
	running, port, _ := a.webhooks.Status()
	return WebhookSnapshot{Running: running, Port: port, Events: a.webhooks.ListSummaries()}
}

func (a *App) GetWebhookEvent(eventID string) (httpclient.WebhookEvent, error) {
	ev, ok := a.webhooks.GetEvent(eventID)
	if !ok {
		return httpclient.WebhookEvent{}, fmt.Errorf("webhook event %q not found", eventID)
	}
	return ev, nil
}

func (a *App) ClearWebhooks() { a.webhooks.Clear() }

func (a *App) ReplayWebhook(eventID, targetURL string) (httpclient.Response, error) {
	return a.webhooks.Replay(eventID, targetURL)
}
