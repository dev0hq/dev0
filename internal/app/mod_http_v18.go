package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
)

// HTTPRuleEvalResult returns extracted variables (with sensitive values redacted from persistence) and assertion outcomes.
type HTTPRuleEvalResult struct {
	Extracted      map[string]string            `json:"extracted"`
	SecretVarNames []string                     `json:"secretVarNames,omitempty"`
	Assertions     []httpclient.AssertionResult `json:"assertions"`
}

func randomHexID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (m *HTTPModule) autoForwardWebhook(wh *httpclient.WebhookServer, ev httpclient.WebhookEvent, deps Deps) {
	if wh == nil || deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	rules, err := m.api.ListWebhookForwardRules()
	if err != nil || len(rules) == 0 {
		return
	}
	matched := httpclient.MatchWebhookForwardRules(ev, rules)
	for _, r := range matched {
		rule := r
		go func() {
			if _, err := wh.Replay(ev.ID, rule.TargetURL); err != nil {
				deps.Log("webhook", "warn", fmt.Sprintf("auto-forward %q -> %s failed: %v", rule.Name, rule.TargetURL, err))
			} else {
				deps.Log("webhook", "ok", fmt.Sprintf("auto-forwarded %s %s -> %s", ev.Method, ev.Path, rule.TargetURL))
			}
		}()
	}
}

func (api *HTTPAPI) activeMergedVars(deps Deps) map[string]string {
	envVars := api.m.loadEnvironmentVars(deps, api.GetActiveHTTPEnvironment())
	sessVars := api.m.snapshotSessionVars()
	return httpclient.MergeVars(envVars, sessVars)
}

// SendGraphQL executes a GraphQL query/mutation over HTTP POST, interpolating {{var}} placeholders.
func (api *HTTPAPI) SendGraphQL(req httpclient.GraphQLRequest) (httpclient.Response, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.Response{}, err
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		req.URL, _, _ = httpclient.InterpolateString(req.URL, merged)
		req.AuthUser, _, _ = httpclient.InterpolateString(req.AuthUser, merged)
		req.AuthToken, _, _ = httpclient.InterpolateString(req.AuthToken, merged)
		req.AuthHeader, _, _ = httpclient.InterpolateString(req.AuthHeader, merged)
		if len(req.Headers) > 0 {
			hdrs := make(map[string]string, len(req.Headers))
			for k, v := range req.Headers {
				nv, _, _ := httpclient.InterpolateString(v, merged)
				hdrs[k] = nv
			}
			req.Headers = hdrs
		}
	}
	return httpclient.SendGraphQL(req)
}

// IntrospectGraphQL fetches a compact schema type/field summary from a GraphQL endpoint.
func (api *HTTPAPI) IntrospectGraphQL(rawURL string, headers map[string]string) ([]httpclient.GraphQLTypeSummary, error) {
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
	return httpclient.IntrospectGraphQL(rawURL, headers)
}

// ImportHTTPCollection parses OpenAPI 3.x, Postman v2.1, or cURL and persists redacted requests into a new collection.
func (api *HTTPAPI) ImportHTTPCollection(collectionName, raw, format string) (int, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return 0, err
	}
	items, err := httpclient.ImportCollectionSpec(raw, format)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, fmt.Errorf("no requests found in import spec")
	}
	colName := strings.TrimSpace(collectionName)
	if colName == "" {
		colName = "Imported " + time.Now().Format("2006-01-02 15:04")
	}
	colID := randomHexID()
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := deps.DB.SQL().BeginTx(context.Background(), nil)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(context.Background(), `INSERT INTO http_collections (id, name, parent_id, created_at) VALUES (?, ?, '', ?)`, colID, colName, now); err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	count := 0
	for _, it := range items {
		redacted := redactHTTPRequest(it.Request)
		// #nosec G117 -- Explicitly redacted via redactHTTPRequest above.
		reqJSON, merr := json.Marshal(redacted)
		if merr != nil {
			continue
		}
		name := strings.TrimSpace(it.Name)
		if it.Folder != "" {
			name = it.Folder + " / " + name
		}
		if name == "" {
			name = redacted.Method + " " + redacted.URL
		}
		if _, err := tx.ExecContext(context.Background(),
			`INSERT INTO http_requests (id, collection_id, name, request_json, updated_at) VALUES (?, ?, ?, ?, ?)`,
			randomHexID(), colID, name, string(reqJSON), now,
		); err != nil {
			_ = tx.Rollback()
			return 0, err
		}
		count++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	deps.Log("http", "ok", fmt.Sprintf("imported %d request(s) into %q", count, colName))
	return count, nil
}

