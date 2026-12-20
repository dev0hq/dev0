package githost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestReviewWriterGitHubOperationsAndETagEviction(t *testing.T) {
	var lastMethod, lastPath string
	var lastPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.Path
		if r.Header.Get("Authorization") != "Bearer gh-secret-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Body != nil {
			body, _ := io.ReadAll(r.Body)
			lastPayload = nil
			if len(body) > 0 {
				_ = json.Unmarshal(body, &lastPayload)
			}
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/app/pulls/12/reviews":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":1}`))
		case r.Method == http.MethodPost && r.URL.Path == "/repos/org/app/issues/12/comments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":2}`))
		case r.Method == http.MethodPut && r.URL.Path == "/repos/org/app/pulls/12/merge":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"merged":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "gh-evict-test", Provider: "github", BaseURL: srv.URL}
	otherAcct := store.GitAccount{ID: "gh-other-keep", Provider: "github", BaseURL: srv.URL}
	ctx := context.Background()

	seedCache := func() {
		etagCache.set(acct.ID, srv.URL+"/search/issues", `"etag-a"`, []byte(`{}`))
		etagCache.set(otherAcct.ID, srv.URL+"/search/issues", `"etag-b"`, []byte(`{}`))
	}
	assertEvicted := func(label string) {
		t.Helper()
		if _, ok := etagCache.get(acct.ID, srv.URL+"/search/issues"); ok {
			t.Fatalf("%s: expected ETag cache evicted for %s", label, acct.ID)
		}
		if _, ok := etagCache.get(otherAcct.ID, srv.URL+"/search/issues"); !ok {
			t.Fatalf("%s: expected unrelated account cache preserved", label)
		}
	}

	// Capabilities
	caps := GetReviewCapabilities(acct)
	if !caps.CanApprove || !caps.CanRequestChanges || !caps.CanComment || !caps.CanMerge || !caps.CanViewCILogs {
		t.Fatalf("unexpected GitHub capabilities: %+v", caps)
	}

	// Approve
	seedCache()
	if err := ApprovePR(ctx, acct, "gh-secret-tok", "org/app", 12, "LGTM"); err != nil {
		t.Fatalf("ApprovePR failed: %v", err)
	}
	if lastMethod != http.MethodPost || lastPath != "/repos/org/app/pulls/12/reviews" || lastPayload["event"] != "APPROVE" || lastPayload["body"] != "LGTM" {
		t.Fatalf("unexpected approve request: %s %s %#v", lastMethod, lastPath, lastPayload)
	}
	assertEvicted("ApprovePR")

	// RequestChanges requires non-empty body
	if err := RequestChangesPR(ctx, acct, "gh-secret-tok", "org/app", 12, "   "); err == nil {
		t.Fatal("expected empty body rejected for RequestChangesPR")
	}

	// RequestChanges valid
	seedCache()
	if err := RequestChangesPR(ctx, acct, "gh-secret-tok", "org/app", 12, "Please add tests"); err != nil {
		t.Fatalf("RequestChangesPR failed: %v", err)
	}
	if lastMethod != http.MethodPost || lastPath != "/repos/org/app/pulls/12/reviews" || lastPayload["event"] != "REQUEST_CHANGES" || lastPayload["body"] != "Please add tests" {
		t.Fatalf("unexpected request_changes request: %s %s %#v", lastMethod, lastPath, lastPayload)
	}
	assertEvicted("RequestChangesPR")

	// PostComment
	seedCache()
	if err := PostPRComment(ctx, acct, "gh-secret-tok", "org/app", 12, "Nice refactor"); err != nil {
		t.Fatalf("PostPRComment failed: %v", err)
	}
	if lastMethod != http.MethodPost || lastPath != "/repos/org/app/issues/12/comments" || lastPayload["body"] != "Nice refactor" {
		t.Fatalf("unexpected comment request: %s %s %#v", lastMethod, lastPath, lastPayload)
	}
	assertEvicted("PostPRComment")

	// MergePR validates method strictly
	if err := MergePR(ctx, acct, "gh-secret-tok", "org/app", 12, "fast-forward"); err == nil {
		t.Fatal("expected invalid merge method rejected")
	}
	for _, method := range []string{"", "merge", "squash", "rebase"} {
		seedCache()
		if err := MergePR(ctx, acct, "gh-secret-tok", "org/app", 12, method); err != nil {
			t.Fatalf("MergePR(%q) failed: %v", method, err)
		}
		if lastMethod != http.MethodPut || lastPath != "/repos/org/app/pulls/12/merge" {
			t.Fatalf("unexpected merge request: %s %s", lastMethod, lastPath)
		}
		if method != "" && lastPayload["merge_method"] != method {
			t.Fatalf("expected merge_method=%q, got %#v", method, lastPayload)
		}
		assertEvicted("MergePR(" + method + ")")
	}

	// Reject invalid repo / number
	if err := ApprovePR(ctx, acct, "gh-secret-tok", "../evil", 12, ""); err == nil {
		t.Fatal("expected repo traversal rejected")
	}
	if err := ApprovePR(ctx, acct, "gh-secret-tok", "org/app", 0, ""); err == nil {
		t.Fatal("expected PR number 0 rejected")
	}

	EvictAccount(otherAcct.ID)
}

