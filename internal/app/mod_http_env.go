package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

// SessionVarView represents an ephemeral in-memory HTTP session variable for UI display.
// Secret values are always masked before crossing the RPC boundary.
type SessionVarView struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	IsSecret bool   `json:"isSecret"`
}

func (m *HTTPModule) loadEnvironmentVars(deps Deps, envID string) map[string]string {
	id := strings.TrimSpace(envID)
	if id == "" || deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	var raw, secretRef string
	err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT variables_json, secret_ref FROM http_environments WHERE id = ?`, id).Scan(&raw, &secretRef)
	if err != nil {
		return nil
	}
	vars := make(map[string]string)
	if json.Unmarshal([]byte(raw), &vars) != nil {
		return nil
	}
	if secretRef != "" {
		for k, v := range loadHTTPEnvSecrets(deps, secretRef) {
			if v != "" {
				vars[k] = v
			}
		}
	}
	return vars
}

func (m *HTTPModule) snapshotSessionVars() map[string]string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.sessionVars) == 0 {
		return nil
	}
	return maps.Clone(m.sessionVars)
}

// SetActiveHTTPEnvironment selects the active environment used for {{var}} interpolation.
// Passing an empty envID clears the active environment selection.
func (api *HTTPAPI) SetActiveHTTPEnvironment(envID string) error {
	_, deps, err := api.m.server()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(envID)
	if id != "" && deps.DB != nil && deps.DB.SQL() != nil {
		var found string
		err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT id FROM http_environments WHERE id = ?`, id).Scan(&found)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("environment %q not found", id)
		}
		if err != nil {
			return err
		}
	}
	api.m.mu.Lock()
	api.m.activeEnvID = id
	api.m.mu.Unlock()
	return nil
}

// GetActiveHTTPEnvironment returns the currently active environment ID (empty if none).
func (api *HTTPAPI) GetActiveHTTPEnvironment() string {
	api.m.mu.RLock()
	defer api.m.mu.RUnlock()
	return api.m.activeEnvID
}

// GetSessionVars returns active ephemeral session variables with secret values masked.
func (api *HTTPAPI) GetSessionVars() []SessionVarView {
	api.m.mu.RLock()
	defer api.m.mu.RUnlock()
	if len(api.m.sessionVars) == 0 {
		return []SessionVarView{}
	}
	keys := make([]string, 0, len(api.m.sessionVars))
	for k := range api.m.sessionVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]SessionVarView, 0, len(keys))
	for _, k := range keys {
		secret := httpclient.IsSecretVarName(k)
		val := api.m.sessionVars[k]
		if secret {
			val = "••••••••"
		}
		out = append(out, SessionVarView{
			Key:      k,
			Value:    val,
			IsSecret: secret,
		})
	}
	return out
}

// SetSessionVar sets an ephemeral in-memory session variable (never persisted to SQLite).
func (api *HTTPAPI) SetSessionVar(key, value string) error {
	if _, _, err := api.m.server(); err != nil {
		return err
	}
	k := strings.TrimSpace(key)
	if k == "" {
		return fmt.Errorf("variable name is required")
	}
	api.m.mu.Lock()
	if api.m.sessionVars == nil {
		api.m.sessionVars = make(map[string]string)
	}
	api.m.sessionVars[k] = value
	api.m.mu.Unlock()
	return nil
}

// DeleteSessionVar removes a single ephemeral session variable by key.
func (api *HTTPAPI) DeleteSessionVar(key string) error {
	if _, _, err := api.m.server(); err != nil {
		return err
	}
	k := strings.TrimSpace(key)
	api.m.mu.Lock()
	delete(api.m.sessionVars, k)
	api.m.mu.Unlock()
	return nil
}

// ClearSessionVars wipes all ephemeral session variables from memory.
func (api *HTTPAPI) ClearSessionVars() {
	api.m.mu.Lock()
	clear(api.m.sessionVars)
	api.m.mu.Unlock()
}

func defaultHTTPCookieScope(envID string) string {
	id := strings.TrimSpace(envID)
	if id == "" {
		return "default"
	}
	return "env:" + id
}

