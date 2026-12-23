package httpclient

import "testing"

func TestEvaluateResponseExtractors(t *testing.T) {
	body := `{"data":{"user":{"name":"alice"},"items":[{"id":101,"meta":{"x-code":"ABC"}}],"special-key":"found"}}`
	headers := map[string]string{
		"X-Request-Id": "req-99",
		"Content-Type": "application/json",
	}

	got, err := EvaluateResponseExtractors(200, headers, body, []ResponseExtractorRule{
		{VarName: "userName", Source: "jsonpath", Expression: "$.data.user.name"},
		{VarName: "firstID", Source: "jsonpath", Expression: "$.data.items[0].id"},
		{VarName: "metaCode", Source: "jsonpath", Expression: `data.items[0].meta["x-code"]`},
		{VarName: "special", Source: "jsonpath", Expression: `data['special-key']`},
		{VarName: "reqID", Source: "header", Expression: "x-request-id"},
		{VarName: "capID", Source: "regex", Expression: `"id":(\d+)`},
		{VarName: "missing", Source: "jsonpath", Expression: "$.data.none"},
	})
	if err != nil {
		t.Fatalf("EvaluateResponseExtractors: %v", err)
	}
	want := map[string]string{
		"userName": "alice",
		"firstID":  "101",
		"metaCode": "ABC",
		"special":  "found",
		"reqID":    "req-99",
		"capID":    "101",
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected extracted count: got=%+v want=%+v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("key %q: got %q, want %q", k, got[k], v)
		}
	}

	// Unsupported source and bad regex must return errors.
	if _, err := EvaluateResponseExtractors(200, headers, body, []ResponseExtractorRule{
		{VarName: "bad", Source: "xpath", Expression: "//div"},
	}); err == nil {
		t.Fatal("expected error for unsupported source")
	}
	if _, err := EvaluateResponseExtractors(200, headers, body, []ResponseExtractorRule{
		{VarName: "bad", Source: "regex", Expression: "[unclosed"},
	}); err == nil {
		t.Fatal("expected error for invalid regex")
	}
}
