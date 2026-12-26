package redisx

import (
	"strings"
	"testing"
)

func TestRedactRedisArgsExtendedCommands(t *testing.T) {
	cases := []struct {
		name   string
		line   string
		secret string
		keep   string
	}{
		{"mset-secret-key", `MSET cache:foo bar api_token msetsecret1`, "msetsecret1", "bar"},
		{"msetnx-secret-key", `MSETNX user:password msetnxsecret2 count 5`, "msetnxsecret2", "5"},
		{"hmset-secret-field", `HMSET user:1 name alice password hmsetsecret3`, "hmsetsecret3", "alice"},
		{"hmset-secret-key", `HMSET app_secrets k1 hmsetsecret4`, "hmsetsecret4", "app_secrets"},
		{"acl-setuser-gt", `ACL SETUSER alice on >aclsecret5 ~* +@all`, "aclsecret5", "alice"},
		{"acl-setuser-lt", `ACL SETUSER alice <oldaclsecret6`, "oldaclsecret6", "alice"},
		{"acl-setuser-hash", `ACL SETUSER alice #deadbeefhash7 !oldhash8`, "deadbeefhash7", "alice"},
		{"acl-setuser-rmhash", `ACL SETUSER alice !oldhash8`, "oldhash8", "alice"},
		{"migrate-auth", `MIGRATE 10.0.0.2 6379 "" 0 5000 COPY AUTH migratesecret9 KEYS k1 AUTH`, "migratesecret9", "KEYS"},
		{"migrate-auth2", `MIGRATE 10.0.0.2 6379 "" 0 5000 AUTH2 miguser10 migpass11 KEYS k2`, "migpass11", "k2"},
	}
	for _, tc := range cases {
		got := SanitizeMonitorLine(`1700000000.000000 [0 127.0.0.1:5000] ` + tc.line)
		if strings.Contains(got, tc.secret) {
			t.Errorf("%s: leaked secret %q in %q", tc.name, tc.secret, got)
		}
		if tc.keep != "" && !strings.Contains(got, tc.keep) {
			t.Errorf("%s: expected %q preserved in %q", tc.name, tc.keep, got)
		}
		if !strings.Contains(got, "[REDACTED]") {
			t.Errorf("%s: expected [REDACTED] marker in %q", tc.name, got)
		}
	}

	// Ensure MIGRATE stops redacting after KEYS so a key named "AUTH" is kept.
	migGot := SanitizeMonitorLine(`1700000000.000000 [0 127.0.0.1:5000] MIGRATE 10.0.0.2 6379 "" 0 5000 AUTH realpw KEYS AUTH`)
	if strings.Contains(migGot, "realpw") {
		t.Fatalf("MIGRATE leaked password: %q", migGot)
	}
	if !strings.HasSuffix(migGot, `"AUTH"`) {
		t.Fatalf("MIGRATE redacted key name after KEYS: %q", migGot)
	}

	// Ensure empty args do not panic.
	if out := redactRedisArgs(nil); out != nil {
		t.Fatalf("expected nil for empty args, got %v", out)
	}
}
