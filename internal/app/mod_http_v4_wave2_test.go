package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func TestHTTPWave2HARCookiesRunnerAndTraces(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session_token", Value: "tok_super_secret", HttpOnly: true, Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "ui_lang", Value: "en", Path: "/"})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/whoami":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"cookie": r.Header.Get("Cookie")})
		case "/upload":
			_ = r.ParseMultipartForm(1 << 20)
			f, fh, err := r.FormFile("doc")
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			defer func() { _ = f.Close() }()
			raw, _ := io.ReadAll(f)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"name": fh.Filename, "data": string(raw)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "http_w2.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	sec := newMemSecretStore()
	mod := NewHTTPModule()
	if err := st.ApplyModuleMigrations("http", mod.Migrations()); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	if err := mod.Init(Deps{DB: st, Secrets: sec, StopCtx: context.Background(), Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	// 1. Cookie Jar + sensitive cookie stored exclusively in SecretStore.
	if _, err := mod.api.SendHTTPMultipartRequest("", "", "ws:demo", httpclient.Request{
		Method: "GET",
		URL:    srv.URL + "/login",
	}, nil); err != nil {
		t.Fatalf("login request: %v", err)
	}
	cookies, err := mod.api.ListHTTPCookies("ws:demo")
	if err != nil || len(cookies) != 2 {
		t.Fatalf("ListHTTPCookies: %+v err=%v", cookies, err)
	}
	for _, c := range cookies {
		if c.Name == "session_token" && (c.Value != "" || c.SecretRef == "") {
			t.Fatalf("sensitive cookie leaked or missing SecretRef: %+v", c)
		}
	}
	who, err := mod.api.SendHTTPMultipartRequest("", "", "ws:demo", httpclient.Request{
		Method: "GET",
		URL:    srv.URL + "/whoami",
	}, nil)
	if err != nil || !strings.Contains(who.Body, "session_token=tok_super_secret") || !strings.Contains(who.Body, "ui_lang=en") {
		t.Fatalf("expected hydrated Cookie header sent to /whoami, got resp=%+v err=%v", who, err)
	}

	// 2. Multipart file upload RPC.
	up, err := mod.api.SendHTTPMultipartRequest("", "", "", httpclient.Request{
		Method: "POST",
		URL:    srv.URL + "/upload",
	}, []httpclient.MultipartFile{{
		Field:         "doc",
		Filename:      "note.txt",
		ContentType:   "text/plain",
		ContentBase64: base64.StdEncoding.EncodeToString([]byte("file-payload")),
	}})
	if err != nil || !strings.Contains(up.Body, "file-payload") {
		t.Fatalf("multipart upload failed: resp=%+v err=%v", up, err)
	}

	// 3. Collection Runner history & diff + HAR export/import.
	col, err := mod.api.SaveHTTPCollection(HTTPCollection{Name: "Wave2 API"})
	if err != nil {
		t.Fatalf("SaveHTTPCollection: %v", err)
	}
	if _, err := mod.api.SaveHTTPRequest(HTTPSavedRequest{
		CollectionID: col.ID,
		Name:         "Users / Login",
		Request:      httpclient.Request{Method: "GET", URL: srv.URL + "/login", Headers: map[string]string{"Authorization": "Bearer secret123"}},
	}); err != nil {
		t.Fatalf("SaveHTTPRequest: %v", err)
	}
	harJSON, err := mod.api.ExportHARCollection(col.ID)
	if err != nil || strings.Contains(harJSON, "secret123") {
		t.Fatalf("ExportHARCollection: err=%v har=%s", err, harJSON)
	}
	imp, err := mod.api.ImportHARCollection(harJSON)
	if err != nil || len(imp.Requests) != 1 {
		t.Fatalf("ImportHARCollection: %+v err=%v", imp, err)
	}

	if _, err := mod.api.RunHTTPCollection(col.ID, "", false); err != nil {
		t.Fatalf("RunHTTPCollection #1: %v", err)
	}
	if _, err := mod.api.RunHTTPCollection(col.ID, "", false); err != nil {
		t.Fatalf("RunHTTPCollection #2: %v", err)
	}
	runs, err := mod.api.ListHTTPRunHistory(col.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("ListHTTPRunHistory: %+v err=%v", runs, err)
	}
	diff, err := mod.api.DiffHTTPRuns(runs[1].ID, runs[0].ID)
	if err != nil || len(diff.Steps) != 1 {
		t.Fatalf("DiffHTTPRuns: %+v err=%v", diff, err)
	}

	// 4. Trace bundle export & pin/unpin.
	mod.api.SetRequestTraceEnabled(true)
	mod.RecordCapturedExchange(httpclient.CapturedExchange{
		ID:         "ex-pin-1",
		Method:     "GET",
		URL:        "http://app.test/secret?token=shouldredact",
		Host:       "app.test",
		StatusCode: 200,
		DurationMs: 15,
		ReqHeaders: map[string]string{"Authorization": "Bearer secret_abc"},
		CapturedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	traces := mod.api.ListRequestTraces(10)
	if len(traces) != 1 {
		t.Fatalf("expected 1 trace, got %d", len(traces))
	}
	bundle, err := mod.api.ExportRequestTraceBundle(traces[0].ID)
	if err != nil || strings.Contains(bundle, "shouldredact") || strings.Contains(bundle, "secret_abc") {
		t.Fatalf("ExportRequestTraceBundle leaked or failed: err=%v bundle=%s", err, bundle)
	}
	if _, err := mod.api.PinRequestTrace(traces[0].ID); err != nil {
		t.Fatalf("PinRequestTrace: %v", err)
	}
	mod.api.ClearRequestTraces()
	pinned, err := mod.api.ListPinnedRequestTraces(10)
	if err != nil || len(pinned) != 1 {
		t.Fatalf("ListPinnedRequestTraces: %+v err=%v", pinned, err)
	}
	if detail, err := mod.api.GetRequestTraceDetail(pinned[0].ID); err != nil || detail.Summary.ID != pinned[0].ID {
		t.Fatalf("expected GetRequestTraceDetail fallback to pinned DB trace, got %+v err=%v", detail, err)
	}
	if err := mod.api.UnpinRequestTrace(pinned[0].ID); err != nil {
		t.Fatalf("UnpinRequestTrace: %v", err)
	}
}
