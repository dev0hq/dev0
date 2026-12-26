package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func setupHTTPV7TestModule(t *testing.T) (*HTTPModule, *store.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "http_v7.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mod := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      st,
		Secrets: newMemSecretStore(),
		StopCtx: context.Background(),
		Log:     func(string, string, string) {},
	}); err != nil {
		t.Fatalf("HTTPModule.Init: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(mod)
		traceStores.Delete(mod)
		_ = mod.Close()
	})
	return mod, st
}

func TestHTTPV7InsomniaImportAndExport(t *testing.T) {
	mod, _ := setupHTTPV7TestModule(t)

	raw := `{
		"_type": "export",
		"__export_format": 4,
		"resources": [
			{"_id": "wrk_1", "_type": "workspace", "name": "Insomnia WS"},
			{"_id": "env_1", "_type": "environment", "parentId": "wrk_1", "data": {"baseUrl": "http://api.test", "secret_token": "leak123"}},
			{"_id": "req_1", "_type": "request", "parentId": "wrk_1", "name": "Ping", "method": "GET", "url": "{{ _.baseUrl }}/ping", "headers": [{"name": "Authorization", "value": "Bearer live_tok"}]}
		]
	}`
	col, err := mod.api.ImportInsomniaCollection(raw)
	if err != nil {
		t.Fatalf("ImportInsomniaCollection: %v", err)
	}
	if col.Name != "Insomnia WS" || len(col.Requests) != 1 {
		t.Fatalf("unexpected imported collection: %+v", col)
	}
	if col.Variables["secret_token"] != "" || col.Requests[0].Request.Headers["Authorization"] != "" {
		t.Fatalf("expected secrets scrubbed on import: vars=%+v hdrs=%+v", col.Variables, col.Requests[0].Request.Headers)
	}

	savedCol, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "Saved WS"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	if _, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: savedCol.ID,
		Name:         "Orders / List",
		Request: httpclient.Request{
			Method:    "GET",
			URL:       "http://orders.test/list",
			AuthType:  "bearer",
			AuthToken: "must_never_leak",
			Headers:   map[string]string{"Authorization": "Bearer hdr_secret"},
		},
	}); err != nil {
		t.Fatalf("SaveHTTPRequest: %v", err)
	}
	exported, err := mod.api.ExportInsomniaCollection(savedCol.ID)
	if err != nil {
		t.Fatalf("ExportInsomniaCollection: %v", err)
	}
	if strings.Contains(exported, "must_never_leak") || strings.Contains(exported, "hdr_secret") {
		t.Fatalf("exported Insomnia JSON leaked secrets: %s", exported)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(exported), &doc); err != nil || doc["_type"] != "export" || doc["__export_format"] != float64(4) {
		t.Fatalf("invalid Insomnia v4 export: %s (err=%v)", exported, err)
	}
}

