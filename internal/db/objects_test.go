package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestListObjectsAndGetObjectDDLSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "objects.sqlite")
	conn := store.DBConnection{ID: "sq-obj", Label: "Local", Engine: "sqlite", FilePath: dbPath}
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	setup := []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, updated_at TEXT)`,
		`CREATE VIEW active_items AS SELECT id, name FROM items`,
		`CREATE TRIGGER trg_items_after AFTER INSERT ON items BEGIN UPDATE items SET updated_at = 'now' WHERE id = NEW.id; END`,
	}
	for _, s := range setup {
		if _, err := mgr.RunQuery("setup", conn, "", s, false, 50, 0); err != nil {
			t.Fatalf("setup %q: %v", s, err)
		}
	}

	objs, err := mgr.ListObjects(context.Background(), conn, "", "", "")
	if err != nil {
		t.Fatalf("ListObjects: %v", err)
	}
	foundKinds := make(map[string]DBObjectInfo)
	for _, o := range objs {
		foundKinds[o.Kind+":"+o.Name] = o
	}
	if _, ok := foundKinds["table:items"]; !ok {
		t.Fatalf("missing table:items in %+v", objs)
	}
	if _, ok := foundKinds["view:active_items"]; !ok {
		t.Fatalf("missing view:active_items in %+v", objs)
	}
	trg, ok := foundKinds["trigger:trg_items_after"]
	if !ok || trg.SubType != "ON items" {
		t.Fatalf("missing/invalid trigger in %+v", objs)
	}

	tblDDL, err := mgr.GetObjectDDL(context.Background(), conn, "", "", "", "table", "items")
	if err != nil || !strings.Contains(strings.ToUpper(tblDDL), "CREATE TABLE") {
		t.Fatalf("unexpected table DDL: %q (%v)", tblDDL, err)
	}
	viewDDL, err := mgr.GetObjectDDL(context.Background(), conn, "", "", "", "view", "active_items")
	if err != nil || !strings.Contains(strings.ToUpper(viewDDL), "CREATE VIEW") {
		t.Fatalf("unexpected view DDL: %q (%v)", viewDDL, err)
	}
	trgDDL, err := mgr.GetObjectDDL(context.Background(), conn, "", "", "", "trigger", "trg_items_after")
	if err != nil || !strings.Contains(strings.ToUpper(trgDDL), "CREATE TRIGGER") {
		t.Fatalf("unexpected trigger DDL: %q (%v)", trgDDL, err)
	}

	// Reject unsafe object identifier and unsupported kind.
	if _, err := mgr.GetObjectDDL(context.Background(), conn, "", "", "", "table", "items; DROP TABLE items"); err == nil {
		t.Fatal("expected error for unsafe object name")
	}
	if _, err := mgr.GetObjectDDL(context.Background(), conn, "", "", "", "sequence", "items"); err == nil {
		t.Fatal("expected error for unsupported kind")
	}
}

type queryMatchConnector struct {
	fn func(query string) (driver.Rows, error)
}

func (c *queryMatchConnector) Connect(context.Context) (driver.Conn, error) {
	return &queryMatchConn{fn: c.fn}, nil
}
func (c *queryMatchConnector) Driver() driver.Driver { return stubDriver{} }

type queryMatchConn struct {
	fn func(query string) (driver.Rows, error)
}

func (c *queryMatchConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("not implemented")
}
func (c *queryMatchConn) Close() error              { return nil }
func (c *queryMatchConn) Begin() (driver.Tx, error) { return nil, errors.New("not implemented") }
func (c *queryMatchConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	return c.fn(query)
}

type simpleRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *simpleRows) Columns() []string { return r.cols }
func (r *simpleRows) Close() error      { return nil }
func (r *simpleRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func TestListMySQLObjectsSkipsPermissionErrors(t *testing.T) {
	handle := sql.OpenDB(&queryMatchConnector{
		fn: func(query string) (driver.Rows, error) {
			up := strings.ToUpper(query)
			switch {
			case strings.Contains(up, "INFORMATION_SCHEMA.TABLES"):
				return &simpleRows{
					cols: []string{"TABLE_NAME", "TABLE_TYPE", "ENGINE", "TABLE_ROWS", "DATA_LENGTH", "INDEX_LENGTH", "AUTO_INCREMENT", "TABLE_COLLATION", "UPDATE_TIME", "TABLE_COMMENT"},
					data: [][]driver.Value{
						{"users", "BASE TABLE", "InnoDB", int64(42), int64(16384), int64(8192), "43", "utf8mb4_unicode_ci", "2026-01-01", "Users table"},
						{"active_users", "VIEW", "", int64(0), int64(0), int64(0), "", "", "", ""},
					},
				}, nil
			case strings.Contains(up, "INFORMATION_SCHEMA.TRIGGERS"):
				return nil, errors.New("Error 1142: SELECT command denied to user 'app'")
			case strings.Contains(up, "INFORMATION_SCHEMA.ROUTINES"):
				return nil, errors.New("Access denied for user 'app'")
			case strings.Contains(up, "INFORMATION_SCHEMA.EVENTS"):
				return nil, errors.New("Error 1044: access denied")
			default:
				return nil, errors.New("unexpected query: " + query)
			}
		},
	})
	defer func() { _ = handle.Close() }()

	objs, err := listMySQLObjects(context.Background(), handle)
	if err != nil {
		t.Fatalf("expected permission errors to be skipped, got %v", err)
	}
	if len(objs) != 2 || objs[0].Kind != "table" || objs[0].RowCountEst != 42 || objs[1].Kind != "view" {
		t.Fatalf("unexpected MySQL objects: %+v", objs)
	}
}

func TestListPostgresObjectsAndIsPermissionErr(t *testing.T) {
	if !isPermissionErr(errors.New("ERROR: permission denied for table secrets (SQLSTATE 42501)")) {
		t.Fatal("expected postgres 42501 permission error to be detected")
	}
	if isPermissionErr(errors.New("connection refused")) {
		t.Fatal("did not expect network error to be classified as permission error")
	}

	handle := sql.OpenDB(&queryMatchConnector{
		fn: func(query string) (driver.Rows, error) {
			up := strings.ToUpper(query)
			switch {
			case strings.Contains(up, "FROM PG_CLASS"):
				return &simpleRows{
					cols: []string{"nspname", "relname", "relkind", "rows", "tbl_bytes", "idx_bytes", "comment"},
					data: [][]driver.Value{
						{"public", "orders", "r", int64(100), int64(8192), int64(4096), "orders"},
						{"public", "orders_part", "p", int64(500), int64(0), int64(0), ""},
						{"public", "orders_v", "v", int64(0), int64(0), int64(0), ""},
						{"public", "orders_mv", "m", int64(25), int64(4096), int64(0), ""},
					},
				}, nil
			case strings.Contains(up, "FROM PG_TRIGGER"):
				return &simpleRows{
					cols: []string{"nspname", "tgname", "relname", "comment"},
					data: [][]driver.Value{{"public", "trg_orders", "orders", ""}},
				}, nil
			case strings.Contains(up, "FROM PG_PROC"):
				return &simpleRows{
					cols: []string{"nspname", "proname", "prokind", "comment"},
					data: [][]driver.Value{{"public", "calc_total", "f", "sum helper"}},
				}, nil
			default:
				return nil, errors.New("unexpected query: " + query)
			}
		},
	})
	defer func() { _ = handle.Close() }()

	objs, err := listPostgresObjects(context.Background(), handle, "public")
	if err != nil {
		t.Fatalf("listPostgresObjects: %v", err)
	}
	if len(objs) != 6 {
		t.Fatalf("expected 6 postgres objects, got %d: %+v", len(objs), objs)
	}
	if objs[1].Kind != "table" || objs[1].SubType != "PARTITIONED" {
		t.Fatalf("expected partitioned table, got %+v", objs[1])
	}
	if objs[3].Kind != "view" || objs[3].SubType != "MATERIALIZED" {
		t.Fatalf("expected materialized view, got %+v", objs[3])
	}
	if objs[4].Kind != "trigger" || objs[5].Kind != "routine" {
		t.Fatalf("unexpected trigger/routine: %+v, %+v", objs[4], objs[5])
	}
}
