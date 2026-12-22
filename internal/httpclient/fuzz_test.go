package httpclient

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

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

func FuzzCollectionRunner(f *testing.F) {
	f.Add("GET", "https://{{host}}/items", `{"token":"tok_abc","id":42}`, "api_token", "token", "jsonPath", "id", "eq", "42", true)
	f.Add("POST", "{{base}}/users/{{id}}", `{"user":{"name":"alice"}}`, "name", "user.name", "bodyContains", "", "contains", "alice", false)
	f.Add("", "", "not-json", "", "", "status", "", "eq", "200", true)
	f.Add("DELETE", "http://127.0.0.1/{{unknown}}", `[]`, "secret_key", "0", "header", "X-Req", "exists", "", false)

	f.Fuzz(func(t *testing.T, method, rawURL, respBody, targetVar, expr, assertKind, assertTarget, assertOp, assertExpected string, stopOnErr bool) {
		steps := []CollectionStep{
			{
				RequestID: "step-1",
				Name:      "Step 1",
				Request: Request{
					Method:  method,
					URL:     rawURL,
					Headers: map[string]string{"X-Step": "{{host}}"},
				},
				Extractors: []ExtractorRule{
					{ID: "ex-1", TargetVar: targetVar, Source: "json", Expression: expr, IsSecret: IsSecretVarName(targetVar)},
				},
				Assertions: []AssertionRule{
					{ID: "as-1", Kind: assertKind, Target: assertTarget, Operator: assertOp, Expected: assertExpected},
				},
			},
			{
				RequestID: "step-2",
				Name:      "Step 2",
				Request: Request{
					Method:    "GET",
					URL:       "https://app.test/next?v={{" + targetVar + "}}",
					AuthType:  "bearer",
					AuthToken: "{{" + targetVar + "}}",
				},
			},
		}

		res, _ := RunCollection(
			context.Background(),
			steps,
			CollectionRunOptions{
				CollectionID:   "fuzz-col",
				CollectionName: "Fuzz",
				EnvVars:        map[string]string{"host": "app.test", "base": "https://app.test"},
				StopOnError:    stopOnErr,
				MaxSteps:       10,
			},
			func(_ context.Context, _ Request) (Response, error) {
				return Response{
					Status:  200,
					Headers: map[string]string{"X-Req": "ok", "Content-Type": "application/json"},
					Body:    respBody,
				}, nil
			},
		)

		if res.ExecutedSteps > len(steps) {
			t.Fatalf("ExecutedSteps %d > len(steps) %d", res.ExecutedSteps, len(steps))
		}
		if res.PassedSteps+res.FailedSteps != res.ExecutedSteps {
			t.Fatalf("step count mismatch: passed=%d failed=%d executed=%d", res.PassedSteps, res.FailedSteps, res.ExecutedSteps)
		}
		// Ensure secret extracted variable values are never exposed in PublicExtracted.
		if IsSecretVarName(targetVar) && len(res.Steps) > 0 {
			for k, v := range res.Steps[0].PublicExtracted {
				if strings.EqualFold(k, strings.TrimSpace(targetVar)) && v != "[REDACTED]" {
					t.Fatalf("secret var %q leaked in PublicExtracted: %q", k, v)
				}
			}
		}
		if _, err := json.Marshal(res); err != nil {
			t.Fatalf("CollectionRunResult not JSON-marshalable: %v", err)
		}
	})
}
