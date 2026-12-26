package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestIsProdEnv(t *testing.T) {
	prodCases := []string{
		"prod", "PROD", "production", "Production", " prod ",
		"live", "LIVE", " live ",
		"prod-us", "prod_main", "production-eu", "production_primary",
		"live-eu", "live_main",
	}
	for _, env := range prodCases {
		if !IsProdEnv(env) {
			t.Errorf("expected IsProdEnv(%q) == true", env)
		}
	}
	safeCases := []string{"", " ", "local", "dev", "development", "staging", "test", "preview", "product", "liveness"}
	for _, env := range safeCases {
		if IsProdEnv(env) {
			t.Errorf("expected IsProdEnv(%q) == false", env)
		}
	}
}

func TestCloneAndDropRefuseProdConnections(t *testing.T) {
	mgr := NewManager(nil)
	ctx := context.Background()
	engines := []string{"sqlite", "postgres", "mysql", "mariadb"}
	envs := []string{"prod", "production", "PROD", "prod-east"}

	for _, eng := range engines {
		for _, env := range envs {
			conn := store.DBConnection{
				Label:        "live-" + eng,
				Engine:       eng,
				DatabaseName: "app_live",
				FilePath:     filepath.Join(t.TempDir(), "live.sqlite"),
				Env:          env,
			}
			if _, err := mgr.CloneDatabase(ctx, conn, "secret", "app_live", "app_clone"); err == nil {
				t.Errorf("CloneDatabase allowed prod connection engine=%s env=%s", eng, env)
			}
			if err := mgr.DropClonedDatabase(ctx, conn, "secret", "app_clone"); err == nil {
				t.Errorf("DropClonedDatabase allowed prod connection engine=%s env=%s", eng, env)
			}
		}
	}
}

