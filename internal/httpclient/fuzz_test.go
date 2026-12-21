package httpclient

import "testing"

func FuzzHTTPVarInterpolate(f *testing.F) {
	f.Add("https://{{host}}/v1?k={{api_key}}", "host", "app.test", "api_key", "secret123")
	f.Add("{{{{nested}}}} {{ unknown }} {{}}", "nested", "{{nested}}", "token", "abc")
	f.Add("Bearer {{bearer_token}}", "bearer_token", "tok_live", "host", "127.0.0.1")
	f.Add("no placeholders at all", "a", "b", "c", "d")
	f.Add("{{unclosed", "unclosed", "val", "k", "v")
	f.Add("}}closed-first{{k}}", "k", "v", "secret", "s")
	f.Add("{{a}}{{a}}{{a}}{{a}}{{a}}", "a", "{{b}}", "b", "loop")
	f.Add("", "", "", "", "")

	f.Fuzz(func(t *testing.T, tpl, envKey, envVal, sessKey, sessVal string) {
		envVars := map[string]string{envKey: envVal}
		sessVars := map[string]string{sessKey: sessVal}

		req := Request{
			Method:     "POST",
			URL:        tpl,
			Headers:    map[string]string{"X-Test": tpl},
			Body:       tpl,
			AuthUser:   tpl,
			AuthToken:  tpl,
			AuthHeader: tpl,
			Multipart:  map[string]string{"f": tpl},
		}

		res := InterpolateRequest(req, envVars, sessVars)
		if len(res.Request.URL) > MaxInterpolatedBytes {
			t.Fatalf("URL exceeded max cap: %d", len(res.Request.URL))
		}
		if len(res.Request.Body) > MaxInterpolatedBytes {
			t.Fatalf("Body exceeded max cap: %d", len(res.Request.Body))
		}
		if req.URL != tpl || req.Body != tpl {
			t.Fatal("InterpolateRequest mutated input request")
		}
	})
}
