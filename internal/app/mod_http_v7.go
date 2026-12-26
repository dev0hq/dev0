package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

var replaySkipHeaders = map[string]bool{
	"host":                true,
	"content-length":      true,
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailers":            true,
	"transfer-encoding":   true,
	"upgrade":             true,
}

// ImportInsomniaCollection parses an Insomnia v4 JSON export into a structured collection DTO
// with sensitive auth tokens, headers, and variables scrubbed (never persisting plaintext secrets).
func (api *HTTPAPI) ImportInsomniaCollection(rawJSON string) (httpclient.ImportedCollection, error) {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.ImportedCollection{}, err
	}
	col, err := httpclient.ParseInsomniaExport(rawJSON)
	if err != nil {
		return httpclient.ImportedCollection{}, err
	}
	for i := range col.Requests {
		col.Requests[i].Request = redactHTTPRequest(col.Requests[i].Request)
	}
	if len(col.Variables) > 0 {
		col.Variables = redactHTTPEnvVars(col.Variables)
	}
	return col, nil
}

// ExportInsomniaCollection exports a saved HTTP collection as secret-redacted Insomnia v4 JSON.
func (api *HTTPAPI) ExportInsomniaCollection(collectionID string) (string, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return "", err
	}
	cid := strings.TrimSpace(collectionID)
	if cid == "" {
		return "", fmt.Errorf("collection id required")
	}

	var colName string
	if err := deps.DB.SQL().QueryRow(`SELECT name FROM http_collections WHERE id = ?`, cid).Scan(&colName); err != nil {
		return "", fmt.Errorf("collection %q not found: %w", cid, err)
	}

	rows, err := deps.DB.SQL().Query(`SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name`, cid)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	var reqs []httpclient.ImportedRequest
	for rows.Next() {
		var name, raw string
		if err := rows.Scan(&name, &raw); err != nil {
			return "", err
		}
		var req httpclient.Request
		if json.Unmarshal([]byte(raw), &req) != nil {
			continue
		}
		folder := ""
		reqName := name
		if f, rest, ok := strings.Cut(name, " / "); ok {
			folder = strings.TrimSpace(f)
			reqName = strings.TrimSpace(rest)
		}
		reqs = append(reqs, httpclient.ImportedRequest{
			Name:    reqName,
			Folder:  folder,
			Request: redactHTTPRequest(req),
		})
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	return httpclient.ExportInsomniaV4(httpclient.ImportedCollection{
		Name:     colName,
		Format:   "insomnia_v4",
		Requests: reqs,
	})
}

// ListHTTPRealtimeTemplates lists saved WS/SSE message templates, optionally filtered by protocol.
func (api *HTTPAPI) ListHTTPRealtimeTemplates(protocol string) ([]store.HTTPRealtimeTemplate, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListHTTPRealtimeTemplates(protocol)
}

// SaveHTTPRealtimeTemplate validates, redacts secrets, and upserts a WS/SSE message template.
func (api *HTTPAPI) SaveHTTPRealtimeTemplate(tpl store.HTTPRealtimeTemplate) (store.HTTPRealtimeTemplate, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return store.HTTPRealtimeTemplate{}, err
	}
	return deps.DB.SaveHTTPRealtimeTemplate(tpl)
}

// DeleteHTTPRealtimeTemplate removes a saved WS/SSE message template by ID.
func (api *HTTPAPI) DeleteHTTPRealtimeTemplate(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	return deps.DB.DeleteHTTPRealtimeTemplate(id)
}

func (api *HTTPAPI) validateLocalReplayTarget(deps Deps, rawURL string) (string, error) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		return "", fmt.Errorf("target URL is required")
	}
	if !httpclient.IsLocalTargetURL(target) {
		return "", fmt.Errorf("target URL must be a local loopback or .test URL")
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 3*time.Second)
	defer cancel()
	validated, err := api.m.trafficProxy().ValidateTrafficTarget(ctx, target)
	if err != nil {
		return "", err
	}
	return validated.String(), nil
}

