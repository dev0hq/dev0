package app

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

type spySecretStore struct {
	inner  store.SecretStore
	gotRef string
	gotVal string
}

func (s *spySecretStore) Set(k, v string) error { return s.inner.Set(k, v) }
func (s *spySecretStore) Delete(k string) error { return s.inner.Delete(k) }
func (s *spySecretStore) Get(k string) (string, error) {
	v, err := s.inner.Get(k)
	s.gotRef = k
	s.gotVal = v
	return v, err
}

func seedV5TestDB(t *testing.T) (store.DBConnection, store.DBConnection, store.DBConnection, *DBModule, *store.DB, *bool) {
	t.Helper()
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "v5.sqlite")

	localConn := store.DBConnection{ID: "c-local", Label: "Local SQLite", Engine: "sqlite", FilePath: dbFile, Env: "local"}
	roConn := store.DBConnection{ID: "c-ro", Label: "RO SQLite", Engine: "sqlite", FilePath: dbFile, Env: "local", ReadOnly: true}
	prodConn := store.DBConnection{ID: "c-prod", Label: "Prod SQLite", Engine: "sqlite", FilePath: dbFile, Env: "production"}

	seedMgr := db.NewManager(nil)
	defer seedMgr.ClosePools()
	if err := seedMgr.ApplyTableDDL(context.Background(), localConn, "", "", []string{
		`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE)`,
		`CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, title TEXT, FOREIGN KEY (user_id) REFERENCES users(id))`,
		`CREATE VIEW active_posts AS SELECT id, title FROM posts`,
		`CREATE TRIGGER trg_posts_touch AFTER INSERT ON posts BEGIN SELECT 1; END`,
		`INSERT INTO users (id, email) VALUES (1, 'alice@example.com')`,
		`INSERT INTO posts (id, user_id, title) VALUES (10, 1, 'hello')`,
	}); err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}

	conns := map[string]store.DBConnection{
		localConn.ID: localConn,
		roConn.ID:    roConn,
		prodConn.ID:  prodConn,
	}
	safeMode := true

	st, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mod := NewDBModule()
	if err := st.ApplyModuleMigrations("database", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	for _, c := range conns {
		if err := st.SaveDBConnection(c); err != nil {
			t.Fatalf("SaveDBConnection %s: %v", c.ID, err)
		}
	}
	if err := mod.Init(Deps{
		StopCtx: context.Background(),
		DB:      st,
		Config: func() config.Config {
			return config.Config{SafeModeDefault: safeMode}
		},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			if c, ok := conns[id]; ok {
				return c, "", nil
			}
			return store.DBConnection{}, "", os.ErrNotExist
		},
	}); err != nil {
		t.Fatalf("DBModule.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })
	return localConn, roConn, prodConn, mod, st, &safeMode
}

func TestSaveDBConnectionServerLevelAndSQLiteValidation(t *testing.T) {
	a, _ := newTestApp(t)
	dbAPI := testMod[*DBModule](t, a, "database").api

	mysqlConn, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label: "MySQL Server", Engine: "mysql", Host: "127.0.0.1", Port: 3306, Username: "root", DatabaseName: "  ",
	}, "")
	if err != nil {
		t.Fatalf("expected empty DatabaseName allowed for mysql, got: %v", err)
	}
	if mysqlConn.DatabaseName != "" {
		t.Fatalf("expected trimmed empty DatabaseName, got %q", mysqlConn.DatabaseName)
	}

	pgConn, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label: "PG Server", Engine: "postgres", Host: "127.0.0.1", Port: 5432, Username: "postgres", DatabaseName: "",
	}, "")
	if err != nil {
		t.Fatalf("expected empty DatabaseName allowed for postgres, got: %v", err)
	}
	if pgConn.DatabaseName != "" {
		t.Fatalf("expected empty DatabaseName, got %q", pgConn.DatabaseName)
	}

	if _, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label: "Bad SQLite", Engine: "sqlite", FilePath: "   ",
	}, ""); err == nil {
		t.Fatal("expected SQLite connection without FilePath to fail")
	}

	sqConn, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label: "Good SQLite", Engine: "sqlite", FilePath: filepath.Join(t.TempDir(), "ok.sqlite"),
	}, "")
	if err != nil || sqConn.ID == "" {
		t.Fatalf("expected valid SQLite connection to save, got conn=%+v err=%v", sqConn, err)
	}
}

