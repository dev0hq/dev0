package app

import (
	"context"
	"database/sql"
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

func (m *HTTPModule) Init(deps Deps) error {
	httpclient.SetHARCreatorVersion(AppVersion)
	wh := httpclient.NewWebhookServer()
	if deps.DB != nil && deps.DB.SQL() != nil {
		func() {
			rows, err := deps.DB.SQL().Query(`SELECT event_json FROM http_webhooks ORDER BY rowid ASC LIMIT 100`)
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
				_, _ = deps.DB.SQL().Exec(
					`INSERT OR REPLACE INTO http_webhooks (id, event_json, captured_at) VALUES (?, ?, ?)`,
					redacted.ID, string(raw), time.Now().UTC().Format(time.RFC3339),
				)
				_, _ = deps.DB.SQL().Exec(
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

func (api *HTTPAPI) ListHTTPCollections() ([]HTTPCollection, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().Query(`SELECT id, name, parent_id, created_at FROM http_collections ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPCollection, 0)
	for rows.Next() {
		var c HTTPCollection
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) SaveHTTPCollection(c HTTPCollection) (HTTPCollection, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPCollection{}, err
	}
	if c.Name == "" {
		return HTTPCollection{}, fmt.Errorf("collection name required")
	}
	if c.ID == "" {
		c.ID, err = store.NewSecretRef("hcol")
		if err != nil {
			return HTTPCollection{}, err
		}
	}
	if c.CreatedAt == "" {
		c.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO http_collections (id, name, parent_id, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, parent_id=excluded.parent_id`,
		c.ID, c.Name, c.ParentID, c.CreatedAt,
	)
	return c, err
}

func (api *HTTPAPI) DeleteHTTPCollection(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	if deps.Secrets != nil {
		if rows, qerr := deps.DB.SQL().Query(`SELECT secret_ref FROM http_requests WHERE collection_id = ? AND secret_ref != ''`, id); qerr == nil {
			var refs []string
			for rows.Next() {
				var ref string
				if rows.Scan(&ref) == nil && strings.TrimSpace(ref) != "" {
					refs = append(refs, ref)
				}
			}
			_ = rows.Err()
			_ = rows.Close()
			for _, ref := range refs {
				_ = deps.Secrets.Delete(ref)
			}
		}
	}
	tx, err := deps.DB.SQL().Begin()
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM http_extractors WHERE request_id IN (SELECT id FROM http_requests WHERE collection_id = ?)`,
		`DELETE FROM http_assertions WHERE request_id IN (SELECT id FROM http_requests WHERE collection_id = ?)`,
		`DELETE FROM http_requests WHERE collection_id = ?`,
		`DELETE FROM http_collections WHERE id = ?`,
	} {
		if _, err := tx.Exec(stmt, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (api *HTTPAPI) ListHTTPRequests(collectionID string) ([]HTTPSavedRequest, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if collectionID == "" {
		rows, err = deps.DB.SQL().Query(`SELECT id, collection_id, name, request_json, secret_ref, updated_at FROM http_requests ORDER BY name`)
	} else {
		rows, err = deps.DB.SQL().Query(`SELECT id, collection_id, name, request_json, secret_ref, updated_at FROM http_requests WHERE collection_id = ? ORDER BY name`, collectionID)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPSavedRequest, 0)
	for rows.Next() {
		var r HTTPSavedRequest
		var raw, secretRef string
		if err := rows.Scan(&r.ID, &r.CollectionID, &r.Name, &raw, &secretRef, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &r.Request)
		if secretRef != "" && r.Request.SecretRef == "" {
			r.Request.SecretRef = secretRef
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (api *HTTPAPI) SaveHTTPRequest(r HTTPSavedRequest) (HTTPSavedRequest, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	if r.Name == "" {
		return HTTPSavedRequest{}, fmt.Errorf("request name required")
	}
	var existingRef string
	if r.ID == "" {
		r.ID, err = store.NewSecretRef("hreq")
		if err != nil {
			return HTTPSavedRequest{}, err
		}
	} else {
		_ = deps.DB.SQL().QueryRow(`SELECT secret_ref FROM http_requests WHERE id = ?`, r.ID).Scan(&existingRef)
	}
	r.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	scrubbed, err := persistHTTPRequestSecrets(deps, existingRef, r.Request)
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	r.Request = scrubbed
	raw, err := json.Marshal(r.Request)
	if err != nil {
		return HTTPSavedRequest{}, err
	}
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO http_requests (id, collection_id, name, request_json, secret_ref, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET collection_id=excluded.collection_id, name=excluded.name, request_json=excluded.request_json, secret_ref=excluded.secret_ref, updated_at=excluded.updated_at`,
		r.ID, r.CollectionID, r.Name, string(raw), r.Request.SecretRef, r.UpdatedAt,
	)
	return r, err
}

func (api *HTTPAPI) DeleteHTTPRequest(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	var existingRef string
	if deps.Secrets != nil && deps.DB.SQL().QueryRow(`SELECT secret_ref FROM http_requests WHERE id = ?`, id).Scan(&existingRef) == nil && existingRef != "" {
		_ = deps.Secrets.Delete(existingRef)
	}
	tx, err := deps.DB.SQL().Begin()
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM http_extractors WHERE request_id = ?`,
		`DELETE FROM http_assertions WHERE request_id = ?`,
		`DELETE FROM http_requests WHERE id = ?`,
	} {
		if _, err := tx.Exec(stmt, id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (api *HTTPAPI) ListHTTPHistory(limit int) ([]HTTPHistoryItem, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := deps.DB.SQL().Query(`SELECT id, request_json, status, duration_ms, executed_at FROM http_history ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPHistoryItem, 0)
	for rows.Next() {
		var it HTTPHistoryItem
		var raw string
		if err := rows.Scan(&it.ID, &raw, &it.Status, &it.DurationMs, &it.ExecutedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(raw), &it.Request)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) ClearHTTPHistory() error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM http_history`)
	return err
}

func (api *HTTPAPI) ListHTTPEnvironments() ([]HTTPEnvironment, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().Query(`SELECT id, name, variables_json, secret_ref, secret_keys_json, updated_at FROM http_environments ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]HTTPEnvironment, 0)
	for rows.Next() {
		var env HTTPEnvironment
		var raw, secretKeysJSON string
		if err := rows.Scan(&env.ID, &env.Name, &raw, &env.SecretRef, &secretKeysJSON, &env.UpdatedAt); err != nil {
			return nil, err
		}
		env.Variables = map[string]string{}
		_ = json.Unmarshal([]byte(raw), &env.Variables)
		if secretKeysJSON != "" && secretKeysJSON != "[]" {
			_ = json.Unmarshal([]byte(secretKeysJSON), &env.SecretKeys)
		}
		out = append(out, env)
	}
	return out, rows.Err()
}

func (api *HTTPAPI) SaveHTTPEnvironment(env HTTPEnvironment) (HTTPEnvironment, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return HTTPEnvironment{}, err
	}
	if env.Name == "" {
		return HTTPEnvironment{}, fmt.Errorf("environment name required")
	}
	var existingRef string
	if env.ID == "" {
		env.ID, err = store.NewSecretRef("henv")
		if err != nil {
			return HTTPEnvironment{}, err
		}
	} else {
		_ = deps.DB.SQL().QueryRow(`SELECT secret_ref FROM http_environments WHERE id = ?`, env.ID).Scan(&existingRef)
	}
	if env.Variables == nil {
		env.Variables = map[string]string{}
	}
	env, err = persistHTTPEnvSecrets(deps, existingRef, env)
	if err != nil {
		return HTTPEnvironment{}, err
	}
	env.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.Marshal(env.Variables)
	if err != nil {
		return HTTPEnvironment{}, err
	}
	secretKeysRaw := "[]"
	if len(env.SecretKeys) > 0 {
		if b, merr := json.Marshal(env.SecretKeys); merr == nil {
			secretKeysRaw = string(b)
		}
	}
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO http_environments (id, name, variables_json, secret_ref, secret_keys_json, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, variables_json=excluded.variables_json, secret_ref=excluded.secret_ref, secret_keys_json=excluded.secret_keys_json, updated_at=excluded.updated_at`,
		env.ID, env.Name, string(raw), env.SecretRef, secretKeysRaw, env.UpdatedAt,
	)
	return env, err
}

func (api *HTTPAPI) DeleteHTTPEnvironment(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	var existingRef string
	if deps.Secrets != nil && deps.DB.SQL().QueryRow(`SELECT secret_ref FROM http_environments WHERE id = ?`, id).Scan(&existingRef) == nil && existingRef != "" {
		_ = deps.Secrets.Delete(existingRef)
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM http_environments WHERE id = ?`, id)
	if err == nil {
		api.m.mu.Lock()
		if api.m.activeEnvID == id {
			api.m.activeEnvID = ""
		}
		api.m.mu.Unlock()
	}
	return err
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
		_, _ = deps.DB.SQL().Exec(`DELETE FROM http_webhooks WHERE id = ?`, eventID)
	}
	return nil
}

func (api *HTTPAPI) ClearWebhooks() {
	if wh, deps, err := api.m.server(); err == nil {
		wh.Clear()
		if deps.DB != nil && deps.DB.SQL() != nil {
			_, _ = deps.DB.SQL().Exec(`DELETE FROM http_webhooks`)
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
