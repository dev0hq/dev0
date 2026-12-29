package githost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestForgeV2AllProvidersRegistered(t *testing.T) {
	for _, prov := range []string{"github", "gitlab", "bitbucket", "gitea", "forgejo", "azuredevops"} {
		acct := store.GitAccount{ID: "acct-" + prov, Provider: prov, Enabled: true}
		if !SupportsForgeV2(acct) {
			t.Errorf("expected provider %q to implement ForgeV2", prov)
		}
	}
}

func TestGitLabFetchMRsETagCachingAndNextPage(t *testing.T) {
	var calls atomic.Int32
	var sawIfNoneMatch atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl_etag_tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n := calls.Add(1)
		if r.Header.Get("If-None-Match") == `"mr-etag-v1"` {
			sawIfNoneMatch.Store(true)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"mr-etag-v1"`)
		w.Header().Set("X-Next-Page", "2")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"id":            10,
				"iid":           42,
				"project_id":    99,
				"title":         "ETag cached MR",
				"state":         "opened",
				"source_branch": "feat/etag",
				"target_branch": "main",
				"web_url":       "https://gitlab.example/acme/app/-/merge_requests/42",
				"author":        map[string]any{"username": "alice"},
				"references":    map[string]any{"full": "acme/app!42"},
			},
		})
		_ = n
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "acct-gl-etag", Provider: "gitlab", Label: "GL", BaseURL: srv.URL, Enabled: true}
	defer EvictAccount(acct.ID)

	page1, err := ListPullRequestsCursor(context.Background(), acct, "gl_etag_tok", "all", "", 5)
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	if len(page1.Items) != 1 || !page1.HasMore || page1.NextCursor != "2" {
		t.Fatalf("unexpected first page: %+v", page1)
	}

	page1Again, err := ListPullRequestsCursor(context.Background(), acct, "gl_etag_tok", "all", "", 5)
	if err != nil {
		t.Fatalf("second fetch (304): %v", err)
	}
	if !sawIfNoneMatch.Load() {
		t.Fatal("expected second GitLab request to send If-None-Match header")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 HTTP calls, got %d", calls.Load())
	}
	if len(page1Again.Items) != 1 || page1Again.Items[0].Number != 42 || !page1Again.HasMore || page1Again.NextCursor != "2" {
		t.Fatalf("expected cached body and X-Next-Page=2 on 304, got %+v", page1Again)
	}
}

func TestForgeV2BitbucketCursorAndAnnotations(t *testing.T) {
	var seenPagelen string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bb_tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/user":
			_ = json.NewEncoder(w).Encode(map[string]any{"uuid": "{u-1}", "username": "alice"})
		case "/pullrequests/{u-1}":
			seenPagelen = r.URL.Query().Get("pagelen")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"next": "https://api.bitbucket.org/2.0/pullrequests/%7Bu-1%7D?page=2",
				"values": []map[string]any{
					{
						"id":         7,
						"title":      "BB PR",
						"state":      "OPEN",
						"updated_on": "2026-12-29T00:00:00Z",
						"author":     map[string]any{"nickname": "alice"},
						"source": map[string]any{
							"branch":     map[string]any{"name": "feat/bb"},
							"repository": map[string]any{"full_name": "acme/web"},
						},
						"destination": map[string]any{
							"branch":     map[string]any{"name": "main"},
							"repository": map[string]any{"full_name": "acme/web"},
						},
						"links": map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/web/pull-requests/7"}},
					},
				},
			})
		case "/repositories/acme/web/pullrequests/7/statuses":
			_ = json.NewEncoder(w).Encode(map[string]any{"values": []map[string]any{{"state": "SUCCESSFUL"}}})
		case "/repositories/acme/web/pullrequests/7":
			_ = json.NewEncoder(w).Encode(map[string]any{"source": map[string]any{"commit": map[string]any{"hash": "deadbeef"}}})
		case "/repositories/acme/web/commit/deadbeef/reports":
			_ = json.NewEncoder(w).Encode(map[string]any{"values": []map[string]any{{"uuid": "rep-1", "title": "golangci-lint"}}})
		case "/repositories/acme/web/commit/deadbeef/reports/rep-1/annotations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"values": []map[string]any{
					{"path": "./main.go", "line": 15, "severity": "HIGH", "summary": "errcheck", "details": "unchecked error"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "acct-bb-v2", Provider: "bitbucket", Label: "BB", BaseURL: srv.URL, Enabled: true}
	defer EvictAccount(acct.ID)

	page, err := ListPullRequestsCursor(context.Background(), acct, "bb_tok", "all", "", 12)
	if err != nil {
		t.Fatalf("Bitbucket ListPullRequestsCursor: %v", err)
	}
	if seenPagelen != "12" {
		t.Fatalf("expected dynamic pagelen=12, got %q", seenPagelen)
	}
	if len(page.Items) != 1 || !page.HasMore || page.NextCursor != "page:2" {
		t.Fatalf("unexpected Bitbucket page: %+v", page)
	}

	anns, err := ListCheckAnnotations(context.Background(), acct, "bb_tok", "acme/web", 7)
	if err != nil {
		t.Fatalf("Bitbucket ListCheckAnnotations: %v", err)
	}
	if len(anns) != 1 || anns[0].Path != "main.go" || anns[0].StartLine != 15 || anns[0].Level != "failure" {
		t.Fatalf("unexpected Bitbucket annotations: %+v", anns)
	}
}

func TestForgeV2GiteaCursorAndAnnotations(t *testing.T) {
	var seenLimit string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token gt_tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/repos/issues/search":
			seenLimit = r.URL.Query().Get("limit")
			w.Header().Set("Link", `<`+srvURL(r)+`/api/v1/repos/issues/search?page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"number":     3,
					"title":      "Gitea PR",
					"state":      "open",
					"html_url":   "https://gitea.example/acme/api/pulls/3",
					"updated_at": "2026-12-29T00:00:00Z",
					"user":       map[string]any{"login": "bob"},
					"repository": map[string]any{"full_name": "acme/api"},
				},
			})
		case "/api/v1/repos/acme/api/pulls/3":
			_ = json.NewEncoder(w).Encode(map[string]any{"head": map[string]any{"ref": "feat", "sha": "abc123"}, "base": map[string]any{"ref": "main"}})
		case "/api/v1/repos/acme/api/commits/abc123/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"state": "success"})
		case "/api/v1/repos/acme/api/commits/abc123/check-runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"check_runs": []map[string]any{
					{
						"name": "ci",
						"annotations": []map[string]any{
							{"path": "./app.go", "start_line": 9, "end_line": 10, "annotation_level": "warning", "title": "lint", "message": "unused var"},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "acct-gt-v2", Provider: "gitea", Label: "GT", BaseURL: srv.URL, Enabled: true}
	defer EvictAccount(acct.ID)

	page, err := ListPullRequestsCursor(context.Background(), acct, "gt_tok", "all", "", 7)
	if err != nil {
		t.Fatalf("Gitea ListPullRequestsCursor: %v", err)
	}
	if seenLimit != "7" {
		t.Fatalf("expected dynamic limit=7, got %q", seenLimit)
	}
	if len(page.Items) != 1 || !page.HasMore || page.NextCursor != "page:2" {
		t.Fatalf("unexpected Gitea page: %+v", page)
	}

	anns, err := ListCheckAnnotations(context.Background(), acct, "gt_tok", "acme/api", 3)
	if err != nil {
		t.Fatalf("Gitea ListCheckAnnotations: %v", err)
	}
	if len(anns) != 1 || anns[0].Path != "app.go" || anns[0].StartLine != 9 || anns[0].EndLine != 10 || anns[0].Level != "warning" {
		t.Fatalf("unexpected Gitea annotations: %+v", anns)
	}
}

