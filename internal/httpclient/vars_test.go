package httpclient

import (
	"slices"
	"strings"
	"testing"
)

func TestIsSecretVarName(t *testing.T) {
	secrets := []string{
		"token", "api_token", "API_KEY", "apikey", "secret", "clientSecret",
		"password", "db_passwd", "auth", "Authorization", "bearer",
		"credential", "session_cookie", "X-Auth-Token",
	}
	for _, k := range secrets {
		if !IsSecretVarName(k) {
			t.Errorf("expected %q to be detected as secret", k)
		}
	}
	nonSecrets := []string{"", "baseUrl", "host", "port", "apiVersion", "userId", "orgName"}
	for _, k := range nonSecrets {
		if IsSecretVarName(k) {
			t.Errorf("expected %q not to be detected as secret", k)
		}
	}
}

func TestInterpolateStringSinglePassAndEdgeCases(t *testing.T) {
	vars := map[string]string{
		"baseUrl":   "https://app.test",
		"api_token": "tok_live_secret",
		"recursive": "{{recursive}}",
		"indirect":  "{{api_token}}",
	}

	got, sec, keys := InterpolateString("{{ baseUrl }}/v1/items?missing={{unknown}}", vars)
	if got != "https://app.test/v1/items?missing={{unknown}}" {
		t.Fatalf("unexpected result: %q", got)
	}
	if sec {
		t.Fatal("expected SecretSubstituted=false for non-secret vars")
	}
	if !slices.Equal(keys, []string{"baseUrl"}) {
		t.Fatalf("unexpected used keys: %v", keys)
	}

	// Single-pass guarantee: recursive and indirect vars must not re-expand.
	got, sec, _ = InterpolateString("{{recursive}} {{indirect}}", vars)
	if got != "{{recursive}} {{api_token}}" {
		t.Fatalf("single-pass violated: %q", got)
	}
	if sec {
		t.Fatal("indirect unexpanded reference should not mark secretUsed")
	}

	// Secret substitution detected.
	got, sec, _ = InterpolateString("Bearer {{api_token}}", vars)
	if got != "Bearer tok_live_secret" || !sec {
		t.Fatalf("expected secret substituted, got=%q sec=%v", got, sec)
	}

	// Unmatched and nested braces handled linearly without corruption.
	got, _, _ = InterpolateString("{{unclosed {{baseUrl}} {{}} {{   }} }}", vars)
	if got != "{{unclosed https://app.test {{}} {{   }} }}" {
		t.Fatalf("unexpected edge-case result: %q", got)
	}
}

func TestInterpolateRequestPrecedenceAndImmutability(t *testing.T) {
	orig := Request{
		Method: "POST",
		URL:    "{{baseUrl}}/api/{{ver}}",
		Headers: map[string]string{
			"X-Env":    "{{envName}}",
			"X-Custom": "val-{{overrideMe}}",
		},
		Body:       `{"secret":"{{api_secret}}"}`,
		AuthType:   "bearer",
		AuthUser:   "{{user}}",
		AuthToken:  "{{bearer_token}}",
		AuthHeader: "{{hdrName}}",
		Multipart: map[string]string{
			"field": "{{overrideMe}}",
		},
	}

	envVars := map[string]string{
		"baseUrl":    "http://127.0.0.1:8080",
		"ver":        "v1",
		"envName":    "dev",
		"overrideMe": "from-env",
		"user":       "alice",
		"hdrName":    "X-Custom-Key",
	}
	sessionVars := map[string]string{
		"overrideMe":   "from-session",
		"api_secret":   "s3cr3t-body",
		"bearer_token": "tok-session-123",
	}

	res := InterpolateRequest(orig, envVars, sessionVars)
	if !res.SecretSubstituted {
		t.Fatal("expected SecretSubstituted=true")
	}
	if res.Request.URL != "http://127.0.0.1:8080/api/v1" {
		t.Fatalf("unexpected URL: %q", res.Request.URL)
	}
	if res.Request.Headers["X-Custom"] != "val-from-session" {
		t.Fatalf("expected sessionVars to override envVars in headers, got %q", res.Request.Headers["X-Custom"])
	}
	if res.Request.Body != `{"secret":"s3cr3t-body"}` {
		t.Fatalf("unexpected body: %q", res.Request.Body)
	}
	if res.Request.AuthToken != "tok-session-123" || res.Request.AuthUser != "alice" || res.Request.AuthHeader != "X-Custom-Key" {
		t.Fatalf("unexpected auth fields: %+v", res.Request)
	}
	if res.Request.Multipart["field"] != "from-session" {
		t.Fatalf("unexpected multipart field: %q", res.Request.Multipart["field"])
	}

	// Original request must not be mutated.
	if orig.URL != "{{baseUrl}}/api/{{ver}}" || orig.Headers["X-Custom"] != "val-{{overrideMe}}" || orig.Multipart["field"] != "{{overrideMe}}" {
		t.Fatalf("original request was mutated: %+v", orig)
	}
}

func TestInterpolateStringCap(t *testing.T) {
	bigVal := strings.Repeat("a", 1<<20) // 1 MiB
	tpl := strings.Repeat("{{x}}", 10)   // would expand to 10 MiB without cap
	got, _, _ := InterpolateString(tpl, map[string]string{"x": bigVal})
	if len(got) > MaxInterpolatedBytes {
		t.Fatalf("interpolated output %d exceeds cap %d", len(got), MaxInterpolatedBytes)
	}
}
