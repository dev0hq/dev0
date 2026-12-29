package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// DatabaseInfo summarizes a database/catalog discovered on a server connection.
type DatabaseInfo struct {
	Name       string `json:"name"`
	Charset    string `json:"charset,omitempty"`
	Collation  string `json:"collation,omitempty"`
	SizeBytes  int64  `json:"sizeBytes"`
	TableCount int    `json:"tableCount"`
	IsSystem   bool   `json:"isSystem,omitempty"`
	Path       string `json:"path,omitempty"`
}

var (
	mysqlSystemDBs = map[string]bool{
		"information_schema": true,
		"mysql":              true,
		"performance_schema": true,
		"sys":                true,
	}
	pgTemplateSystemDBs = map[string]bool{
		"template0": true,
		"template1": true,
	}
	dropBlockedSystemDBs = map[string]bool{
		"mysql":              true,
		"information_schema": true,
		"performance_schema": true,
		"sys":                true,
		"postgres":           true,
		"template0":          true,
		"template1":          true,
		"master":             true,
		"tempdb":             true,
		"model":              true,
		"msdb":               true,
	}
	charsetRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	collationRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

func ensureDBCtx(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, timeout)
}

// ListDatabases lists databases on the connected MySQL, Postgres, or SQLite server.
func (m *Manager) ListDatabases(ctx context.Context, conn store.DBConnection, password string) ([]DatabaseInfo, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 10*time.Second)
	defer cancel()

	out, err := listDatabasesWithHandle(ctx, handle, conn.Engine)
	if err != nil {
		return nil, scrubErrSecret(err, password)
	}
	return out, nil
}

func listDatabasesWithHandle(ctx context.Context, handle *sql.DB, engine string) ([]DatabaseInfo, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "mysql", "mariadb":
		return listMySQLDatabases(ctx, handle)
	case "postgres":
		return listPostgresDatabases(ctx, handle)
	case "sqlite":
		return listSQLiteDatabases(ctx, handle)
	case "mssql":
		return listMSSQLDatabases(ctx, handle)
	default:
		return nil, fmt.Errorf("unsupported database engine %q", engine)
	}
}

func listMySQLDatabases(ctx context.Context, handle *sql.DB) ([]DatabaseInfo, error) {
	const q = `
		SELECT s.SCHEMA_NAME,
		       COALESCE(s.DEFAULT_CHARACTER_SET_NAME, ''),
		       COALESCE(s.DEFAULT_COLLATION_NAME, ''),
		       COALESCE(t.table_count, 0),
		       COALESCE(t.size_bytes, 0)
		FROM information_schema.SCHEMATA s
		LEFT JOIN (
			SELECT TABLE_SCHEMA,
			       COUNT(*) AS table_count,
			       COALESCE(SUM(data_length + index_length), 0) AS size_bytes
			FROM information_schema.TABLES
			GROUP BY TABLE_SCHEMA
		) t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
		ORDER BY s.SCHEMA_NAME`
	rows, err := handle.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]DatabaseInfo, 0)
	for rows.Next() {
		var info DatabaseInfo
		if err := rows.Scan(&info.Name, &info.Charset, &info.Collation, &info.TableCount, &info.SizeBytes); err != nil {
			return nil, err
		}
		info.IsSystem = mysqlSystemDBs[strings.ToLower(info.Name)]
		out = append(out, info)
	}
	return out, rows.Err()
}

func listPostgresDatabases(ctx context.Context, handle *sql.DB) ([]DatabaseInfo, error) {
	const q = `
		SELECT datname,
		       COALESCE(pg_encoding_to_char(encoding), ''),
		       COALESCE(datcollate, ''),
		       COALESCE(pg_database_size(datname), 0)
		FROM pg_database
		WHERE datistemplate = false
		ORDER BY datname`
	rows, err := handle.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]DatabaseInfo, 0)
	for rows.Next() {
		var info DatabaseInfo
		if err := rows.Scan(&info.Name, &info.Charset, &info.Collation, &info.SizeBytes); err != nil {
			return nil, err
		}
		info.IsSystem = pgTemplateSystemDBs[strings.ToLower(info.Name)]
		out = append(out, info)
	}
	return out, rows.Err()
}