// ListHTTPExtractors lists variable extraction rules for a request (or all when requestID is empty).
func (api *HTTPAPI) ListHTTPExtractors(requestID string) ([]httpclient.ExtractorRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	q := `SELECT id, request_id, target_var, source, expression, is_secret FROM http_extractors ORDER BY target_var ASC`
	var args []any
	if strings.TrimSpace(requestID) != "" {
		q = `SELECT id, request_id, target_var, source, expression, is_secret FROM http_extractors WHERE request_id = ? ORDER BY target_var ASC`
		args = []any{strings.TrimSpace(requestID)}
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]httpclient.ExtractorRule, 0)
	for rows.Next() {
		var r httpclient.ExtractorRule
		var sec int
		if err := rows.Scan(&r.ID, &r.RequestID, &r.TargetVar, &r.Source, &r.Expression, &sec); err != nil {
			return nil, err
		}
		r.IsSecret = sec != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveHTTPExtractor inserts or updates a response extractor rule.
func (api *HTTPAPI) SaveHTTPExtractor(r httpclient.ExtractorRule) (httpclient.ExtractorRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return httpclient.ExtractorRule{}, err
	}
	r.TargetVar = strings.TrimSpace(r.TargetVar)
	r.Expression = strings.TrimSpace(r.Expression)
	if r.TargetVar == "" || r.Expression == "" {
		return httpclient.ExtractorRule{}, fmt.Errorf("target variable and expression are required")
	}
	if strings.TrimSpace(r.ID) == "" {
		r.ID = randomHexID()
	}
	switch strings.ToLower(strings.TrimSpace(r.Source)) {
	case "header":
		r.Source = "header"
	case "jsonpath":
		r.Source = "jsonpath"
	case "regex":
		if len(r.Expression) > 512 {
			return httpclient.ExtractorRule{}, fmt.Errorf("extractor regex exceeds 512 byte limit")
		}
		if _, err := regexp.Compile(r.Expression); err != nil {
			return httpclient.ExtractorRule{}, fmt.Errorf("invalid extractor regex: %w", err)
		}
		r.Source = "regex"
	default:
		r.Source = "json"
	}
	sec := 0
	if r.IsSecret || isSensitiveHTTPKey(r.TargetVar) {
		sec = 1
		r.IsSecret = true
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO http_extractors (id, request_id, target_var, source, expression, is_secret)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET request_id=excluded.request_id, target_var=excluded.target_var, source=excluded.source, expression=excluded.expression, is_secret=excluded.is_secret`,
		r.ID, strings.TrimSpace(r.RequestID), r.TargetVar, r.Source, r.Expression, sec,
	)
	return r, err
}

// DeleteHTTPExtractor deletes an extractor rule by ID.
func (api *HTTPAPI) DeleteHTTPExtractor(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_extractors WHERE id = ?`, strings.TrimSpace(id))
	return err
}

// ListHTTPAssertions lists assertion rules for a request (or all when requestID is empty).
func (api *HTTPAPI) ListHTTPAssertions(requestID string) ([]httpclient.AssertionRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	q := `SELECT id, request_id, kind, target, operator, expected FROM http_assertions ORDER BY kind ASC`
	var args []any
	if strings.TrimSpace(requestID) != "" {
		q = `SELECT id, request_id, kind, target, operator, expected FROM http_assertions WHERE request_id = ? ORDER BY kind ASC`
		args = []any{strings.TrimSpace(requestID)}
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), q, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]httpclient.AssertionRule, 0)
	for rows.Next() {
		var r httpclient.AssertionRule
		if err := rows.Scan(&r.ID, &r.RequestID, &r.Kind, &r.Target, &r.Operator, &r.Expected); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveHTTPAssertion inserts or updates an assertion rule.
func (api *HTTPAPI) SaveHTTPAssertion(r httpclient.AssertionRule) (httpclient.AssertionRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return httpclient.AssertionRule{}, err
	}
	if strings.TrimSpace(r.Kind) == "" {
		return httpclient.AssertionRule{}, fmt.Errorf("assertion kind is required")
	}
	if strings.TrimSpace(r.ID) == "" {
		r.ID = randomHexID()
	}
	if strings.TrimSpace(r.Operator) == "" {
		r.Operator = "eq"
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO http_assertions (id, request_id, kind, target, operator, expected)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET request_id=excluded.request_id, kind=excluded.kind, target=excluded.target, operator=excluded.operator, expected=excluded.expected`,
		r.ID, strings.TrimSpace(r.RequestID), strings.TrimSpace(r.Kind), strings.TrimSpace(r.Target), strings.TrimSpace(r.Operator), r.Expected,
	)
	return r, err
}

// DeleteHTTPAssertion deletes an assertion rule by ID.
func (api *HTTPAPI) DeleteHTTPAssertion(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM http_assertions WHERE id = ?`, strings.TrimSpace(id))
	return err
}

