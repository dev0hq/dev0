package httpclient

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseOpenAPI3Full(t *testing.T) {
	spec := `{
		"openapi": "3.1.0",
		"info": {"title": "Orders API", "description": "Order management"},
		"servers": [{"url": "https://{env}.api.test/v1", "variables": {"env": {"default": "local"}}}],
		"paths": {
			"/orders": {
				"parameters": [{"name": "X-Tenant", "in": "header", "example": "acme"}],
				"get": {
					"summary": "List orders",
					"tags": ["Orders"],
					"parameters": [{"name": "limit", "in": "query", "schema": {"default": 25}}]
				},
				"post": {
					"operationId": "createOrder",
					"tags": ["Orders"],
					"requestBody": {
						"content": {
							"application/json": {
								"schema": {
									"type": "object",
									"properties": {
										"sku": {"type": "string", "example": "WIDGET-1"},
										"qty": {"type": "integer", "default": 2}
									}
								}
							}
						}
					}
				}
			}
		}
	}`

	col, err := ParseOpenAPIOrPostman(spec)
	if err != nil {
		t.Fatalf("ParseOpenAPIOrPostman: %v", err)
	}
	if col.Format != "openapi3" || col.Name != "Orders API" || col.BaseURL != "https://local.api.test/v1" {
		t.Fatalf("unexpected collection metadata: %+v", col)
	}
	if len(col.Requests) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(col.Requests))
	}
	getReq := col.Requests[0]
	if getReq.Request.Method != "GET" || getReq.Request.URL != "https://local.api.test/v1/orders?limit=25" {
		t.Fatalf("unexpected GET request: %+v", getReq)
	}
	if getReq.Request.Headers["X-Tenant"] != "acme" {
		t.Fatalf("expected merged path header X-Tenant=acme, got %+v", getReq.Request.Headers)
	}
	postReq := col.Requests[1]
	if postReq.Name != "createOrder" || !strings.Contains(postReq.Request.Body, `"WIDGET-1"`) {
		t.Fatalf("unexpected POST request: %+v", postReq)
	}
}

func TestParsePostmanV2AndExportOpenAPI3RoundTrip(t *testing.T) {
	postman := `{
		"info": {
			"name": "Demo API",
			"description": "Postman import test",
			"schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"
		},
		"variable": [{"key": "baseUrl", "value": "http://demo.test"}],
		"item": [
			{
				"name": "Users",
				"item": [
					{
						"name": "Create User",
						"request": {
							"method": "POST",
							"header": [
								{"key": "X-Trace", "value": "abc"},
								{"key": "Authorization", "value": "Bearer super_secret_token"},
								{"key": "X-Disabled", "value": "skip", "disabled": true}
							],
							"url": {
								"host": ["demo", "test"],
								"path": ["users"],
								"query": [{"key": "dryRun", "value": "1"}]
							},
							"body": {"mode": "raw", "raw": "{\"name\":\"alice\"}"}
						}
					}
				]
			}
		]
	}`

	col, err := ParseOpenAPIOrPostman(postman)
	if err != nil {
		t.Fatalf("ParseOpenAPIOrPostman: %v", err)
	}
	if col.Format != "postman_v2" || col.Name != "Demo API" || col.Variables["baseUrl"] != "http://demo.test" {
		t.Fatalf("unexpected postman collection: %+v", col)
	}
	if len(col.Requests) != 1 {
		t.Fatalf("expected 1 request, got %d", len(col.Requests))
	}
	r := col.Requests[0]
	if r.Folder != "Users" || r.Request.URL != "https://demo.test/users?dryRun=1" {
		t.Fatalf("unexpected parsed request: %+v", r)
	}
	if _, hasDisabled := r.Request.Headers["X-Disabled"]; hasDisabled {
		t.Fatalf("disabled header should have been skipped: %+v", r.Request.Headers)
	}

	exported, err := ExportOpenAPI3(col)
	if err != nil {
		t.Fatalf("ExportOpenAPI3: %v", err)
	}
	if strings.Contains(exported, "super_secret_token") {
		t.Fatalf("ExportOpenAPI3 leaked secret header value: %s", exported)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(exported), &doc); err != nil {
		t.Fatalf("exported OpenAPI JSON invalid: %v", err)
	}
	if doc["openapi"] != "3.0.3" {
		t.Fatalf("expected openapi 3.0.3, got %v", doc["openapi"])
	}

	// Re-import exported OpenAPI spec.
	roundTrip, err := ParseOpenAPIOrPostman(exported)
	if err != nil || len(roundTrip.Requests) != 1 || roundTrip.Requests[0].Request.Method != "POST" {
		t.Fatalf("round-trip failed: col=%+v err=%v", roundTrip, err)
	}
}