func TestDBObjectsAndDDLRPCsAndGuards(t *testing.T) {
	localConn, roConn, prodConn, mod, _, safeMode := seedV5TestDB(t)
	api := mod.api

	dbs, err := api.ListDBDatabases(localConn.ID)
	if err != nil || len(dbs) == 0 {
		t.Fatalf("ListDBDatabases: dbs=%+v err=%v", dbs, err)
	}

	// Create/Drop database guards.
	if err := api.CreateDBDatabase(roConn.ID, "testdb", "", ""); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error on CreateDBDatabase, got %v", err)
	}
	if err := api.CreateDBDatabase(prodConn.ID, "testdb", "", ""); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("expected production error on CreateDBDatabase, got %v", err)
	}
	if err := api.CreateDBDatabaseConfirmed(localConn.ID, "testdb", "", "", false); err == nil || !strings.Contains(strings.ToLower(err.Error()), "sqlite") {
		t.Fatalf("expected SQLite unsupported error on CreateDBDatabaseConfirmed, got %v", err)
	}
	if err := api.DropDBDatabase(roConn.ID, "testdb", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error on DropDBDatabase, got %v", err)
	}
	if err := api.DropDBDatabase(prodConn.ID, "testdb", false); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("expected production error on DropDBDatabase, got %v", err)
	}

	objs, err := api.ListDBObjects(localConn.ID, "", "")
	if err != nil || len(objs) < 4 {
		t.Fatalf("ListDBObjects: expected >=4 objects, got %+v err=%v", objs, err)
	}
	ddl, err := api.GetDBObjectDDL(localConn.ID, "", "", "table", "users")
	if err != nil || !strings.Contains(ddl, "CREATE TABLE") {
		t.Fatalf("GetDBObjectDDL: ddl=%q err=%v", ddl, err)
	}
	schema, err := api.GetDBTableFullSchema(localConn.ID, "", "posts")
	if err != nil || len(schema.Columns) != 3 || len(schema.ForeignKeys) != 1 || len(schema.Triggers) != 1 {
		t.Fatalf("GetDBTableFullSchema: schema=%+v err=%v", schema, err)
	}

	stmts, err := api.PreviewTableAlterBatchSQL("sqlite", "posts", []db.TableAlterOp{
		{Kind: db.AlterOpAddColumn, Column: db.ColumnSpec{Name: "body", Type: "TEXT", Nullable: true}},
		{Kind: db.AlterOpRenameTable, NewTableName: "articles"},
	})
	if err != nil || len(stmts) != 2 {
		t.Fatalf("PreviewTableAlterBatchSQL: stmts=%+v err=%v", stmts, err)
	}

	// ApplyDBTableDDL guards: ReadOnly, prod, SafeMode.
	if err := api.ApplyDBTableDDL(roConn.ID, "", []string{"CREATE TABLE t1 (id INT)"}, true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error on ApplyDBTableDDL, got %v", err)
	}
	if err := api.ApplyDBTableDDL(prodConn.ID, "", []string{"CREATE TABLE t1 (id INT)"}, false); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("expected production error on ApplyDBTableDDL, got %v", err)
	}
	if err := api.ApplyDBTableDDL(localConn.ID, "", []string{"DROP TABLE posts"}, false); err == nil || !strings.Contains(strings.ToLower(err.Error()), "safe mode") {
		t.Fatalf("expected safe mode error on DROP TABLE, got %v", err)
	}
	if err := api.ApplyDBTableDDL(localConn.ID, "", []string{"CREATE TABLE tags (id INTEGER PRIMARY KEY, name TEXT)"}, false); err != nil {
		t.Fatalf("expected CREATE TABLE allowed under safe mode, got %v", err)
	}
	*safeMode = false
	if err := api.ApplyDBTableDDL(localConn.ID, "", []string{"ALTER TABLE tags ADD COLUMN slug TEXT"}, false); err != nil {
		t.Fatalf("expected ALTER TABLE allowed with safe mode off, got %v", err)
	}
	*safeMode = true

	// MaintainDBTables guards & ops.
	if _, err := api.MaintainDBTables(roConn.ID, "", []string{"tags"}, "drop", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error on MaintainDBTables drop, got %v", err)
	}
	if _, err := api.MaintainDBTables(prodConn.ID, "", []string{"tags"}, "truncate", false); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("expected production error on MaintainDBTables truncate, got %v", err)
	}
	if execSQL, err := api.MaintainDBTables(localConn.ID, "", []string{"tags"}, "analyze", false); err != nil || len(execSQL) != 1 {
		t.Fatalf("MaintainDBTables analyze: sql=%+v err=%v", execSQL, err)
	}
	if execSQL, err := api.MaintainDBTables(localConn.ID, "", []string{"tags"}, "check", false); err != nil || len(execSQL) != 1 {
		t.Fatalf("MaintainDBTables check: sql=%+v err=%v", execSQL, err)
	}
	if _, err := api.MaintainDBTables(localConn.ID, "", []string{"tags"}, "drop", false); err != nil {
		t.Fatalf("MaintainDBTables drop: %v", err)
	}

	// FormatDBRows.
	formatted, err := api.FormatDBRows("sqlite", "users", []string{"id", "email"}, [][]any{{1, "alice@example.com"}}, []string{"id"}, "markdown")
	if err != nil || !strings.Contains(formatted, "alice@example.com") {
		t.Fatalf("FormatDBRows markdown: out=%q err=%v", formatted, err)
	}
}

