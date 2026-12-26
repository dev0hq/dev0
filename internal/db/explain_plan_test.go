package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestParsePostgresExplainJSON(t *testing.T) {
	const raw = `[{
		"Plan": {
			"Node Type": "Nested Loop",
			"Total Cost": 42.5,
			"Plan Rows": 10,
			"Actual Rows": 500,
			"Actual Total Time": 3.45,
			"Plans": [
				{
					"Node Type": "Seq Scan",
					"Relation Name": "users",
					"Alias": "u",
					"Total Cost": 18.0,
					"Plan Rows": 100,
					"Actual Rows": 120,
					"Shared Hit Blocks": 5,
					"Shared Read Blocks": 2,
					"Filter": "(active = true)"
				},
				{
					"Node Type": "Index Scan",
					"Relation Name": "orders",
					"Index Name": "idx_orders_user_id",
					"Total Cost": 12.0,
					"Plan Rows": 5,
					"Actual Rows": 4
				}
			]
		},
		"Execution Time": 4.12
	}]`

	roots, execMs, err := ParsePostgresExplainJSON(raw)
	if err != nil {
		t.Fatalf("ParsePostgresExplainJSON: %v", err)
	}
	if execMs == nil || *execMs != 4.12 {
		t.Fatalf("expected Execution Time 4.12, got %v", execMs)
	}
	if len(roots) != 1 || len(roots[0].Children) != 2 {
		t.Fatalf("expected 1 root with 2 children, got %+v", roots)
	}
	if !strings.Contains(roots[0].Warning, "off by 50x") {
		t.Fatalf("expected row estimate mismatch warning on root, got %q", roots[0].Warning)
	}
	seq := roots[0].Children[0]
	if seq.Relation != "users (u)" || seq.BuffersHit == nil || *seq.BuffersHit != 5 || !strings.Contains(seq.Warning, "full table scan") {
		t.Fatalf("unexpected seq scan node: %+v", seq)
	}
	idx := roots[0].Children[1]
	if idx.IndexName != "idx_orders_user_id" {
		t.Fatalf("expected index name idx_orders_user_id, got %+v", idx)
	}
}

func TestParseMySQLExplainJSON(t *testing.T) {
	const raw = `{
		"query_block": {
			"select_id": 1,
			"cost_info": { "query_cost": "14.25" },
			"ordering_operation": {
				"nested_loop": [
					{
						"table": {
							"table_name": "accounts",
							"access_type": "ALL",
							"rows_examined_per_scan": 1200,
							"cost_info": { "read_cost": 10.5 },
							"attached_condition": "accounts.active = 1"
						}
					},
					{
						"table": {
							"table_name": "invoices",
							"access_type": "ref",
							"key": "idx_invoices_account_id",
							"rows_examined_per_scan": 3
						}
					}
				]
			}
		}
	}`

	roots, err := ParseMySQLExplainJSON(raw)
	if err != nil {
		t.Fatalf("ParseMySQLExplainJSON: %v", err)
	}
	flat, warnings := flattenExplainTree(roots)
	if len(flat) != 4 {
		t.Fatalf("expected 4 flattened nodes, got %d (%+v)", len(flat), flat)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "full table scan") {
		t.Fatalf("expected full table scan warning for ALL access, got %v", warnings)
	}
	foundIdx := false
	for _, n := range flat {
		if n.Relation == "invoices" && n.IndexName == "idx_invoices_account_id" {
			foundIdx = true
		}
	}
	if !foundIdx {
		t.Fatalf("expected invoices index name in nodes: %+v", flat)
	}
}

