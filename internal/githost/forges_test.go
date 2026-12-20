package githost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

// Compile-time structural check matching the ReviewWriter contract without importing writer.go.
type testReviewWriter interface {
	Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error
	GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error)
}

var (
	_ testReviewWriter = (*bitbucketProvider)(nil)
	_ testReviewWriter = (*giteaProvider)(nil)
	_ testReviewWriter = (*azureDevOpsProvider)(nil)
)

func TestMultiForgeProvidersRegistered(t *testing.T) {
	keys := RegisteredProviders()
	for _, want := range []string{"bitbucket", "gitea", "forgejo", "azuredevops"} {
		if !slices.Contains(keys, want) {
			t.Fatalf("expected provider %q registered, got %v", want, keys)
		}
	}
}

func TestBitbucketProviderLifecycleAndWrites(t *testing.T) {
	const tok = "bb-secret-token-123"
	var sawApprove, sawReqChanges, sawComment, sawMerge bool
	var lastMergeStrategy string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"uuid":"{u-1}","username":"alice"}`))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/pullrequests/"):
			if r.URL.Query().Get("page") != "2" {
				t.Errorf("expected page=2, got %q", r.URL.RawQuery)
			}
			if strings.Contains(r.URL.Query().Get("q"), `reviewers.uuid="{u-1}"`) {
				_, _ = w.Write([]byte(`{"values":[{"id":12,"title":"Review me","state":"OPEN","updated_on":"2026-12-20T00:00:00Z","author":{"nickname":"bob"},"source":{"branch":{"name":"feat/x"}},"destination":{"branch":{"name":"main"},"repository":{"full_name":"ws/app"}},"links":{"html":{"href":"https://bitbucket.org/ws/app/pull-requests/12"}}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"values":[{"id":11,"title":"Auth fix","state":"OPEN","updated_on":"2026-12-20T00:00:00Z","author":{"nickname":"alice"},"source":{"branch":{"name":"fix/auth"}},"destination":{"branch":{"name":"main"},"repository":{"full_name":"ws/app"}},"links":{"html":{"href":"https://bitbucket.org/ws/app/pull-requests/11"}}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repositories/ws/app/pullrequests/11/statuses":
			_, _ = w.Write([]byte(`{"values":[{"state":"SUCCESSFUL","key":"ci","name":"Build & Test","description":"All green","url":"https://ci.local/11"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repositories/ws/app/pullrequests/12/statuses":
			_, _ = w.Write([]byte(`{"values":[{"state":"FAILED","key":"lint","name":"Lint","description":"gofmt failed","url":"https://ci.local/12"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/repositories/ws/app/pullrequests/11/diff":
			_, _ = w.Write([]byte(
				"diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-old\n+new\n" +
					"diff --git a/old.txt b/dev/null\n--- a/old.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-gone\n",
			))
		case r.Method == http.MethodPost && r.URL.Path == "/repositories/ws/app/pullrequests/11/approve":
			sawApprove = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/repositories/ws/app/pullrequests/11/request-changes":
			sawReqChanges = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/repositories/ws/app/pullrequests/11/comments":
			var body map[string]map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["content"]["raw"] == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sawComment = true
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/repositories/ws/app/pullrequests/11/merge":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastMergeStrategy = body["merge_strategy"]
			sawMerge = true
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "bb1", Provider: "bitbucket", BaseURL: srv.URL}
	ctx := context.Background()

	prs, err := ListPullRequestsPage(ctx, acct, tok, "authored", 2)
	if err != nil || len(prs) != 1 || prs[0].Number != 11 || prs[0].CIStatus != "success" || prs[0].Provider != "bitbucket" {
		t.Fatalf("unexpected Bitbucket authored PRs: %#v err=%v", prs, err)
	}
	revPRs, err := ListPullRequestsPage(ctx, acct, tok, "review", 2)
	if err != nil || len(revPRs) != 1 || revPRs[0].Number != 12 || revPRs[0].CIStatus != "failed" {
		t.Fatalf("unexpected Bitbucket review PRs: %#v err=%v", revPRs, err)
	}

	diff, err := GetPullRequestDiff(ctx, acct, tok, "ws/app", 11)
	if err != nil || len(diff) != 2 || diff[0].Path != "main.go" || diff[1].Path != "old.txt" {
		t.Fatalf("unexpected Bitbucket diff: %#v err=%v", diff, err)
	}

	p := &bitbucketProvider{client: srv.Client()}
	etagCache.set(acct.ID, srv.URL+"/cached", `"e1"`, []byte("stale"))
	if err := p.Approve(ctx, acct, tok, "ws/app", 11, "LGTM!"); err != nil {
		t.Fatalf("Approve failed: %v", err)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/cached"); ok {
		t.Fatal("expected ETag cache evicted after Approve")
	}

	if err := p.RequestChanges(ctx, acct, tok, "ws/app", 11, "Please add tests"); err != nil {
		t.Fatalf("RequestChanges failed: %v", err)
	}
	if err := p.PostComment(ctx, acct, tok, "ws/app", 11, "Standalone comment"); err != nil {
		t.Fatalf("PostComment failed: %v", err)
	}
	if err := p.PostComment(ctx, acct, tok, "ws/app", 11, "   "); err == nil {
		t.Fatal("expected empty comment rejected")
	}
	if err := p.MergePR(ctx, acct, tok, "ws/app", 11, "squash"); err != nil {
		t.Fatalf("MergePR failed: %v", err)
	}
	if err := p.MergePR(ctx, acct, tok, "ws/app", 11, "octopus"); err == nil {
		t.Fatal("expected invalid merge strategy rejected")
	}
	if !sawApprove || !sawReqChanges || !sawComment || !sawMerge || lastMergeStrategy != "squash" {
		t.Fatalf("missing expected write ops: approve=%v req=%v comment=%v merge=%v strat=%q",
			sawApprove, sawReqChanges, sawComment, sawMerge, lastMergeStrategy)
	}

	logs, err := p.GetCILogs(ctx, acct, tok, "ws/app", 11)
	if err != nil || !strings.Contains(logs, "[SUCCESSFUL] Build & Test") {
		t.Fatalf("unexpected Bitbucket CI logs: %q err=%v", logs, err)
	}
}

func TestGiteaAndForgejoProvidersLifecycleAndWrites(t *testing.T) {
	const tok = "gt-secret-token-456"
	for _, providerName := range []string{"gitea", "forgejo"} {
		t.Run(providerName, func(t *testing.T) {
			var sawReviewEvent, sawMergeDo string
			var sawComment bool

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "token "+tok {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/issues/search":
					if r.URL.Query().Get("type") != "pulls" || r.URL.Query().Get("page") != "3" {
						t.Errorf("unexpected query: %s", r.URL.RawQuery)
					}
					if r.URL.Query().Get("review_requested") == "true" {
						_, _ = w.Write([]byte(`[{"number":8,"title":"Review PR","state":"open","html_url":"https://git.local/team/api/pulls/8","user":{"login":"carol"},"repository":{"full_name":"team/api"},"pull_request":{"draft":true}}]`))
						return
					}
					_, _ = w.Write([]byte(`[{"number":7,"title":"My PR","state":"open","html_url":"https://git.local/team/api/pulls/7","user":{"login":"alice"},"repository":{"full_name":"team/api"},"pull_request":{"draft":false}}]`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/pulls/7":
					_, _ = w.Write([]byte(`{"draft":false,"head":{"ref":"feat/a","sha":"abc123"},"base":{"ref":"main"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/pulls/8":
					_, _ = w.Write([]byte(`{"draft":true,"head":{"ref":"feat/b","sha":"def456"},"base":{"ref":"main"}}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/commits/abc123/status":
					_, _ = w.Write([]byte(`{"state":"success","statuses":[{"status":"success","context":"ci/build","description":"passed","target_url":"https://ci.local/7"}]}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/commits/def456/status":
					_, _ = w.Write([]byte(`{"state":"pending","statuses":[]}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/actions/runs":
					_, _ = w.Write([]byte(`{"workflow_runs":[{"run_number":9,"name":"CI","status":"completed","conclusion":"success","html_url":"https://git.local/runs/9"}]}`))
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/team/api/pulls/7.diff":
					_, _ = w.Write([]byte("diff --git a/dev/null b/new.go\n--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+package main\n"))
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/team/api/pulls/7/reviews":
					var body map[string]string
					_ = json.NewDecoder(r.Body).Decode(&body)
					sawReviewEvent = body["event"]
					w.WriteHeader(http.StatusOK)
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/team/api/issues/7/comments":
					sawComment = true
					w.WriteHeader(http.StatusCreated)
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/team/api/pulls/7/merge":
					var body map[string]string
					_ = json.NewDecoder(r.Body).Decode(&body)
					sawMergeDo = body["Do"]
					w.WriteHeader(http.StatusOK)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			acct := store.GitAccount{ID: providerName + "1", Provider: providerName, BaseURL: srv.URL}
			ctx := context.Background()

			prs, err := ListPullRequestsPage(ctx, acct, tok, "authored", 3)
			if err != nil || len(prs) != 1 || prs[0].Provider != providerName || prs[0].HeadBranch != "feat/a" || prs[0].CIStatus != "success" {
				t.Fatalf("unexpected %s authored PRs: %#v err=%v", providerName, prs, err)
			}
			revPRs, err := ListPullRequestsPage(ctx, acct, tok, "review", 3)
			if err != nil || len(revPRs) != 1 || !revPRs[0].Draft || revPRs[0].CIStatus != "pending" {
				t.Fatalf("unexpected %s review PRs: %#v err=%v", providerName, revPRs, err)
			}

			diff, err := GetPullRequestDiff(ctx, acct, tok, "team/api", 7)
			if err != nil || len(diff) != 1 || diff[0].Path != "new.go" {
				t.Fatalf("unexpected %s diff: %#v err=%v", providerName, diff, err)
			}

			p := &giteaProvider{name: providerName, client: srv.Client()}
			etagCache.set(acct.ID, srv.URL+"/c", `"e"`, []byte("x"))
			if err := p.Approve(ctx, acct, tok, "team/api", 7, "ok"); err != nil || sawReviewEvent != "APPROVED" {
				t.Fatalf("Approve failed: event=%q err=%v", sawReviewEvent, err)
			}
			if _, ok := etagCache.get(acct.ID, srv.URL+"/c"); ok {
				t.Fatal("expected cache evicted after Approve")
			}
			if err := p.RequestChanges(ctx, acct, tok, "team/api", 7, " "); err == nil {
				t.Fatal("expected empty RequestChanges body rejected")
			}
			if err := p.RequestChanges(ctx, acct, tok, "team/api", 7, "fix race"); err != nil || sawReviewEvent != "REQUEST_CHANGES" {
				t.Fatalf("RequestChanges failed: event=%q err=%v", sawReviewEvent, err)
			}
			if err := p.PostComment(ctx, acct, tok, "team/api", 7, "note"); err != nil || !sawComment {
				t.Fatalf("PostComment failed: saw=%v err=%v", sawComment, err)
			}
			if err := p.MergePR(ctx, acct, tok, "team/api", 7, "rebase"); err != nil || sawMergeDo != "rebase" {
				t.Fatalf("MergePR failed: do=%q err=%v", sawMergeDo, err)
			}
			if err := p.MergePR(ctx, acct, tok, "team/api", 7, "fast_forward"); err == nil {
				t.Fatal("expected unsupported merge method rejected")
			}

			logs, err := p.GetCILogs(ctx, acct, tok, "team/api", 7)
			if err != nil || !strings.Contains(logs, "ci/build") || !strings.Contains(logs, "Action runs:") {
				t.Fatalf("unexpected CI logs: %q err=%v", logs, err)
			}
		})
	}
}

func TestAzureDevOpsProviderLifecycleAndWrites(t *testing.T) {
	const tok = "ado-secret-pat-789"
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(":"+tok))

	var lastVote int
	var sawThread, sawMerge bool
	var lastStrategy string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != wantAuth {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/_apis/connectionData" {
			_, _ = w.Write([]byte(`{"authenticatedUser":{"id":"user-guid-1"}}`))
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/_apis/git/pullrequests":
			if r.URL.Query().Get("api-version") != "7.1" || r.URL.Query().Get("$skip") != "30" {
				t.Errorf("unexpected query: %s", r.URL.RawQuery)
			}
			if r.URL.Query().Get("searchCriteria.reviewerId") == "user-guid-1" {
				_, _ = w.Write([]byte(`{"value":[{"pullRequestId":52,"title":"Review ADO","status":"active","isDraft":false,"sourceRefName":"refs/heads/f2","targetRefName":"refs/heads/main","creationDate":"2026-12-20T00:00:00Z","createdBy":{"displayName":"Bob"},"repository":{"name":"svc","webUrl":"https://dev.azure.com/org/My%20Project/_git/svc","project":{"name":"My Project"}}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[{"pullRequestId":51,"title":"My ADO PR","status":"active","isDraft":true,"sourceRefName":"refs/heads/f1","targetRefName":"refs/heads/main","creationDate":"2026-12-20T00:00:00Z","createdBy":{"displayName":"Alice"},"repository":{"name":"svc","webUrl":"https://dev.azure.com/org/My%20Project/_git/svc","project":{"name":"My Project"}}}]}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51/iterations":
			_, _ = w.Write([]byte(`{"value":[{"id":1},{"id":3}]}`))
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51/iterations/3/changes":
			_, _ = w.Write([]byte(`{"changeEntries":[{"changeType":"edit","item":{"path":"/src/app.go"}},{"changeType":"rename","originalPath":"/old.go","item":{"path":"/new.go"}}]}`))
		case r.Method == http.MethodPut && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51/reviewers/user-guid-1":
			var body map[string]int
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastVote = body["vote"]
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51/threads":
			sawThread = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51":
			_, _ = w.Write([]byte(`{"lastMergeSourceCommit":{"commitId":"deadbeef"}}`))
		case r.Method == http.MethodPatch && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51":
			var body struct {
				Status            string `json:"status"`
				CompletionOptions struct {
					MergeStrategy string `json:"mergeStrategy"`
				} `json:"completionOptions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Status != "completed" {
				t.Errorf("expected completed status, got %q", body.Status)
			}
			lastStrategy = body.CompletionOptions.MergeStrategy
			sawMerge = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/My%20Project/_apis/git/repositories/svc/pullrequests/51/statuses":
			_, _ = w.Write([]byte(`{"value":[{"state":"succeeded","description":"Build #42 green","targetUrl":"https://dev.azure.com/org/build/42","context":{"genre":"ci","name":"pipeline"}}]}`))
		default:
			raw, _ := io.ReadAll(r.Body)
			t.Logf("unexpected ADO request: %s %s (escaped=%s) body=%s", r.Method, r.URL.String(), r.URL.EscapedPath(), string(raw))
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "ado1", Provider: "azuredevops", BaseURL: srv.URL}
	ctx := context.Background()

	prs, err := ListPullRequestsPage(ctx, acct, tok, "authored", 2)
	if err != nil || len(prs) != 1 || prs[0].Number != 51 || prs[0].Repo != "My Project/svc" || prs[0].HeadBranch != "f1" {
		t.Fatalf("unexpected ADO authored PRs: %#v err=%v", prs, err)
	}
	revPRs, err := ListPullRequestsPage(ctx, acct, tok, "review", 2)
	if err != nil || len(revPRs) != 1 || revPRs[0].Number != 52 {
		t.Fatalf("unexpected ADO review PRs: %#v err=%v", revPRs, err)
	}

	diff, err := GetPullRequestDiff(ctx, acct, tok, "My Project/svc", 51)
	if err != nil || len(diff) != 2 || diff[0].Path != "src/app.go" || !strings.Contains(diff[1].Patch, "old.go -> new.go") {
		t.Fatalf("unexpected ADO diff: %#v err=%v", diff, err)
	}

	p := &azureDevOpsProvider{client: srv.Client()}
	etagCache.set(acct.ID, srv.URL+"/c", `"e"`, []byte("x"))
	if err := p.Approve(ctx, acct, tok, "My Project/svc", 51, ""); err != nil || lastVote != 10 {
		t.Fatalf("Approve failed: vote=%d err=%v", lastVote, err)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/c"); ok {
		t.Fatal("expected cache evicted after Approve")
	}
	if err := p.RequestChanges(ctx, acct, tok, "My Project/svc", 51, ""); err == nil {
		t.Fatal("expected empty RequestChanges body rejected")
	}
	if err := p.RequestChanges(ctx, acct, tok, "My Project/svc", 51, "Needs work"); err != nil || lastVote != -5 || !sawThread {
		t.Fatalf("RequestChanges failed: vote=%d thread=%v err=%v", lastVote, sawThread, err)
	}
	if err := p.MergePR(ctx, acct, tok, "My Project/svc", 51, "rebaseMerge"); err != nil || !sawMerge || lastStrategy != "rebaseMerge" {
		t.Fatalf("MergePR failed: saw=%v strat=%q err=%v", sawMerge, lastStrategy, err)
	}
	logs, err := p.GetCILogs(ctx, acct, tok, "My Project/svc", 51)
	if err != nil || !strings.Contains(logs, "[SUCCEEDED] ci/pipeline: Build #42 green") {
		t.Fatalf("unexpected ADO CI logs: %q err=%v", logs, err)
	}
}

func TestMultiForgeScopeErrorsAndTokenRedaction(t *testing.T) {
	const rawTok = "custom-super-secret-xyz"
	b64Tok := base64.StdEncoding.EncodeToString([]byte(":" + rawTok))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("denied for token " + rawTok + " basic=" + b64Tok))
	}))
	defer srv.Close()

	ctx := context.Background()
	cases := []struct {
		name      string
		fn        func() error
		wantScope string
	}{
		{
			name: "bitbucket",
			fn: func() error {
				return (&bitbucketProvider{client: srv.Client()}).PostComment(ctx, store.GitAccount{ID: "b", Provider: "bitbucket", BaseURL: srv.URL}, rawTok, "ws/repo", 1, "hi")
			},
			wantScope: "pullrequest:write",
		},
		{
			name: "gitea",
			fn: func() error {
				return (&giteaProvider{name: "gitea", client: srv.Client()}).Approve(ctx, store.GitAccount{ID: "g", Provider: "gitea", BaseURL: srv.URL}, rawTok, "ws/repo", 1, "hi")
			},
			wantScope: "write:repository",
		},
		{
			name: "gitea-comment",
			fn: func() error {
				return (&giteaProvider{name: "gitea", client: srv.Client()}).PostComment(ctx, store.GitAccount{ID: "g", Provider: "gitea", BaseURL: srv.URL}, rawTok, "ws/repo", 1, "hi")
			},
			wantScope: "write:issue",
		},
		{
			name: "azuredevops",
			fn: func() error {
				return (&azureDevOpsProvider{client: srv.Client()}).PostComment(ctx, store.GitAccount{ID: "a", Provider: "azuredevops", BaseURL: srv.URL}, rawTok, "proj/repo", 1, "hi")
			},
			wantScope: "Pull Request Threads (Read & write)",
		},
	}

	for _, tc := range cases {
		err := tc.fn()
		if err == nil {
			t.Fatalf("%s: expected 403 error", tc.name)
		}
		msg := err.Error()
		if !strings.Contains(msg, "403") || !strings.Contains(msg, tc.wantScope) {
			t.Fatalf("%s: expected 403 with scope %q, got %q", tc.name, tc.wantScope, msg)
		}
		if strings.Contains(msg, rawTok) || strings.Contains(msg, b64Tok) {
			t.Fatalf("%s: raw token leaked in error: %q", tc.name, msg)
		}
	}
}

func TestMultiForgeValidationAndSSRFRejection(t *testing.T) {
	ctx := context.Background()

	// Empty baseURL rejected for self-hosted / org-scoped providers.
	for _, p := range []string{"gitea", "forgejo", "azuredevops"} {
		if _, err := ListPullRequests(ctx, store.GitAccount{ID: "x", Provider: p}, "tok", "authored"); err == nil {
			t.Fatalf("%s: expected empty baseURL rejected", p)
		}
	}
	// Bare dev.azure.com without org rejected.
	if _, err := ListPullRequests(ctx, store.GitAccount{ID: "a", Provider: "azuredevops", BaseURL: "https://dev.azure.com"}, "tok", "authored"); err == nil {
		t.Fatal("expected bare dev.azure.com without org rejected")
	}

	// SSRF / insecure baseURLs rejected across all 4 providers.
	badURLs := []string{"http://git.example.com", "https://169.254.169.254", "https://10.0.0.1", "https://u:p@git.example.com"}
	for _, p := range []string{"bitbucket", "gitea", "forgejo", "azuredevops"} {
		for _, u := range badURLs {
			if _, err := ListPullRequests(ctx, store.GitAccount{ID: "x", Provider: p, BaseURL: u}, "tok", "authored"); err == nil {
				t.Fatalf("%s: expected bad baseURL %q rejected", p, u)
			}
		}
	}

	// Path traversal repo & invalid PR number rejected.
	badRepos := []string{"../admin", "org/..", "org/repo/extra", "org/a%2fb", "no-slash"}
	for _, p := range []string{"bitbucket", "gitea", "forgejo", "azuredevops"} {
		for _, repo := range badRepos {
			if _, err := GetPullRequestDiff(ctx, store.GitAccount{ID: "x", Provider: p, BaseURL: "http://127.0.0.1:9"}, "tok", repo, 1); err == nil {
				t.Fatalf("%s: expected bad repo %q rejected", p, repo)
			}
		}
		if _, err := GetPullRequestDiff(ctx, store.GitAccount{ID: "x", Provider: p, BaseURL: "http://127.0.0.1:9"}, "tok", "org/repo", 0); err == nil {
			t.Fatalf("%s: expected PR number 0 rejected", p)
		}
	}

	// Cross-origin redirect must fail without leaking auth headers.
	leaked := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	for _, p := range []string{"bitbucket", "gitea", "forgejo", "azuredevops"} {
		if _, err := ListPullRequests(ctx, store.GitAccount{ID: "r", Provider: p, BaseURL: origin.URL}, "secret", "authored"); err == nil {
			t.Fatalf("%s: expected cross-origin redirect rejected", p)
		}
		if leaked {
			t.Fatalf("%s: token leaked on cross-origin redirect", p)
		}
	}
}