func TestDBInDatabaseRPCsAndWithDatabaseHonoring(t *testing.T) {
	localConn, roConn, prodConn, mod, st, _ := seedV5TestDB(t)
	api := mod.api

	// Existing helpers must honor db.WithDatabase (no-op on SQLite, preserves schema access).
	comp, err := api.GetDBSchemaCompletion(localConn.ID, "other_db_ignored_on_sqlite")
	if err != nil || len(comp["users"]) != 2 {
		t.Fatalf("GetDBSchemaCompletion: comp=%+v err=%v", comp, err)
	}
	fks, err := api.GetDBForeignKeys(localConn.ID, "other_db_ignored_on_sqlite", "posts")
	if err != nil || len(fks) != 1 {
		t.Fatalf("GetDBForeignKeys: fks=%+v err=%v", fks, err)
	}

	res, err := api.RunDBQueryInDatabase("q-in-db", localConn.ID, "ignored", "SELECT id, email FROM users", 10, 0, 15)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("RunDBQueryInDatabase: res=%+v err=%v", res, err)
	}
	hist, err := st.ListQueryHistory(localConn.ID, 10)
	if err != nil || len(hist) == 0 || !strings.Contains(hist[0].Statement, "SELECT id, email FROM users") {
		t.Fatalf("expected RunDBQueryInDatabase history recorded, got %+v err=%v", hist, err)
	}

	cols, err := api.DescribeDBTableInDatabase(localConn.ID, "ignored", "users")
	if err != nil || len(cols) != 2 {
		t.Fatalf("DescribeDBTableInDatabase: cols=%+v err=%v", cols, err)
	}
	er, err := api.GetDBERDiagramInDatabase(localConn.ID, "ignored")
	if err != nil || len(er.Tables) < 2 {
		t.Fatalf("GetDBERDiagramInDatabase: er=%+v err=%v", er, err)
	}
	plan, err := api.ExplainDBQueryInDatabase(localConn.ID, "ignored", "SELECT * FROM users")
	if err != nil || len(plan.Nodes) == 0 {
		t.Fatalf("ExplainDBQueryInDatabase: plan=%+v err=%v", plan, err)
	}
	if _, err := api.ExplainDBQueryInDatabase(localConn.ID, "ignored", "DELETE FROM users WHERE id = 1"); err == nil {
		t.Fatal("expected mutating query rejected by ExplainDBQueryInDatabase")
	}
	if _, err := api.ExplainDBQueryAnalyzeInDatabase(prodConn.ID, "ignored", "SELECT * FROM users", false); err == nil {
		t.Fatal("expected production ExplainDBQueryAnalyzeInDatabase blocked without confirmProd")
	}
	if planA, err := api.ExplainDBQueryAnalyzeInDatabase(localConn.ID, "ignored", "SELECT * FROM users", false); err != nil || !planA.Analyzed {
		t.Fatalf("ExplainDBQueryAnalyzeInDatabase: plan=%+v err=%v", planA, err)
	}

	// Row mutations + ReadOnly/prod guards.
	if err := api.InsertDBRowInDatabase(roConn.ID, "ignored", "users", map[string]any{"id": 2, "email": "bob@example.com"}); err == nil {
		t.Fatal("expected read-only error on InsertDBRowInDatabase")
	}
	if err := api.InsertDBRowInDatabase(localConn.ID, "ignored", "users", map[string]any{"id": 2, "email": "bob@example.com"}); err != nil {
		t.Fatalf("InsertDBRowInDatabase: %v", err)
	}
	if err := api.UpdateDBRowByKeyInDatabase(roConn.ID, "ignored", "users", map[string]any{"id": 2}, "email", "x@example.com"); err == nil {
		t.Fatal("expected read-only error on UpdateDBRowByKeyInDatabase")
	}
	if err := api.UpdateDBRowByKeyInDatabase(localConn.ID, "ignored", "users", map[string]any{"id": 2}, "email", "bobby@example.com"); err != nil {
		t.Fatalf("UpdateDBRowByKeyInDatabase: %v", err)
	}
	if err := api.DeleteDBRowByKeyInDatabase(roConn.ID, "ignored", "users", map[string]any{"id": 2}); err == nil {
		t.Fatal("expected read-only error on DeleteDBRowByKeyInDatabase")
	}
	if err := api.DeleteDBRowByKeyInDatabase(localConn.ID, "ignored", "users", map[string]any{"id": 2}); err != nil {
		t.Fatalf("DeleteDBRowByKeyInDatabase: %v", err)
	}
	if err := api.ApplyDBBatchEditsInDatabase(roConn.ID, "ignored", "users", nil, true); err == nil {
		t.Fatal("expected read-only error on ApplyDBBatchEditsInDatabase")
	}
	if err := api.ApplyDBBatchEditsInDatabase(prodConn.ID, "ignored", "users", nil, false); err == nil {
		t.Fatal("expected prod error on ApplyDBBatchEditsInDatabase")
	}
	if err := api.ApplyDBBatchEditsInDatabase(localConn.ID, "ignored", "users", []db.RowEdit{
		{Op: "insert", Values: map[string]any{"id": 3, "email": "carol@example.com"}},
	}, false); err != nil {
		t.Fatalf("ApplyDBBatchEditsInDatabase: %v", err)
	}
}

