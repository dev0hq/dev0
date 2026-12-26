package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestWorkspaceManifestV6ParseMigrateAndValidation(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantMigrate bool
		wantErr     bool
		errContains string
	}{
		{
			name:        "v4 rejected",
			raw:         `{"schemaVersion":4,"name":"v4-app","domain":"v4.test"}`,
			wantErr:     true,
			errContains: "upgrade via v8.x",
		},
		{
			name:        "v5 auto-adapts",
			raw:         `{"schemaVersion":5,"name":"v5-app","overlays":{"staging":{"env":"staging"}}}`,
			wantMigrate: true,
		},
		{
			name:        "v6 valid queriesDir and worktree template",
			raw:         `{"schemaVersion":6,"name":"v6-app","queriesDir":".dev0/queries","worktree":{"baseDir":".worktrees","domainSuffix":"wt.test","cloneDb":true,"envOverrides":{"APP_ENV":"branch"},"postCreate":["composer install"]}}`,
			wantMigrate: false,
		},
		{
			name:        "v3 rejected",
			raw:         `{"schemaVersion":3,"name":"old"}`,
			wantErr:     true,
			errContains: "upgrade via v8.x",
		},
		{
			name:        "v2 rejected",
			raw:         `{"schemaVersion":2,"name":"old"}`,
			wantErr:     true,
			errContains: "upgrade via v8.x",
		},
		{
			name:        "v7 rejected",
			raw:         `{"schemaVersion":7,"name":"future"}`,
			wantErr:     true,
			errContains: "unsupported workspace schemaVersion",
		},
		{
			name:    "queriesDir traversal rejected",
			raw:     `{"schemaVersion":6,"name":"bad","queriesDir":"../secrets"}`,
			wantErr: true,
		},
		{
			name:    "worktree env credential rejected",
			raw:     `{"schemaVersion":6,"name":"bad","worktree":{"envOverrides":{"DATABASE_URL":"mysql://user:pw@host/db"}}}`,
			wantErr: true,
		},
		{
			name:    "worktree blocked env key rejected",
			raw:     `{"schemaVersion":6,"name":"bad","worktree":{"envOverrides":{"PATH":"/evil"}}}`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mf, needMig, err := ParseWorkspaceManifestV6([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got mf=%+v", mf)
				}
				if tc.errContains != "" && !strings.Contains(err.Error(), tc.errContains) {
					t.Fatalf("expected error containing %q, got %v", tc.errContains, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if needMig != tc.wantMigrate {
				t.Fatalf("needsMigration want %v got %v", tc.wantMigrate, needMig)
			}
			if mf.SchemaVersion != WorkspaceSchemaVersionV6 {
				t.Fatalf("expected schemaVersion 6, got %d", mf.SchemaVersion)
			}
		})
	}

	// File migration creates backup and upgrades v5 -> v6.
	dir := t.TempDir()
	wsPath := filepath.Join(dir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(dir, "seed-*.tmp", wsPath, []byte(`{"schemaVersion":5,"name":"mig-v6","overlays":{"local":{"env":"local"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigrateWorkspaceFileV6(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFileV6: %v", err)
	}
	baks, err := filepath.Glob(filepath.Join(dir, ".dev0.v5.*.bak.json"))
	if err != nil || len(baks) != 1 {
		t.Fatalf("expected 1 v5 backup, got %v err=%v", baks, err)
	}
	loaded, needMig, err := LoadWorkspaceManifestV6(dir)
	if err != nil || needMig || loaded == nil || loaded.SchemaVersion != 6 || loaded.Name != "mig-v6" {
		t.Fatalf("unexpected loaded v6 manifest: mf=%+v needMig=%v err=%v", loaded, needMig, err)
	}
}

func TestCollectWorkspaceQueriesForBundleStripsCredentials(t *testing.T) {
	dir := t.TempDir()
	qDir := filepath.Join(dir, ".dev0", "queries")
	if err := os.MkdirAll(qDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sqlContent := `-- @dev0 name: Active Users connection: app-db database: shop folder: reports description: uses mysql://admin:supersecret@db.local/shop password=hunter2
SELECT id, email FROM users WHERE active = 1 LIMIT 20;
`
	if err := fsutil.WriteAtomicTemp(qDir, "q-*.tmp", filepath.Join(qDir, "active-users.sql"), []byte(sqlContent), 0o644); err != nil {
		t.Fatal(err)
	}
	items, err := CollectWorkspaceQueriesForBundle(dir, ".dev0/queries")
	if err != nil {
		t.Fatalf("CollectWorkspaceQueriesForBundle: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 workspace query, got %+v", items)
	}
	q := items[0]
	if q.FileName != "active-users.sql" || q.Name != "Active Users" || q.Connection != "app-db" || q.Database != "shop" || q.Folder != "reports" {
		t.Fatalf("unexpected parsed query metadata: %+v", q)
	}
	if strings.Contains(q.Description, "supersecret") || strings.Contains(q.Description, "hunter2") {
		t.Fatalf("credentials leaked into bundle metadata: %q", q.Description)
	}
	if len(q.SHA256) != 64 || q.Bytes != len(sqlContent) {
		t.Fatalf("unexpected digest/bytes: %+v", q)
	}

	raw, digest, err := MarshalTeamBundle(TeamBundle{
		SchemaVersion:    TeamBundleSchemaVersion,
		Name:             "with-queries",
		WorkspaceQueries: items,
	})
	if err != nil {
		t.Fatalf("MarshalTeamBundle: %v", err)
	}
	parsed, err := VerifyAndParseTeamBundle(raw, digest)
	if err != nil {
		t.Fatalf("VerifyAndParseTeamBundle: %v", err)
	}
	if len(parsed.WorkspaceQueries) != 1 || parsed.WorkspaceQueries[0].FileName != "active-users.sql" {
		t.Fatalf("unexpected round-tripped workspaceQueries: %+v", parsed.WorkspaceQueries)
	}

	// Traversal rejected.
	if _, err := CollectWorkspaceQueriesForBundle(dir, "../escape"); err == nil {
		t.Fatal("expected traversal queriesDir rejected")
	}
}
