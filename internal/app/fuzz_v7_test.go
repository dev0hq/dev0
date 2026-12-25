package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/store"
)

func FuzzWorktreeProvisionSpec(f *testing.F) {
	f.Add("billing.test", "feat/login-flow", "--clone-db", "--db-conn", "conn-local", "--tls")
	f.Add("app.test", "fix/bug-123", "--redis-prefix=wt:", "", "", "")
	f.Add("site", "--evil", "--unknown", "", "", "")
	f.Add("", "", "", "", "", "")
	f.Add("s", "a..b\x00c", "--db-conn", "", "", "")

	f.Fuzz(func(t *testing.T, site, branch, f1, f2, f3, f4 string) {
		args := []string{site, branch}
		for _, flag := range []string{f1, f2, f3, f4} {
			if flag != "" {
				args = append(args, flag)
			}
		}
		_, _ = parseWorktreeUpArgs(args)
		_, _, _, _ = parseWorktreeDownArgs(args)

		slug := worktreeSlug(branch)
		if len(slug) > maxWorktreeSlugLen {
			t.Fatalf("worktreeSlug(%q) length %d exceeds %d", branch, len(slug), maxWorktreeSlugLen)
		}
		cloneDB := sanitizeCloneDBName(site, slug)
		if len(cloneDB) > maxDBIdentLen {
			t.Fatalf("sanitizeCloneDBName(%q, %q) length %d exceeds %d", site, slug, len(cloneDB), maxDBIdentLen)
		}
		_, _ = validateWorktreeBranchInput(branch)
	})
}

func FuzzProxyTapRedaction(f *testing.F) {
	f.Add("GET", "/api/users", "app.test", "Bearer sk_live_1234567890", "sid=secret", "api_key_abc", `{"token":"secret123"}`, 200)
	f.Add("POST", "https://api.test/login", "api.test", "Basic dXNlcjpwYXNz", "", "", "password=hunter2", 401)
	f.Add("", "", "", "", "", "", "", 0)
	f.Add("PUT", "/\x00path", "h", "Bearer x", "a=b", "k", strings.Repeat("A", 1024), 500)

	f.Fuzz(func(t *testing.T, method, rawURL, host, auth, cookie, apiKey, body string, status int) {
		reqH := http.Header{}
		if auth != "" {
			reqH.Set("Authorization", auth)
		}
		if cookie != "" {
			reqH.Set("Cookie", cookie)
		}
		if apiKey != "" {
			reqH.Set("X-Api-Key", apiKey)
		}
		respH := http.Header{}
		if cookie != "" {
			respH.Set("Set-Cookie", cookie)
		}
		ev := proxy.TapEvent{
			Method:      method,
			URL:         rawURL,
			Host:        host,
			StatusCode:  status,
			DurationMs:  1,
			ReqHeaders:  reqH,
			ReqBody:     []byte(body),
			RespHeaders: respH,
			RespBody:    []byte(body),
			CapturedAt:  time.Now().UTC(),
		}
		ex := NativeProxyTapToExchange(ev)
		tp := httpclient.NewTrafficProxy(store.Redact)
		tp.Record(ex)
		listed := tp.List(1)
		if len(listed) != 1 {
			t.Fatalf("expected 1 recorded exchange, got %d", len(listed))
		}
		got := listed[0]
		if auth != "" && got.ReqHeaders["Authorization"] != "[REDACTED]" {
			t.Fatalf("Authorization header was not redacted: %q", got.ReqHeaders["Authorization"])
		}
		if cookie != "" && got.ReqHeaders["Cookie"] != "[REDACTED]" {
			t.Fatalf("Cookie header was not redacted: %q", got.ReqHeaders["Cookie"])
		}
		if apiKey != "" && got.ReqHeaders["X-Api-Key"] != "[REDACTED]" {
			t.Fatalf("X-Api-Key header was not redacted: %q", got.ReqHeaders["X-Api-Key"])
		}
		if cookie != "" && got.RespHeaders["Set-Cookie"] != "[REDACTED]" {
			t.Fatalf("Set-Cookie header was not redacted: %q", got.RespHeaders["Set-Cookie"])
		}
	})
}

func FuzzMCPPolicyEval(f *testing.F) {
	f.Add("db_query_write", "once", `{"connId":"c1","env":"production"}`, "=SUM(A1:A2)")
	f.Add("http_run_collection", "session", `{"envId":"staging","confirmProd":true}`, "+cmd|' /C calc'!A0")
	f.Add("db_*", "once", `not-json`, "-1+1")
	f.Add("", "", `null`, "@evil")
	f.Add("redis_set", "SESSION", `{"env":"local"}`, "safe text")

	a := &App{}
	f.Fuzz(func(t *testing.T, tool, scope, rawArgs, csvVal string) {
		_, _ = normalizeMCPPolicyScope(scope)
		if cleanTool, err := validateMCPPolicyToolName(tool); err == nil {
			if strings.Contains(cleanTool, "*") {
				t.Fatalf("validateMCPPolicyToolName accepted wildcard %q", cleanTool)
			}
		}
		// Unparseable non-empty JSON must fail closed (return true).
		trimmed := strings.TrimSpace(rawArgs)
		targetingProd := a.isMCPArgsTargetingProd(tool, json.RawMessage(rawArgs))
		if trimmed != "" && trimmed != "null" && !json.Valid([]byte(trimmed)) && !targetingProd {
			t.Fatalf("isMCPArgsTargetingProd failed open on invalid JSON %q", rawArgs)
		}
		_ = a.tryConsumeMCPSessionRule(tool, json.RawMessage(rawArgs))
		cell := neutralizeCSVCell(csvVal)
		if cell != "" {
			switch cell[0] {
			case '=', '+', '-', '@', '\t', '\r':
				t.Fatalf("neutralizeCSVCell left formula prefix %q in %q", cell[0], cell)
			}
		}
	})
}
