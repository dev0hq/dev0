package githost

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestGitHubAndGitLabProvidersWithMockServer(t *testing.T) {
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"number":42,"title":"Add Redis viewer","state":"open","draft":false,"html_url":"https://github.com/org/repo/pull/42","repository_url":"` + "http://" + r.Host + `/repos/org/repo","user":{"login":"alice"}}]}`))
	}))
	defer ghSrv.Close()

	prs, err := ListPullRequests(context.Background(), store.GitAccount{ID: "gh1", Provider: "github", BaseURL: ghSrv.URL}, "gh-tok", "authored")
	if err != nil || len(prs) != 1 || prs[0].Number != 42 || prs[0].Repo != "org/repo" {
		t.Fatalf("unexpected GitHub PRs: %#v err=%v", prs, err)
	}

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`[{"iid":7,"project_id":99,"title":"Fix nginx TLS","state":"opened","draft":false,"source_branch":"fix/tls","target_branch":"main","web_url":"https://git.local/team/app/-/merge_requests/7","author":{"username":"bob"},"references":{"full":"team/app!7"},"head_pipeline":{"status":"success"}}]`))
	}))
	defer glSrv.Close()

	mrs, err := ListPullRequests(context.Background(), store.GitAccount{ID: "gl1", Provider: "gitlab", BaseURL: glSrv.URL}, "gl-tok", "authored")
	if err != nil || len(mrs) != 1 || mrs[0].Number != 7 || mrs[0].CIStatus != "success" {
		t.Fatalf("unexpected GitLab MRs: %#v err=%v", mrs, err)
	}
}

