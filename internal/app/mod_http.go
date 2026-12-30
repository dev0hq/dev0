package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// WebhookSnapshot represents the live state of the local webhook catcher.
type WebhookSnapshot struct {
	Running bool                      `json:"running"`
	Port    int                       `json:"port"`
	Events  []httpclient.WebhookEvent `json:"events"`
}

// HTTPCollection groups saved API requests into folders.
type HTTPCollection struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ParentID  string `json:"parentId"`
	CreatedAt string `json:"createdAt"`
}

// HTTPSavedRequest persists a reusable request definition inside a collection.
type HTTPSavedRequest struct {
	ID           string             `json:"id"`
	CollectionID string             `json:"collectionId"`
	Name         string             `json:"name"`
	Request      httpclient.Request `json:"request"`
	UpdatedAt    string             `json:"updatedAt"`
}

// HTTPHistoryItem records a previously sent HTTP request and summary response.
type HTTPHistoryItem struct {
	ID         int64              `json:"id"`
	Request    httpclient.Request `json:"request"`
	Status     int                `json:"status"`
	DurationMs int64              `json:"durationMs"`
	ExecutedAt string             `json:"executedAt"`
}

// HTTPEnvironment holds reusable key-value template variables (e.g. {{baseUrl}}).
// Secret variable values live exclusively in the OS keyring under SecretRef.
type HTTPEnvironment struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Variables  map[string]string `json:"variables"`
	SecretRef  string            `json:"secretRef,omitempty"`
	SecretKeys []string          `json:"secretKeys,omitempty"`
	UpdatedAt  string            `json:"updatedAt"`
}

// HTTPModule owns the local API tester, collections/history/environments, and persistent webhook catcher.
type inFlightHTTP struct {
	cancel context.CancelFunc
}

type HTTPModule struct {
	mu          sync.RWMutex
	deps        Deps
	webhooks    *httpclient.WebhookServer
	inFlight    map[string]*inFlightHTTP
	sessionVars map[string]string
	activeEnvID string
	api         *HTTPAPI
}

// NewHTTPModule constructs the HTTP module with its bound Wails RPC struct.
func NewHTTPModule() *HTTPModule {
	m := &HTTPModule{inFlight: make(map[string]*inFlightHTTP)}
	m.api = &HTTPAPI{m: m}
	return m
}

func isSensitiveHTTPKey(k string) bool {
	return httpclient.IsSecretVarName(k)
}

func redactHTTPRequest(req httpclient.Request) httpclient.Request {
	out := req
	out.AuthToken = ""
	if strings.EqualFold(out.AuthType, "basic") {
		out.AuthUser = ""
	}
	if req.Headers != nil {
		hdrs := make(map[string]string, len(req.Headers))
		for k, v := range req.Headers {
			if isSensitiveHTTPKey(k) {
				hdrs[k] = ""
			} else {
				hdrs[k] = v
			}
		}
		out.Headers = hdrs
	}
	if req.Multipart != nil {
		mp := make(map[string]string, len(req.Multipart))
		for k, v := range req.Multipart {
			if isSensitiveHTTPKey(k) {
				mp[k] = ""
			} else {
				mp[k] = v
			}
		}
		out.Multipart = mp
	}
	return out
}

func redactHTTPEnvVars(vars map[string]string) map[string]string {
	out := make(map[string]string, len(vars))
	for k, v := range vars {
		if isSensitiveHTTPKey(k) {
			out[k] = ""
		} else {
			out[k] = v
		}
	}
	return out
}

func (m *HTTPModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "http",
		Label:          "HTTP",
		Description:    "Local API request tester, collections, environments, and persistent webhook catcher",
		Icon:           "http",
		Order:          70,
		DefaultEnabled: true,
	}
}

func (m *HTTPModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `
			CREATE TABLE IF NOT EXISTS http_collections (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				parent_id TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS http_requests (
				id TEXT PRIMARY KEY,
				collection_id TEXT NOT NULL DEFAULT '',
				name TEXT NOT NULL,
				request_json TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS http_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				request_json TEXT NOT NULL,
				status INTEGER NOT NULL DEFAULT 0,
				duration_ms INTEGER NOT NULL DEFAULT 0,
				executed_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS http_environments (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				variables_json TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS http_webhooks (
				id TEXT PRIMARY KEY,
				event_json TEXT NOT NULL,
				captured_at TEXT NOT NULL
			);`,
		},
		{
			Version: 2,
			DDL: `
			CREATE TABLE IF NOT EXISTS http_extractors (
				id TEXT PRIMARY KEY,
				request_id TEXT NOT NULL DEFAULT '',
				target_var TEXT NOT NULL,
				source TEXT NOT NULL DEFAULT 'json',
				expression TEXT NOT NULL,
				is_secret INTEGER NOT NULL DEFAULT 0
			);
			CREATE TABLE IF NOT EXISTS http_assertions (
				id TEXT PRIMARY KEY,
				request_id TEXT NOT NULL DEFAULT '',
				kind TEXT NOT NULL,
				target TEXT NOT NULL DEFAULT '',
				operator TEXT NOT NULL DEFAULT 'eq',
				expected TEXT NOT NULL DEFAULT ''
			);
			CREATE TABLE IF NOT EXISTS webhook_forward_rules (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				path_prefix TEXT NOT NULL DEFAULT '',
				header_name TEXT NOT NULL DEFAULT '',
				header_value TEXT NOT NULL DEFAULT '',
				target_url TEXT NOT NULL,
				enabled INTEGER NOT NULL DEFAULT 1
			);`,
		},
		{
			Version: 3,
			DDL: `
			ALTER TABLE http_environments ADD COLUMN secret_ref TEXT NOT NULL DEFAULT '';
			ALTER TABLE http_environments ADD COLUMN secret_keys_json TEXT NOT NULL DEFAULT '[]';
			ALTER TABLE http_requests ADD COLUMN secret_ref TEXT NOT NULL DEFAULT '';`,
		},
	}
}