func TestCloneAndDropSQLiteRoundtrip(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "app.sqlite")
	dstPath := filepath.Join(dir, "app-wt-feat.sqlite")

	srcDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(srcPath))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := srcDB.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO items (name) VALUES ('alpha'), ('beta');`); err != nil {
		_ = srcDB.Close()
		t.Fatalf("seed sqlite: %v", err)
	}
	if err := srcDB.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}

	// Refuse cloning onto self.
	if err := CloneSQLiteFile(srcPath, srcPath); err == nil {
		t.Fatal("expected self-clone error")
	}

	mgr := NewManager(nil)
	conn := store.DBConnection{Label: "local", Engine: "sqlite", FilePath: srcPath, Env: "local"}
	res, err := mgr.CloneDatabase(context.Background(), conn, "", srcPath, dstPath)
	if err != nil {
		t.Fatalf("CloneDatabase sqlite: %v", err)
	}
	if res.Engine != "sqlite" || res.TargetPath != dstPath {
		t.Fatalf("unexpected CloneResult: %+v", res)
	}

	// Verify clone has independent data.
	cloneDB, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dstPath))
	if err != nil {
		t.Fatalf("open clone: %v", err)
	}
	var count int
	if err := cloneDB.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count); err != nil {
		_ = cloneDB.Close()
		t.Fatalf("count clone rows: %v", err)
	}
	if _, err := cloneDB.Exec(`DELETE FROM items`); err != nil {
		_ = cloneDB.Close()
		t.Fatalf("mutate clone: %v", err)
	}
	_ = cloneDB.Close()
	if count != 2 {
		t.Fatalf("expected 2 cloned rows, got %d", count)
	}

	// Source must remain untouched.
	verifySrc, err := sql.Open("sqlite", "file:"+filepath.ToSlash(srcPath))
	if err != nil {
		t.Fatalf("reopen src: %v", err)
	}
	var srcCount int
	if err := verifySrc.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&srcCount); err != nil {
		_ = verifySrc.Close()
		t.Fatalf("count src rows: %v", err)
	}
	_ = verifySrc.Close()
	if srcCount != 2 {
		t.Fatalf("source DB mutated; expected 2 rows, got %d", srcCount)
	}

	// Refuse dropping source DB or non-SQLite file.
	if err := mgr.DropClonedDatabase(context.Background(), conn, "", srcPath); err == nil {
		t.Fatal("expected refusal when dropping source SQLite DB")
	}
	if err := DropSQLiteClone(filepath.Join(dir, "notes.txt"), srcPath); err == nil {
		t.Fatal("expected refusal when dropping non-SQLite file")
	}

	// Drop clone cleanly.
	if err := mgr.DropClonedDatabase(context.Background(), conn, "", dstPath); err != nil {
		t.Fatalf("DropClonedDatabase sqlite: %v", err)
	}
	if _, err := os.Stat(dstPath); !os.IsNotExist(err) {
		t.Fatalf("expected cloned sqlite file removed, stat err=%v", err)
	}
}

func TestCloneSQLiteFileWALSafe(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "wal-src.sqlite")
	dstPath := filepath.Join(dir, "wal-dst.sqlite")

	srcURI, err := buildSQLiteURI(srcPath, false)
	if err != nil {
		t.Fatalf("buildSQLiteURI: %v", err)
	}
	srcDB, err := sql.Open("sqlite", srcURI)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = srcDB.Close() }()
	srcDB.SetMaxOpenConns(1)

	if _, err := srcDB.Exec(`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes (body) VALUES ('first'), ('second'), ('third');`); err != nil {
		t.Fatalf("seed wal sqlite: %v", err)
	}
	// Confirm WAL sidecar exists with uncheckpointed committed frames while srcDB stays open.
	if walInfo, err := os.Stat(srcPath + "-wal"); err != nil || walInfo.Size() == 0 {
		t.Fatalf("expected non-empty -wal file before clone, stat err=%v info=%v", err, walInfo)
	}

	if err := CloneSQLiteFile(srcPath, dstPath); err != nil {
		t.Fatalf("CloneSQLiteFile on active WAL db: %v", err)
	}

	dstURI, err := buildSQLiteURI(dstPath, true)
	if err != nil {
		t.Fatalf("buildSQLiteURI dst: %v", err)
	}
	dstDB, err := sql.Open("sqlite", dstURI)
	if err != nil {
		t.Fatalf("open clone: %v", err)
	}
	defer func() { _ = dstDB.Close() }()
	var count int
	if err := dstDB.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&count); err != nil {
		t.Fatalf("count cloned rows: %v", err)
	}
	if count != 3 {
		t.Fatalf("WAL clone dropped committed rows: got %d, want 3", count)
	}
}

func TestPostgresCloneAndDropSQLQuoting(t *testing.T) {
	stmt, err := buildPostgresCloneSQL("app_dev", "app_wt_feat")
	if err != nil {
		t.Fatalf("buildPostgresCloneSQL: %v", err)
	}
	want := `CREATE DATABASE "app_wt_feat" WITH TEMPLATE "app_dev";`
	if stmt != want {
		t.Fatalf("got %q, want %q", stmt, want)
	}

	badNames := []string{
		`app"; DROP DATABASE postgres;--`,
		`app-dash`,
		`1leadingdigit`,
		`has space`,
		``,
	}
	for _, bad := range badNames {
		if _, err := buildPostgresCloneSQL("app_dev", bad); err == nil {
			t.Errorf("expected invalid target error for %q", bad)
		}
		if _, err := buildPostgresCloneSQL(bad, "app_wt"); err == nil {
			t.Errorf("expected invalid source error for %q", bad)
		}
		if _, err := buildDropClonedDBSQL("postgres", bad); err == nil {
			t.Errorf("expected invalid drop error for %q", bad)
		}
	}

	for _, sys := range []string{"postgres", "template0", "template1", "mysql", "information_schema", "performance_schema", "sys"} {
		if _, err := buildDropClonedDBSQL("postgres", sys); err == nil {
			t.Errorf("expected refusal to drop system DB %q", sys)
		}
	}

	dropPG, err := buildDropClonedDBSQL("postgres", "app_wt_feat")
	if err != nil || dropPG != `DROP DATABASE IF EXISTS "app_wt_feat";` {
		t.Fatalf("unexpected postgres drop SQL: %q err=%v", dropPG, err)
	}
	dropMy, err := buildDropClonedDBSQL("mysql", "app_wt_feat")
	if err != nil || dropMy != "DROP DATABASE IF EXISTS `app_wt_feat`;" {
		t.Fatalf("unexpected mysql drop SQL: %q err=%v", dropMy, err)
	}
}

