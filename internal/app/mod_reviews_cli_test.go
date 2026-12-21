package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/store"
)

type reviewsTestSecretStore struct {
	data map[string]string
}

func (m *reviewsTestSecretStore) Set(ref, value string) error {
	if m.data == nil {
		m.data = make(map[string]string)
	}
	m.data[ref] = value
	return nil
}

func (m *reviewsTestSecretStore) Get(ref string) (string, error) {
	return m.data[ref], nil
}

func (m *reviewsTestSecretStore) Delete(ref string) error {
	delete(m.data, ref)
	return nil
}

func newTestReviewsModule(t *testing.T) (*ReviewsModule, *store.DB, *reviewsTestSecretStore) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "dev0.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	secrets := &reviewsTestSecretStore{data: make(map[string]string)}
	mod := NewReviewsModule()
	if err := mod.Init(Deps{
		DB:      db,
		Secrets: secrets,
		Log:     func(_, _, _ string) {},
	}); err != nil {
		t.Fatalf("init reviews module: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })
	return mod, db, secrets
}

func TestReviewsProfileSectionSecretFreeAndPreservesLocalSecretRef(t *testing.T) {
	mod, db, secrets := newTestReviewsModule(t)
	saved, err := mod.api.SaveGitAccount(store.GitAccount{
		ID:       "git-gh-1",
		Provider: "github",
		Label:    "Work GitHub",
		BaseURL:  "https://api.github.com",
	}, "ghp_supersecret_token_value")
	if err != nil {
		t.Fatalf("SaveGitAccount failed: %v", err)
	}
	if saved.SecretRef == "" {
		t.Fatalf("expected non-empty SecretRef after saving PAT")
	}

	if mod.ProfileKey() != "gitAccounts" {
		t.Fatalf("unexpected ProfileKey: %q", mod.ProfileKey())
	}
	exported, err := mod.ExportProfile()
	if err != nil {
		t.Fatalf("ExportProfile failed: %v", err)
	}
	raw, err := json.Marshal(exported)
	if err != nil {
		t.Fatalf("marshal exported profile: %v", err)
	}
	if strings.Contains(string(raw), saved.SecretRef) || strings.Contains(string(raw), "ghp_supersecret") {
		t.Fatalf("exported profile leaked secret or SecretRef: %s", string(raw))
	}

	// Re-importing over the same ID must update label while preserving local SecretRef.
	modUpdated := strings.ReplaceAll(string(raw), "Work GitHub", "Work GitHub Updated")
	if err := mod.ImportProfile(json.RawMessage(modUpdated)); err != nil {
		t.Fatalf("ImportProfile failed: %v", err)
	}
	after, ok, err := db.GetGitAccount("git-gh-1")
	if err != nil || !ok {
		t.Fatalf("GetGitAccount after import: ok=%v err=%v", ok, err)
	}
	if after.Label != "Work GitHub Updated" {
		t.Fatalf("expected updated label, got %q", after.Label)
	}
	if after.SecretRef != saved.SecretRef {
		t.Fatalf("expected local SecretRef %q preserved, got %q", saved.SecretRef, after.SecretRef)
	}
	tok, err := secrets.Get(after.SecretRef)
	if err != nil || tok != "ghp_supersecret_token_value" {
		t.Fatalf("expected token still retrievable from keyring, got %q err=%v", tok, err)
	}
}

func TestReviewsCLICommandsAndETag304(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"login":"alice"}`))
		case strings.HasPrefix(r.URL.Path, "/search/issues"):
			hits.Add(1)
			if r.Header.Get("If-None-Match") == `"etag-review-v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"etag-review-v1"`)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[{"id":1,"number":42,"title":"Fix cache","html_url":"https://example/pr/42","repository_url":"https://api.github.com/repos/acme/api","user":{"login":"bob"},"updated_at":"2026-12-21T10:00:00Z","draft":false,"pull_request":{"url":"https://api.github.com/repos/acme/api/pulls/42"}}]}`))
		case r.URL.Path == "/repos/acme/api/pulls/42/files":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"filename":"main.go","status":"modified","additions":2,"deletions":1,"patch":"@@ -1 +1 @@\n-a\n+b"}]`))
		case r.URL.Path == "/repos/acme/api/pulls/42":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"head":{"sha":"abc123","ref":"feat/cache"},"base":{"ref":"main"}}`))
		case r.URL.Path == "/repos/acme/api/commits/abc123/check-runs":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"check_runs":[{"name":"ci","status":"completed","conclusion":"success","output":{"title":"OK","summary":"all green"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mod, _, _ := newTestReviewsModule(t)
	acct, err := mod.api.SaveGitAccount(store.GitAccount{
		ID:       "git-local-1",
		Provider: "github",
		Label:    "Mock GH",
		BaseURL:  srv.URL,
	}, "ghp_mock_token")
	if err != nil {
		t.Fatalf("SaveGitAccount failed: %v", err)
	}
	defer githost.EvictAccount(acct.ID)

	cmds := mod.CLICommands()
	if len(cmds) != 1 || cmds[0].Name != "reviews" {
		t.Fatalf("unexpected CLI commands: %+v", cmds)
	}
	run := cmds[0].Run

	// 1. reviews list review (first hit populates ETag, second hit gets 304 Not Modified).
	res1, err := run([]string{"list", "review"})
	if err != nil {
		t.Fatalf("cli reviews list failed: %v", err)
	}
	batch1, ok := res1.(PullRequestBatch)
	if !ok || len(batch1.Items) != 1 || batch1.Items[0].Number != 42 {
		t.Fatalf("unexpected list result: %+v", res1)
	}
	res2, err := run([]string{"list", "review"})
	if err != nil {
		t.Fatalf("cli reviews list (304 cached) failed: %v", err)
	}
	batch2, ok := res2.(PullRequestBatch)
	if !ok || len(batch2.Items) != 1 || batch2.Items[0].Number != 42 {
		t.Fatalf("unexpected 304 cached result: %+v", res2)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected conditional ETag request on second call, got %d hits", hits.Load())
	}

	// 2. reviews diff
	diffRes, err := run([]string{"diff", acct.ID, "acme/api", "42"})
	if err != nil {
		t.Fatalf("cli reviews diff failed: %v", err)
	}
	files, ok := diffRes.([]githost.DiffFile)
	if !ok || len(files) != 1 || files[0].Path != "main.go" {
		t.Fatalf("unexpected diff result: %+v", diffRes)
	}

	// 3. reviews checks
	chkRes, err := run([]string{"checks", acct.ID, "acme/api", "42"})
	if err != nil {
		t.Fatalf("cli reviews checks failed: %v", err)
	}
	chkMap, ok := chkRes.(map[string]any)
	if !ok || !strings.Contains(chkMap["logs"].(string), "all green") {
		t.Fatalf("unexpected checks result: %+v", chkRes)
	}

	// 4. invalid subcommand errors cleanly
	if _, err := run([]string{"nope"}); err == nil {
		t.Fatalf("expected error on unknown subcommand")
	}
}
