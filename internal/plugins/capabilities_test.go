package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseAndValidatePanelSchema(t *testing.T) {
	valid := json.RawMessage(`{
		"title": "MongoDB Status",
		"cards": [{"id": "conns", "label": "Connections", "value": "12", "tone": "ok", "hint": "local"}],
		"tables": [{"id": "dbs", "title": "Databases", "columns": ["Name", "Size"], "rows": [["app", "4 MB"]]}],
		"actions": [{"id": "refresh", "label": "Refresh", "method": "ui.panel", "tone": "primary"}]
	}`)
	schema, err := ParseAndValidatePanelSchema(valid)
	if err != nil || schema.Title != "MongoDB Status" || len(schema.Cards) != 1 || len(schema.Tables) != 1 {
		t.Fatalf("ParseAndValidatePanelSchema valid: schema=%+v err=%v", schema, err)
	}

	rejected := []struct {
		name string
		raw  string
	}{
		{"raw html field", `{"title":"X","html":"<script>alert(1)</script>"}`},
		{"missing title", `{"title":"","cards":[]}`},
		{"bad card tone", `{"title":"X","cards":[{"id":"c1","label":"L","value":"V","tone":"rainbow"}]}`},
		{"row column mismatch", `{"title":"X","tables":[{"id":"t1","columns":["A","B"],"rows":[["only-one"]]}]}`},
		{"bad action tone", `{"title":"X","actions":[{"id":"a1","label":"Go","method":"ping","tone":"evil"}]}`},
		{"oversized text", `{"title":"` + strings.Repeat("x", MaxPanelTextBytes+1) + `"}`},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseAndValidatePanelSchema(json.RawMessage(tc.raw)); err == nil {
				t.Fatalf("expected panel schema %s to be rejected", tc.name)
			}
		})
	}
}

func TestCheckPluginDBQueryNoSQL(t *testing.T) {
	for _, safe := range []string{
		`{"find":"users","filter":{"active":true}}`,
		`{"aggregate":"orders","pipeline":[{"$match":{"total":{"$gt":10}}}]}`,
		`{"op":"find","collection":"users"}`,
		`db.users.find({"active": true})`,
	} {
		if err := CheckPluginDBQueryNoSQL(safe, true); err != nil {
			t.Fatalf("expected safe NoSQL query %s to pass, got %v", safe, err)
		}
	}
	for _, dangerous := range []string{
		`{"dropDatabase":1}`,
		`{"drop":"users"}`,
		`{"delete":"users","deletes":[{"q":{},"limit":1}]}`,
		`{"deleteOne":{"filter":{"_id":1}}}`,
		`{"deleteMany":{"filter":{}}}`,
		`{"update":"users","updates":[{"q":{},"u":{"$set":{"role":"admin"}}}]}`,
		`{"updateOne":{"filter":{},"update":{"$set":{"a":1}}}}`,
		`{"insert":"users","documents":[{"name":"alice"}]}`,
		`{"insertOne":{"document":{"name":"alice"}}}`,
		`{"op":"delete","collection":"users"}`,
		`{"command":"insert","collection":"users"}`,
		`{"aggregate":"orders","pipeline":[{"$out":"archive"}]}`,
		`{"aggregate":"orders","pipeline":[{"$merge":"archive"}]}`,
		`db.users.drop()`,
		`db.users.deleteMany({})`,
		`db.users.updateOne({_id:1}, {$set:{x:2}})`,
		`db.users.insertOne({name:"bob"})`,
	} {
		if err := CheckPluginDBQueryNoSQL(dangerous, true); err == nil {
			t.Fatalf("expected safe mode to block %s", dangerous)
		}
		if err := CheckPluginDBQueryNoSQL(dangerous, false); err != nil {
			t.Fatalf("expected safeMode=false to allow %s, got %v", dangerous, err)
		}
	}
}

func TestDoLoopbackHTTPGuards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("X-Demo", "yes")
			w.Header().Set("Set-Cookie", "secret=1")
			_, _ = w.Write([]byte("loopback-ok"))
		case "/redir-external":
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	resp, err := DoLoopbackHTTP(context.Background(), http.MethodGet, srv.URL+"/ok", "")
	if err != nil {
		t.Fatalf("DoLoopbackHTTP loopback: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.Body != "loopback-ok" {
		t.Fatalf("unexpected loopback response: %+v", resp)
	}
	if _, leaked := resp.Headers["Set-Cookie"]; leaked {
		t.Fatalf("expected Set-Cookie stripped from loopback headers: %+v", resp.Headers)
	}

	if _, err := DoLoopbackHTTP(context.Background(), http.MethodGet, srv.URL+"/redir-external", ""); err == nil {
		t.Fatal("expected redirect to non-loopback host to be blocked")
	}
	for _, blocked := range []string{
		"https://example.com/",
		"http://169.254.169.254/latest/meta-data",
		"http://192.168.1.1/",
		"file:///etc/passwd",
		"http://user:pass@127.0.0.1:8080/",
	} {
		if _, err := DoLoopbackHTTP(context.Background(), http.MethodGet, blocked, ""); err == nil {
			t.Fatalf("expected non-loopback or invalid target %q to be blocked", blocked)
		}
	}
}
