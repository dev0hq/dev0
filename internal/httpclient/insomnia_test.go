package httpclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseAndExportInsomniaV4(t *testing.T) {
	raw := `{
		"_type": "export",
		"__export_format": 4,
		"resources": [
			{"_id": "wrk_1", "_type": "workspace", "name": "Demo API", "description": "Local services"},
			{"_id": "env_1", "_type": "environment", "parentId": "wrk_1", "name": "Base", "data": {
				"baseUrl": "http://api.test",
				"api_token": "super_secret_token",
				"tenant": "acme"
			}},
			{"_id": "fld_1", "_type": "request_group", "parentId": "wrk_1", "name": "V1"},
			{"_id": "fld_2", "_type": "request_group", "parentId": "fld_1", "name": "Users"},
			{
				"_id": "req_1",
				"_type": "request",
				"parentId": "fld_2",
				"name": "Create User",
				"method": "post",
				"url": "{{ _.baseUrl }}/users",
				"headers": [
					{"name": "Content-Type", "value": "application/json"},
					{"name": "Authorization", "value": "Bearer leak_me"},
					{"name": "X-Tenant", "value": "{{ _.tenant }}"},
					{"name": "X-Disabled", "value": "ignore", "disabled": true}
				],
				"parameters": [
					{"name": "dryRun", "value": "1"},
					{"name": "token", "value": "secret_q"},
					{"name": "skip", "value": "x", "disabled": true}
				],
				"authentication": {"type": "bearer", "token": "raw_bearer_secret"},
				"body": {"mimeType": "application/json", "text": "{\"name\":\"Ada\"}"}
			},
			{
				"_id": "req_2",
				"_type": "request",
				"parentId": "wrk_1",
				"name": "Upload",
				"method": "POST",
				"url": "{{ _.baseUrl }}/upload",
				"body": {
					"mimeType": "multipart/form-data",
					"params": [
						{"name": "label", "value": "avatar"},
						{"name": "client_secret", "value": "do_not_keep"}
					]
				}
			}
		]
	}`

	col, err := ParseInsomniaExport(raw)
	if err != nil {
		t.Fatalf("ParseInsomniaExport: %v", err)
	}
	if col.Format != "insomnia_v4" || col.Name != "Demo API" || col.BaseURL != "http://api.test" {
		t.Fatalf("unexpected collection metadata: %+v", col)
	}
	if col.Variables["api_token"] != "" {
		t.Fatalf("expected secret env var scrubbed, got %q", col.Variables["api_token"])
	}
	if col.Variables["tenant"] != "acme" {
		t.Fatalf("expected non-secret env var preserved, got %q", col.Variables["tenant"])
	}
	if len(col.Requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(col.Requests))
	}

	// Requests are sorted deterministically by Folder, then Name.
	upload := col.Requests[0]
	if upload.Folder != "" || upload.Name != "Upload" {
		t.Fatalf("unexpected first request: %+v", upload)
	}
	if upload.Request.Multipart["client_secret"] != "" || upload.Request.Multipart["label"] != "avatar" {
		t.Fatalf("unexpected multipart redaction: %+v", upload.Request.Multipart)
	}

	create := col.Requests[1]
	if create.Folder != "V1/Users" || create.Request.Method != "POST" {
		t.Fatalf("unexpected folder/method: %+v", create)
	}
	if !strings.Contains(create.Request.URL, "{{baseUrl}}/users?dryRun=1&token=") || strings.Contains(create.Request.URL, "secret_q") {
		t.Fatalf("unexpected normalized/redacted URL: %q", create.Request.URL)
	}
	if create.Request.Headers["Authorization"] != "" {
		t.Fatalf("expected Authorization header scrubbed, got %q", create.Request.Headers["Authorization"])
	}
	if create.Request.Headers["X-Tenant"] != "{{tenant}}" {
		t.Fatalf("expected normalized header var, got %q", create.Request.Headers["X-Tenant"])
	}
	if _, hasDisabled := create.Request.Headers["X-Disabled"]; hasDisabled {
		t.Fatal("expected disabled header skipped")
	}
	if create.Request.AuthType != "bearer" || create.Request.AuthToken != "" || !create.Request.HasAuthSecret {
		t.Fatalf("expected scrubbed bearer auth, got %+v", create.Request)
	}

	// Inject raw secrets before export and verify ExportInsomniaV4 redacts all of them.
	col.Variables["api_token"] = "raw_env_secret_value"
	col.Requests[1].Request.Headers["Authorization"] = "Bearer raw_header_secret_value"
	col.Requests[1].Request.AuthToken = "raw_auth_token_value"
	col.Requests[0].Request.Multipart["client_secret"] = "raw_mp_secret_value"

	exported, err := ExportInsomniaV4(col)
	if err != nil {
		t.Fatalf("ExportInsomniaV4: %v", err)
	}
	for _, secret := range []string{"raw_env_secret_value", "raw_header_secret_value", "raw_auth_token_value", "raw_mp_secret_value"} {
		if strings.Contains(exported, secret) {
			t.Fatalf("exported Insomnia JSON leaked secret %q", secret)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(exported), &doc); err != nil {
		t.Fatalf("exported JSON invalid: %v", err)
	}
	if doc["_type"] != "export" || doc["__export_format"] != float64(4) {
		t.Fatalf("unexpected export header: %+v", doc)
	}
	if !strings.Contains(exported, "{{ _.baseUrl }}") {
		t.Fatalf("expected Insomnia variable syntax in export: %s", exported)
	}
}

func TestParseInsomniaExportValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", "  "},
		{"non-object", `[]`},
		{"bad-type", `{"_type":"other","__export_format":4,"resources":[{"_type":"request"}]}`},
		{"bad-format", `{"_type":"export","__export_format":3,"resources":[{"_type":"request"}]}`},
		{"no-resources", `{"_type":"export","__export_format":4,"resources":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseInsomniaExport(tc.raw); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