func TestForgeV2AzureDevOpsCursorAndAnnotations(t *testing.T) {
	var seenTop, seenSkip string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_apis/git/pullrequests":
			seenTop = r.URL.Query().Get("$top")
			seenSkip = r.URL.Query().Get("$skip")
			w.Header().Set("X-Ms-Continuationtoken", "next-token")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{
						"pullRequestId": 11,
						"title":         "ADO PR",
						"status":        "active",
						"sourceRefName": "refs/heads/feat",
						"targetRefName": "refs/heads/main",
						"creationDate":  "2026-12-29T00:00:00Z",
						"createdBy":     map[string]any{"displayName": "Carol"},
						"repository": map[string]any{
							"name":    "svc",
							"webUrl":  "https://dev.azure.com/org/proj/_git/svc",
							"project": map[string]any{"name": "proj"},
						},
					},
				},
			})
		case "/proj/_apis/git/repositories/svc/pullrequests/11/threads":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"value": []map[string]any{
					{
						"status": "active",
						"threadContext": map[string]any{
							"filePath":       "/src/index.ts",
							"rightFileStart": map[string]any{"line": 22},
							"rightFileEnd":   map[string]any{"line": 24},
						},
						"comments": []map[string]any{
							{"content": "policy violation", "commentType": "system", "author": map[string]any{"displayName": "Build Service"}},
							{"content": "human note", "commentType": "text", "author": map[string]any{"displayName": "Alice"}},
						},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "acct-ado-v2", Provider: "azuredevops", Label: "ADO", BaseURL: srv.URL, Enabled: true}
	defer EvictAccount(acct.ID)

	page, err := ListPullRequestsCursor(context.Background(), acct, "ado_tok", "all", "page:2", 5)
	if err != nil {
		t.Fatalf("AzureDevOps ListPullRequestsCursor: %v", err)
	}
	if seenTop != "5" || seenSkip != "5" {
		t.Fatalf("expected $top=5 $skip=5, got $top=%q $skip=%q", seenTop, seenSkip)
	}
	if len(page.Items) != 1 || !page.HasMore || page.NextCursor != "page:3" {
		t.Fatalf("unexpected ADO page: %+v", page)
	}

	anns, err := ListCheckAnnotations(context.Background(), acct, "ado_tok", "proj/svc", 11)
	if err != nil {
		t.Fatalf("AzureDevOps ListCheckAnnotations: %v", err)
	}
	if len(anns) != 1 || anns[0].Path != "src/index.ts" || anns[0].StartLine != 22 || anns[0].EndLine != 24 || anns[0].CheckName != "Build Service" {
		t.Fatalf("unexpected ADO annotations: %+v", anns)
	}
}

func srvURL(r *http.Request) string {
	return "http://" + r.Host
}
