package httpclient

import "testing"

func FuzzImportParsers(f *testing.F) {
	f.Add(`{"openapi":"3.0.3","servers":[{"url":"https://api.example.test/"}],"paths":{"/items":{"get":{"summary":"List items","tags":["Items"]},"post":{"operationId":"createItem","requestBody":{"content":{"application/json":{"example":{"name":"widget"}}}}}}}}`, "auto")
	f.Add(`{"openapi":"3.1.0","paths":{"/health":{"head":{}}}}`, "openapi")
	f.Add(`{"info":{"name":"Demo"},"item":[{"name":"Folder","item":[{"name":"Nested","request":{"method":"POST","header":[{"key":"Content-Type","value":"application/json"}],"url":{"raw":"http://127.0.0.1:8080/login"},"body":{"mode":"raw","raw":"{\"ok\":true}"}}}]}]}`, "postman")
	f.Add(`{"item":[{"name":"Flat","request":{"method":"GET","url":"http://localhost/ping"}}]}`, "auto")
	f.Add(`curl -X PUT "http://api.test/v1/items/1" -H "Authorization: Bearer tok" -d '{"a":1}'`, "curl")
	f.Add(`curl --url http://api.test/hook -H 'X-Test: 1' --data-raw "hello"`, "auto")
	f.Add(`curl "unterminated`, "curl")
	f.Add(`{"paths":`, "auto")
	f.Add(`{{{{{{{{`, "auto")
	f.Add("", "auto")
	f.Add("not a spec", "unknown")

	f.Fuzz(func(t *testing.T, raw, format string) {
		for _, fm := range []string{format, "auto", "openapi", "postman", "curl"} {
			reqs, err := ImportCollectionSpec(raw, fm)
			if err == nil && len(reqs) > maxImportedReqs {
				t.Fatalf("format=%q returned %d requests, exceeds cap %d", fm, len(reqs), maxImportedReqs)
			}
		}
	})
}
