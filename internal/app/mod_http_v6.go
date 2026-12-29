package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
)

// ImportHTTPCollectionSpec parses an OpenAPI 3.0/3.1 JSON or Postman Collection v2.1 JSON
// into a structured collection DTO for preview/import without storing plaintext secrets.
func (api *HTTPAPI) ImportHTTPCollectionSpec(rawJSON string) (httpclient.ImportedCollection, error) {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.ImportedCollection{}, err
	}
	col, err := httpclient.ParseOpenAPIOrPostman(rawJSON)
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

// ExportHTTPCollectionOpenAPI exports a saved HTTP collection as secret-free OpenAPI 3.0.3 JSON.
func (api *HTTPAPI) ExportHTTPCollectionOpenAPI(collectionID string) (string, error) {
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

	return httpclient.ExportOpenAPI3(httpclient.ImportedCollection{
		Name:     colName,
		Format:   "openapi3",
		Requests: reqs,
	})
}

// ExtractHTTPResponseVars evaluates jsonpath, header, and regex extractors against an HTTP response.
func (api *HTTPAPI) ExtractHTTPResponseVars(status int, headers map[string]string, body string, rules []httpclient.ResponseExtractorRule) (map[string]string, error) {
	if _, _, err := api.m.server(); err != nil {
		return nil, err
	}
	return httpclient.EvaluateResponseExtractors(status, headers, body, rules)
}

// IntrospectGraphQLSchema executes standard GraphQL introspection and returns a normalized schema summary.
// Interpolates {{var}} placeholders using active environment and ephemeral session variables.
func (api *HTTPAPI) IntrospectGraphQLSchema(rawURL string, headers map[string]string) (httpclient.GraphQLSchemaSummary, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GraphQLSchemaSummary{}, err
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
	return httpclient.IntrospectGraphQLSchema(rawURL, headers)
}

// DiffHTTPResponses compares two HTTP response snapshots and returns status, header, and line-level body diffs.
func (api *HTTPAPI) DiffHTTPResponses(left, right httpclient.ResponseSnapshot) httpclient.ResponseDiffResult {
	return httpclient.DiffResponses(left, right)
}
