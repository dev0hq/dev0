package githost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestRequiredScopeForAllSixProviders(t *testing.T) {
	for _, provider := range []string{"github", "gitlab", "bitbucket", "gitea", "forgejo", "azuredevops"} {
		for _, action := range []string{"approve", "comment", "merge", "ci_logs"} {
			if got := requiredScopeFor(provider, action); strings.TrimSpace(got) == "" {
				t.Errorf("requiredScopeFor(%q, %q) returned empty scope hint", provider, action)
			}
		}
	}
}

func TestGitHubThreadAndInlineComment(t *testing.T) {
	const secretToken = "ghp_superSecretTokenForThreadTest12345"
	var posted map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/pulls/42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":      "Add threads",
				"body":       "PR description body",
				"state":      "open",
				"created_at": "2026-12-20T10:00:00Z",
				"user":       map[string]string{"login": "alice"},
				"head":       map[string]string{"sha": "deadbeef123"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/issues/42/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         101,
					"body":       "General comment",
					"created_at": "2026-12-20T10:05:00Z",
					"user":       map[string]string{"login": "bob"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/pulls/42/comments":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":         202,
					"body":       "Inline nit",
					"path":       "main.go",
					"line":       18,
					"side":       "RIGHT",
					"created_at": "2026-12-20T10:02:00Z",
					"user":       map[string]string{"login": "carol"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/pulls/42/reviews":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id":           303,
					"body":         "LGTM",
					"state":        "APPROVED",
					"submitted_at": "2026-12-20T10:09:00Z",
					"user":         map[string]string{"login": "dave"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/acme/app/pulls/42/comments":
			if r.Header.Get("Authorization") == "Bearer forbidden" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"message":"Resource not accessible by ` + secretToken + `"}`))
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":999}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "gh-test", Provider: "github", BaseURL: srv.URL}

	thread, err := GetPullRequestThread(context.Background(), acct, secretToken, "acme/app", 42)
	if err != nil {
		t.Fatalf("GetPullRequestThread: %v", err)
	}
	if thread.Title != "Add threads" || thread.Description != "PR description body" || len(thread.Comments) != 3 {
		t.Fatalf("unexpected GitHub thread: %+v", thread)
	}
	// Verify chronological sorting: inline (10:02) -> general (10:05) -> review (10:09).
	if thread.Comments[0].Kind != "inline" || thread.Comments[0].Path != "main.go" || thread.Comments[0].Line != 18 {
		t.Fatalf("expected inline comment first, got %+v", thread.Comments[0])
	}
	if thread.Comments[1].Kind != "comment" || thread.Comments[2].Kind != "review" {
		t.Fatalf("unexpected comment order: %+v", thread.Comments)
	}

	if err := PostInlineReviewComment(context.Background(), acct, secretToken, "acme/app", 42, "main.go", 25, "RIGHT", "Check nil"); err != nil {
		t.Fatalf("PostInlineReviewComment: %v", err)
	}
	if posted["commit_id"] != "deadbeef123" || posted["path"] != "main.go" || posted["side"] != "RIGHT" || posted["body"] != "Check nil" {
		t.Fatalf("unexpected GitHub inline payload: %+v", posted)
	}

	// HTTP 403 returns ScopeError with token redacted.
	err = PostInlineReviewComment(context.Background(), acct, "forbidden", "acme/app", 42, "main.go", 25, "RIGHT", "Check")
	var scopeErr *ScopeError
	if !errors.As(err, &scopeErr) {
		t.Fatalf("expected ScopeError on 403, got %v", err)
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatalf("token leaked in error: %v", err)
	}
}

func TestGitLabThreadAndInlineComment(t *testing.T) {
	var posted map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests/7"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"title":       "GitLab MR",
				"description": "MR body",
				"state":       "opened",
				"created_at":  "2026-12-20T09:00:00Z",
				"author":      map[string]string{"username": "gl-alice"},
				"diff_refs": map[string]string{
					"base_sha":  "base111",
					"start_sha": "start222",
					"head_sha":  "head333",
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/merge_requests/7/discussions"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"id": "disc-1",
					"notes": []map[string]any{
						{
							"id":         1,
							"body":       "system note ignored",
							"system":     true,
							"created_at": "2026-12-20T09:01:00Z",
							"author":     map[string]string{"username": "sys"},
						},
						{
							"id":         2,
							"body":       "Inline MR note",
							"system":     false,
							"created_at": "2026-12-20T09:05:00Z",
							"author":     map[string]string{"username": "gl-bob"},
							"position": map[string]any{
								"new_path": "pkg/foo.go",
								"old_path": "pkg/foo.go",
								"new_line": 12,
							},
						},
					},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/merge_requests/7/discussions"):
			_ = json.NewDecoder(r.Body).Decode(&posted)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"disc-2"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "gl-test", Provider: "gitlab", BaseURL: srv.URL}

	thread, err := GetPullRequestThread(context.Background(), acct, "glpat-test", "group/project", 7)
	if err != nil {
		t.Fatalf("GetPullRequestThread (GitLab): %v", err)
	}
	if thread.Title != "GitLab MR" || len(thread.Comments) != 1 || thread.Comments[0].Path != "pkg/foo.go" || thread.Comments[0].Line != 12 {
		t.Fatalf("unexpected GitLab thread: %+v", thread)
	}

	if err := PostInlineReviewComment(context.Background(), acct, "glpat-test", "group/project", 7, "pkg/foo.go", 14, "LEFT", "Old line note"); err != nil {
		t.Fatalf("PostInlineReviewComment (GitLab): %v", err)
	}
	pos, _ := posted["position"].(map[string]any)
	if pos["head_sha"] != "head333" || pos["base_sha"] != "base111" || pos["old_line"] != float64(14) {
		t.Fatalf("unexpected GitLab position payload: %+v", posted)
	}
}