func TestBoundedETagCacheIsolationEvictionAndTTL(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prevCache := etagCache
	etagCache = newBoundedETagCache(2, 10, 10*time.Minute)
	etagCache.now = func() time.Time { return now }
	defer func() { etagCache = prevCache }()

	var fail atomic.Bool
	var sawINM atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" {
			sawINM.Store(true)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"e1"`)
		_, _ = w.Write([]byte("bodyA"))
	}))
	defer srv.Close()

	// Populate acct-a.
	body, err := doCachedGET(context.Background(), srv.Client(), "acct-a", srv.URL, nil)
	if err != nil || string(body) != "bodyA" {
		t.Fatalf("acct-a GET failed: body=%q err=%v", string(body), err)
	}
	// acct-b must NOT send acct-a's ETag or see acct-a's cache.
	sawINM.Store(false)
	fail.Store(true)
	if _, err := doCachedGET(context.Background(), srv.Client(), "acct-b", srv.URL, nil); err == nil {
		t.Fatalf("expected error for acct-b without its own cache")
	}
	if sawINM.Load() {
		t.Fatalf("acct-b leaked acct-a If-None-Match header")
	}

	// EvictAccount removes only acct-a.
	etagCache.set("acct-b", srv.URL, `"e2"`, []byte("b2"))
	EvictAccount("acct-a")
	if _, ok := etagCache.get("acct-a", srv.URL); ok {
		t.Fatalf("expected acct-a evicted")
	}
	if _, ok := etagCache.get("acct-b", srv.URL); !ok {
		t.Fatalf("expected acct-b preserved")
	}

	// LRU maxEntries=2 and maxBytes=10.
	etagCache.set("u1", "http://k1", `"1"`, []byte("1111"))
	etagCache.set("u2", "http://k2", `"2"`, []byte("2222"))
	// u1 evicted by acct-b already in cache? Verify total <= 2 entries and <= 10 bytes.
	if etagCache.order.Len() > 2 || etagCache.totalBytes > 10 {
		t.Fatalf("cache bounds exceeded: len=%d bytes=%d", etagCache.order.Len(), etagCache.totalBytes)
	}
	// Touch u1 so u2 becomes LRU.
	_, _ = etagCache.get("u1", "http://k1")
	etagCache.set("u3", "http://k3", `"3"`, []byte("3333"))
	if _, ok := etagCache.get("u2", "http://k2"); ok {
		t.Fatalf("expected LRU entry u2 evicted")
	}
	if _, ok := etagCache.get("u1", "http://k1"); !ok {
		t.Fatalf("expected MRU entry u1 retained")
	}
	// Max bytes eviction: adding 8 bytes evicts 4-byte entries so total <= 10.
	etagCache.set("u4", "http://k4", `"4"`, []byte("44444444"))
	if etagCache.totalBytes > 10 {
		t.Fatalf("expected totalBytes <= 10, got %d", etagCache.totalBytes)
	}

	// TTL expiry blocks stale fallback on network error.
	etagCache.set("acct-t", "http://127.0.0.1:1/unreachable", `"t"`, []byte("ok"))
	now = now.Add(11 * time.Minute)
	if _, err := doCachedGET(context.Background(), srv.Client(), "acct-t", "http://127.0.0.1:1/unreachable", nil); err == nil {
		t.Fatalf("expected error after TTL expiry on network failure")
	}
}

func TestBoundedETagCacheSameAccountNetworkFallbackBeforeExpiry(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	prevCache := etagCache
	etagCache = newBoundedETagCache(64, 32<<20, 10*time.Minute)
	etagCache.now = func() time.Time { return now }
	defer func() { etagCache = prevCache }()

	target := "http://127.0.0.1:1/unreachable"
	etagCache.set("acct-1", target, `"e1"`, []byte("cached"))
	// Advance 5 minutes (still valid).
	now = now.Add(5 * time.Minute)
	got, err := doCachedGET(context.Background(), &http.Client{Timeout: 500 * time.Millisecond}, "acct-1", target, nil)
	if err != nil || string(got) != "cached" {
		t.Fatalf("expected unexpired same-account fallback, got %q err=%v", string(got), err)
	}
	// Different account must NOT receive cached body.
	if _, err := doCachedGET(context.Background(), &http.Client{Timeout: 500 * time.Millisecond}, "acct-2", target, nil); err == nil {
		t.Fatalf("expected error for different account")
	}
}

func TestValidateBaseURLRedirectsAndRepoValidation(t *testing.T) {
	if _, err := ValidateBaseURL("http://git.example.com"); err == nil {
		t.Fatal("expected non-loopback http baseURL rejected")
	}
	if _, err := ValidateBaseURL("https://user:pass@git.example.com"); err == nil {
		t.Fatal("expected baseURL with credentials rejected")
	}
	if got, err := ValidateBaseURL("https://git.example.com/"); err != nil || got != "https://git.example.com" {
		t.Fatalf("expected https baseURL accepted, got %q err=%v", got, err)
	}
	if _, err := ValidateBaseURL("http://127.0.0.1:8080"); err != nil {
		t.Fatalf("expected loopback http accepted, got %v", err)
	}

	// Reject invalid GitHub repo path traversal.
	if _, err := GetPullRequestDiff(context.Background(), store.GitAccount{ID: "gh", Provider: "github", BaseURL: "http://127.0.0.1:9"}, "tok", "../admin", 1); err == nil {
		t.Fatal("expected invalid GitHub repo rejected")
	}
	if _, err := GetPullRequestDiff(context.Background(), store.GitAccount{ID: "gh", Provider: "github", BaseURL: "http://127.0.0.1:9"}, "tok", "org/repo/extra", 1); err == nil {
		t.Fatal("expected multi-slash GitHub repo rejected")
	}

	// Cross-origin redirect must be rejected without forwarding token.
	leaked := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("PRIVATE-TOKEN") != "" {
			leaked = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	if _, err := ListPullRequests(context.Background(), store.GitAccount{ID: "ghr", Provider: "github", BaseURL: origin.URL}, "secret-tok", "authored"); err == nil {
		t.Fatal("expected cross-origin redirect rejected")
	}
	if leaked {
		t.Fatal("token leaked on cross-origin redirect")
	}
}

func TestGitLabScopesDedupAndAPIBaseNormalization(t *testing.T) {
	var sawUserCalls atomic.Int32
	var sawPaths []string

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "gl-pat-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		sawPaths = append(sawPaths, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/api/v4/user":
			sawUserCalls.Add(1)
			_, _ = w.Write([]byte(`{"id":42,"username":"dev-alice"}`))
		case "/api/v4/merge_requests":
			q := r.URL.Query()
			switch {
			case q.Get("scope") == "all" && q.Get("reviewer_id") == "42":
				_, _ = w.Write([]byte(`[
					{"iid":10,"project_id":1,"title":"Shared MR","state":"opened","source_branch":"f/shared","target_branch":"main","author":{"username":"bob"},"references":{"full":"team/app!10"}},
					{"iid":11,"project_id":1,"title":"Review only","state":"opened","source_branch":"f/rev","target_branch":"main","author":{"username":"carol"},"references":{"full":"team/app!11"}}
				]`))
			case q.Get("scope") == "assigned_to_me":
				_, _ = w.Write([]byte(`[
					{"iid":10,"project_id":1,"title":"Shared MR","state":"opened","source_branch":"f/shared","target_branch":"main","author":{"username":"bob"},"references":{"full":"team/app!10"}},
					{"iid":12,"project_id":2,"title":"Assigned only","state":"opened","source_branch":"f/asgn","target_branch":"main","author":{"username":"dave"},"references":{"full":"team/svc!12"}}
				]`))
			case q.Get("scope") == "created_by_me":
				_, _ = w.Write([]byte(`[
					{"iid":5,"project_id":1,"title":"Authored MR","state":"opened","source_branch":"f/mine","target_branch":"main","author":{"username":"dev-alice"},"references":{"full":"team/app!5"}}
				]`))
			case q.Get("scope") == "all" && q.Get("reviewer_id") == "":
				_, _ = w.Write([]byte(`[
					{"iid":1,"project_id":1,"title":"Open A","state":"opened","author":{"username":"x"},"references":{"full":"team/app!1"}},
					{"iid":2,"project_id":2,"title":"Open B","state":"opened","author":{"username":"y"},"references":{"full":"team/svc!2"}}
				]`))
			default:
				t.Errorf("unexpected merge_requests query: %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	// Test trailing /api/v4 (case-insensitive & duplicated) normalization.
	for _, suffix := range []string{"", "/api/v4", "/api/v4/", "/API/V4", "/api/v4/api/v4/"} {
		acct := store.GitAccount{ID: "gl-norm-" + suffix, Provider: "gitlab", BaseURL: glSrv.URL + suffix}
		mrs, err := ListPullRequestsPage(context.Background(), acct, "gl-pat-tok", "all", 1)
		if err != nil {
			t.Fatalf("suffix=%q scope=all failed: %v", suffix, err)
		}
		if len(mrs) != 2 || mrs[0].Scope != "all" {
			t.Fatalf("suffix=%q expected 2 open MRs for scope=all, got %#v", suffix, mrs)
		}
		EvictAccount(acct.ID)
	}

	acct := store.GitAccount{ID: "gl-scopes", Provider: "gitlab", BaseURL: glSrv.URL + "/api/v4"}
	defer EvictAccount(acct.ID)

	// Empty scope must map to "all" (not created_by_me).
	allDefault, err := ListPullRequestsPage(context.Background(), acct, "gl-pat-tok", "", 1)
	if err != nil || len(allDefault) != 2 || allDefault[0].Scope != "all" {
		t.Fatalf("expected empty scope to return 2 all MRs, got %#v err=%v", allDefault, err)
	}

	// Authored scope queries created_by_me.
	authored, err := ListPullRequestsPage(context.Background(), acct, "gl-pat-tok", "authored", 1)
	if err != nil || len(authored) != 1 || authored[0].Number != 5 || authored[0].Scope != "authored" {
		t.Fatalf("unexpected authored MRs: %#v err=%v", authored, err)
	}

	// Review scope queries reviewer_id=<id> AND assigned_to_me, deduplicated by project_id!iid.
	review, err := ListPullRequestsPage(context.Background(), acct, "gl-pat-tok", "review", 1)
	if err != nil || len(review) != 3 {
		t.Fatalf("expected 3 deduplicated review MRs (10,11,12), got %#v err=%v", review, err)
	}
	if review[0].Number != 10 || review[1].Number != 11 || review[2].Number != 12 {
		t.Fatalf("unexpected review MR numbers: %#v", review)
	}

	// Second review call must reuse cached /api/v4/user response.
	if _, err := ListPullRequestsPage(context.Background(), acct, "gl-pat-tok", "review", 2); err != nil {
		t.Fatalf("second review call failed: %v", err)
	}
	if got := sawUserCalls.Load(); got != 1 {
		t.Fatalf("expected /api/v4/user cached (1 call), got %d (paths=%v)", got, sawPaths)
	}

	// TestAccount verifies live user + openCount without polluting cache.
	res := TestAccount(context.Background(), acct, "gl-pat-tok")
	if !res.OK || res.Username != "dev-alice" || res.OpenCount != 2 || res.Error != "" {
		t.Fatalf("unexpected TestAccount result: %+v", res)
	}
}

func TestGitLabBearerFallbackOn401AndDiffsFallbackToChanges(t *testing.T) {
	var userAuthHeaders []string
	var mrAuthHeader string
	var diffsHits atomic.Int32
	var changesHits atomic.Int32

	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.RawPath
		if rawPath == "" {
			rawPath = r.URL.Path
		}
		if r.Header.Get("Authorization") != "Bearer gl-oauth-tok" {
			// Simulate OAuth token rejected when sent via PRIVATE-TOKEN.
			if r.URL.Path == "/api/v4/user" {
				userAuthHeaders = append(userAuthHeaders, r.Header.Get("PRIVATE-TOKEN"))
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401 Unauthorized"}`))
			return
		}
		switch rawPath {
		case "/api/v4/user":
			userAuthHeaders = append(userAuthHeaders, r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"id":99,"username":"oauth-user"}`))
		case "/api/v4/merge_requests":
			mrAuthHeader = r.Header.Get("Authorization")
			_, _ = w.Write([]byte(`[{"iid":21,"project_id":7,"title":"OAuth MR","state":"opened","author":{"username":"oauth-user"},"references":{"full":"grp/proj!21"}}]`))
		case "/api/v4/projects/grp%2Fnew/merge_requests/3/diffs":
			diffsHits.Add(1)
			_, _ = w.Write([]byte(`[{"new_path":"a.go","old_path":"a.go","diff":"@@ -1 +1 @@\n-x\n+y"},{"new_path":"","old_path":"deleted.go","diff":"@@ -1 +0,0 @@\n-bye"}]`))
		case "/api/v4/projects/grp%2Fold/merge_requests/4/diffs":
			diffsHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"404 Not Found"}`))
		case "/api/v4/projects/grp%2Fold/merge_requests/4/changes":
			changesHits.Add(1)
			_, _ = w.Write([]byte(`{"changes":[{"new_path":"legacy.go","old_path":"legacy.go","diff":"@@ -1 +1 @@\n-1\n+2"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	acct := store.GitAccount{ID: "gl-oauth", Provider: "gitlab", BaseURL: glSrv.URL}
	defer EvictAccount(acct.ID)

	mrs, err := ListPullRequestsPage(context.Background(), acct, "gl-oauth-tok", "review", 1)
	if err != nil || len(mrs) != 1 || mrs[0].Number != 21 {
		t.Fatalf("expected OAuth MR via Bearer fallback, got %#v err=%v", mrs, err)
	}
	if len(userAuthHeaders) < 2 || userAuthHeaders[0] != "gl-oauth-tok" || userAuthHeaders[1] != "Bearer gl-oauth-tok" {
		t.Fatalf("expected PRIVATE-TOKEN then Bearer on /user, got %v", userAuthHeaders)
	}
	if mrAuthHeader != "Bearer gl-oauth-tok" {
		t.Fatalf("expected cached Bearer header reused for /merge_requests, got %q", mrAuthHeader)
	}

	// GitLab 15.7+ /diffs succeeds without hitting /changes.
	dNew, err := GetPullRequestDiff(context.Background(), acct, "gl-oauth-tok", "grp/new", 3)
	if err != nil || len(dNew) != 2 || dNew[0].Path != "a.go" || dNew[1].Path != "deleted.go" {
		t.Fatalf("unexpected /diffs result: %#v err=%v", dNew, err)
	}
	if changesHits.Load() != 0 {
		t.Fatalf("did not expect /changes hit when /diffs returned 200")
	}

	// Older GitLab returns 404 on /diffs -> falls back to /changes.
	dOld, err := GetPullRequestDiff(context.Background(), acct, "gl-oauth-tok", "grp/old", 4)
	if err != nil || len(dOld) != 1 || dOld[0].Path != "legacy.go" {
		t.Fatalf("unexpected /changes fallback result: %#v err=%v", dOld, err)
	}
	if diffsHits.Load() != 2 || changesHits.Load() != 1 {
		t.Fatalf("expected 2 /diffs hits and 1 /changes hit, got diffs=%d changes=%d", diffsHits.Load(), changesHits.Load())
	}

	// TestAccount should succeed with Bearer fallback too.
	res := TestAccount(context.Background(), acct, "gl-oauth-tok")
	if !res.OK || res.Username != "oauth-user" || res.OpenCount != 1 {
		t.Fatalf("unexpected OAuth TestAccount result: %+v", res)
	}
}

func TestGitLabSelfHostedPrivateIPsAndGitHubAPIBaseNormalization(t *testing.T) {
	// Self-hosted HTTPS GitLab allows RFC1918/RFC4193 private LAN/VPN IPs.
	for _, u := range []string{
		"https://10.0.0.5",
		"https://172.16.10.20:8443/api/v4",
		"https://192.168.1.50",
		"https://[fd00::1]",
	} {
		if _, err := ValidateBaseURLForProvider("gitlab", u); err != nil {
			t.Fatalf("expected HTTPS private GitLab URL %q allowed, got %v", u, err)
		}
	}
	// Still block HTTP private IPs, metadata, link-local, 0.0.0.0/8, and CGNAT.
	for _, u := range []string{
		"http://10.0.0.5",
		"http://192.168.1.50",
		"https://169.254.169.254",
		"https://[fe80::1]",
		"https://0.0.0.0",
		"https://0.1.2.3",
		"https://100.64.0.1",
	} {
		if _, err := ValidateBaseURLForProvider("gitlab", u); err == nil {
			t.Fatalf("expected disallowed GitLab URL %q rejected", u)
		}
	}
	// Strict ValidateBaseURL remains unchanged for non-GitLab providers.
	if _, err := ValidateBaseURL("https://10.0.0.5"); err == nil {
		t.Fatal("expected strict ValidateBaseURL to keep rejecting RFC1918 IP")
	}
	if isDisallowedPrivateAllowedIP(net.ParseIP("169.254.169.254"), true) != true {
		t.Fatal("expected metadata IP blocked even with private allowed")
	}
	if isDisallowedPrivateAllowedIP(net.ParseIP("10.1.2.3"), false) != false {
		t.Fatal("expected RFC1918 IP allowed with private allowed")
	}

	// GitHub apiBase /api/v3 normalization.
	gh := &githubProvider{}
	cases := []struct {
		in   string
		want string
	}{
		{"https://api.github.com/api/v3", "https://api.github.com"},
		{"https://github.company.com/api/v3/api/v3/", "https://github.company.com/api/v3"},
		{"https://github.company.com/API/V3", "https://github.company.com/api/v3"},
		{"https://github.com", "https://api.github.com"},
	}
	for _, tc := range cases {
		got, err := gh.apiBase(store.GitAccount{Provider: "github", BaseURL: tc.in})
		if err != nil || got != tc.want {
			t.Fatalf("github apiBase(%q) = %q err=%v, want %q", tc.in, got, err, tc.want)
		}
	}

	// GitHub scope=all queries involves:@me.
	var lastQ string
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQ = r.URL.Query().Get("q")
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer ghSrv.Close()
	if _, err := ListPullRequestsPage(context.Background(), store.GitAccount{ID: "gh-all", Provider: "github", BaseURL: ghSrv.URL}, "tok", "all", 1); err != nil {
		t.Fatalf("github scope=all failed: %v", err)
	}
	if !strings.Contains(lastQ, "involves:@me") {
		t.Fatalf("expected github scope=all query to contain involves:@me, got %q", lastQ)
	}
}