func TestDBAdminRPCsAndExportProgress(t *testing.T) {
	localConn, roConn, prodConn, mod, _, _ := seedV5TestDB(t)
	var progressEvents []db.ExportProgress
	mod.mu.Lock()
	mod.deps.EventsEmit = func(name string, data ...any) {
		if name == "db:export-progress" && len(data) > 0 {
			if p, ok := data[0].(db.ExportProgress); ok {
				progressEvents = append(progressEvents, p)
			}
		}
	}
	mod.mu.Unlock()
	api := mod.api

	sum, err := api.GetDBServerSummary(localConn.ID)
	if err != nil || sum.Engine != "sqlite" {
		t.Fatalf("GetDBServerSummary: sum=%+v err=%v", sum, err)
	}
	procs, err := api.ListDBServerProcesses(localConn.ID)
	if err != nil || procs == nil || len(procs) != 0 {
		t.Fatalf("ListDBServerProcesses: procs=%+v err=%v", procs, err)
	}
	if err := api.KillDBServerProcess(roConn.ID, "1", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only error on KillDBServerProcess, got %v", err)
	}
	if err := api.KillDBServerProcess(prodConn.ID, "1", false); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("expected prod error on KillDBServerProcess, got %v", err)
	}
	if err := api.KillDBServerProcess(localConn.ID, "1", false); err == nil || !strings.Contains(strings.ToLower(err.Error()), "sqlite") {
		t.Fatalf("expected sqlite unsupported error on KillDBServerProcess, got %v", err)
	}
	vars, err := api.ListDBServerVariables(localConn.ID, "page")
	if err != nil || len(vars) == 0 {
		t.Fatalf("ListDBServerVariables: vars=%+v err=%v", vars, err)
	}
	status, err := api.ListDBServerStatus(localConn.ID, "table_count")
	if err != nil || len(status) == 0 {
		t.Fatalf("ListDBServerStatus: status=%+v err=%v", status, err)
	}
	users, err := api.ListDBServerUsers(localConn.ID)
	if err != nil || users == nil || len(users) != 0 {
		t.Fatalf("ListDBServerUsers: users=%+v err=%v", users, err)
	}

	if _, err := api.ExportDBSQLAdvanced(localConn.ID, db.SQLExportOptions{OutPath: ""}); err == nil {
		t.Fatal("expected empty outPath rejected")
	}
	if _, err := api.ExportDBSQLAdvanced(localConn.ID, db.SQLExportOptions{OutPath: "relative/dump.sql"}); err == nil {
		t.Fatal("expected relative outPath rejected")
	}
	outPath := filepath.Join(t.TempDir(), "dump.sql")
	res, err := api.ExportDBSQLAdvanced(localConn.ID, db.SQLExportOptions{
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
		InsertBatchSize:    10,
		OutPath:            outPath,
	})
	if err != nil || res.Rows != 2 || len(progressEvents) == 0 || !progressEvents[len(progressEvents)-1].Done {
		t.Fatalf("ExportDBSQLAdvanced: res=%+v progress=%+v err=%v", res, progressEvents, err)
	}
}

