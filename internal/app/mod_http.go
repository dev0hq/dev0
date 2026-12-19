package app

import (
	"fmt"
	"sync"

	"github.com/dev0hq/dev0/internal/httpclient"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// WebhookSnapshot represents the live state of the local webhook catcher.
type WebhookSnapshot struct {
	Running bool                      `json:"running"`
	Port    int                       `json:"port"`
	Events  []httpclient.WebhookEvent `json:"events"`
}

// HTTPModule owns the local API tester and webhook catcher subsystem.
type HTTPModule struct {
	mu       sync.RWMutex
	deps     Deps
	webhooks *httpclient.WebhookServer
	api      *HTTPAPI
}

// NewHTTPModule constructs the HTTP module with its bound Wails RPC struct.
func NewHTTPModule() *HTTPModule {
	m := &HTTPModule{}
	m.api = &HTTPAPI{m: m}
	return m
}

func (m *HTTPModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "http",
		Label:          "HTTP",
		Description:    "Local API request tester and webhook catcher/replayer",
		Icon:           "http",
		Order:          70,
		DefaultEnabled: true,
	}
}

func (m *HTTPModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.webhooks = httpclient.NewWebhookServer()
	m.mu.Unlock()
	return nil
}

func (m *HTTPModule) Close() error {
	m.mu.Lock()
	wh := m.webhooks
	m.webhooks = nil
	m.mu.Unlock()
	if wh != nil {
		wh.Stop()
	}
	return nil
}

func (m *HTTPModule) Service() application.Service { return application.NewService(m.api) }

func (m *HTTPModule) server() (*httpclient.WebhookServer, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.webhooks == nil {
		return nil, Deps{}, moduleDisabledError("http")
	}
	return m.webhooks, m.deps, nil
}

// HTTPAPI exposes HTTP client and webhook catcher RPC methods to Wails.
type HTTPAPI struct {
	m *HTTPModule
}

func (api *HTTPAPI) SendHTTPRequest(req httpclient.Request) (httpclient.Response, error) {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.Response{}, err
	}
	return httpclient.Send(req)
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

func (api *HTTPAPI) ClearWebhooks() {
	if wh, _, err := api.m.server(); err == nil {
		wh.Clear()
	}
}

func (api *HTTPAPI) ReplayWebhook(eventID, targetURL string) (httpclient.Response, error) {
	wh, _, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	return wh.Replay(eventID, targetURL)
}
