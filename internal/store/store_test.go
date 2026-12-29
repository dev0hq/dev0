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

func TestRedactFastPathAndAllPatterns(t *testing.T) {
	// Benign lines containing punctuation (: = - _ @ A) should pass through unchanged with zero allocs.
	benign := []string{
		"",
		"ok",
		"[2026-12-19 12:04:05] local.INFO: GET /api/users status=200 duration_ms=14",
		"https://example.com/path?foo=bar&baz=1",
		"user@example.com action=login retries=0",
		"bypass=true monkey=1 cooking=fast author=alice",
		"App started with AKIA_SHORT_VALUE and gh_invalid",
		"private-mode=enabled api_version=2",
		"xoxo-1234567890123456 task-1234567890abcdefghij desk-abcdef12345678901234",
	}
	for _, s := range benign {
		if mayContainSecret(s) {
			t.Fatalf("expected mayContainSecret(%q) = false", s)
		}
		if got := Redact(s); got != s {
			t.Fatalf("expected clean string unchanged, got %q want %q", got, s)
		}
	}
	sample := "[2026-12-19 12:04:05] local.INFO: GET /api/users status=200 duration_ms=14"
	if allocs := testing.AllocsPerRun(100, func() { _ = Redact(sample) }); allocs != 0 {
		t.Fatalf("expected 0 allocs on clean Redact fast path, got %v", allocs)
	}

	// Every single regex pattern in secrets.go must bypass the fast path and redact.
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"pem-closed", "-----BEGIN EC PRIVATE KEY-----\nABC\n-----END EC PRIVATE KEY-----", "ABC"},
		{"pem-unclosed", "-----BEGIN OPENSSH PRIVATE KEY-----\ntruncatedsecret", "truncatedsecret"},
		{"ghp", "ghp_1234567890abcdefghij", "1234567890abcdefghij"},
		{"gho", "gho_1234567890abcdefghij", "1234567890abcdefghij"},
		{"ghu", "ghu_1234567890abcdefghij", "1234567890abcdefghij"},
		{"ghs", "ghs_1234567890abcdefghij", "1234567890abcdefghij"},
		{"ghr", "ghr_1234567890abcdefghij", "1234567890abcdefghij"},
		{"github-pat", "github_pat_1234567890abcdefghij", "1234567890abcdefghij"},
		{"glpat", "glpat-1234567890abcdef", "1234567890abcdef"},
		{"glrt", "glrt-1234567890abcdef", "1234567890abcdef"},
		{"gloas", "gloas-1234567890abcdef", "1234567890abcdef"},
		{"akia", "key AKIAIOSFODNN7EXAMPLE here", "AKIAIOSFODNN7EXAMPLE"},
		{"asia", "key ASIAIOSFODNN7EXAMPLE here", "ASIAIOSFODNN7EXAMPLE"},
		{"slack-xoxb", "slack xoxb-1234567890-abcdef123456", "abcdef123456"},
		{"slack-xoxa", "slack xoxa-1234567890-abcdef123456", "abcdef123456"},
		{"slack-xoxp", "slack xoxp-1234567890-abcdef123456", "abcdef123456"},
		{"slack-xoxr", "slack xoxr-1234567890-abcdef123456", "abcdef123456"},
		{"slack-xoxs", "slack xoxs-1234567890-abcdef123456", "abcdef123456"},
		{"stripe-sk-live", "stripe sk_live_51AbCdEfGhIjKlMnOpQr", "51AbCdEfGhIjKlMnOpQr"},
		{"stripe-rk-live", "stripe rk_live_51AbCdEfGhIjKlMnOpQr", "51AbCdEfGhIjKlMnOpQr"},
		{"ai-anthropic", "key sk-ant-api03-1234567890abcdef", "1234567890abcdef"},
		{"ai-openai-proj", "key sk-proj-1234567890abcdefghij", "1234567890abcdefghij"},
		{"ai-openai", "key sk-1234567890abcdefghij1234", "1234567890abcdefghij1234"},
		{"url-auth", "mysql://root:myurlpass@127.0.0.1:3306/app", "myurlpass"},
		{"redis-url-empty-user", "redis://:redispass123@127.0.0.1:6379/0", "redispass123"},
		{"auth-bearer", "Authorization: Bearer myjwtsecret", "myjwtsecret"},
		{"auth-basic", "authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"auth-token", "Authorization: Token tokhdrsecret", "tokhdrsecret"},
		{"auth-apikey", "Authorization: ApiKey apikeyhdrsecret", "apikeyhdrsecret"},
		{"private-token", "PRIVATE-TOKEN: glheadersecret", "glheadersecret"},
		{"x-api-key-hdr", "X-Api-Key: xapikeyheadersecret", "xapikeyheadersecret"},
		{"cookie", "Cookie: sid=cooksecret", "cooksecret"},
		{"redis-password", "REDIS_PASSWORD=redissecretval", "redissecretval"},
		{"pwd-kv", "Server=localhost;Uid=sa;Pwd=mssqlpwdsecret;", "mssqlpwdsecret"},
		{"pass-kv", "pass=plainpasssecret", "plainpasssecret"},
		{"requirepass-kv", "requirepass=reqpasssecret", "reqpasssecret"},
		{"db-pass", "DB_PASS=dbpasssecretval", "dbpasssecretval"},
		{"db-password", `DB_PASSWORD="dbpasswordsecret"`, "dbpasswordsecret"},
		{"bare-jwt", "tok eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signaturepart123", "eyJzdWIiOiIxMjM0NTY3ODkwIn0"},
		{"json-api-key", `{"api-key":"jsonapisecret"}`, "jsonapisecret"},
		{"json-private-key", `{"private_key":"jsonprivsecret"}`, "jsonprivsecret"},
		{"json-client-secret", `{"client_secret":"jsonclientsecret"}`, "jsonclientsecret"},
		{"quoted-single", `api_key='singleqsecret'`, "singleqsecret"},
		{"quoted-double", `passwd="doubleqsecret"`, "doubleqsecret"},
		{"plain-kv", `token=x`, "token=x"},
		{"short-pwd", `pwd=1`, "pwd=1"},
		{"unicode-long-s", "pa\u017f\u017fword=longssecret", "longssecret"},
		{"unicode-kelvin", "api_\u212aey=kelvinsecret", "kelvinsecret"},
	}
	for _, tc := range cases {
		if !mayContainSecret(tc.input) {
			t.Fatalf("%s: fast path skipped secret input %q", tc.name, tc.input)
		}
		got := Redact(tc.input)
		if tc.name == "plain-kv" {
			if got != "token=[REDACTED]" {
				t.Fatalf("%s: got %q want token=[REDACTED]", tc.name, got)
			}
			continue
		}
		if tc.name == "short-pwd" {
			if got != "pwd=[REDACTED]" {
				t.Fatalf("%s: got %q want pwd=[REDACTED]", tc.name, got)
			}
			continue
		}
		if strings.Contains(got, tc.secret) {
			t.Fatalf("%s: expected %q scrubbed, got %q", tc.name, tc.secret, got)
		}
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

func TestDBConnectionFolderRoundTripLegacyAndSorting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "folder.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	// Simulate a legacy DB row created before the folder column existed.
	if _, err := db.SQL().Exec(`INSERT INTO db_connections (id, label, engine, env, created_at) VALUES ('legacy1', 'Legacy Z', 'sqlite', 'local', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	leg, ok, err := db.GetDBConnection("legacy1")
	if err != nil || !ok || leg.Folder != "" {
		t.Fatalf("expected legacy folder default empty, got=%+v ok=%v err=%v", leg, ok, err)
	}

	// Save connections with folders (including leading/trailing whitespace) to verify trimming + sort order.
	inputs := []DBConnection{
		{ID: "c-zeta", Label: "Zeta", Engine: "postgres", Env: "staging", Folder: "  Client B  "},
		{ID: "c-alpha-pg", Label: "Alpha", Engine: "postgres", Env: "local", Folder: "Client A"},
		{ID: "c-alpha-my", Label: "Beta", Engine: "mysql", Env: "local", Folder: "Client A"},
		{ID: "c-prod", Label: "Prod", Engine: "mysql", Env: "production", Folder: "Client A"},
		{ID: "c-root-a", Label: "Root A", Engine: "sqlite", Env: "local", Folder: "   "},
	}
	for _, c := range inputs {
		if err := db.SaveDBConnection(c); err != nil {
			t.Fatalf("SaveDBConnection %s: %v", c.ID, err)
		}
	}

	got, ok, err := db.GetDBConnection("c-zeta")
	if err != nil || !ok || got.Folder != "Client B" {
		t.Fatalf("expected trimmed folder 'Client B', got=%+v ok=%v err=%v", got, ok, err)
	}

	list, err := db.ListDBConnections()
	if err != nil {
		t.Fatalf("ListDBConnections: %v", err)
	}
	wantOrder := []string{"legacy1", "c-root-a", "c-alpha-my", "c-alpha-pg", "c-prod", "c-zeta"}
	if len(list) != len(wantOrder) {
		t.Fatalf("expected %d connections, got %d: %+v", len(wantOrder), len(list), list)
	}
	for i, wantID := range wantOrder {
		if list[i].ID != wantID {
			t.Fatalf("order[%d]: got %q (folder=%q, env=%q, engine=%q, label=%q), want %q",
				i, list[i].ID, list[i].Folder, list[i].Env, list[i].Engine, list[i].Label, wantID)
		}
	}
}

type fakeSecretStore struct {
	data map[string]string
}

func (f *fakeSecretStore) Set(k, v string) error { f.data[k] = v; return nil }
func (f *fakeSecretStore) Get(k string) (string, error) {
	v, ok := f.data[k]
	if !ok {
		return "", ErrTestNotFound
	}
	return v, nil
}
func (f *fakeSecretStore) Delete(k string) error { delete(f.data, k); return nil }

var ErrTestNotFound = &testNotFoundErr{}

type testNotFoundErr struct{}

func (*testNotFoundErr) Error() string { return "not found" }

func TestDeleteDBConnectionCascadesSchedulesAndBakpassSecrets(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "cascade.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	secrets := &fakeSecretStore{data: map[string]string{"bakpass_1": "s3cr3t"}}
	db.SetSecretStore(secrets)

	if err := db.SaveDBConnection(DBConnection{ID: "db-c1", Label: "Main", Engine: "sqlite"}); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	if err := db.SaveDBBackupSchedule(DBBackupSchedule{
		ID:            "sched-1",
		ConnectionID:  "db-c1",
		Cron:          "0 2 * * *",
		BackupDir:     dir,
		PassphraseRef: "bakpass_1",
		Enabled:       true,
	}); err != nil {
		t.Fatalf("SaveDBBackupSchedule: %v", err)
	}
	if err := db.DeleteDBConnection("db-c1"); err != nil {
		t.Fatalf("DeleteDBConnection: %v", err)
	}
	scheds, err := db.ListDBBackupSchedules("db-c1")
	if err != nil || len(scheds) != 0 {
		t.Fatalf("expected backup schedules cascaded, got %+v err=%v", scheds, err)
	}
	if _, exists := secrets.data["bakpass_1"]; exists {
		t.Fatalf("expected bakpass_1 keyring ref deleted on connection deletion")
	}
}

func TestBackupDBBeforeMigrationPrefixAndPrune(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dev0.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	_ = db.SetKV("k", "v")
	defer db.Close()

	var last string
	for i := 0; i < 7; i++ {
		p, err := db.BackupBeforeMigration()
		if err != nil {
			t.Fatalf("BackupBeforeMigration %d: %v", i, err)
		}
		last = p
	}
	if !strings.HasPrefix(filepath.Base(last), "dev0.bak.") || !strings.HasSuffix(last, ".bak.db") {
		t.Fatalf("unexpected backup name: %s", last)
	}
	// Verify pruned to defaultKeepDBBackups (5).
	entries, err := filepath.Glob(filepath.Join(dir, "dev0.bak.*.bak.db"))
	if err != nil || len(entries) != defaultKeepDBBackups {
		t.Fatalf("expected %d retained backups, got %d (%v)", defaultKeepDBBackups, len(entries), entries)
	}
}
