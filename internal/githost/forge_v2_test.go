package githost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestForgeV2GitHubCursorAndCheckAnnotations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh_tok_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/issues":
			page := r.URL.Query().Get("page")
			if page == "1" {
				w.Header().Set("Link", `<`+r.URL.Scheme+`://`+r.Host+`/search/issues?q=is:pr&page=2>; rel="next"`)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"total_count": 2,
					"items": []map[string]any{
						{
							"number":         101,
							"title":          "Add ForgeV2 annotations",
							"state":          "open",
							"html_url":       "https://github.com/acme/web/pull/101",
							"updated_at":     "2026-12-22T00:00:00Z",
							"repository_url": "http://" + r.Host + "/repos/acme/web",
							"user":           map[string]any{"login": "alice"},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 2,
				"items": []map[string]any{
					{
						"number":         102,
						"title":          "Second page PR",
						"state":          "open",
						"html_url":       "https://github.com/acme/web/pull/102",
						"updated_at":     "2026-12-22T01:00:00Z",
						"repository_url": "http://" + r.Host + "/repos/acme/web",
						"user":           map[string]any{"login": "bob"},
					},
				},
			})
		case "/repos/acme/web/pulls/101":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"head": map[string]any{"sha": "abc123def456"},
			})
		case "/repos/acme/web/commits/abc123def456/check-runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"check_runs": []map[string]any{
					{
						"id":     555,
						"name":   "golangci-lint",
						"output": map[string]any{"annotations_count": 2},
					},
				},
			})
		case "/repos/acme/web/check-runs/555/annotations":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"path":             "internal/app/mod_reviews.go",
					"start_line":       42,
					"end_line":         42,
					"annotation_level": "failure",
					"title":            "errcheck",
					"message":          "Error return value is not checked",
				},
				{
					"path":             "internal/githost/forge_v2.go",
					"start_line":       10,
					"end_line":         14,
					"annotation_level": "warning",
					"title":            "revive",
					"message":          "exported function should have comment",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{
		ID:       "acct-gh-v2",
		Provider: "github",
		Label:    "GitHub Mock",
		BaseURL:  srv.URL,
		Enabled:  true,
	}
	defer EvictAccount(acct.ID)

	if !SupportsForgeV2(acct) {
		t.Fatal("expected github provider to support ForgeV2")
	}

	page1, err := ListPullRequestsCursor(context.Background(), acct, "gh_tok_test", "all", "", 1)
	if err != nil {
		t.Fatalf("ListPullRequestsCursor page 1: %v", err)
	}
	if len(page1.Items) != 1 || page1.Items[0].Number != 101 || !page1.HasMore || page1.NextCursor != "page:2" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	page2, err := ListPullRequestsCursor(context.Background(), acct, "gh_tok_test", "all", page1.NextCursor, 1)
	if err != nil {
		t.Fatalf("ListPullRequestsCursor page 2: %v", err)
	}
	if len(page2.Items) != 1 || page2.Items[0].Number != 102 || page2.HasMore {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	anns, err := ListCheckAnnotations(context.Background(), acct, "gh_tok_test", "acme/web", 101)
	if err != nil {
		t.Fatalf("ListCheckAnnotations: %v", err)
	}
	if len(anns) != 2 {
		t.Fatalf("expected 2 annotations, got %+v", anns)
	}
	if anns[0].Path != "internal/app/mod_reviews.go" || anns[0].StartLine != 42 || anns[0].Level != "failure" || anns[0].CheckName != "golangci-lint" {
		t.Fatalf("unexpected annotation[0]: %+v", anns[0])
	}
	if anns[1].Level != "warning" || anns[1].EndLine != 14 {
		t.Fatalf("unexpected annotation[1]: %+v", anns[1])
	}
}

func TestForgeV2GitLabCheckAnnotations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl_tok_test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.RawPath == "/api/v4/projects/acme%2Fapi/merge_requests/7/codequality_reports" ||
			r.URL.Path == "/api/v4/projects/acme/api/merge_requests/7/codequality_reports" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"new_errors": []map[string]any{
					{
						"description": "Unused variable",
						"severity":    "major",
						"engine_name": "eslint",
						"location": map[string]any{
							"path":  "./src/app.ts",
							"lines": map[string]any{"begin": 18, "end": 18},
						},
					},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	acct := store.GitAccount{
		ID:       "acct-gl-v2",
		Provider: "gitlab",
		Label:    "GitLab Mock",
		BaseURL:  srv.URL,
		Enabled:  true,
	}
	defer EvictAccount(acct.ID)

	anns, err := ListCheckAnnotations(context.Background(), acct, "gl_tok_test", "acme/api", 7)
	if err != nil {
		t.Fatalf("GitLab ListCheckAnnotations: %v", err)
	}
	if len(anns) != 1 || anns[0].Path != "src/app.ts" || anns[0].StartLine != 18 || anns[0].Level != "warning" || anns[0].CheckName != "eslint" {
		t.Fatalf("unexpected gitlab annotations: %+v", anns)
	}
}
