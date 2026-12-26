package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

type testMemSecrets struct {
	m map[string]string
}

func newTestMemSecrets() *testMemSecrets {
	return &testMemSecrets{m: make(map[string]string)}
}
func (s *testMemSecrets) Set(k, v string) error { s.m[k] = v; return nil }
func (s *testMemSecrets) Get(k string) (string, error) {
	v, ok := s.m[k]
	if !ok {
		return "", fmt.Errorf("missing %s", k)
	}
	return v, nil
}
func (s *testMemSecrets) Delete(k string) error { delete(s.m, k); return nil }

func TestHTTPCookiesSecretIsolationAndFailClosed(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "cookies.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	sec := newTestMemSecrets()

	// Sensitive cookie MUST fail closed when SecretStore is nil.
	if _, err := db.UpsertHTTPCookie(nil, HTTPCookieRecord{
		Scope:       "env:dev",
		Domain:      "app.test",
		Path:        "/",
		Name:        "session_id",
		Value:       "super-secret-sess",
		IsSensitive: true,
		HttpOnly:    true,
	}); err == nil {
		t.Fatal("expected sensitive cookie upsert to fail closed when SecretStore is nil")
	}

	// Store sensitive cookie with keyring.
	saved, err := db.UpsertHTTPCookie(sec, HTTPCookieRecord{
		Scope:       "env:dev",
		Domain:      "app.test",
		Path:        "/",
		Name:        "session_id",
		Value:       "super-secret-sess",
		IsSensitive: true,
		HttpOnly:    true,
	})
	if err != nil {
		t.Fatalf("UpsertHTTPCookie sensitive: %v", err)
	}
	if saved.SecretRef == "" || saved.Value != "" {
		t.Fatalf("expected opaque SecretRef and empty Value, got %+v", saved)
	}

	// Verify SQLite table contains zero plaintext secret value.
	var rawVal, rawRef string
	if err := db.SQL().QueryRow(`SELECT value, secret_ref FROM http_cookies WHERE id = ?`, saved.ID).Scan(&rawVal, &rawRef); err != nil {
		t.Fatalf("query raw sqlite row: %v", err)
	}
	if rawVal != "" || rawRef != saved.SecretRef {
		t.Fatalf("SQLite leaked value=%q ref=%q", rawVal, rawRef)
	}

	// Non-sensitive cookie stored normally.
	if _, err := db.UpsertHTTPCookie(sec, HTTPCookieRecord{
		Scope:  "env:dev",
		Domain: "app.test",
		Path:   "/",
		Name:   "theme",
		Value:  "graphite",
	}); err != nil {
		t.Fatalf("UpsertHTTPCookie plain: %v", err)
	}

	// List masks sensitive value; Resolve hydrates it for runtime use.
	listed, err := db.ListHTTPCookies("env:dev")
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListHTTPCookies: %+v err=%v", listed, err)
	}
	for _, c := range listed {
		if c.Name == "session_id" && c.Value != "" {
			t.Fatalf("ListHTTPCookies leaked sensitive value: %+v", c)
		}
	}
	resolved, err := db.ResolveHTTPCookies(sec, "env:dev")
	if err != nil {
		t.Fatalf("ResolveHTTPCookies: %v", err)
	}
	foundSens := false
	for _, c := range resolved {
		if c.Name == "session_id" && c.Value == "super-secret-sess" {
			foundSens = true
		}
	}
	if !foundSens {
		t.Fatalf("expected ResolveHTTPCookies to hydrate session_id, got %+v", resolved)
	}

	// Delete removes keyring secret too.
	if err := db.DeleteHTTPCookie(sec, saved.ID); err != nil {
		t.Fatalf("DeleteHTTPCookie: %v", err)
	}
	if _, exists := sec.m[saved.SecretRef]; exists {
		t.Fatal("expected keyring entry deleted with cookie")
	}
}

func TestHTTPRunsAndPinnedTracesRedactionAndRetention(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "runs_traces.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	// HTTPRunRecord redacts secrets.
	run, err := db.SaveHTTPRun(HTTPRunRecord{
		CollectionID:   "col-1",
		CollectionName: "Auth API",
		TotalSteps:     2,
		ExecutedSteps:  2,
		PassedSteps:    1,
		FailedSteps:    1,
		StepsJSON:      `[{"error":"Authorization: Bearer ghp_1234567890abcdef1234567890abcdef1234"}]`,
	})
	if err != nil {
		t.Fatalf("SaveHTTPRun: %v", err)
	}
	if strings.Contains(run.StepsJSON, "ghp_1234567890abcdef1234567890abcdef1234") {
		t.Fatalf("secret leaked in HTTPRunRecord: %s", run.StepsJSON)
	}
	runs, err := db.ListHTTPRuns("col-1", 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListHTTPRuns: %+v err=%v", runs, err)
	}
	if err := db.ClearHTTPRuns("col-1"); err != nil {
		t.Fatalf("ClearHTTPRuns: %v", err)
	}

	// PinnedTraceRecord redacts secrets and enforces 256 KiB cap.
	pin, err := db.SavePinnedTrace(PinnedTraceRecord{
		ID:         "tr-1",
		Method:     "post",
		URL:        "https://app.test/login?token=abcsecret",
		Host:       "app.test",
		StatusCode: 200,
		DurationMs: 12,
		DetailJSON: `{"summary":{"id":"tr-1"},"note":"password=supersecretvalue"}`,
	})
	if err != nil {
		t.Fatalf("SavePinnedTrace: %v", err)
	}
	if strings.Contains(pin.URL, "abcsecret") || strings.Contains(pin.DetailJSON, "supersecretvalue") {
		t.Fatalf("secret leaked in PinnedTraceRecord: url=%s detail=%s", pin.URL, pin.DetailJSON)
	}
	if _, err := db.SavePinnedTrace(PinnedTraceRecord{
		ID:         "tr-too-big",
		Method:     "GET",
		URL:        "http://app.test/big",
		DetailJSON: strings.Repeat("x", maxPinnedTraceDetailBytes+1),
	}); err == nil {
		t.Fatal("expected oversized pinned trace to be rejected")
	}
	pins, err := db.ListPinnedTraces(10)
	if err != nil || len(pins) != 1 {
		t.Fatalf("ListPinnedTraces: %+v err=%v", pins, err)
	}
	if err := db.DeletePinnedTrace("tr-1"); err != nil {
		t.Fatalf("DeletePinnedTrace: %v", err)
	}
}