func TestMySQLInsertSQLAndReadOnlyGuards(t *testing.T) {
	sqlStr, err := buildMySQLInsertSQL("mysql", "`users`", []string{"id", "email"}, 2)
	if err != nil {
		t.Fatalf("buildMySQLInsertSQL: %v", err)
	}
	want := "INSERT INTO `users` (`id`,`email`) VALUES (?,?),(?,?)"
	if sqlStr != want {
		t.Fatalf("got %q, want %q", sqlStr, want)
	}
	if _, err := buildMySQLInsertSQL("mysql", "`users`", []string{"id;DROP"}, 1); err == nil {
		t.Fatal("expected unsafe column identifier rejection")
	}

	mgr := NewManager(nil)
	roConn := store.DBConnection{Label: "ro", Engine: "postgres", DatabaseName: "app", Env: "local", ReadOnly: true}
	if _, err := mgr.CloneDatabase(context.Background(), roConn, "", "app", "app_wt"); err == nil {
		t.Fatal("expected read-only clone rejection")
	}
	if err := mgr.DropClonedDatabase(context.Background(), roConn, "", "app_wt"); err == nil {
		t.Fatal("expected read-only drop rejection")
	}
	selfDrop := store.DBConnection{Label: "dev", Engine: "mysql", DatabaseName: "app", Env: "local"}
	if err := mgr.DropClonedDatabase(context.Background(), selfDrop, "", "app"); err == nil {
		t.Fatal("expected refusal to drop primary connection database")
	}
}

// Lightweight fake database/sql/driver connector to verify streaming MySQL schema+data clone.
type fakeMySQLConnector struct {
	state *fakeMySQLState
}

type fakeMySQLState struct {
	execLog []string
}

func (c *fakeMySQLConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeMySQLConn{state: c.state}, nil
}
func (c *fakeMySQLConnector) Driver() driver.Driver { return nil }

type fakeMySQLConn struct{ state *fakeMySQLState }

func (c *fakeMySQLConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *fakeMySQLConn) Close() error                        { return nil }
func (c *fakeMySQLConn) Begin() (driver.Tx, error)           { return &fakeMySQLTx{}, nil }
func (c *fakeMySQLConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return &fakeMySQLTx{}, nil
}

type fakeMySQLTx struct{}

func (fakeMySQLTx) Commit() error   { return nil }
func (fakeMySQLTx) Rollback() error { return nil }

func (c *fakeMySQLConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.execLog = append(c.state.execLog, query)
	return driver.RowsAffected(int64(len(args))), nil
}

func (c *fakeMySQLConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.HasPrefix(query, "SHOW FULL TABLES"):
		return &fakeRows{
			cols: []string{"Tables_in_src", "Table_type"},
			data: [][]driver.Value{{"users", "BASE TABLE"}},
		}, nil
	case strings.HasPrefix(query, "SHOW CREATE TABLE"):
		return &fakeRows{
			cols: []string{"Table", "Create Table"},
			data: [][]driver.Value{{"users", "CREATE TABLE `users` (`id` int PRIMARY KEY, `name` varchar(50))"}},
		}, nil
	case strings.HasPrefix(query, "SELECT * FROM"):
		return &fakeRows{
			cols: []string{"id", "name"},
			data: [][]driver.Value{{int64(1), []byte("alice")}, {int64(2), []byte("bob")}},
		}, nil
	default:
		return &fakeRows{}, nil
	}
}

type fakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *fakeRows) Columns() []string { return r.cols }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func TestCloneMySQLSchemaAndDataStreaming(t *testing.T) {
	srcState := &fakeMySQLState{}
	tgtState := &fakeMySQLState{}
	srcDB := sql.OpenDB(&fakeMySQLConnector{state: srcState})
	defer func() { _ = srcDB.Close() }()
	tgtDB := sql.OpenDB(&fakeMySQLConnector{state: tgtState})
	defer func() { _ = tgtDB.Close() }()

	tables, rows, err := cloneMySQLSchemaAndData(context.Background(), srcDB, tgtDB, "mysql", "app_src", "app_tgt")
	if err != nil {
		t.Fatalf("cloneMySQLSchemaAndData: %v", err)
	}
	if tables != 1 || rows != 2 {
		t.Fatalf("expected tables=1 rows=2, got tables=%d rows=%d", tables, rows)
	}

	joined := strings.Join(tgtState.execLog, "\n")
	for _, want := range []string{
		"SET FOREIGN_KEY_CHECKS = 0",
		"CREATE TABLE `users`",
		"INSERT INTO `users` (`id`,`name`) VALUES (?,?),(?,?)",
		"SET FOREIGN_KEY_CHECKS = 1",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected target exec log to contain %q, got:\n%s", want, joined)
		}
	}
}
