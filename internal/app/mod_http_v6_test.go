package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func TestHTTPV6ImportExportExtractIntrospectAndDiff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"__schema":{"queryType":{"name":"Query"},"types":[{"name":"Query","kind":"OBJECT","fields":[{"name":"ping"}]}]}}}`))
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "http_v6.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	mod := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      st,
		Secrets: newMemSecretStore(),
		StopCtx: context.Background(),
		Log:     func(string, string, string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	// ImportHTTPCollectionSpec scrubs sensitive headers.
	spec := `{
		"info": {"name": "V6 API", "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"item": [{
			"name": "Auth Check",
			"request": {
				"method": "GET",
				"header": [{"key": "Authorization", "value": "Bearer live_secret_tok"}],
				"url": "http://api.test/check"
			}
		}]
	}`
	imported, err := mod.api.ImportHTTPCollectionSpec(spec)
	if err != nil || len(imported.Requests) != 1 {
		t.Fatalf("ImportHTTPCollectionSpec: col=%+v err=%v", imported, err)
	}
	if imported.Requests[0].Request.Headers["Authorization"] != "" {
		t.Fatalf("expected scrubbed Authorization header, got %+v", imported.Requests[0].Request.Headers)
	}

	// ExportHTTPCollectionOpenAPI exports saved collection to OpenAPI 3.0.3 JSON.
	col, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "Exported"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	if _, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Users / List",
		Request: httpclient.Request{
			Method: "GET",
			URL:    "http://api.test/users?page=1",
		},
	}); err != nil {
		t.Fatalf("SaveHTTPRequest: %v", err)
	}
	exported, err := mod.api.ExportHTTPCollectionOpenAPI(col.ID)
	if err != nil {
		t.Fatalf("ExportHTTPCollectionOpenAPI: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(exported), &doc); err != nil || doc["openapi"] != "3.0.3" || !strings.Contains(exported, "/users") {
		t.Fatalf("unexpected exported OpenAPI doc: %s (err=%v)", exported, err)
	}

	// ExtractHTTPResponseVars.
	vars, err := mod.api.ExtractHTTPResponseVars(200, map[string]string{"X-Tok": "abc"}, `{"items":[{"id":7}]}`, []httpclient.ResponseExtractorRule{
		{VarName: "id", Source: "jsonpath", Expression: "$.items[0].id"},
		{VarName: "tok", Source: "header", Expression: "x-tok"},
		{VarName: "rx", Source: "regex", Expression: `"id":(\d+)`},
	})
	if err != nil || vars["id"] != "7" || vars["tok"] != "abc" || vars["rx"] != "7" {
		t.Fatalf("ExtractHTTPResponseVars: vars=%+v err=%v", vars, err)
	}

	// IntrospectGraphQLSchema.
	schema, err := mod.api.IntrospectGraphQLSchema(srv.URL, nil)
	if err != nil || len(schema.QueryFields) != 1 || schema.QueryFields[0] != "ping" {
		t.Fatalf("IntrospectGraphQLSchema: schema=%+v err=%v", schema, err)
	}

	// DiffHTTPResponses.
	diff := mod.api.DiffHTTPResponses(
		httpclient.ResponseSnapshot{Status: 200, Body: "a\nb"},
		httpclient.ResponseSnapshot{Status: 404, Body: "a\nc"},
	)
	if !diff.StatusChanged || !diff.BodyChanged {
		t.Fatalf("unexpected diff: %+v", diff)
	}
}
