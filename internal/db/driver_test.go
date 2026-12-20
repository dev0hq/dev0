package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
)

type stubSet struct {
	cols []string
	rows [][]driver.Value
	err  error
}

type stubConnector struct {
	sets []stubSet
}

func (c *stubConnector) Connect(context.Context) (driver.Conn, error) {
	return &stubConn{sets: c.sets}, nil
}
func (c *stubConnector) Driver() driver.Driver { return stubDriver{} }

type stubDriver struct{}

func (stubDriver) Open(string) (driver.Conn, error) { return nil, errors.New("not implemented") }

type stubConn struct {
	sets []stubSet
}

func (c *stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c *stubConn) Close() error                        { return nil }
func (c *stubConn) Begin() (driver.Tx, error)           { return nil, errors.New("not implemented") }
func (c *stubConn) QueryContext(_ context.Context, _ string, _ []driver.NamedValue) (driver.Rows, error) {
	return &stubMultiRows{sets: c.sets}, nil
}

type stubMultiRows struct {
	sets []stubSet
	si   int
	ri   int
}

func (r *stubMultiRows) Columns() []string {
	if r.si >= len(r.sets) {
		return nil
	}
	return r.sets[r.si].cols
}

func (r *stubMultiRows) Close() error { return nil }

func (r *stubMultiRows) Next(dest []driver.Value) error {
	if r.si >= len(r.sets) {
		return io.EOF
	}
	set := r.sets[r.si]
	if r.ri >= len(set.rows) {
		if set.err != nil {
			return set.err
		}
		return io.EOF
	}
	copy(dest, set.rows[r.ri])
	r.ri++
	return nil
}

func (r *stubMultiRows) HasNextResultSet() bool {
	return r.si+1 < len(r.sets)
}

func (r *stubMultiRows) NextResultSet() error {
	if !r.HasNextResultSet() {
		return io.EOF
	}
	r.si++
	r.ri = 0
	return nil
}

func TestMultiResultSetsAndErrorPropagation(t *testing.T) {
	handle := sql.OpenDB(&stubConnector{
		sets: []stubSet{
			{
				cols: []string{"id", "label"},
				rows: [][]driver.Value{{int64(1), "alpha"}, {int64(2), "beta"}},
			},
			{
				cols: []string{"count"},
				rows: [][]driver.Value{{int64(42)}},
			},
		},
	})
	defer func() { _ = handle.Close() }()

	res, err := queryAllResultSets(context.Background(), handle, "SELECT id, label FROM a; SELECT COUNT(*) FROM b")
	if err != nil {
		t.Fatalf("queryAllResultSets: %v", err)
	}
	if len(res.ResultSets) != 2 {
		t.Fatalf("expected 2 result sets, got %d", len(res.ResultSets))
	}
	// Backward compatibility: top-level fields match ResultSets[0].
	if len(res.Columns) != 2 || res.RowCount != 2 || res.Rows[0][1] != "alpha" {
		t.Fatalf("top-level backward-compatible fields mismatch: %+v", res)
	}
	if res.ResultSets[1].Columns[0] != "count" || res.ResultSets[1].RowCount != 1 || res.ResultSets[1].Rows[0][0] != int64(42) {
		t.Fatalf("second result set mismatch: %+v", res.ResultSets[1])
	}

	// Error returned mid-iteration must propagate.
	errHandle := sql.OpenDB(&stubConnector{
		sets: []stubSet{
			{cols: []string{"x"}, rows: [][]driver.Value{{int64(1)}}},
			{cols: []string{"y"}, rows: [][]driver.Value{}, err: errors.New("boom")},
		},
	})
	defer func() { _ = errHandle.Close() }()
	if _, err := queryAllResultSets(context.Background(), errHandle, "SELECT 1; SELECT 2"); err == nil {
		t.Fatal("expected error from second result set to propagate")
	}
}

func TestParsePostgresAndMySQLPlanJSON(t *testing.T) {
	pgRaw := `[{"Plan":{"Node Type":"Hash Join","Total Cost":120.5,"Plan Rows":50,"Plans":[{"Node Type":"Seq Scan","Relation Name":"orders","Total Cost":40.0,"Plan Rows":100},{"Node Type":"Index Scan","Relation Name":"users","Index Name":"users_pkey","Total Cost":12.2,"Plan Rows":10}]}}]`
	pgNodes, err := parsePostgresPlanJSON(pgRaw)
	if err != nil {
		t.Fatalf("parsePostgresPlanJSON: %v", err)
	}
	if len(pgNodes) != 3 || pgNodes[0].Op != "Hash Join" || pgNodes[1].ParentID != pgNodes[0].ID || pgNodes[2].Relation != "users" {
		t.Fatalf("unexpected postgres plan nodes: %+v", pgNodes)
	}

	myRaw := `{"query_block":{"select_id":1,"cost_info":{"query_cost":"4.20"},"nested_loop":[{"table":{"table_name":"users","access_type":"ref","key":"idx_email","rows_examined_per_scan":1,"cost_info":{"read_cost":"1.00"}}}]}}`
	myNodes, err := parseMySQLPlanJSON(myRaw)
	if err != nil {
		t.Fatalf("parseMySQLPlanJSON: %v", err)
	}
	if len(myNodes) != 2 || myNodes[0].Op != "QUERY BLOCK" || myNodes[1].Relation != "users" || myNodes[1].Op != "REF" {
		t.Fatalf("unexpected mysql plan nodes: %+v", myNodes)
	}
}
