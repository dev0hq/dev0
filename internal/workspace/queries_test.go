package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceSQLQueryFrontmatterParseAndRoundTrip(t *testing.T) {
	inline := `-- @dev0 name: Active Users connection: app-pg database: billing
SELECT id, email FROM users WHERE active = 1;
`
	q := ParseWorkspaceSQLQuery("active-users.sql", inline)
	if q.Name != "Active Users" || q.Connection != "app-pg" || q.Database != "billing" {
		t.Fatalf("unexpected inline parse result: %+v", q)
	}
	if q.SQL != "SELECT id, email FROM users WHERE active = 1;" {
		t.Fatalf("unexpected SQL body: %q", q.SQL)
	}

	formatted := FormatWorkspaceSQLQuery(WorkspaceSQLQuery{
		FileName:    "active-users.sql",
		Name:        "Active\nUsers",
		Connection:  "app-pg",
		Folder:      "Analytics",
		Description: "Recent active accounts",
		SQL:         "SELECT 1;",
	})
	if strings.Contains(formatted, "Active\nUsers") {
		t.Fatalf("expected newline injection stripped in header:\n%s", formatted)
	}
	round := ParseWorkspaceSQLQuery("active-users.sql", formatted)
	if round.Name != "Active Users" || round.Connection != "app-pg" || round.Folder != "Analytics" || round.Description != "Recent active accounts" || round.SQL != "SELECT 1;" {
		t.Fatalf("unexpected round-trip parse: %+v", round)
	}
}

func TestWorkspaceSQLQueriesCRUDAndTraversalGuards(t *testing.T) {
	projectDir := t.TempDir()

	// Empty workspace returns empty list without error.
	list, err := ListWorkspaceQueries(projectDir)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty query list, got list=%+v err=%v", list, err)
	}

	saved, err := SaveWorkspaceQuery(projectDir, WorkspaceSQLQuery{
		Name:       "Pending Orders",
		Connection: "orders-db",
		Folder:     "Ops",
		SQL:        "SELECT * FROM orders WHERE status = 'pending';",
	})
	if err != nil {
		t.Fatalf("SaveWorkspaceQuery: %v", err)
	}
	if saved.FileName != "pending-orders.sql" {
		t.Fatalf("expected slugified fileName, got %q", saved.FileName)
	}

	// Verify file exists inside .dev0/queries/.
	raw, err := os.ReadFile(filepath.Join(projectDir, ".dev0", "queries", saved.FileName))
	if err != nil {
		t.Fatalf("read saved query file: %v", err)
	}
	if !strings.Contains(string(raw), "-- @dev0 name: Pending Orders") || !strings.Contains(string(raw), "-- @dev0 connection: orders-db") {
		t.Fatalf("unexpected saved file contents:\n%s", string(raw))
	}

	list, err = ListWorkspaceQueries(projectDir)
	if err != nil || len(list) != 1 || list[0].Connection != "orders-db" {
		t.Fatalf("expected 1 saved query, got list=%+v err=%v", list, err)
	}

	// Strict path-traversal rejections.
	for _, bad := range []string{"../evil.sql", `..\evil.sql`, "sub/file.sql", ".hidden.sql", "notes.txt", "C:evil.sql"} {
		if _, err := SaveWorkspaceQuery(projectDir, WorkspaceSQLQuery{FileName: bad, Name: "Bad", SQL: "SELECT 1;"}); err == nil {
			t.Fatalf("expected SaveWorkspaceQuery to reject %q", bad)
		}
		if err := DeleteWorkspaceQuery(projectDir, bad); err == nil {
			t.Fatalf("expected DeleteWorkspaceQuery to reject %q", bad)
		}
	}
	if _, err := SaveWorkspaceQuery(projectDir, WorkspaceSQLQuery{SQL: "SELECT 1;"}); err == nil {
		t.Fatal("expected SaveWorkspaceQuery to reject empty name and fileName")
	}
	if err := DeleteWorkspaceQuery(projectDir, ""); err == nil {
		t.Fatal("expected DeleteWorkspaceQuery to reject empty fileName")
	}

	if err := DeleteWorkspaceQuery(projectDir, saved.FileName); err != nil {
		t.Fatalf("DeleteWorkspaceQuery: %v", err)
	}
	list, err = ListWorkspaceQueries(projectDir)
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after delete, got list=%+v err=%v", list, err)
	}
}