// ReplayCapturedHTTPRequest replays a captured exchange strictly against a local loopback or .test target,
// stripping hop-by-hop headers and any redacted secret placeholders.
func (api *HTTPAPI) ReplayCapturedHTTPRequest(exchangeID, overrideURL string) (httpclient.Response, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	id := strings.TrimSpace(exchangeID)
	if id == "" {
		return httpclient.Response{}, fmt.Errorf("captured exchange id is required")
	}
	exchanges := api.m.trafficProxy().List(httpclient.MaxCapturedExchanges)
	var found *httpclient.CapturedExchange
	for i := range exchanges {
		if exchanges[i].ID == id {
			found = &exchanges[i]
			break
		}
	}
	if found == nil {
		return httpclient.Response{}, fmt.Errorf("captured exchange %q not found", id)
	}

	rawTarget := found.URL
	if strings.TrimSpace(overrideURL) != "" {
		rawTarget = overrideURL
	}
	target, err := api.validateLocalReplayTarget(deps, rawTarget)
	if err != nil {
		return httpclient.Response{}, fmt.Errorf("replay target rejected: %w", err)
	}

	hdrs := make(map[string]string, len(found.ReqHeaders))
	for k, v := range found.ReqHeaders {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || replaySkipHeaders[lk] || isRedactionPlaceholder(v) {
			continue
		}
		hdrs[k] = v
	}

	method := strings.ToUpper(strings.TrimSpace(found.Method))
	if method == "" {
		method = "GET"
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	resp, err := httpclient.SendWithContext(parentCtx, httpclient.Request{
		Method:  method,
		URL:     target,
		Headers: hdrs,
		Body:    found.ReqBody,
	})
	if err != nil {
		return httpclient.Response{}, err
	}
	if deps.Log != nil {
		deps.Log("http", "ok", fmt.Sprintf("replayed captured %s %s -> %d", method, target, resp.Status))
	}
	return resp, nil
}

// ForwardWebhookToLocalSite forwards a captured webhook event strictly to a local loopback or .test site.
func (api *HTTPAPI) ForwardWebhookToLocalSite(eventID, targetURL string) (httpclient.Response, error) {
	wh, deps, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	id := strings.TrimSpace(eventID)
	if id == "" {
		return httpclient.Response{}, fmt.Errorf("webhook event id is required")
	}
	target, err := api.validateLocalReplayTarget(deps, targetURL)
	if err != nil {
		return httpclient.Response{}, fmt.Errorf("webhook forward target rejected: %w", err)
	}
	resp, err := wh.Replay(id, target)
	if err != nil {
		return httpclient.Response{}, err
	}
	if deps.Log != nil {
		deps.Log("webhook", "ok", fmt.Sprintf("forwarded event %s -> %s (%d)", id, target, resp.Status))
	}
	return resp, nil
}

// ImportHARCollection parses a HAR 1.2 JSON archive into a secret-redacted ImportedCollection.
func (api *HTTPAPI) ImportHARCollection(rawJSON string) (httpclient.ImportedCollection, error) {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.ImportedCollection{}, err
	}
	col, err := httpclient.ParseHAR(rawJSON, store.Redact)
	if err != nil {
		return httpclient.ImportedCollection{}, err
	}
	for i := range col.Requests {
		col.Requests[i].Request = redactHTTPRequest(col.Requests[i].Request)
	}
	return col, nil
}

// ExportHARCollection exports a saved HTTP collection as a secret-redacted HAR 1.2 JSON archive.
func (api *HTTPAPI) ExportHARCollection(collectionID string) (string, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return "", err
	}
	cid := strings.TrimSpace(collectionID)
	if cid == "" {
		return "", fmt.Errorf("collection id required")
	}
	var colName string
	if err := deps.DB.SQL().QueryRow(`SELECT name FROM http_collections WHERE id = ?`, cid).Scan(&colName); err != nil {
		return "", fmt.Errorf("collection %q not found: %w", cid, err)
	}
	rows, err := deps.DB.SQL().Query(`SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name`, cid)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()

	var reqs []httpclient.ImportedRequest
	for rows.Next() {
		var name, raw string
		if err := rows.Scan(&name, &raw); err != nil {
			return "", err
		}
		var req httpclient.Request
		if json.Unmarshal([]byte(raw), &req) != nil {
			continue
		}
		folder := ""
		reqName := name
		if f, rest, ok := strings.Cut(name, " / "); ok {
			folder = strings.TrimSpace(f)
			reqName = strings.TrimSpace(rest)
		}
		reqs = append(reqs, httpclient.ImportedRequest{
			Name:    reqName,
			Folder:  folder,
			Request: redactHTTPRequest(req),
		})
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return httpclient.ExportHAR(colName, reqs, store.Redact)
}

// ListHTTPCookies lists persisted cookie metadata for scope with sensitive values masked.
func (api *HTTPAPI) ListHTTPCookies(scope string) ([]store.HTTPCookieRecord, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListHTTPCookies(scope)
}

// SaveHTTPCookie persists a cookie in the workspace/env-scoped jar.
// Sensitive/auth/HttpOnly cookies are stored exclusively in store.SecretStore via an opaque SecretRef.
func (api *HTTPAPI) SaveHTTPCookie(scope string, cookie httpclient.CookieItem) (store.HTTPCookieRecord, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return store.HTTPCookieRecord{}, err
	}
	sens := httpclient.IsSensitiveCookie(cookie.Name, cookie.HttpOnly)
	rec, err := deps.DB.UpsertHTTPCookie(deps.Secrets, store.HTTPCookieRecord{
		Scope:       scope,
		Domain:      cookie.Domain,
		Path:        cookie.Path,
		Name:        cookie.Name,
		Value:       cookie.Value,
		IsSensitive: sens,
		Secure:      cookie.Secure,
		HttpOnly:    cookie.HttpOnly,
		SameSite:    cookie.SameSite,
		ExpiresAt:   cookie.ExpiresAt,
	})
	if err != nil {
		return store.HTTPCookieRecord{}, err
	}
	if rec.IsSensitive || rec.HttpOnly {
		rec.Value = ""
	}
	return rec, nil
}