func TestHTTPV7RealtimeTemplatesCRUD(t *testing.T) {
	mod, _ := setupHTTPV7TestModule(t)

	wsTpl, err := mod.api.SaveHTTPRealtimeTemplate(store.HTTPRealtimeTemplate{
		Name:     "Heartbeat",
		Protocol: "ws",
		URL:      "ws://127.0.0.1:8080/ws",
		Payload:  `{"type":"ping","token":"ghp_1234567890abcdef1234567890abcdef1234"}`,
	})
	if err != nil {
		t.Fatalf("SaveHTTPRealtimeTemplate ws: %v", err)
	}
	if strings.Contains(wsTpl.Payload, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Fatalf("expected secret redacted from WS template payload, got %q", wsTpl.Payload)
	}

	sseTpl, err := mod.api.SaveHTTPRealtimeTemplate(store.HTTPRealtimeTemplate{
		Name:     "Stream",
		Protocol: "sse",
		URL:      "http://127.0.0.1:8080/events",
		Payload:  "retry: 3000",
	})
	if err != nil {
		t.Fatalf("SaveHTTPRealtimeTemplate sse: %v", err)
	}

	all, err := mod.api.ListHTTPRealtimeTemplates("")
	if err != nil || len(all) != 2 {
		t.Fatalf("ListHTTPRealtimeTemplates all: got %d err=%v", len(all), err)
	}
	wsOnly, err := mod.api.ListHTTPRealtimeTemplates("ws")
	if err != nil || len(wsOnly) != 1 || wsOnly[0].ID != wsTpl.ID {
		t.Fatalf("ListHTTPRealtimeTemplates ws: got %+v err=%v", wsOnly, err)
	}

	if err := mod.api.DeleteHTTPRealtimeTemplate(sseTpl.ID); err != nil {
		t.Fatalf("DeleteHTTPRealtimeTemplate: %v", err)
	}
	after, err := mod.api.ListHTTPRealtimeTemplates("")
	if err != nil || len(after) != 1 {
		t.Fatalf("expected 1 template after delete, got %d err=%v", len(after), err)
	}
	if _, err := mod.api.SaveHTTPRealtimeTemplate(store.HTTPRealtimeTemplate{Name: "Bad", Protocol: "grpc"}); err == nil {
		t.Fatal("expected unsupported protocol rejected")
	}
}

