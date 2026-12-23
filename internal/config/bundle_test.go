package config

import (
	"strings"
	"testing"
)

func TestTeamBundleMarshalVerifyAndRejectSecrets(t *testing.T) {
	b := TeamBundle{
		SchemaVersion: TeamBundleSchemaVersion,
		Name:          "acme-shop",
		Workspace: &TeamBundleWorkspace{
			Name:     "acme-shop",
			Domain:   "acme.test",
			Services: []string{"mysql", "redis"},
			Overlays: map[string]WorkspaceOverlay{
				"staging": {Env: "staging", DBConnID: "db-stg"},
			},
		},
		DBTemplates: []TeamBundleDBTemplate{
			{Label: "Local MySQL", Engine: "mysql", Host: "127.0.0.1", Port: 3306, Username: "root"},
		},
		RedisTemplates: []TeamBundleRedisTemplate{
			{Label: "Local Redis", Host: "127.0.0.1", Port: 6379},
		},
		SSHTemplates: []TeamBundleSSHTemplate{
			{Label: "Staging Box", Host: "staging.example.com", Port: 22, User: "deploy"},
		},
		SavedQueries: []TeamBundleSavedQuery{
			{Name: "Active Users", Query: "SELECT id, email FROM users LIMIT 20;"},
		},
		HTTPCollections: []TeamBundleHTTPCollection{
			{
				Name: "Health",
				Requests: []TeamBundleHTTPRequest{
					{Name: "Ping", Method: "GET", URL: "https://acme.test/health", Headers: map[string]string{"Accept": "application/json"}},
				},
			},
		},
	}

	raw, digest, err := MarshalTeamBundle(b)
	if err != nil {
		t.Fatalf("MarshalTeamBundle: %v", err)
	}
	parsed, err := VerifyAndParseTeamBundle(raw, digest)
	if err != nil {
		t.Fatalf("VerifyAndParseTeamBundle: %v", err)
	}
	if parsed.DigestSHA256 != digest || parsed.Name != "acme-shop" {
		t.Fatalf("unexpected parsed bundle: %+v", parsed)
	}

	// Fail-closed digest checks.
	if _, err := VerifyAndParseTeamBundle(raw, ""); err == nil {
		t.Fatal("expected empty expectedSHA256 to fail closed")
	}
	if _, err := VerifyAndParseTeamBundle(raw, strings.Repeat("0", 64)); err == nil {
		t.Fatal("expected mismatched expectedSHA256 to fail closed")
	}

	// Secret field rejection.
	secretPayloads := []string{
		`{"schemaVersion":1,"dbTemplates":[{"label":"x","engine":"mysql","host":"127.0.0.1","password":"leak"}]}`,
		`{"schemaVersion":1,"dbTemplates":[{"label":"x","engine":"mysql","host":"127.0.0.1","secretRef":"dev0/db/1"}]}`,
		`{"schemaVersion":1,"redisTemplates":[{"label":"x","host":"127.0.0.1","token":"abc"}]}`,
		`{"schemaVersion":1,"sshTemplates":[{"label":"x","host":"h","privateKey":"-----BEGIN OPENSSH PRIVATE KEY-----"}]}`,
		`{"schemaVersion":1,"httpCollections":[{"name":"c","requests":[{"name":"r","method":"GET","url":"https://a.test","headers":{"Authorization":"Bearer 1234567890"}}]}]}`,
		`{"schemaVersion":1,"savedQueries":[{"name":"q","query":"mysql://admin:pw@prod/db"}]}`,
		`{"schemaVersion":1,"unknownField":true}`,
	}
	for _, sp := range secretPayloads {
		if _, err := ParseTeamBundle([]byte(sp)); err == nil {
			t.Errorf("expected secret/invalid bundle rejected: %s", sp)
		}
	}
}

func FuzzParseTeamBundle(f *testing.F) {
	f.Add([]byte(`{"schemaVersion":1,"name":"demo","dbTemplates":[{"label":"db","engine":"sqlite","host":"127.0.0.1"}]}`))
	f.Add([]byte(`{"schemaVersion":1,"password":"nope"}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`not-json`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := ParseTeamBundle(data)
		if err != nil {
			return
		}
		if err := b.Validate(); err != nil {
			t.Fatalf("ParseTeamBundle returned invalid bundle: %v", err)
		}
	})
}