// DeleteHTTPCookie deletes a single cookie and any associated OS keyring secret.
func (api *HTTPAPI) DeleteHTTPCookie(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	return deps.DB.DeleteHTTPCookie(deps.Secrets, id)
}

// ClearHTTPCookies clears all cookies for scope (or all scopes when scope == "*").
func (api *HTTPAPI) ClearHTTPCookies(scope string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	return deps.DB.ClearHTTPCookies(deps.Secrets, scope)
}

// SendHTTPMultipartRequest sends an HTTP request with optional multipart file attachments
// and persistent Cookie Jar integration (sensitive cookies stored exclusively in OS keyring).
func (api *HTTPAPI) SendHTTPMultipartRequest(
	requestID, envID, cookieScope string,
	req httpclient.Request,
	files []httpclient.MultipartFile,
) (httpclient.Response, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	effectiveEnvID := strings.TrimSpace(envID)
	if effectiveEnvID == "" {
		effectiveEnvID = api.GetActiveHTTPEnvironment()
	}
	envVars := api.m.loadEnvironmentVars(deps, effectiveEnvID)
	sessVars := api.m.snapshotSessionVars()
	hydrated := hydrateHTTPRequestSecrets(deps, req)
	interp := httpclient.InterpolateRequest(hydrated, envVars, sessVars)

	scope := strings.TrimSpace(cookieScope)
	if scope != "" && deps.DB != nil && deps.DB.SQL() != nil {
		hasCookieHdr := false
		for k := range interp.Request.Headers {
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
				matched := httpclient.MatchCookiesForURL(interp.Request.URL, items, time.Now().UTC())
				if hdrVal := httpclient.FormatCookieHeader(matched); hdrVal != "" {
					if interp.Request.Headers == nil {
						interp.Request.Headers = make(map[string]string)
					}
					interp.Request.Headers["Cookie"] = hdrVal
				}
			}
		}
	}

	parentCtx := deps.StopCtx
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

	resp, setCookies, serr := httpclient.SendWithSetCookies(ctx, interp.Request, files)
	if serr == nil && deps.DB != nil && deps.DB.SQL() != nil {
		if scope != "" && len(setCookies) > 0 {
			now := time.Now().UTC()
			for _, ck := range httpclient.ParseSetCookieHeaders(interp.Request.URL, setCookies) {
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
		if raw, merr := json.Marshal(redactHTTPRequest(req)); merr == nil {
			_, _ = deps.DB.SQL().Exec(
				`INSERT INTO http_history (request_json, status, duration_ms, executed_at) VALUES (?, ?, ?, ?)`,
				string(raw), resp.Status, resp.DurationMs, time.Now().UTC().Format(time.RFC3339),
			)
			_, _ = deps.DB.SQL().Exec(
				`DELETE FROM http_history WHERE id NOT IN (SELECT id FROM http_history ORDER BY id DESC LIMIT 200)`,
			)
		}
	}
	return resp, serr
}

// SubscribeGraphQLWS opens a bounded graphql-transport-ws subscription and returns received frames.
func (api *HTTPAPI) SubscribeGraphQLWS(
	rawURL string,
	headers map[string]string,
	initPayloadJSON, query, variablesJSON, operationName string,
	maxEvents, timeoutSec int,
) ([]httpclient.StreamFrame, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return nil, err
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		rawURL, _, _ = httpclient.InterpolateString(rawURL, merged)
		if len(headers) > 0 {
			hdrs := make(map[string]string, len(headers))
			for k, v := range headers {
				nv, _, _ := httpclient.InterpolateString(v, merged)
				hdrs[k] = nv
			}
			headers = hdrs
		}
	}
	var initPayload map[string]any
	if s := strings.TrimSpace(initPayloadJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &initPayload); err != nil {
			return nil, fmt.Errorf("invalid init payload JSON: %w", err)
		}
	}
	var vars map[string]any
	if s := strings.TrimSpace(variablesJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &vars); err != nil {
			return nil, fmt.Errorf("invalid variables JSON: %w", err)
		}
	}
	if maxEvents <= 0 || maxEvents > 100 {
		maxEvents = 20
	}
	if timeoutSec <= 0 || timeoutSec > 60 {
		timeoutSec = 10
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	frames := make([]httpclient.StreamFrame, 0, min(maxEvents, 16))
	err = httpclient.SubscribeGraphQLWS(ctx, rawURL, headers, initPayload, query, vars, operationName, func(f httpclient.StreamFrame) {
		frames = append(frames, f)
		if len(frames) >= maxEvents {
			cancel()
		}
	})
	if err != nil && ctx.Err() == nil {
		return frames, err
	}
	return frames, nil
}
