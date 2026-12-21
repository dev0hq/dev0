package githost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestGiteaAndForgejoThreadsAndInlineComments(t *testing.T) {
	var posted map[string]any
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/pulls/12":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":      "Fix auth",
				"body":       "PR description",
				"state":      "open",
				"created_at": "2026-12-20T10:00:00Z",
				"user":       map[string]string{"login": "alice"},
				"head":       map[string]string{"sha": "deadbeef1234"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/issues/12/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "body": "General note", "created_at": "2026-12-20T10:05:00Z", "user": map[string]string{"login": "bob"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/pulls/12/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 9, "body": "Looks solid", "state": "APPROVED", "submitted_at": "2026-12-20T10:15:00Z", "user": map[string]string{"login": "carol"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/acme/app/pulls/12/reviews/9/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 99, "body": "Check nil", "path": "auth.go", "new_line_num": 42, "created_at": "2026-12-20T10:10:00Z", "user": map[string]string{"login": "carol"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/acme/app/pulls/12/reviews":
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":10}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, name := range []string{"gitea", "forgejo"} {
		t.Run(name, func(t *testing.T) {
			p := &giteaProvider{name: name, client: srv.Client()}
			acct := store.GitAccount{ID: "acct-" + name, Provider: name, BaseURL: srv.URL}

			thread, err := p.GetThread(context.Background(), acct, "tok-secret-123", "acme/app", 12)
			if err != nil {
				t.Fatalf("GetThread(%s): %v", name, err)
			}
			if thread.Title != "Fix auth" || thread.Description != "PR description" || len(thread.Comments) != 3 {
				t.Fatalf("unexpected %s thread: %+v", name, thread)
			}
			if thread.Comments[1].Kind != "inline" || thread.Comments[1].Path != "auth.go" || thread.Comments[1].Line != 42 || thread.Comments[1].Side != "RIGHT" {
				t.Fatalf("unexpected inline comment ordering/fields: %+v", thread.Comments)
			}

			posted = nil
			if err := p.PostInlineComment(context.Background(), acct, "tok-secret-123", "acme/app", 12, "auth.go", 42, "LEFT", "Handle old line"); err != nil {
				t.Fatalf("PostInlineComment(%s): %v", name, err)
			}
			if posted["commit_id"] != "deadbeef1234" || posted["event"] != "COMMENT" {
				t.Fatalf("unexpected %s inline payload: %+v", name, posted)
			}
		})
	}
}

func TestBitbucketThreadInlineAndScopeRedaction(t *testing.T) {
	var posted map[string]any
	secretTok := "bb-super-secret-token-xyz"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repositories/team/api/pullrequests/7":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":       "Add cache",
				"description": "Cache layer",
				"state":       "OPEN",
				"created_on":  "2026-12-20T09:00:00Z",
				"author":      map[string]string{"nickname": "dev1"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repositories/team/api/pullrequests/7/comments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"values": []map[string]any{
					{"id": 1, "deleted": false, "created_on": "2026-12-20T09:01:00Z", "content": map[string]string{"raw": "LGTM"}, "user": map[string]string{"nickname": "rev1"}},
					{"id": 2, "deleted": true, "created_on": "2026-12-20T09:02:00Z", "content": map[string]string{"raw": "deleted"}},
					{"id": 3, "deleted": false, "created_on": "2026-12-20T09:03:00Z", "content": map[string]string{"raw": "Use TTL"}, "user": map[string]string{"nickname": "rev2"}, "inline": map[string]any{"path": "cache.go", "to": 18}},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repositories/team/api/pullrequests/7/comments":
			if r.Header.Get("Authorization") == "Bearer "+secretTok+"-403" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte("denied for token " + secretTok + "-403"))
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":4}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &bitbucketProvider{client: srv.Client()}
	acct := store.GitAccount{ID: "acct-bb", Provider: "bitbucket", BaseURL: srv.URL}

	thread, err := p.GetThread(context.Background(), acct, secretTok, "team/api", 7)
	if err != nil {
		t.Fatalf("Bitbucket GetThread: %v", err)
	}
	if len(thread.Comments) != 2 || thread.Comments[1].Kind != "inline" || thread.Comments[1].Path != "cache.go" || thread.Comments[1].Line != 18 {
		t.Fatalf("unexpected Bitbucket thread: %+v", thread)
	}

	if err := p.PostInlineComment(context.Background(), acct, secretTok, "team/api", 7, "cache.go", 18, "RIGHT", "Add jitter"); err != nil {
		t.Fatalf("Bitbucket PostInlineComment: %v", err)
	}
	inlineMap, _ := posted["inline"].(map[string]any)
	if inlineMap["path"] != "cache.go" || inlineMap["to"] != float64(18) {
		t.Fatalf("unexpected Bitbucket inline payload: %+v", posted)
	}

	err = p.PostInlineComment(context.Background(), acct, secretTok+"-403", "team/api", 7, "cache.go", 18, "RIGHT", "Test 403")
	if err == nil || !strings.Contains(err.Error(), "pullrequest:write") {
		t.Fatalf("expected HTTP 403 scope hint error, got %v", err)
	}
	if strings.Contains(err.Error(), secretTok) {
		t.Fatalf("expected secret token redacted from error, got %v", err)
	}
}

func TestAzureDevOpsThreadAndInlineComment(t *testing.T) {
	var posted map[string]any
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/org/MyProj/_apis/git/repositories/backend/pullrequests/5":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":        "Refactor router",
				"description":  "Router cleanup",
				"status":       "active",
				"creationDate": "2026-12-20T08:00:00Z",
				"createdBy":    map[string]string{"displayName": "Ada"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/org/MyProj/_apis/git/repositories/backend/pullrequests/5/threads":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{
						"id":        10,
						"isDeleted": false,
						"comments": []map[string]any{
							{"id": 1, "content": "System vote update", "commentType": "system", "publishedDate": "2026-12-20T08:01:00Z"},
							{"id": 2, "content": "Looks good", "commentType": "text", "publishedDate": "2026-12-20T08:02:00Z", "author": map[string]string{"displayName": "Grace"}},
						},
					},
					{
						"id":        11,
						"isDeleted": false,
						"threadContext": map[string]any{
							"filePath":       "/pkg/router.go",
							"rightFileStart": map[string]int{"line": 77},
						},
						"comments": []map[string]any{
							{"id": 1, "content": "Avoid alloc", "commentType": 1, "publishedDate": "2026-12-20T08:03:00Z", "author": map[string]string{"displayName": "Linus"}},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/org/MyProj/_apis/git/repositories/backend/pullrequests/5/threads":
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":12}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := &azureDevOpsProvider{client: srv.Client()}
	acct := store.GitAccount{ID: "acct-ado", Provider: "azuredevops", BaseURL: srv.URL + "/org"}

	thread, err := p.GetThread(context.Background(), acct, "ado-pat-999", "MyProj/backend", 5)
	if err != nil {
		t.Fatalf("Azure DevOps GetThread: %v", err)
	}
	if len(thread.Comments) != 2 {
		t.Fatalf("expected 2 non-system comments, got %+v", thread.Comments)
	}
	if thread.Comments[1].Kind != "inline" || thread.Comments[1].Path != "pkg/router.go" || thread.Comments[1].Line != 77 || thread.Comments[1].Side != "RIGHT" {
		t.Fatalf("unexpected ADO inline comment: %+v", thread.Comments[1])
	}

	if err := p.PostInlineComment(context.Background(), acct, "ado-pat-999", "MyProj/backend", 5, "pkg/router.go", 77, "LEFT", "Old line note"); err != nil {
		t.Fatalf("Azure DevOps PostInlineComment: %v", err)
	}
	tc, _ := posted["threadContext"].(map[string]any)
	if tc["filePath"] != "/pkg/router.go" || tc["leftFileStart"] == nil {
		t.Fatalf("unexpected ADO inline payload: %+v", posted)
	}
}
