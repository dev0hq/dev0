package httpclient

import "testing"

func FuzzParseOpenAPIOrPostman(f *testing.F) {
	f.Add(`{"openapi":"3.0.3","info":{"title":"T"},"servers":[{"url":"http://api.test"}],"paths":{"/u":{"get":{"summary":"List","tags":["U"]}}}}`)
	f.Add(`{"info":{"name":"P","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},"item":[{"name":"Req","request":{"method":"POST","url":"http://api.test/x","body":{"mode":"raw","raw":"{}"}}}]}`)
	f.Add(`{"paths":{"/a":{"post":{"requestBody":{"content":{"application/json":{"schema":{"properties":{"id":{"type":"integer"}}}}}}}}}}`)
	f.Add(`{}`)
	f.Add(``)
	f.Add(`{"paths":`)
	f.Add(`[[[[[[[[`)

	f.Fuzz(func(t *testing.T, raw string) {
		col, err := ParseOpenAPIOrPostman(raw)
		if err == nil && len(col.Requests) > maxImportedReqs {
			t.Fatalf("parsed %d requests, exceeds cap %d", len(col.Requests), maxImportedReqs)
		}
		if err == nil {
			_, _ = ExportOpenAPI3(col)
		}
	})
}

func FuzzEvaluateExtractors(f *testing.F) {
	f.Add(200, "X-Id", "abc", `{"data":{"items":[{"id":7}]}}`, "jsonpath", `$.data.items[0].id`)
	f.Add(201, "Content-Type", "application/json", `id=42`, "regex", `id=(\d+)`)
	f.Add(404, "X-Req", "r1", `not json`, "header", "x-req")
	f.Add(200, "", "", `{"a":1}`, "jsonpath", `[[[`)
	f.Add(200, "", "", `{}`, "regex", `[unclosed`)
	f.Add(200, "", "", `{}`, "invalid", `foo`)

	f.Fuzz(func(t *testing.T, status int, hKey, hVal, body, source, expr string) {
		hdrs := map[string]string{}
		if hKey != "" {
			hdrs[hKey] = hVal
		}
		_, _ = EvaluateResponseExtractors(status, hdrs, body, []ResponseExtractorRule{
			{VarName: "v", Source: source, Expression: expr},
		})
	})
}