func TestParseMSSQLShowPlanXML(t *testing.T) {
	const xmlPlan = `<?xml version="1.0" encoding="utf-16"?>
<ShowPlanXML xmlns="http://schemas.microsoft.com/sqlserver/2004/07/showplan" Version="1.5">
  <BatchSequence>
    <Batch>
      <Statements>
        <StmtSimple StatementText="SELECT * FROM dbo.Users">
          <QueryPlan>
            <RelOp NodeId="0" PhysicalOp="Nested Loops" LogicalOp="Inner Join" EstimateRows="25" EstimatedTotalSubtreeCost="0.54">
              <RunTimeInformation>
                <RunTimeCountersPerThread Thread="0" ActualRows="30" ActualElapsedms="1.8" />
              </RunTimeInformation>
              <NestedLoops>
                <RelOp NodeId="1" PhysicalOp="Table Scan" LogicalOp="Table Scan" EstimateRows="25" EstimatedTotalSubtreeCost="0.22">
                  <TableScan>
                    <Object Database="[app]" Schema="[dbo]" Table="[Users]" />
                  </TableScan>
                </RelOp>
                <RelOp NodeId="2" PhysicalOp="Index Seek" LogicalOp="Index Seek" EstimateRows="1" EstimatedTotalSubtreeCost="0.01">
                  <IndexScan>
                    <Object Database="[app]" Schema="[dbo]" Table="[Orders]" Index="[IX_Orders_UserId]" />
                  </IndexScan>
                </RelOp>
              </NestedLoops>
            </RelOp>
          </QueryPlan>
        </StmtSimple>
      </Statements>
    </Batch>
  </BatchSequence>
</ShowPlanXML>`

	roots, err := ParseMSSQLShowPlanXML(xmlPlan)
	if err != nil {
		t.Fatalf("ParseMSSQLShowPlanXML: %v", err)
	}
	if len(roots) != 1 || len(roots[0].Children) != 2 {
		t.Fatalf("expected 1 root with 2 children, got %+v", roots)
	}
	if roots[0].ActualRows == nil || *roots[0].ActualRows != 30 || roots[0].ActualTimeMs == nil || *roots[0].ActualTimeMs != 1.8 {
		t.Fatalf("expected runtime stats on root, got %+v", roots[0])
	}
	scan := roots[0].Children[0]
	if scan.Relation != "Users" || !strings.Contains(scan.Warning, "full table scan") {
		t.Fatalf("expected Users Table Scan warning, got %+v", scan)
	}
	seek := roots[0].Children[1]
	if seek.Relation != "Orders" || seek.IndexName != "IX_Orders_UserId" {
		t.Fatalf("expected Orders/IX_Orders_UserId, got %+v", seek)
	}
}

func TestExplainQueryPlanSQLiteAndProdGuard(t *testing.T) {
	dir := t.TempDir()
	localConn := store.DBConnection{ID: "ep-local", Label: "Local", Engine: "sqlite", FilePath: filepath.Join(dir, "ep.sqlite"), Env: "local"}
	prodConn := store.DBConnection{ID: "ep-prod", Label: "Prod", Engine: "sqlite", FilePath: filepath.Join(dir, "ep.sqlite"), Env: "production"}

	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	if _, err := mgr.RunQuery("", localConn, "", `CREATE TABLE items (id INTEGER PRIMARY KEY, sku TEXT, qty INTEGER); CREATE INDEX idx_items_sku ON items(sku); INSERT INTO items (id, sku, qty) VALUES (1, 'A', 5), (2, 'B', 10);`, false, 10, 0); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Non-analyze EXPLAIN works on SQLite and detects index usage.
	plan, err := mgr.ExplainQueryPlan(context.Background(), localConn, "", "SELECT * FROM items WHERE sku = 'A'", false, false)
	if err != nil {
		t.Fatalf("ExplainQueryPlan: %v", err)
	}
	if plan.Format != "sqlite" || plan.Analyzed || len(plan.Flat) == 0 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	if plan.Flat[0].IndexName != "idx_items_sku" {
		t.Fatalf("expected idx_items_sku, got %+v", plan.Flat[0])
	}

	// Analyze on production (including prod-* / prod_* variants) strictly requires confirmProd=true.
	for _, env := range []string{"prod", "production", "prod-us", "prod_main", "production-eu"} {
		p := prodConn
		p.Env = env
		if _, err := mgr.ExplainQueryPlan(context.Background(), p, "", "SELECT * FROM items", true, false); err == nil {
			t.Fatalf("expected prod guard error for env=%q when analyze=true and confirmProd=false", env)
		}
	}

	// Analyze with confirmProd=true runs rollback-wrapped and records actual rows/time.
	analyzed, err := mgr.ExplainQueryPlan(context.Background(), prodConn, "", "SELECT * FROM items", true, true)
	if err != nil {
		t.Fatalf("ExplainQueryPlan analyze: %v", err)
	}
	if !analyzed.Analyzed || !analyzed.RolledBack || analyzed.Root[0].ActualRows == nil || *analyzed.Root[0].ActualRows != 2 {
		t.Fatalf("unexpected analyzed plan: %+v", analyzed)
	}

	// Write statements remain blocked even for analyze=false.
	if _, err := mgr.ExplainQueryPlan(context.Background(), localConn, "", "DELETE FROM items WHERE id = 1", false, false); err == nil {
		t.Fatal("expected write query to be blocked")
	}
}