func TestReviewWriterGitLabOperationsAndETagEviction(t *testing.T) {
	var lastMethod, lastRawPath string
	var lastPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastRawPath = r.URL.RawPath
		if lastRawPath == "" {
			lastRawPath = r.URL.Path
		}
		if r.Header.Get("PRIVATE-TOKEN") != "gl-secret-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		lastPayload = nil
		if len(body) > 0 {
			_ = json.Unmarshal(body, &lastPayload)
		}
		switch {
		case r.Method == http.MethodPost && lastRawPath == "/api/v4/projects/team%2Fapp/merge_requests/7/approve":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"approved":true}`))
		case r.Method == http.MethodPost && lastRawPath == "/api/v4/projects/team%2Fapp/merge_requests/7/notes":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":99}`))
		case r.Method == http.MethodPut && lastRawPath == "/api/v4/projects/team%2Fapp/merge_requests/7/merge":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"state":"merged"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	acct := store.GitAccount{ID: "gl-evict-test", Provider: "gitlab", BaseURL: srv.URL}
	ctx := context.Background()

	caps := GetReviewCapabilities(acct)
	if !caps.CanApprove || !caps.CanRequestChanges || !caps.CanComment || !caps.CanMerge || !caps.CanViewCILogs {
		t.Fatalf("unexpected GitLab capabilities: %+v", caps)
	}
	if !strings.Contains(caps.Notes, "GitLab CE") {
		t.Fatalf("expected GitLab CE note in capabilities, got %q", caps.Notes)
	}

	// Approve
	etagCache.set(acct.ID, srv.URL+"/api/v4/merge_requests", `"gl-e1"`, []byte(`[]`))
	if err := ApprovePR(ctx, acct, "gl-secret-tok", "team/app", 7, ""); err != nil {
		t.Fatalf("GitLab ApprovePR failed: %v", err)
	}
	if lastMethod != http.MethodPost || lastRawPath != "/api/v4/projects/team%2Fapp/merge_requests/7/approve" {
		t.Fatalf("unexpected GitLab approve request: %s %s", lastMethod, lastRawPath)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/api/v4/merge_requests"); ok {
		t.Fatal("expected GitLab ETag cache evicted after ApprovePR")
	}

	// RequestChanges posts prefixed note
	etagCache.set(acct.ID, srv.URL+"/api/v4/merge_requests", `"gl-e2"`, []byte(`[]`))
	if err := RequestChangesPR(ctx, acct, "gl-secret-tok", "team/app", 7, "Fix lint issue"); err != nil {
		t.Fatalf("GitLab RequestChangesPR failed: %v", err)
	}
	noteBody, _ := lastPayload["body"].(string)
	if lastMethod != http.MethodPost || lastRawPath != "/api/v4/projects/team%2Fapp/merge_requests/7/notes" || !strings.Contains(noteBody, "Changes requested") || !strings.Contains(noteBody, "Fix lint issue") {
		t.Fatalf("unexpected GitLab request_changes payload: %s %s %#v", lastMethod, lastRawPath, lastPayload)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/api/v4/merge_requests"); ok {
		t.Fatal("expected GitLab ETag cache evicted after RequestChangesPR")
	}

	// PostComment
	etagCache.set(acct.ID, srv.URL+"/api/v4/merge_requests", `"gl-e3"`, []byte(`[]`))
	if err := PostPRComment(ctx, acct, "gl-secret-tok", "team/app", 7, "Looks clean"); err != nil {
		t.Fatalf("GitLab PostPRComment failed: %v", err)
	}
	if lastPayload["body"] != "Looks clean" {
		t.Fatalf("unexpected GitLab comment payload: %#v", lastPayload)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/api/v4/merge_requests"); ok {
		t.Fatal("expected GitLab ETag cache evicted after PostPRComment")
	}

	// MergePR squash
	etagCache.set(acct.ID, srv.URL+"/api/v4/merge_requests", `"gl-e4"`, []byte(`[]`))
	if err := MergePR(ctx, acct, "gl-secret-tok", "team/app", 7, "squash"); err != nil {
		t.Fatalf("GitLab MergePR failed: %v", err)
	}
	if lastMethod != http.MethodPut || lastRawPath != "/api/v4/projects/team%2Fapp/merge_requests/7/merge" || lastPayload["squash"] != true {
		t.Fatalf("unexpected GitLab merge request: %s %s %#v", lastMethod, lastRawPath, lastPayload)
	}
	if _, ok := etagCache.get(acct.ID, srv.URL+"/api/v4/merge_requests"); ok {
		t.Fatal("expected GitLab ETag cache evicted after MergePR")
	}
}