// EvaluateHTTPRules runs saved extractors and assertions against resp.
// Secret or sensitive variable values stay exclusively in ephemeral session memory (never SQLite).
func (api *HTTPAPI) EvaluateHTTPRules(resp httpclient.Response, requestID string) (HTTPRuleEvalResult, error) {
	extractors, err := api.ListHTTPExtractors(requestID)
	if err != nil {
		return HTTPRuleEvalResult{}, err
	}
	assertions, err := api.ListHTTPAssertions(requestID)
	if err != nil {
		return HTTPRuleEvalResult{}, err
	}
	rawExtracted := httpclient.EvaluateExtractors(resp, extractors)
	secretByName := make(map[string]bool)
	for _, r := range extractors {
		if r.IsSecret || isSensitiveHTTPKey(r.TargetVar) {
			secretByName[r.TargetVar] = true
		}
	}
	publicExtracted := make(map[string]string)
	var secretNames []string
	api.m.mu.Lock()
	if api.m.sessionVars == nil {
		api.m.sessionVars = make(map[string]string)
	}
	for k, v := range rawExtracted {
		api.m.sessionVars[k] = v
		if secretByName[k] || isSensitiveHTTPKey(k) {
			secretNames = append(secretNames, k)
			publicExtracted[k] = "[session-only]"
		} else {
			publicExtracted[k] = v
		}
	}
	api.m.mu.Unlock()
	return HTTPRuleEvalResult{
		Extracted:      publicExtracted,
		SecretVarNames: secretNames,
		Assertions:     httpclient.EvaluateAssertions(resp, assertions),
	}, nil
}

// ListWebhookForwardRules returns all persisted local webhook auto-forward rules.
func (api *HTTPAPI) ListWebhookForwardRules() ([]httpclient.WebhookForwardRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, path_prefix, header_name, header_value, target_url, enabled FROM webhook_forward_rules ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]httpclient.WebhookForwardRule, 0)
	for rows.Next() {
		var r httpclient.WebhookForwardRule
		var en int
		if err := rows.Scan(&r.ID, &r.Name, &r.PathPrefix, &r.HeaderName, &r.HeaderValue, &r.TargetURL, &en); err != nil {
			return nil, err
		}
		r.Enabled = en != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveWebhookForwardRule validates TargetURL is strictly local and persists the auto-forward rule.
func (api *HTTPAPI) SaveWebhookForwardRule(r httpclient.WebhookForwardRule) (httpclient.WebhookForwardRule, error) {
	deps, err := api.m.dbDeps()
	if err != nil {
		return httpclient.WebhookForwardRule{}, err
	}
	r.Name = strings.TrimSpace(r.Name)
	r.TargetURL = strings.TrimSpace(r.TargetURL)
	if r.Name == "" || r.TargetURL == "" {
		return httpclient.WebhookForwardRule{}, fmt.Errorf("rule name and target URL are required")
	}
	if !httpclient.IsLocalTargetURL(r.TargetURL) {
		return httpclient.WebhookForwardRule{}, fmt.Errorf("webhook auto-forward target must be a local loopback or .test URL")
	}
	if strings.TrimSpace(r.ID) == "" {
		r.ID = randomHexID()
	}
	en := 0
	if r.Enabled {
		en = 1
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO webhook_forward_rules (id, name, path_prefix, header_name, header_value, target_url, enabled)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET name=excluded.name, path_prefix=excluded.path_prefix, header_name=excluded.header_name, header_value=excluded.header_value, target_url=excluded.target_url, enabled=excluded.enabled`,
		r.ID, r.Name, strings.TrimSpace(r.PathPrefix), strings.TrimSpace(r.HeaderName), r.HeaderValue, r.TargetURL, en,
	)
	return r, err
}

// DeleteWebhookForwardRule removes a webhook auto-forward rule by ID.
func (api *HTTPAPI) DeleteWebhookForwardRule(id string) error {
	deps, err := api.m.dbDeps()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM webhook_forward_rules WHERE id = ?`, strings.TrimSpace(id))
	return err
}