func TestDBCLISubcommandsAndMCPTools(t *testing.T) {
	localConn, _, _, mod, _, _ := seedV5TestDB(t)
	var dbCmd CLICommand
	for _, cmd := range mod.CLICommands() {
		if cmd.Name == "db" {
			dbCmd = cmd
			break
		}
	}
	if dbCmd.Run == nil {
		t.Fatal("db CLI command not found")
	}
	if _, err := dbCmd.Run(nil); err != nil {
		t.Fatalf("db (default list): %v", err)
	}
	if _, err := dbCmd.Run([]string{"list"}); err != nil {
		t.Fatalf("db list: %v", err)
	}
	if _, err := dbCmd.Run([]string{"databases", localConn.ID}); err != nil {
		t.Fatalf("db databases: %v", err)
	}
	if _, err := dbCmd.Run([]string{"objects", localConn.ID}); err != nil {
		t.Fatalf("db objects: %v", err)
	}
	if _, err := dbCmd.Run([]string{"schema", localConn.ID, "posts"}); err != nil {
		t.Fatalf("db schema: %v", err)
	}
	if _, err := dbCmd.Run([]string{"processes", localConn.ID}); err != nil {
		t.Fatalf("db processes: %v", err)
	}
	if _, err := dbCmd.Run([]string{"databases"}); err == nil {
		t.Fatal("expected usage error for db databases without connId")
	}
	if _, err := dbCmd.Run([]string{"bogus"}); err == nil {
		t.Fatal("expected error for unknown db subcommand")
	}

	// Verify MCP tools are registered read-only and callable under DefaultMCPPolicy.
	for _, toolName := range []string{"db_list_databases", "db_list_objects", "db_table_schema"} {
		spec, ok := lookupMCPTool(toolName)
		if !ok || spec.mutating {
			t.Fatalf("expected read-only MCP tool %q registered, ok=%v mutating=%v", toolName, ok, spec.mutating)
		}
	}
	host := NewModuleHost(mod.deps)
	if err := host.Register(mod); err != nil {
		t.Fatalf("host.Register: %v", err)
	}
	a := &App{host: host}

	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"db_list_databases", map[string]any{"connId": localConn.ID}, "main"},
		{"db_list_objects", map[string]any{"connId": localConn.ID}, "active_posts"},
		{"db_table_schema", map[string]any{"connId": localConn.ID, "table": "posts"}, "user_id"},
	} {
		params, _ := json.Marshal(map[string]any{"name": tc.name, "arguments": tc.args})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: params})
		raw, _ := json.Marshal(resp.Result)
		if resp.Error != nil || !strings.Contains(string(raw), tc.want) || strings.Contains(string(raw), `"isError":true`) {
			t.Fatalf("MCP %s failed: resp=%+v raw=%s", tc.name, resp, string(raw))
		}
	}
	params, _ := json.Marshal(map[string]any{"name": "db_table_schema", "arguments": map[string]any{"connId": localConn.ID}})
	errResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 2, Method: "tools/call", Params: params})
	if m, _ := errResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected db_table_schema without table to return isError, got %+v", errResp)
	}
}