func listSQLiteDatabases(ctx context.Context, handle *sql.DB) ([]DatabaseInfo, error) {
	type rawDB struct {
		name string
		path string
	}
	raws := make([]rawDB, 0, 2)
	if err := func() error {
		rows, err := handle.QueryContext(ctx, `PRAGMA database_list`)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var seq int
			var name, file string
			if err := rows.Scan(&seq, &name, &file); err != nil {
				return err
			}
			raws = append(raws, rawDB{name: name, path: file})
		}
		return rows.Err()
	}(); err != nil {
		return nil, err
	}

	out := make([]DatabaseInfo, 0, len(raws))
	for _, r := range raws {
		info := DatabaseInfo{
			Name:     r.name,
			Path:     r.path,
			IsSystem: strings.EqualFold(r.name, "temp"),
		}
		if r.path != "" {
			if st, err := os.Stat(r.path); err == nil && !st.IsDir() {
				info.SizeBytes = st.Size()
			}
		}
		if qName, err := quoteIdent("sqlite", r.name); err == nil {
			var count int
			q := fmt.Sprintf(`SELECT COUNT(*) FROM %s.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%%'`, qName)
			if err := handle.QueryRowContext(ctx, q).Scan(&count); err == nil {
				info.TableCount = count
			}
		}
		out = append(out, info)
	}
	return out, nil
}

// CreateDatabaseWithOptions creates a new database with optional charset/collation
// using strict identifier and option validation. Rejected on read-only connections and SQLite.
func (m *Manager) CreateDatabaseWithOptions(ctx context.Context, conn store.DBConnection, password, name, charset, collation string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return err
	}
	if eng == "sqlite" {
		return fmt.Errorf("SQLite does not support CREATE DATABASE; create a new .sqlite file connection instead")
	}
	stmt, err := buildCreateDatabaseSQL(eng, name, charset, collation)
	if err != nil {
		return err
	}

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 15*time.Second)
	defer cancel()

	if _, err := handle.ExecContext(ctx, stmt); err != nil {
		return scrubErrSecret(err, password)
	}
	return nil
}

func buildCreateDatabaseSQL(eng, name, charset, collation string) (string, error) {
	qName, err := quoteIdent(eng, strings.TrimSpace(name))
	if err != nil {
		return "", err
	}
	cs := strings.TrimSpace(charset)
	if cs != "" && !charsetRe.MatchString(cs) {
		return "", fmt.Errorf("invalid charset %q", charset)
	}
	col := strings.TrimSpace(collation)
	if col != "" && !collationRe.MatchString(col) {
		return "", fmt.Errorf("invalid collation %q", collation)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "CREATE DATABASE %s", qName)
	switch eng {
	case "mysql", "mariadb":
		if cs != "" {
			fmt.Fprintf(&b, " CHARACTER SET %s", cs)
		}
		if col != "" {
			fmt.Fprintf(&b, " COLLATE %s", col)
		}
	case "postgres":
		if cs != "" {
			fmt.Fprintf(&b, " ENCODING '%s'", cs)
		}
		if col != "" {
			fmt.Fprintf(&b, " LC_COLLATE '%s'", col)
		}
	case "mssql":
		if cs != "" {
			return "", fmt.Errorf("MSSQL does not support CHARACTER SET on CREATE DATABASE; specify a collation instead")
		}
		if col != "" {
			fmt.Fprintf(&b, " COLLATE %s", col)
		}
	default:
		return "", fmt.Errorf("unsupported database engine %q", eng)
	}
	b.WriteByte(';')
	return b.String(), nil
}

// DropDatabase drops a non-system database after strict validation and quoting.
// Refused on read-only connections, SQLite, and protected system databases.
func (m *Manager) DropDatabase(ctx context.Context, conn store.DBConnection, password, name string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	eng, err := normalizeDDLEngine(conn.Engine)
	if err != nil {
		return err
	}
	if eng == "sqlite" {
		return fmt.Errorf("SQLite does not support DROP DATABASE")
	}
	trimmed := strings.TrimSpace(name)
	if dropBlockedSystemDBs[strings.ToLower(trimmed)] {
		return fmt.Errorf("refusing to drop system database %q", trimmed)
	}
	qName, err := quoteIdent(eng, trimmed)
	if err != nil {
		return err
	}

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 15*time.Second)
	defer cancel()

	if _, err := handle.ExecContext(ctx, "DROP DATABASE "+qName+";"); err != nil {
		return scrubErrSecret(err, password)
	}
	return nil
}
