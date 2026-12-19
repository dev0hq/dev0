package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMigrateAndKVPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dev0.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := db.SetKV("last_view", "ssh"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	_ = db.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()

	got, ok, err := reopened.GetKV("last_view")
	if err != nil || !ok || got != "ssh" {
		t.Fatalf("expected ('ssh', true, nil), got (%q, %v, %v)", got, ok, err)
	}
}

func TestRedactScrubsTokensAndPasswords(t *testing.T) {
	raw := strings.Join([]string{
		"curl -H 'Authorization: ghp_1234567890abcdefghij1234' glpat-abcdef1234567890xy glrt-1234567890abcdef gloas-1234567890abcdef",
		`password=supersecret password="my secret pass" AKIAIOSFODNN7EXAMPLE`,
		`{"password":"json secret","token":"tok123"}`,
		`Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig`,
		`Authorization: Basic dXNlcjpwYXNz`,
		`PRIVATE-TOKEN: secret-gl-header`,
		`Cookie: session=abc123; theme=dark`,
		`postgres://alice:s3cr3tpass@db.internal:5432/app`,
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----",
	}, "\n")
	got := Redact(raw)
	for _, secret := range []string{
		"ghp_1234567890",
		"glpat-abcdef",
		"glrt-1234567890",
		"gloas-1234567890",
		"supersecret",
		"my secret pass",
		"AKIAIOSFODNN7EXAMPLE",
		"json secret",
		"tok123",
		"eyJhbGciOiJIUzI1NiJ9",
		"dXNlcjpwYXNz",
		"secret-gl-header",
		"session=abc123",
		"s3cr3tpass",
		"MIIEowIBAAKCAQEA",
	} {
		if strings.Contains(got, secret) {
			t.Fatalf("expected %q scrubbed, got %q", secret, got)
		}
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker, got %q", got)
	}
}

func TestOpenSpecialCharsAndGettersAndTLSModeMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dev0 #1 %20 test.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open special filename: %v", err)
	}
	defer db.Close()

	if err := db.SaveSSHHost(SSHHost{ID: "ssh1", Label: "Prod", Host: "10.0.0.1", Username: "deploy", AuthType: "key"}); err != nil {
		t.Fatalf("SaveSSHHost: %v", err)
	}
	sh, ok, err := db.GetSSHHost("ssh1")
	if err != nil || !ok || sh.Host != "10.0.0.1" {
		t.Fatalf("GetSSHHost: got=%+v ok=%v err=%v", sh, ok, err)
	}
	if _, ok, err := db.GetSSHHost("missing"); err != nil || ok {
		t.Fatalf("expected missing SSH host, got ok=%v err=%v", ok, err)
	}

	if err := db.SaveDBConnection(DBConnection{ID: "db1", Label: "PG", Engine: "postgres", Host: "db.example.com", TLSMode: "verify-full"}); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	dc, ok, err := db.GetDBConnection("db1")
	if err != nil || !ok || dc.TLSMode != "verify-full" {
		t.Fatalf("GetDBConnection: got=%+v ok=%v err=%v", dc, ok, err)
	}
	list, err := db.ListDBConnections()
	if err != nil || len(list) != 1 || list[0].TLSMode != "verify-full" {
		t.Fatalf("ListDBConnections: got=%+v err=%v", list, err)
	}

	if err := db.SaveGitAccount(GitAccount{ID: "ga1", Provider: "github", Label: "Work", Enabled: true}); err != nil {
		t.Fatalf("SaveGitAccount: %v", err)
	}
	ga, ok, err := db.GetGitAccount("ga1")
	if err != nil || !ok || ga.Provider != "github" {
		t.Fatalf("GetGitAccount: got=%+v ok=%v err=%v", ga, ok, err)
	}
}

func TestQueryHistoryTruncatePruneAndCascadeDelete(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hist.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	if err := db.SaveDBConnection(DBConnection{ID: "conn1", Label: "Local", Engine: "sqlite"}); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	bigSQL := "SELECT '" + strings.Repeat("a", maxQueryHistoryStmtBytes+100) + "'"
	for i := 0; i < 205; i++ {
		if err := db.RecordQueryHistory("conn1", bigSQL, int64(i)); err != nil {
			t.Fatalf("RecordQueryHistory %d: %v", i, err)
		}
	}
	hist, err := db.ListQueryHistory("conn1", 999)
	if err != nil {
		t.Fatalf("ListQueryHistory: %v", err)
	}
	if len(hist) != maxQueryHistoryRows {
		t.Fatalf("expected %d history rows, got %d", maxQueryHistoryRows, len(hist))
	}
	if !strings.HasSuffix(hist[0].Statement, "... [truncated]") {
		t.Fatalf("expected truncated SQL statement, len=%d", len(hist[0].Statement))
	}
	if err := db.DeleteDBConnection("conn1"); err != nil {
		t.Fatalf("DeleteDBConnection: %v", err)
	}
	after, err := db.ListQueryHistory("conn1", 10)
	if err != nil || len(after) != 0 {
		t.Fatalf("expected history deleted with connection, got %d err=%v", len(after), err)
	}
}