func TestReviewWriterScopeErrorAndNoTokenLeak(t *testing.T) {
	ghSecret := "ghp_superSecretDoNotLeak1234567890"
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"Resource not accessible by personal access token ` + ghSecret + `"}`))
	}))
	defer ghSrv.Close()

	acct := store.GitAccount{ID: "gh-403", Provider: "github", BaseURL: ghSrv.URL}
	err := ApprovePR(context.Background(), acct, ghSecret, "org/app", 5, "")
	if err == nil {
		t.Fatal("expected 403 ScopeError for GitHub")
	}
	var se *ScopeError
	if !errors.As(err, &se) {
		t.Fatalf("expected *ScopeError, got %T: %v", err, err)
	}
	if se.StatusCode != http.StatusForbidden || !strings.Contains(se.RequiredScope, "Pull requests") {
		t.Fatalf("unexpected GitHub ScopeError: %+v", se)
	}
	if strings.Contains(err.Error(), ghSecret) {
		t.Fatalf("raw PAT leaked in error: %s", err.Error())
	}

	glSecret := "glpat-customTokenShouldNeverLeak"
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"insufficient_scope ` + glSecret + `"}`))
	}))
	defer glSrv.Close()

	glAcct := store.GitAccount{ID: "gl-403", Provider: "gitlab", BaseURL: glSrv.URL}
	err = MergePR(context.Background(), glAcct, glSecret, "team/app", 3, "merge")
	if err == nil {
		t.Fatal("expected 403 ScopeError for GitLab")
	}
	if !errors.As(err, &se) {
		t.Fatalf("expected *ScopeError, got %T: %v", err, err)
	}
	if se.StatusCode != http.StatusForbidden || se.RequiredScope != "api" {
		t.Fatalf("unexpected GitLab ScopeError: %+v", se)
	}
	if strings.Contains(err.Error(), glSecret) {
		t.Fatalf("raw GitLab PAT leaked in error: %s", err.Error())
	}
}

func TestReviewWriterCILogsAndRedirectStripsAuth(t *testing.T) {
	// Separate blob server simulating signed log storage; must not receive Authorization header.
	var blobSawAuth bool
	blobSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("PRIVATE-TOKEN") != "" {
			blobSawAuth = true
		}
		_, _ = w.Write([]byte("Step 1: go test ./...\nFAIL: TestBoom\n"))
	}))
	defer blobSrv.Close()

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/org/app/pulls/9":
			_, _ = w.Write([]byte(`{"head":{"sha":"abc123"}}`))
		case "/repos/org/app/commits/abc123/check-runs":
			_, _ = w.Write([]byte(`{"check_runs":[{"name":"lint","status":"completed","conclusion":"success","output":{"title":"OK"}}]}`))
		case "/repos/org/app/actions/runs":
			_, _ = w.Write([]byte(`{"workflow_runs":[{"id":101,"name":"CI","status":"completed","conclusion":"failure"}]}`))
		case "/repos/org/app/actions/runs/101/jobs":
			_, _ = w.Write([]byte(`{"jobs":[{"id":202,"name":"test","status":"completed","conclusion":"failure"}]}`))
		case "/repos/org/app/actions/jobs/202/logs":
			http.Redirect(w, r, blobSrv.URL+"/log.txt", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	logs, err := GetPRChecksLogs(context.Background(), store.GitAccount{ID: "gh-ci", Provider: "github", BaseURL: ghSrv.URL}, "gh-tok", "org/app", 9)
	if err != nil {
		t.Fatalf("GitHub GetPRChecksLogs failed: %v", err)
	}
	if blobSawAuth {
		t.Fatal("Authorization header leaked to redirected CI log server")
	}
	if !strings.Contains(logs, "lint: success") || !strings.Contains(logs, "FAIL: TestBoom") {
		t.Fatalf("unexpected GitHub CI logs: %s", logs)
	}

	// GitLab CI logs bounded to <= 1 MiB.
	oversized := strings.Repeat("A", maxCILogBytes+2048)
	glSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.RawPath
		if rawPath == "" {
			rawPath = r.URL.Path
		}
		switch rawPath {
		case "/api/v4/projects/team%2Fapp/merge_requests/4/pipelines":
			_, _ = w.Write([]byte(`[{"id":50,"status":"failed"}]`))
		case "/api/v4/projects/team%2Fapp/pipelines/50/jobs":
			_, _ = w.Write([]byte(`[{"id":77,"name":"unit","status":"failed"}]`))
		case "/api/v4/projects/team%2Fapp/jobs/77/trace":
			_, _ = w.Write([]byte(oversized))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer glSrv.Close()

	glLogs, err := GetPRChecksLogs(context.Background(), store.GitAccount{ID: "gl-ci", Provider: "gitlab", BaseURL: glSrv.URL}, "gl-tok", "team/app", 4)
	if err != nil {
		t.Fatalf("GitLab GetPRChecksLogs failed: %v", err)
	}
	if len(glLogs) > maxCILogBytes {
		t.Fatalf("expected GitLab CI logs <= %d bytes, got %d", maxCILogBytes, len(glLogs))
	}
	if !strings.Contains(glLogs, "truncated at 1 MiB") {
		t.Fatalf("expected truncation notice in oversized GitLab CI logs")
	}
}
