package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestExplainGuardAllowedAndBlocked(t *testing.T) {
	allowed := []string{
		"EXPLAIN SELECT * FROM users",
		"EXPLAIN FORMAT=JSON SELECT * FROM users",
		"EXPLAIN FORMAT = JSON SELECT * FROM users",
		"EXPLAIN FORMAT=TRADITIONAL SELECT * FROM users",
		"EXPLAIN FORMAT=TREE SELECT * FROM users",
		"EXPLAIN QUERY PLAN SELECT * FROM users",
		"explain query plan select id from orders where total > 10",
		"EXPLAIN (COSTS off, VERBOSE) SELECT * FROM users",
		"EXPLAIN /* comment */ SELECT 'ANALYZE' FROM users",
		"EXPLAIN -- note\nFORMAT=JSON SELECT * FROM users",
		"EXPLAIN WITH cte AS (SELECT 1) SELECT * FROM cte",
	}
	for _, q := range allowed {
		if err := ValidateQuery(q, false, true); err != nil {
			t.Errorf("expected Safe Mode to allow %q, got: %v", q, err)
		}
		if err := ValidateQuery(q, true, true); err != nil {
			t.Errorf("expected Read-Only + Safe Mode to allow %q, got: %v", q, err)
		}
	}

	blocked := []string{
		"EXPLAIN ANALYZE SELECT * FROM users",
		"explain analyze select 1",
		"ExPlAiN AnAlYzE SELECT 1",
		"EXPLAIN ANALYSE SELECT 1",
		"EXPLAIN /* comment */ ANALYZE SELECT 1",
		"EXPLAIN -- line comment\nANALYZE SELECT 1",
		"EXPLAIN (ANALYZE) SELECT 1",
		"EXPLAIN (ANALYZE true) SELECT 1",
		"EXPLAIN (COSTS off, ANALYZE false) SELECT 1",
		"EXPLAIN (FORMAT JSON, ANALYZE) SELECT 1",
		"EXPLAIN (VERBOSE, ANALYSE) SELECT 1",
		"EXPLAIN FORMAT=JSON ANALYZE SELECT 1",
		"EXPLAIN FORMAT = JSON ANALYZE SELECT 1",
		"EXPLAIN FORMAT=ANALYZE SELECT 1",
		"EXPLAIN FORMAT=JSON, ANALYZE SELECT 1",
		"EXPLAIN FORMAT=JSON DELETE FROM users",
		"EXPLAIN FORMAT = TRADITIONAL DROP TABLE users",
		"EXPLAIN QUERY PLAN ANALYZE SELECT 1",
		"EXPLAIN QUERY PLAN DELETE FROM users",
		"EXPLAIN WITH d AS (DELETE FROM users) SELECT * FROM d",
		"SELECT 1; EXPLAIN ANALYZE SELECT 1",
		"EXPLAIN SELECT 1; DROP TABLE users",
		"EXPLAIN ANALYZE",
	}
	for _, q := range blocked {
		if err := ValidateQuery(q, false, true); err == nil {
			t.Errorf("expected Safe Mode to block %q", q)
		}
		if err := ValidateQuery(q, true, false); err == nil {
			t.Errorf("expected Read-Only to block %q", q)
		}
	}

	// Safe Mode (writable) allows EXPLAIN of a scoped DELETE, but Read-Only must still block it.
	if err := ValidateQuery("EXPLAIN DELETE FROM users WHERE id = 1", false, true); err != nil {
		t.Errorf("expected Safe Mode (writable) to allow scoped EXPLAIN DELETE: %v", err)
	}
	if err := ValidateQuery("EXPLAIN DELETE FROM users WHERE id = 1", true, true); err == nil {
		t.Errorf("expected Read-Only to block EXPLAIN DELETE")
	}
}

func TestInjectPaginationSkipsMultiStatement(t *testing.T) {
	multi := "SELECT 1; SELECT 2"
	if got := InjectPagination(multi, 50, 0); got != multi {
		t.Fatalf("expected multi-statement SQL untouched, got %q", got)
	}
}

func TestExplainQuerySQLite(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "plan.db")
	conn := store.DBConnection{ID: "plan-1", Label: "Plan", Engine: "sqlite", FilePath: dbFile}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	if _, err := mgr.RunQuery("p1", conn, "", "CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)", false, 10, 0); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := mgr.RunQuery("p2", conn, "", "CREATE INDEX idx_users_email ON users(email)", false, 10, 0); err != nil {
		t.Fatalf("create index: %v", err)
	}

	plan, err := mgr.ExplainQuery(context.Background(), conn, "", "SELECT id, email FROM users WHERE email = 'a@b.test'")
	if err != nil {
		t.Fatalf("ExplainQuery: %v", err)
	}
	if plan.Engine != "sqlite" || plan.Format != "sqlite" {
		t.Fatalf("unexpected plan metadata: %+v", plan)
	}
	if len(plan.Nodes) == 0 {
		t.Fatalf("expected normalized plan nodes, got empty: %+v", plan)
	}
	if !strings.Contains(strings.ToUpper(plan.Nodes[0].Detail), "USERS") {
		t.Fatalf("expected plan detail to reference users table, got %+v", plan.Nodes[0])
	}
	if len(plan.RawRows) == 0 || len(plan.Columns) < 4 {
		t.Fatalf("expected raw sqlite EXPLAIN QUERY PLAN rows, got cols=%v rows=%v", plan.Columns, plan.RawRows)
	}

	// Already-EXPLAIN query passes cleanly.
	plan2, err := mgr.ExplainQuery(context.Background(), conn, "", "EXPLAIN QUERY PLAN SELECT * FROM users")
	if err != nil {
		t.Fatalf("ExplainQuery with explicit EXPLAIN QUERY PLAN: %v", err)
	}
	if len(plan2.Nodes) == 0 {
		t.Fatalf("expected plan nodes for explicit EXPLAIN QUERY PLAN")
	}

	// EXPLAIN ANALYZE, writes, and multi-statement queries are strictly rejected.
	for _, bad := range []string{
		"EXPLAIN ANALYZE SELECT * FROM users",
		"EXPLAIN (ANALYZE true) SELECT * FROM users",
		"DELETE FROM users WHERE id = 1",
		"SELECT 1; SELECT 2",
	} {
		if _, err := mgr.ExplainQuery(context.Background(), conn, "", bad); err == nil {
			t.Errorf("expected ExplainQuery to reject %q", bad)
		}
	}
}
