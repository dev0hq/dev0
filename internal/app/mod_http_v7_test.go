package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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
