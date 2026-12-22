package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestReviewsInboxCacheAndForgeV2RPCs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search/issues":
			w.Header().Set("Link", `<http://`+r.Host+`/search/issues?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_count": 2,
				"items": []map[string]any{
					{
						"number":         42,
						"title":          "Ship ForgeV2 inbox cache",
						"state":          "open",
						"html_url":       "https://github.com/acme/dev0/pull/42",
						"updated_at":     "2026-12-22T02:00:00Z",
						"repository_url": "http://" + r.Host + "/repos/acme/dev0",
						"user":           map[string]any{"login": "carol"},
					},
				},
			})
		case "/repos/acme/dev0/pulls/42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"head": map[string]any{"sha": "deadbeef1234"},
			})
		case "/repos/acme/dev0/commits/deadbeef1234/check-runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"check_runs": []map[string]any{
					{"id": 9, "name": "go-vet", "output": map[string]any{"annotations_count": 1}},
				},
			})
		case "/repos/acme/dev0/check-runs/9/annotations":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"path":             "main.go",
					"start_line":       12,
					"end_line":         12,
					"annotation_level": "failure",
					"title":            "vet",
					"message":          "unreachable code",
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "reviews.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	mod := NewReviewsModule()
	if err := st.ApplyModuleMigrations("reviews", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	secrets := newMemSecretStore()
	if err := mod.Init(Deps{DB: st, Secrets: secrets, Log: func(string, string, string) {}}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	acct, err := mod.api.SaveGitAccount(store.GitAccount{
		Provider: "github",
		Label:    "Mock GH",
		BaseURL:  srv.URL,
	}, "ghp_mock_token_12345")
	if err != nil {
		t.Fatalf("SaveGitAccount: %v", err)
	}

	batch, err := mod.api.ListPullRequestsCursor("all", "", 1)
	if err != nil {
		t.Fatalf("ListPullRequestsCursor: %v", err)
	}
	if len(batch.Items) != 1 || !batch.HasMore || batch.NextCursor != "page:2" {
		t.Fatalf("unexpected cursor batch: %+v", batch)
	}

	// Shut down server to prove ListCachedPullRequests works completely offline!
	srv.Close()

	cached, err := mod.api.ListCachedPullRequests("all")
	if err != nil {
		t.Fatalf("ListCachedPullRequests: %v", err)
	}
	if !cached.FromCache || len(cached.Items) != 1 || cached.Items[0].Number != 42 || cached.CachedAt == "" {
		t.Fatalf("unexpected cached inbox batch: %+v", cached)
	}

	// Deleting account must purge its cached inbox rows.
	if err := mod.api.DeleteGitAccount(acct.ID); err != nil {
		t.Fatalf("DeleteGitAccount: %v", err)
	}
	afterDel, err := mod.api.ListCachedPullRequests("all")
	if err != nil || len(afterDel.Items) != 0 {
		t.Fatalf("expected empty cache after DeleteGitAccount, got %+v err=%v", afterDel, err)
	}
}
