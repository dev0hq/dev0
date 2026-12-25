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
