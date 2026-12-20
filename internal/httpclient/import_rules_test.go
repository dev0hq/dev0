package httpclient

import "testing"

func TestImportCollectionSpecFormats(t *testing.T) {
	openapi := `{"openapi":"3.0.0","servers":[{"url":"http://api.test"}],"paths":{"/users":{"get":{"summary":"List users","tags":["Users"]}}}}`
	reqs, err := ImportCollectionSpec(openapi, "auto")
	if err != nil || len(reqs) != 1 || reqs[0].Request.URL != "http://api.test/users" || reqs[0].Folder != "Users" {
		t.Fatalf("openapi import failed: reqs=%+v err=%v", reqs, err)
	}

	postman := `{"info":{"name":"Demo"},"item":[{"name":"Auth","item":[{"name":"Login","request":{"method":"POST","header":[{"key":"Content-Type","value":"application/json"}],"url":{"raw":"http://api.test/login"},"body":{"mode":"raw","raw":"{\"a\":1}"}}}]}]}`
	reqs, err = ImportCollectionSpec(postman, "auto")
	if err != nil || len(reqs) != 1 || reqs[0].Folder != "Auth" || reqs[0].Request.Method != "POST" {
		t.Fatalf("postman import failed: reqs=%+v err=%v", reqs, err)
	}

	curlCmd := `curl -X POST "http://api.test/items" -H "Accept: application/json" -d '{"name":"widget"}'`
	reqs, err = ImportCollectionSpec(curlCmd, "auto")
	if err != nil || len(reqs) != 1 || reqs[0].Request.Method != "POST" || reqs[0].Request.Body != `{"name":"widget"}` {
		t.Fatalf("curl import failed: reqs=%+v err=%v", reqs, err)
	}
}

func TestExtractorsAssertionsAndForwardRules(t *testing.T) {
	resp := Response{
		Status:  201,
		Headers: map[string]string{"X-Request-Id": "req-42"},
		Body:    `{"data":{"token":"tok-abc","items":[{"id":7}]}}`,
	}
	extracted := EvaluateExtractors(resp, []ExtractorRule{
		{ID: "e1", TargetVar: "token", Source: "json", Expression: "data.token", IsSecret: true},
		{ID: "e2", TargetVar: "itemId", Source: "json", Expression: "data.items.0.id"},
		{ID: "e3", TargetVar: "reqId", Source: "header", Expression: "x-request-id"},
	})
	if extracted["token"] != "tok-abc" || extracted["itemId"] != "7" || extracted["reqId"] != "req-42" {
		t.Fatalf("unexpected extracted: %+v", extracted)
	}

	results := EvaluateAssertions(resp, []AssertionRule{
		{ID: "a1", Kind: "status", Operator: "eq", Expected: "201"},
		{ID: "a2", Kind: "jsonPath", Target: "data.items.0.id", Operator: "eq", Expected: "7"},
		{ID: "a3", Kind: "header", Target: "X-Missing", Operator: "exists"},
	})
	if !results[0].Passed || !results[1].Passed || results[2].Passed {
		t.Fatalf("unexpected assertion results: %+v", results)
	}

	ev := WebhookEvent{Path: "/webhooks/stripe", Headers: map[string]string{"X-Source": "stripe"}}
	rules := []WebhookForwardRule{
		{ID: "r1", PathPrefix: "/webhooks/stripe", HeaderName: "x-source", HeaderValue: "stripe", TargetURL: "http://shop.test/hook", Enabled: true},
		{ID: "r2", PathPrefix: "/webhooks/stripe", TargetURL: "https://evil.example.com/hook", Enabled: true},
	}
	matched := MatchWebhookForwardRules(ev, rules)
	if len(matched) != 1 || matched[0].ID != "r1" {
		t.Fatalf("expected only local rule r1 to match, got %+v", matched)
	}
}
