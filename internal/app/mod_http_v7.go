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
	if err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT name FROM http_collections WHERE id = ?`, cid).Scan(&colName); err != nil {
		return "", fmt.Errorf("collection %q not found: %w", cid, err)
	}

	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name`, cid)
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
	if err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT name FROM http_collections WHERE id = ?`, cid).Scan(&colName); err != nil {
		return "", fmt.Errorf("collection %q not found: %w", cid, err)
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT name, request_json FROM http_requests WHERE collection_id = ? ORDER BY name`, cid)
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
// through the unified cookie-jar executor (sensitive cookies stored exclusively in OS keyring).
func (api *HTTPAPI) SendHTTPMultipartRequest(
	requestID, envID, cookieScope string,
	req httpclient.Request,
	files []httpclient.MultipartFile,
) (httpclient.Response, error) {
	return api.executeHTTPRequestWithJar(context.TODO(), requestID, envID, cookieScope, req, files, true, true)
}

// GraphQLWSFrameEvent carries one streamed GraphQL WS frame keyed by subscription ID.
type GraphQLWSFrameEvent struct {
	SubID string                 `json:"subId"`
	Frame httpclient.StreamFrame `json:"frame"`
}

// GraphQLWSClosedEvent reports completion or termination of a streamed GraphQL WS subscription.
type GraphQLWSClosedEvent struct {
	SubID string `json:"subId"`
	Error string `json:"error,omitempty"`
}

// StartGraphQLWSSubscription launches a cancellable graphql-transport-ws subscription streaming
// frames over EventBus and Wails events (`http:graphql-ws-frame` / `http:graphql-ws-closed`).
func (api *HTTPAPI) StartGraphQLWSSubscription(
	subID, rawURL string,
	headers map[string]string,
	initPayloadJSON, query, variablesJSON, operationName string,
	maxEvents, timeoutSec int,
) error {
	_, deps, err := api.m.server()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(subID)
	if id == "" {
		return fmt.Errorf("subscription id is required")
	}
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("GraphQL subscription query is required")
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		rawURL, _, _ = httpclient.InterpolateString(rawURL, merged)
		initPayloadJSON, _, _ = httpclient.InterpolateString(initPayloadJSON, merged)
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
			return fmt.Errorf("invalid init payload JSON: %w", err)
		}
	}
	var vars map[string]any
	if s := strings.TrimSpace(variablesJSON); s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &vars); err != nil {
			return fmt.Errorf("invalid variables JSON: %w", err)
		}
	}
	if maxEvents <= 0 || maxEvents > 500 {
		maxEvents = 100
	}
	if timeoutSec <= 0 || timeoutSec > 300 {
		timeoutSec = 60
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, time.Duration(timeoutSec)*time.Second)
	flightKey := "gqlws:" + id
	entry := &inFlightHTTP{cancel: cancel}
	api.m.mu.Lock()
	if prev, ok := api.m.inFlight[flightKey]; ok {
		prev.cancel()
	}
	api.m.inFlight[flightKey] = entry
	api.m.mu.Unlock()

	emit := func(name string, payload any) {
		Publish(deps.Bus, name, payload)
		if deps.EventsEmit != nil {
			deps.EventsEmit(name, payload)
		}
	}

	go func() {
		defer func() {
			cancel()
			api.m.mu.Lock()
			if cur, ok := api.m.inFlight[flightKey]; ok && cur == entry {
				delete(api.m.inFlight, flightKey)
			}
			api.m.mu.Unlock()
		}()
		count := 0
		subErr := httpclient.SubscribeGraphQLWS(ctx, rawURL, headers, initPayload, query, vars, operationName, func(f httpclient.StreamFrame) {
			f.Data = store.Redact(f.Data)
			emit("http:graphql-ws-frame", GraphQLWSFrameEvent{SubID: id, Frame: f})
			count++
			if count >= maxEvents {
				cancel()
			}
		})
		closed := GraphQLWSClosedEvent{SubID: id}
		if subErr != nil && ctx.Err() == nil {
			closed.Error = store.Redact(subErr.Error())
		}
		emit("http:graphql-ws-closed", closed)
	}()
	return nil
}

// CancelGraphQLWSSubscription stops an active streamed GraphQL WS subscription by ID.
func (api *HTTPAPI) CancelGraphQLWSSubscription(subID string) error {
	if _, _, err := api.m.server(); err != nil {
		return err
	}
	flightKey := "gqlws:" + strings.TrimSpace(subID)
	api.m.mu.Lock()
	if entry, ok := api.m.inFlight[flightKey]; ok {
		entry.cancel()
		delete(api.m.inFlight, flightKey)
	}
	api.m.mu.Unlock()
	return nil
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
		initPayloadJSON, _, _ = httpclient.InterpolateString(initPayloadJSON, merged)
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
		f.Data = store.Redact(f.Data)
		f.Event = store.Redact(f.Event)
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
