package githost

import (
	"context"
	"net/http"
	"net/http/httptest"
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