func TestDBFolderAndDetailedAndDraftConnectionRPCs(t *testing.T) {
	a, _ := newTestApp(t)
	dbAPI := testMod[*DBModule](t, a, "database").api

	// Folder round-trip via SaveDBConnection / ListDBConnections.
	dbFile := filepath.Join(t.TempDir(), "v51.sqlite")
	saved, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label:    "App DB",
		Engine:   "sqlite",
		FilePath: dbFile,
		Folder:   "  Client Alpha  ",
	}, "")
	if err != nil {
		t.Fatalf("SaveDBConnection with folder: %v", err)
	}
	list, err := dbAPI.ListDBConnections()
	if err != nil || len(list) != 1 || list[0].Folder != "Client Alpha" {
		t.Fatalf("expected trimmed folder 'Client Alpha', got=%+v err=%v", list, err)
	}

	// TestDBConnectionDetailed on saved SQLite connection.
	res, err := dbAPI.TestDBConnectionDetailed(saved.ID)
	if err != nil {
		t.Fatalf("TestDBConnectionDetailed: %v", err)
	}
	if !res.OK || res.Engine != "sqlite" || res.ServerVersion == "" || res.ViaSSH || res.TLSActive {
		t.Fatalf("unexpected TestDBConnectionDetailed result: %+v", res)
	}

	// TestDBConnectionDraft on unsaved SQLite connection.
	draftRes, err := dbAPI.TestDBConnectionDraft(store.DBConnection{
		Engine:   "sqlite",
		FilePath: filepath.Join(t.TempDir(), "draft.sqlite"),
	}, "")
	if err != nil || !draftRes.OK || draftRes.Engine != "sqlite" {
		t.Fatalf("TestDBConnectionDraft unsaved sqlite: res=%+v err=%v", draftRes, err)
	}

	// Validation errors.
	if _, err := dbAPI.TestDBConnectionDraft(store.DBConnection{Engine: "sqlite", FilePath: " "}, ""); err == nil {
		t.Fatal("expected draft sqlite without filePath to fail")
	}
	if _, err := dbAPI.TestDBConnectionDraft(store.DBConnection{Engine: "unknown"}, ""); err == nil {
		t.Fatal("expected draft unsupported engine to fail")
	}
	if _, err := dbAPI.TestDBConnectionDraft(store.DBConnection{Engine: "mysql", Host: "bad host/name"}, ""); err == nil {
		t.Fatal("expected draft invalid host to fail")
	}
	if _, err := dbAPI.TestDBConnectionDraft(store.DBConnection{Engine: "postgres", Host: "127.0.0.1", Port: 70000}, ""); err == nil {
		t.Fatal("expected draft invalid port to fail")
	}

	// TestDBConnectionDraft reuses saved keyring secret when password is empty and c.ID matches,
	// and wraps SSH TOFU errors cleanly without losing the typed challenge.
	existing, err := dbAPI.SaveDBConnection(store.DBConnection{
		Label:    "Secret Conn",
		Engine:   "mysql",
		Host:     "127.0.0.1",
		Port:     3306,
		Username: "root",
	}, "saved-keyring-pw")
	if err != nil {
		t.Fatalf("SaveDBConnection secret conn: %v", err)
	}
	spy := &spySecretStore{inner: a.secrets}
	mod := NewDBModule()
	if err := mod.Init(Deps{
		StopCtx: context.Background(),
		DB:      a.db,
		Secrets: spy,
		Config:  func() config.Config { return config.Config{SafeModeDefault: true} },
		DialSSH: func(_ context.Context, _ string, _ string, _ string) (net.Conn, error) {
			return nil, &ssh.ErrHostKeyUnknown{
				ChallengeID: "ch-1",
				Host:        "bastion.example.com:22",
				KeyType:     "ssh-ed25519",
				Fingerprint: "SHA256:abc",
				Authorized:  "bastion.example.com ssh-ed25519 AAAA",
			}
		},
	}); err != nil {
		t.Fatalf("mod.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	_, err = mod.api.TestDBConnectionDraft(store.DBConnection{
		ID:        existing.ID,
		Engine:    "mysql",
		Host:      "127.0.0.1",
		Port:      3306,
		Username:  "root",
		SSHHostID: "ssh-bastion",
	}, "")
	if spy.gotRef != existing.SecretRef || spy.gotVal != "saved-keyring-pw" {
		t.Fatalf("expected saved keyring secret loaded for draft test, got ref=%q val=%q (want ref=%q)", spy.gotRef, spy.gotVal, existing.SecretRef)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "TOFU_REQUIRED_JSON:") {
		t.Fatalf("expected TOFU_REQUIRED_JSON error from SSH draft test, got %v", err)
	}

	// Explicit password must override saved keyring lookup.
	spy.gotRef, spy.gotVal = "", ""
	_, err = mod.api.TestDBConnectionDraft(store.DBConnection{
		ID:        existing.ID,
		Engine:    "mysql",
		Host:      "127.0.0.1",
		Port:      3306,
		Username:  "root",
		SSHHostID: "ssh-bastion",
	}, "explicit-pw")
	if spy.gotRef != "" {
		t.Fatalf("expected keyring NOT queried when explicit password provided, got ref=%q", spy.gotRef)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "TOFU_REQUIRED_JSON:") {
		t.Fatalf("expected TOFU_REQUIRED_JSON error with explicit password, got %v", err)
	}
}