func TestHTTPV7ReplayAndForwardLocalOnly(t *testing.T) {
	mod, _ := setupHTTPV7TestModule(t)

	var (
		gotAuth   string
		gotCustom string
		gotBody   string
	)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotCustom = r.Header.Get("X-Trace-Test")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"replayed":true}`))
	}))
	defer target.Close()

	mod.RecordCapturedExchange(httpclient.CapturedExchange{
		ID:     "ex-1",
		Method: "POST",
		URL:    target.URL + "/hook",
		Host:   target.Listener.Addr().String(),
		ReqHeaders: map[string]string{
			"Authorization": "Bearer secret_val",
			"X-Trace-Test":  "hello",
		},
		ReqBody: `{"event":"paid"}`,
	})

	// Reject non-local target.
	if _, err := mod.api.ReplayCapturedHTTPRequest("ex-1", "https://example.com/hook"); err == nil {
		t.Fatal("expected non-local replay target rejected")
	}

	resp, err := mod.api.ReplayCapturedHTTPRequest("ex-1", "")
	if err != nil {
		t.Fatalf("ReplayCapturedHTTPRequest: %v", err)
	}
	if resp.Status != http.StatusAccepted || gotCustom != "hello" || gotAuth != "" || !strings.Contains(gotBody, "paid") {
		t.Fatalf("unexpected replay result: status=%d auth=%q custom=%q body=%q", resp.Status, gotAuth, gotCustom, gotBody)
	}

	// Webhook forward to local site.
	wh, _, _ := mod.server()
	wh.SeedEvents([]httpclient.WebhookEvent{{
		ID:      "wh-local-1",
		Method:  "POST",
		Path:    "/stripe",
		Headers: map[string]string{"X-Trace-Test": "wh-ok", "Authorization": "Bearer drop_me"},
		Body:    `{"ok":1}`,
	}})
	if _, err := mod.api.ForwardWebhookToLocalSite("wh-local-1", "https://example.com/wh"); err == nil {
		t.Fatal("expected non-local webhook forward rejected")
	}
	gotAuth, gotCustom, gotBody = "", "", ""
	whResp, err := mod.api.ForwardWebhookToLocalSite("wh-local-1", target.URL+"/wh")
	if err != nil {
		t.Fatalf("ForwardWebhookToLocalSite: %v", err)
	}
	if whResp.Status != http.StatusAccepted || gotCustom != "wh-ok" || gotAuth != "" {
		t.Fatalf("unexpected webhook forward: status=%d auth=%q custom=%q", whResp.Status, gotAuth, gotCustom)
	}
}

func TestHTTPExtractorRegexJSONPathAndCascadeDeletes(t *testing.T) {
	mod, _ := setupHTTPV7TestModule(t)

	col, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "Cascade"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	req1, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Req 1",
		Request:      httpclient.Request{Method: "GET", URL: "http://app.test/1"},
	})
	if err != nil {
		t.Fatalf("SaveHTTPRequest 1: %v", err)
	}
	req2, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Req 2",
		Request:      httpclient.Request{Method: "GET", URL: "http://app.test/2"},
	})
	if err != nil {
		t.Fatalf("SaveHTTPRequest 2: %v", err)
	}

	if _, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: req1.ID, TargetVar: "bad", Source: "regex", Expression: "[unclosed",
	}); err == nil {
		t.Fatal("expected invalid regex rejected")
	}
	extJP, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: req1.ID, TargetVar: "firstId", Source: "jsonpath", Expression: "$.items[0]['id']",
	})
	if err != nil || extJP.Source != "jsonpath" {
		t.Fatalf("SaveHTTPExtractor jsonpath: %+v err=%v", extJP, err)
	}
	extRe, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: req1.ID, TargetVar: "code", Source: "regex", Expression: `code=([A-Z0-9]+)`,
	})
	if err != nil || extRe.Source != "regex" {
		t.Fatalf("SaveHTTPExtractor regex: %+v err=%v", extRe, err)
	}
	eval, err := mod.api.EvaluateHTTPRules(httpclient.Response{
		Status: 200,
		Body:   `{"items":[{"id":"abc"}],"note":"code=XYZ9"}`,
	}, req1.ID)
	if err != nil {
		t.Fatalf("EvaluateHTTPRules: %v", err)
	}
	if eval.Extracted["firstId"] != "abc" || eval.Extracted["code"] != "XYZ9" {
		t.Fatalf("unexpected extracted vars: %+v", eval.Extracted)
	}

	if _, err := mod.api.SaveHTTPAssertion(httpclient.AssertionRule{
		RequestID: req1.ID, Kind: "status", Operator: "eq", Expected: "200",
	}); err != nil {
		t.Fatalf("SaveHTTPAssertion 1: %v", err)
	}
	if _, err := mod.api.SaveHTTPExtractor(httpclient.ExtractorRule{
		RequestID: req2.ID, TargetVar: "v2", Source: "json", Expression: "id",
	}); err != nil {
		t.Fatalf("SaveHTTPExtractor 2: %v", err)
	}
	if _, err := mod.api.SaveHTTPAssertion(httpclient.AssertionRule{
		RequestID: req2.ID, Kind: "status", Operator: "eq", Expected: "200",
	}); err != nil {
		t.Fatalf("SaveHTTPAssertion 2: %v", err)
	}

	// DeleteHTTPRequest must cascade its extractors/assertions.
	if err := mod.api.DeleteHTTPRequest(req1.ID); err != nil {
		t.Fatalf("DeleteHTTPRequest: %v", err)
	}
	if exts, _ := mod.api.ListHTTPExtractors(req1.ID); len(exts) != 0 {
		t.Fatalf("expected req1 extractors cascaded, got %+v", exts)
	}
	if asrts, _ := mod.api.ListHTTPAssertions(req1.ID); len(asrts) != 0 {
		t.Fatalf("expected req1 assertions cascaded, got %+v", asrts)
	}

	// DeleteHTTPCollection must cascade req2 extractors/assertions.
	if err := mod.api.DeleteHTTPCollection(col.ID); err != nil {
		t.Fatalf("DeleteHTTPCollection: %v", err)
	}
	if exts, _ := mod.api.ListHTTPExtractors(req2.ID); len(exts) != 0 {
		t.Fatalf("expected req2 extractors cascaded, got %+v", exts)
	}
	if asrts, _ := mod.api.ListHTTPAssertions(req2.ID); len(asrts) != 0 {
		t.Fatalf("expected req2 assertions cascaded, got %+v", asrts)
	}
}

func TestHTTPUnifiedCookieJarAndGraphQLWSStream(t *testing.T) {
	var (
		mu        sync.Mutex
		gotCookie string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "app_pref", Value: "compact", Path: "/"})
			w.WriteHeader(http.StatusOK)
		case "/check":
			mu.Lock()
			gotCookie = r.Header.Get("Cookie")
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case "/gqlws":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
				Subprotocols: []string{httpclient.GraphQLWSSubprotocol},
			})
			if err != nil {
				return
			}
			defer func() { _ = conn.CloseNow() }()
			_, _, _ = conn.Read(r.Context()) // connection_init
			ack, _ := httpclient.FormatGraphQLWSMessage("connection_ack", "", nil)
			_ = conn.Write(r.Context(), websocket.MessageText, ack)
			_, data, _ := conn.Read(r.Context()) // subscribe
			_, id, _, _ := httpclient.ParseGraphQLWSFrame(data)
			next, _ := httpclient.FormatGraphQLWSMessage("next", id, map[string]any{"data": map[string]any{"n": 1}})
			_ = conn.Write(r.Context(), websocket.MessageText, next)
			done, _ := httpclient.FormatGraphQLWSMessage("complete", id, nil)
			_ = conn.Write(r.Context(), websocket.MessageText, done)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "unified.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mod := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	var (
		evMu   sync.Mutex
		frames int
		closed = make(chan GraphQLWSClosedEvent, 2)
	)
	if err := mod.Init(Deps{
		DB:      st,
		Secrets: newMemSecretStore(),
		StopCtx: context.Background(),
		Log:     func(string, string, string) {},
		EventsEmit: func(name string, data ...any) {
			evMu.Lock()
			defer evMu.Unlock()
			switch name {
			case "http:graphql-ws-frame":
				frames++
			case "http:graphql-ws-closed":
				if len(data) > 0 {
					if ce, ok := data[0].(GraphQLWSClosedEvent); ok {
						closed <- ce
					}
				}
			}
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	// Login via SendHTTPRequestWithEnv stores cookie in jar for env:default.
	if _, err := mod.api.SendHTTPRequestWithEnv("login", "", httpclient.Request{
		Method: "GET",
		URL:    srv.URL + "/login",
	}); err != nil {
		t.Fatalf("SendHTTPRequestWithEnv login: %v", err)
	}
	// Collection runner shares the same cookie jar!
	col, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "CookieFlow"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	if _, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Check",
		Request:      httpclient.Request{Method: "GET", URL: srv.URL + "/check"},
	}); err != nil {
		t.Fatalf("SaveHTTPRequest: %v", err)
	}
	if _, err := mod.api.RunHTTPCollection(col.ID, "", false); err != nil {
		t.Fatalf("RunHTTPCollection: %v", err)
	}
	mu.Lock()
	c := gotCookie
	mu.Unlock()
	if !strings.Contains(c, "app_pref=compact") {
		t.Fatalf("expected cookie jar shared between SendHTTPRequestWithEnv and RunHTTPCollection, got Cookie=%q", c)
	}

	// Streaming GraphQL WS subscription emits frame + closed events.
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/gqlws"
	if err := mod.api.StartGraphQLWSSubscription("sub-test", wsURL, nil, `{"role":"dev"}`, "subscription { n }", "{}", "", 10, 5); err != nil {
		t.Fatalf("StartGraphQLWSSubscription: %v", err)
	}
	select {
	case ce := <-closed:
		if ce.SubID != "sub-test" || ce.Error != "" {
			t.Fatalf("unexpected closed event: %+v", ce)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for http:graphql-ws-closed")
	}
	evMu.Lock()
	gotFrames := frames
	evMu.Unlock()
	if gotFrames < 2 {
		t.Fatalf("expected >= 2 streamed GraphQL WS frames, got %d", gotFrames)
	}
}