// executeHTTPRequestWithJar is the single unified cookie-jar-aware HTTP execution path used by
// SendHTTPRequestWithEnv, SendHTTPMultipartRequest, and RunHTTPCollection. It hydrates OS keyring
// secrets, interpolates {{var}} templates, attaches matching cookies, tracks cancellation via
// requestID, persists non-expired Set-Cookie responses (RFC 6265 validated), honors per-request
// TimeoutSec up to 120s, and optionally appends the uninterpolated redacted request to http_history.
func (api *HTTPAPI) executeHTTPRequestWithJar(
	parentCtx context.Context,
	requestID, envID, cookieScope string,
	req httpclient.Request,
	files []httpclient.MultipartFile,
	interpolate bool,
	recordHistory bool,
) (httpclient.Response, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	effectiveEnvID := strings.TrimSpace(envID)
	if effectiveEnvID == "" {
		effectiveEnvID = api.GetActiveHTTPEnvironment()
	}
	execReq := req
	if interpolate {
		envVars := api.m.loadEnvironmentVars(deps, effectiveEnvID)
		sessVars := api.m.snapshotSessionVars()
		hydrated := hydrateHTTPRequestSecrets(deps, req)
		execReq = httpclient.InterpolateRequest(hydrated, envVars, sessVars).Request
	}

	scope := strings.TrimSpace(cookieScope)
	if scope == "" {
		scope = defaultHTTPCookieScope(effectiveEnvID)
	}
	if scope != "" && deps.DB != nil && deps.DB.SQL() != nil {
		hasCookieHdr := false
		for k := range execReq.Headers {
			if strings.EqualFold(strings.TrimSpace(k), "cookie") {
				hasCookieHdr = true
				break
			}
		}
		if !hasCookieHdr {
			if stored, cerr := deps.DB.ResolveHTTPCookies(deps.Secrets, scope); cerr == nil && len(stored) > 0 {
				items := make([]httpclient.CookieItem, 0, len(stored))
				for _, sc := range stored {
					items = append(items, httpclient.CookieItem{
						Name:      sc.Name,
						Value:     sc.Value,
						Domain:    sc.Domain,
						Path:      sc.Path,
						Secure:    sc.Secure,
						HttpOnly:  sc.HttpOnly,
						SameSite:  sc.SameSite,
						ExpiresAt: sc.ExpiresAt,
					})
				}
				matched := httpclient.MatchCookiesForURL(execReq.URL, items, time.Now().UTC())
				if hdrVal := httpclient.FormatCookieHeader(matched); hdrVal != "" {
					if execReq.Headers == nil {
						execReq.Headers = make(map[string]string)
					} else {
						execReq.Headers = maps.Clone(execReq.Headers)
					}
					execReq.Headers["Cookie"] = hdrVal
				}
			}
		}
	}

	if parentCtx == nil {
		parentCtx = deps.StopCtx
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx := parentCtx
	var cancel context.CancelFunc
	if requestID != "" {
		ctx, cancel = context.WithCancel(parentCtx)
		entry := &inFlightHTTP{cancel: cancel}
		api.m.mu.Lock()
		if prev, ok := api.m.inFlight[requestID]; ok {
			prev.cancel()
		}
		api.m.inFlight[requestID] = entry
		api.m.mu.Unlock()
		defer func() {
			cancel()
			api.m.mu.Lock()
			if cur, ok := api.m.inFlight[requestID]; ok && cur == entry {
				delete(api.m.inFlight, requestID)
			}
			api.m.mu.Unlock()
		}()
	}

	resp, setCookies, serr := httpclient.SendWithSetCookies(ctx, execReq, files)
	if serr == nil && deps.DB != nil && deps.DB.SQL() != nil {
		if scope != "" && len(setCookies) > 0 {
			now := time.Now().UTC()
			for _, ck := range httpclient.ParseSetCookieHeaders(execReq.URL, setCookies) {
				expired := false
				if ck.ExpiresAt != "" {
					if t, perr := time.Parse(time.RFC3339, ck.ExpiresAt); perr == nil && !t.After(now) {
						expired = true
					}
				}
				if expired {
					_ = deps.DB.DeleteHTTPCookieByKey(deps.Secrets, scope, ck.Domain, ck.Path, ck.Name)
					continue
				}
				sens := httpclient.IsSensitiveCookie(ck.Name, ck.HttpOnly)
				if sens && deps.Secrets == nil {
					continue
				}
				_, _ = deps.DB.UpsertHTTPCookie(deps.Secrets, store.HTTPCookieRecord{
					Scope:       scope,
					Domain:      ck.Domain,
					Path:        ck.Path,
					Name:        ck.Name,
					Value:       ck.Value,
					IsSensitive: sens,
					Secure:      ck.Secure,
					HttpOnly:    ck.HttpOnly,
					SameSite:    ck.SameSite,
					ExpiresAt:   ck.ExpiresAt,
				})
			}
		}
		if recordHistory {
			// Always persist the uninterpolated, redacted request so secret variable values
			// substituted from environment or sessionVars NEVER land in SQLite http_history.
			// #nosec G117 -- Explicitly redacted via redactHTTPRequest before persistence.
			if raw, merr := json.Marshal(redactHTTPRequest(req)); merr == nil {
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`INSERT INTO http_history (request_json, status, duration_ms, executed_at) VALUES (?, ?, ?, ?)`,
					string(raw), resp.Status, resp.DurationMs, time.Now().UTC().Format(time.RFC3339),
				)
				_, _ = deps.DB.SQL().ExecContext(context.Background(),
					`DELETE FROM http_history WHERE id NOT IN (SELECT id FROM http_history ORDER BY id DESC LIMIT 200)`,
				)
			}
		}
	}
	return resp, serr
}

// SendHTTPRequestWithEnv interpolates {{var}} templates using envID (or the active environment
// when envID is empty) overlaid with ephemeral sessionVars, executes the request through the
// unified cookie-jar executor, and records only the uninterpolated redacted request in http_history.
func (api *HTTPAPI) SendHTTPRequestWithEnv(requestID, envID string, req httpclient.Request) (httpclient.Response, error) {
	return api.executeHTTPRequestWithJar(context.TODO(), requestID, envID, "", req, nil, true, true)
}