func (m *HTTPModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "http",
			Summary: "Show webhook status or run a collection: http [status | run <collection> [--env <env>] [--stop-on-error]]",
			Run:     m.runHTTPCLI,
		},
	}
}

func (m *HTTPModule) Init(deps Deps) error {
	httpclient.SetHARCreatorVersion(AppVersion)
	wh := httpclient.NewWebhookServer()
	if deps.DB != nil && deps.DB.SQL() != nil {
		func() {
			rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT event_json FROM http_webhooks ORDER BY rowid ASC LIMIT 100`)
			if err != nil {
				return
			}
			defer func() { _ = rows.Close() }()
			var seeded []httpclient.WebhookEvent
			for rows.Next() {
				var raw string
				if rows.Scan(&raw) == nil {
					var ev httpclient.WebhookEvent
					if json.Unmarshal([]byte(raw), &ev) == nil && ev.ID != "" {
						seeded = append(seeded, ev)
					}
				}
			}
			if rows.Err() == nil && len(seeded) > 0 {
				wh.SeedEvents(seeded)
			}
		}()
	}
	wh.SetOnEvent(func(ev httpclient.WebhookEvent) {
		if deps.DB != nil && deps.DB.SQL() != nil {
			redacted := redactWebhookEvent(ev)
			if raw, err := json.Marshal(redacted); err == nil {
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`INSERT OR REPLACE INTO http_webhooks (id, event_json, captured_at) VALUES (?, ?, ?)`,
					redacted.ID, string(raw), time.Now().UTC().Format(time.RFC3339),
				)
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`DELETE FROM http_webhooks WHERE id NOT IN (SELECT id FROM http_webhooks ORDER BY rowid DESC LIMIT 100)`,
				)
			}
			m.autoForwardWebhook(wh, ev, deps)
		}
		summary := httpclient.WebhookEvent{
			ID:        ev.ID,
			Time:      ev.Time,
			Method:    ev.Method,
			Path:      ev.Path,
			HMACValid: ev.HMACValid,
		}
		Publish(deps.Bus, "http:webhook-event", summary)
		if deps.EventsEmit != nil {
			deps.EventsEmit("http:webhook-event", summary)
		}
	})
	m.mu.Lock()
	m.deps = deps
	m.webhooks = wh
	if m.inFlight == nil {
		m.inFlight = make(map[string]*inFlightHTTP)
	}
	if m.sessionVars == nil {
		m.sessionVars = make(map[string]string)
	}
	m.mu.Unlock()
	return nil
}

func (m *HTTPModule) Close() error {
	m.mu.Lock()
	wh := m.webhooks
	m.webhooks = nil
	for id, entry := range m.inFlight {
		entry.cancel()
		delete(m.inFlight, id)
	}
	m.mu.Unlock()
	if wh != nil {
		wh.Stop()
	}
	stopTrafficProxyForModule(m)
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

func (m *HTTPModule) dbDeps() (Deps, error) {
	_, deps, err := m.server()
	if err != nil {
		return Deps{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return Deps{}, fmt.Errorf("http database unavailable")
	}
	return deps, nil
}

// HTTPAPI exposes HTTP client, collections, environments, history, and webhook RPC methods to Wails.
type HTTPAPI struct {
	m *HTTPModule
}

func (api *HTTPAPI) SendHTTPRequest(req httpclient.Request) (httpclient.Response, error) {
	return api.SendHTTPRequestTracked("", req)
}

func (api *HTTPAPI) SendHTTPRequestTracked(requestID string, req httpclient.Request) (httpclient.Response, error) {
	return api.SendHTTPRequestWithEnv(requestID, "", req)
}

func (api *HTTPAPI) CancelHTTPRequest(requestID string) {
	api.m.mu.Lock()
	if entry, ok := api.m.inFlight[requestID]; ok {
		entry.cancel()
		delete(api.m.inFlight, requestID)
	}
	api.m.mu.Unlock()
}

func (api *HTTPAPI) ExportRequestAsCurl(req httpclient.Request) string {
	return httpclient.ToCurl(req)
}
