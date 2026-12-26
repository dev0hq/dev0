package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func TestHTTPKeyringSecretsPersistAcrossRestartAndZeroPlaintextInSQLite(t *testing.T) {
	const (
		authSecret    = "bearer_ultra_secret_token_v4_12345"
		headerSecret  = "x_api_key_secret_value_v4_99999"
		envSecret     = "env_secret_token_v4_77777"
		plainHostHint = "dev0-local-ok"
	)

	var (
		mu             sync.Mutex
		gotAuthHeader  string
		gotAPIKey      string
		gotEnvTokenHdr string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuthHeader = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("X-Api-Key")
		gotEnvTokenHdr = r.Header.Get("X-Env-Token")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	dbPath := filepath.Join(t.TempDir(), "http_secrets.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	secrets := newMemSecretStore()

	// Session 1: Save environment with secret var and saved request with auth + secret header.
	mod1 := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod1.Migrations()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := mod1.Init(Deps{DB: st, Secrets: secrets, StopCtx: context.Background(), Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init mod1: %v", err)
	}

	env, err := mod1.api.SaveHTTPEnvironment(HTTPEnvironment{
		Name: "Staging",
		Variables: map[string]string{
			"baseUrl":   srv.URL,
			"api_token": envSecret,
			"label":     plainHostHint,
		},
	})
	if err != nil || env.SecretRef == "" || len(env.SecretKeys) != 1 || env.SecretKeys[0] != "api_token" {
		t.Fatalf("SaveHTTPEnvironment: env=%+v err=%v", env, err)
	}
	if env.Variables["api_token"] != "" {
		t.Fatalf("expected scrubbed env secret in returned payload, got %q", env.Variables["api_token"])
	}

	col, err := mod1.api.SaveHTTPCollection(HTTPCollection{Name: "Secrets Suite"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	savedReq, err := mod1.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Authed Call",
		Request: httpclient.Request{
			Method:    "GET",
			URL:       "{{baseUrl}}/check",
			AuthType:  "bearer",
			AuthToken: authSecret,
			Headers: map[string]string{
				"X-Api-Key":   headerSecret,
				"X-Env-Token": "{{api_token}}",
				"X-Label":     "{{label}}",
			},
		},
	})
	if err != nil || savedReq.Request.SecretRef == "" || !savedReq.Request.HasAuthSecret {
		t.Fatalf("SaveHTTPRequest: %+v err=%v", savedReq, err)
	}
	_ = mod1.Close()

	// Session 2 (simulated restart): open a fresh HTTPModule against the same DB + OS keyring.
	mod2 := NewHTTPModule()
	if err := mod2.Init(Deps{DB: st, Secrets: secrets, StopCtx: context.Background(), Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init mod2: %v", err)
	}
	defer func() { _ = mod2.Close() }()

	reqs, err := mod2.api.ListHTTPRequests(col.ID)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("ListHTTPRequests after restart: %+v err=%v", reqs, err)
	}
	if reqs[0].Request.AuthToken != "" || reqs[0].Request.Headers["X-Api-Key"] != "" {
		t.Fatalf("expected scrubbed secrets in listed request, got %+v", reqs[0].Request)
	}

	resp, err := mod2.api.SendHTTPRequestWithEnv("r1", env.ID, reqs[0].Request)
	if err != nil || resp.Status != http.StatusOK {
		t.Fatalf("SendHTTPRequestWithEnv after restart: resp=%+v err=%v", resp, err)
	}

	mu.Lock()
	gotAuth, gotKey, gotEnvTok := gotAuthHeader, gotAPIKey, gotEnvTokenHdr
	mu.Unlock()
	if gotAuth != "Bearer "+authSecret {
		t.Fatalf("expected hydrated bearer auth %q, got %q", "Bearer "+authSecret, gotAuth)
	}
	if gotKey != headerSecret {
		t.Fatalf("expected hydrated X-Api-Key %q, got %q", headerSecret, gotKey)
	}
	if gotEnvTok != envSecret {
		t.Fatalf("expected hydrated env secret %q, got %q", envSecret, gotEnvTok)
	}

	// Prove ZERO plaintext secrets exist anywhere in SQLite tables.
	for _, query := range []string{
		`SELECT request_json FROM http_requests`,
		`SELECT variables_json FROM http_environments`,
		`SELECT request_json FROM http_history`,
	} {
		rows, qerr := st.SQL().Query(query)
		if qerr != nil {
			t.Fatalf("audit query %q: %v", query, qerr)
		}
		func() {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var blob string
				if err := rows.Scan(&blob); err != nil {
					t.Fatalf("scan: %v", err)
				}
				for _, secret := range []string{authSecret, headerSecret, envSecret} {
					if strings.Contains(blob, secret) {
						t.Fatalf("PLAINTEXT SECRET %q FOUND IN SQLITE (%s): %s", secret, query, blob)
					}
				}
			}
			_ = rows.Err()
		}()
	}

	// Verify ToCurl redacts secrets.
	curl := mod2.api.ExportRequestAsCurl(httpclient.Request{
		Method:    "GET",
		URL:       srv.URL,
		AuthType:  "bearer",
		AuthToken: authSecret,
		Headers:   map[string]string{"X-Api-Key": headerSecret},
	})
	if !strings.Contains(curl, "[REDACTED]") || strings.Contains(curl, authSecret) || strings.Contains(curl, headerSecret) {
		t.Fatalf("ToCurl did not redact secrets: %s", curl)
	}
}

func TestHTTPCollectionRunnerAndCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login":
			_, _ = w.Write([]byte(`{"access_token":"tok_chained_999","userId":"42"}`))
		case "/profile/42":
			if r.Header.Get("Authorization") != "Bearer tok_chained_999" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"missing token"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"42","role":"admin"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "runner.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	mod := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := mod.Init(Deps{DB: st, Secrets: newMemSecretStore(), StopCtx: context.Background(), Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	_, err = mod.api.SaveHTTPEnvironment(HTTPEnvironment{
		Name:      "Local",
		Variables: map[string]string{"baseUrl": srv.URL},
	})
	if err != nil {
		t.Fatalf("SaveHTTPEnvironment: %v", err)
	}
	col, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "Auth Flow"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}

	step1, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "01 Login",
		Request:      httpclient.Request{Method: "POST", URL: "{{baseUrl}}/login"},
	})
	if err != nil {
		t.Fatalf("SaveHTTPRequest 1: %v", err)
	}
	if _, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: step1.ID, TargetVar: "access_token", Source: "json", Expression: "access_token", IsSecret: true,
	}); err != nil {
		t.Fatalf("SaveHTTPExtractor token: %v", err)
	}
	if _, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: step1.ID, TargetVar: "userId", Source: "json", Expression: "userId",
	}); err != nil {
		t.Fatalf("SaveHTTPExtractor userId: %v", err)
	}

	step2, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "02 Profile",
		Request: httpclient.Request{
			Method:    "GET",
			URL:       "{{baseUrl}}/profile/{{userId}}",
			AuthType:  "bearer",
			AuthToken: "{{access_token}}",
		},
	})
	if err != nil {
		t.Fatalf("SaveHTTPRequest 2: %v", err)
	}
	if _, err := mod.api.SaveHTTPAssertion(httpclient.AssertionRule{
		RequestID: step2.ID, Kind: "jsonPath", Target: "role", Operator: "eq", Expected: "admin",
	}); err != nil {
		t.Fatalf("SaveHTTPAssertion: %v", err)
	}

	// Execute via CLI command: `dev0 --cli http run "Auth Flow" --env Local`
	cmds := mod.CLICommands()
	resAny, err := cmds[0].Run([]string{"run", "Auth Flow", "--env", "Local"})
	if err != nil {
		t.Fatalf("CLI http run: %v", err)
	}
	res, ok := resAny.(httpclient.CollectionRunResult)
	if !ok {
		t.Fatalf("unexpected CLI return type: %T", resAny)
	}
	if res.ExecutedSteps != 2 || res.PassedSteps != 2 || res.FailedSteps != 0 || res.PassedAssertions != 1 {
		t.Fatalf("unexpected collection run result: %+v", res)
	}
	if res.Steps[0].PublicExtracted["access_token"] != "[REDACTED]" {
		t.Fatalf("expected redacted access_token in step 0 output, got %+v", res.Steps[0].PublicExtracted)
	}
	if res.Steps[0].PublicExtracted["userId"] != "42" {
		t.Fatalf("expected public userId=42, got %+v", res.Steps[0].PublicExtracted)
	}
}
