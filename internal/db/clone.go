package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxSQLiteCloneBytes = 2 << 30 // 2 GiB streaming clone safety cap
	mysqlCloneBatchSize = 100     // rows per batched INSERT
	mysqlCloneTimeout   = 2 * time.Minute
)

// CloneResult describes an isolated database clone created for a branch worktree stack.
type CloneResult struct {
	Engine     string `json:"engine"`
	SourceDB   string `json:"sourceDb"`
	TargetDB   string `json:"targetDb"`
	TargetPath string `json:"targetPath,omitempty"`
	Tables     int    `json:"tables,omitempty"`
	Rows       int64  `json:"rows,omitempty"`
}

// IsProdEnv reports whether env designates a production environment (fail-closed).
func IsProdEnv(env string) bool {
	low := strings.ToLower(strings.TrimSpace(env))
	if low == "" {
		return false
	}
	return low == "prod" ||
		low == "production" ||
		low == "live" ||
		strings.HasPrefix(low, "prod-") ||
		strings.HasPrefix(low, "prod_") ||
		strings.HasPrefix(low, "production-") ||
		strings.HasPrefix(low, "production_") ||
		strings.HasPrefix(low, "live-") ||
		strings.HasPrefix(low, "live_")
}

func refuseProdConn(action string, conn store.DBConnection) error {
	if IsProdEnv(conn.Env) {
		return fmt.Errorf("refusing to %s on production connection %q (env=%q)", action, conn.Label, conn.Env)
	}
	return nil
}

func validateSQLitePathForClone(p, label string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", fmt.Errorf("SQLite %s path is required", label)
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		return "", fmt.Errorf("SQLite %s path must be a filesystem path, not a file: URI", label)
	}
	if strings.ContainsAny(trimmed, "?#\x00") {
		return "", fmt.Errorf("SQLite %s path contains disallowed URI characters", label)
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", fmt.Errorf("resolve SQLite %s path: %w", label, err)
	}
	return abs, nil
}

func canonicalSQLiteCompare(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(resolved)
	}
	if runtime.GOOS == "windows" {
		clean = strings.ToLower(clean)
	}
	return clean
}

// CloneSQLiteFile creates a WAL-safe, atomic snapshot clone of a SQLite database using VACUUM INTO.
// The snapshot captures committed transactions from both the main database and any active -wal sidecar
// without mutating or checkpointing the source, applies 0600 permissions, and atomically renames into place.
func CloneSQLiteFile(srcPath, dstPath string) error {
	srcAbs, err := validateSQLitePathForClone(srcPath, "source")
	if err != nil {
		return err
	}
	dstAbs, err := validateSQLitePathForClone(dstPath, "target")
	if err != nil {
		return err
	}
	if canonicalSQLiteCompare(srcAbs) == canonicalSQLiteCompare(dstAbs) {
		return fmt.Errorf("refusing to clone SQLite database onto itself")
	}

	info, err := os.Stat(srcAbs)
	if err != nil {
		return fmt.Errorf("stat source SQLite file: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("source SQLite path %q is a directory", srcPath)
	}
	totalSize := info.Size()
	if walInfo, werr := os.Stat(srcAbs + "-wal"); werr == nil && !walInfo.IsDir() {
		totalSize += walInfo.Size()
	}
	if totalSize > maxSQLiteCloneBytes {
		return fmt.Errorf("source SQLite file exceeds %d byte clone limit", maxSQLiteCloneBytes)
	}

	dstDir := filepath.Dir(dstAbs)
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return fmt.Errorf("create target directory: %w", err)
	}

	tmp, err := os.CreateTemp(dstDir, ".sqlite-clone.tmp-*")
	if err != nil {
		return fmt.Errorf("create temp clone file: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp clone placeholder: %w", err)
	}
	// VACUUM INTO requires the target path not to exist yet.
	if err := os.Remove(tmpName); err != nil {
		return fmt.Errorf("prepare temp clone path: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
			_ = os.Remove(tmpName + "-wal")
			_ = os.Remove(tmpName + "-shm")
		}
	}()

	srcURI, err := buildSQLiteURI(srcAbs, false)
	if err != nil {
		return err
	}
	srcDB, err := sql.Open("sqlite", srcURI)
	if err != nil {
		return fmt.Errorf("open source SQLite database: %w", err)
	}
	srcDB.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), mysqlCloneTimeout)
	defer cancel()

	// VACUUM INTO produces a self-contained snapshot including committed WAL frames.
	_, vacErr := srcDB.ExecContext(ctx, "VACUUM INTO ?", tmpName)
	closeErr := srcDB.Close()
	if vacErr != nil {
		return fmt.Errorf("vacuum clone SQLite database: %w", vacErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close source SQLite database: %w", closeErr)
	}

	outInfo, err := os.Stat(tmpName)
	if err != nil {
		return fmt.Errorf("stat cloned SQLite file: %w", err)
	}
	if outInfo.Size() > maxSQLiteCloneBytes {
		return fmt.Errorf("cloned SQLite file exceeds %d byte clone limit", maxSQLiteCloneBytes)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("chmod temp clone file: %w", err)
	}
	if err := os.Rename(tmpName, dstAbs); err != nil {
		return fmt.Errorf("commit cloned SQLite file: %w", err)
	}
	cleanup = false
	_ = os.Remove(dstAbs + "-wal")
	_ = os.Remove(dstAbs + "-shm")
	return nil
}

// DropSQLiteClone deletes a cloned SQLite file while refusing to remove sourcePath or directories.
func DropSQLiteClone(clonePath, sourcePath string) error {
	cloneAbs, err := validateSQLitePathForClone(clonePath, "clone")
	if err != nil {
		return err
	}
	if strings.TrimSpace(sourcePath) != "" {
		srcAbs, serr := validateSQLitePathForClone(sourcePath, "source")
		if serr != nil {
			return serr
		}
		if canonicalSQLiteCompare(cloneAbs) == canonicalSQLiteCompare(srcAbs) {
			return fmt.Errorf("refusing to drop source SQLite database")
		}
	}
	low := strings.ToLower(cloneAbs)
	if !strings.HasSuffix(low, ".sqlite") && !strings.HasSuffix(low, ".sqlite3") && !strings.HasSuffix(low, ".db") {
		return fmt.Errorf("refusing to remove non-SQLite file %q", filepath.Base(cloneAbs))
	}
	info, err := os.Stat(cloneAbs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("refusing to remove directory %q", cloneAbs)
	}
	// Remove main clone file plus any WAL/SHM sidecars if present.
	if err := os.Remove(cloneAbs); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(cloneAbs + "-wal")
	_ = os.Remove(cloneAbs + "-shm")
	return nil
}

// CloneDatabase creates an isolated clone of sourceDB as targetDB.
// Production connections are strictly refused (fail-closed, no override).
func (m *Manager) CloneDatabase(ctx context.Context, conn store.DBConnection, password, sourceDB, targetDB string) (CloneResult, error) {
	if err := refuseProdConn("clone database", conn); err != nil {
		return CloneResult{}, err
	}
	eng := strings.ToLower(strings.TrimSpace(conn.Engine))
	if eng == "sqlite" {
		srcPath := strings.TrimSpace(sourceDB)
		if srcPath == "" {
			srcPath = strings.TrimSpace(conn.FilePath)
		}
		if err := CloneSQLiteFile(srcPath, targetDB); err != nil {
			return CloneResult{}, err
		}
		return CloneResult{
			Engine:     "sqlite",
			SourceDB:   srcPath,
			TargetDB:   filepath.Base(targetDB),
			TargetPath: targetDB,
		}, nil
	}

	if conn.ReadOnly {
		return CloneResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	src := strings.TrimSpace(sourceDB)
	if src == "" {
		src = strings.TrimSpace(conn.DatabaseName)
	}
	tgt := strings.TrimSpace(targetDB)
	if src == "" || tgt == "" {
		return CloneResult{}, fmt.Errorf("source and target database names are required")
	}
	if strings.EqualFold(src, tgt) {
		return CloneResult{}, fmt.Errorf("refusing to clone database %q onto itself", src)
	}
	if dropBlockedSystemDBs[strings.ToLower(tgt)] {
		return CloneResult{}, fmt.Errorf("refusing to clone into system database %q", tgt)
	}

	switch eng {
	case "postgres":
		return m.clonePostgres(ctx, conn, password, src, tgt)
	case "mysql", "mariadb":
		return m.cloneMySQL(ctx, conn, password, eng, src, tgt)
	default:
		return CloneResult{}, fmt.Errorf("unsupported database engine %q for clone", conn.Engine)
	}
}

// DropClonedDatabase removes a previously cloned non-system database.
// Production connections and source databases are strictly refused (fail-closed).
func (m *Manager) DropClonedDatabase(ctx context.Context, conn store.DBConnection, password, targetDB string) error {
	if err := refuseProdConn("drop cloned database", conn); err != nil {
		return err
	}
	eng := strings.ToLower(strings.TrimSpace(conn.Engine))
	if eng == "sqlite" {
		return DropSQLiteClone(targetDB, conn.FilePath)
	}
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	tgt := strings.TrimSpace(targetDB)
	if tgt == "" {
		return fmt.Errorf("target database name is required")
	}
	if conn.DatabaseName != "" && strings.EqualFold(tgt, strings.TrimSpace(conn.DatabaseName)) {
		return fmt.Errorf("refusing to drop primary connection database %q", tgt)
	}
	stmt, err := buildDropClonedDBSQL(eng, tgt)
	if err != nil {
		return err
	}

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 20*time.Second)
	defer cancel()

	if _, err := handle.ExecContext(ctx, stmt); err != nil {
		return scrubErrSecret(err, password)
	}
	return nil
}

func buildPostgresCloneSQL(sourceDB, targetDB string) (string, error) {
	qSrc, err := quoteIdent("postgres", sourceDB)
	if err != nil {
		return "", fmt.Errorf("invalid source database: %w", err)
	}
	qTgt, err := quoteIdent("postgres", targetDB)
	if err != nil {
		return "", fmt.Errorf("invalid target database: %w", err)
	}
	return fmt.Sprintf("CREATE DATABASE %s WITH TEMPLATE %s;", qTgt, qSrc), nil
}

func buildDropClonedDBSQL(engine, targetDB string) (string, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", err
	}
	if eng == "sqlite" {
		return "", fmt.Errorf("SQLite does not support DROP DATABASE")
	}
	trimmed := strings.TrimSpace(targetDB)
	if dropBlockedSystemDBs[strings.ToLower(trimmed)] {
		return "", fmt.Errorf("refusing to drop system database %q", trimmed)
	}
	qTgt, err := quoteIdent(eng, trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid target database: %w", err)
	}
	return fmt.Sprintf("DROP DATABASE IF EXISTS %s;", qTgt), nil
}

func (m *Manager) clonePostgres(ctx context.Context, conn store.DBConnection, password, sourceDB, targetDB string) (CloneResult, error) {
	stmt, err := buildPostgresCloneSQL(sourceDB, targetDB)
	if err != nil {
		return CloneResult{}, err
	}
	// Connect to maintenance DB ("postgres") when the primary DB matches sourceDB so
	// PostgreSQL does not reject TEMPLATE because of our own open session.
	adminConn := conn
	if strings.EqualFold(strings.TrimSpace(adminConn.DatabaseName), sourceDB) {
		adminConn.DatabaseName = "postgres"
	}
	handle, release, err := m.acquire(adminConn, password)
	if err != nil {
		return CloneResult{}, scrubErrSecret(err, password)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 60*time.Second)
	defer cancel()

	if _, err := handle.ExecContext(ctx, stmt); err != nil {
		return CloneResult{}, scrubErrSecret(err, password)
	}
	return CloneResult{
		Engine:   "postgres",
		SourceDB: sourceDB,
		TargetDB: targetDB,
	}, nil
}

func (m *Manager) cloneMySQL(ctx context.Context, conn store.DBConnection, password, eng, sourceDB, targetDB string) (CloneResult, error) {
	if _, err := quoteIdent(eng, sourceDB); err != nil {
		return CloneResult{}, fmt.Errorf("invalid source database: %w", err)
	}
	qTgtDB, err := quoteIdent(eng, targetDB)
	if err != nil {
		return CloneResult{}, fmt.Errorf("invalid target database: %w", err)
	}

	adminConn := conn
	adminConn.DatabaseName = sourceDB
	srcHandle, releaseSrc, err := m.acquire(adminConn, password)
	if err != nil {
		return CloneResult{}, scrubErrSecret(err, password)
	}
	defer releaseSrc()

	ctx, cancel := ensureDBCtx(ctx, mysqlCloneTimeout)
	defer cancel()

	if _, err := srcHandle.ExecContext(ctx, "CREATE DATABASE "+qTgtDB+";"); err != nil {
		return CloneResult{}, scrubErrSecret(err, password)
	}

	tgtConn := WithDatabase(conn, targetDB)
	tgtHandle, releaseTgt, err := m.acquire(tgtConn, password)
	if err != nil {
		_, _ = srcHandle.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+qTgtDB+";")
		return CloneResult{}, scrubErrSecret(err, password)
	}
	defer releaseTgt()

	tables, rows, err := cloneMySQLSchemaAndData(ctx, srcHandle, tgtHandle, eng, sourceDB, targetDB)
	if err != nil {
		_, _ = srcHandle.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+qTgtDB+";")
		return CloneResult{}, scrubErrSecret(err, password)
	}
	return CloneResult{
		Engine:   eng,
		SourceDB: sourceDB,
		TargetDB: targetDB,
		Tables:   tables,
		Rows:     rows,
	}, nil
}

func cloneMySQLSchemaAndData(ctx context.Context, srcHandle, tgtHandle *sql.DB, eng, sourceDB, targetDB string) (int, int64, error) {
	qSrcDB, err := quoteIdent(eng, sourceDB)
	if err != nil {
		return 0, 0, err
	}
	if _, err := quoteIdent(eng, targetDB); err != nil {
		return 0, 0, err
	}

	tables, err := listMySQLBaseTables(ctx, srcHandle, qSrcDB)
	if err != nil {
		return 0, 0, err
	}

	tgtConn, err := tgtHandle.Conn(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tgtConn.Close() }()

	_, _ = tgtConn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0")
	defer func() {
		_, _ = tgtConn.ExecContext(context.Background(), "SET FOREIGN_KEY_CHECKS = 1")
	}()

	var totalRows int64
	for _, tbl := range tables {
		qTbl, err := quoteIdent(eng, tbl)
		if err != nil {
			return 0, 0, err
		}
		createSQL, err := queryMySQLCreateSQL(ctx, srcHandle, qSrcDB+"."+qTbl)
		if err != nil {
			return 0, 0, fmt.Errorf("read DDL for %s: %w", tbl, err)
		}
		if _, err := tgtConn.ExecContext(ctx, createSQL); err != nil {
			return 0, 0, fmt.Errorf("create table %s: %w", tbl, err)
		}
		copied, err := streamCopyMySQLTable(ctx, srcHandle, tgtConn, eng, qSrcDB+"."+qTbl, qTbl)
		if err != nil {
			return 0, 0, fmt.Errorf("copy rows for %s: %w", tbl, err)
		}
		totalRows += copied
	}
	return len(tables), totalRows, nil
}

func listMySQLBaseTables(ctx context.Context, handle *sql.DB, qSrcDB string) ([]string, error) {
	rows, err := handle.QueryContext(ctx, "SHOW FULL TABLES FROM "+qSrcDB+" WHERE Table_type = 'BASE TABLE'")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, nil
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}

	var tables []string
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		name := sqlAnyString(vals[0])
		if name != "" {
			tables = append(tables, name)
		}
	}
	return tables, rows.Err()
}

func buildMySQLInsertSQL(eng, qTbl string, cols []string, rowCount int) (string, error) {
	if len(cols) == 0 || rowCount <= 0 {
		return "", fmt.Errorf("cannot build INSERT with %d columns and %d rows", len(cols), rowCount)
	}
	qCols := make([]string, len(cols))
	placeholders := make([]string, len(cols))
	for i, c := range cols {
		qc, err := quoteIdent(eng, c)
		if err != nil {
			return "", err
		}
		qCols[i] = qc
		placeholders[i] = "?"
	}
	tuple := "(" + strings.Join(placeholders, ",") + ")"
	tuples := make([]string, rowCount)
	for i := range tuples {
		tuples[i] = tuple
	}
	return fmt.Sprintf("INSERT INTO %s (%s) VALUES %s", qTbl, strings.Join(qCols, ","), strings.Join(tuples, ",")), nil
}

func streamCopyMySQLTable(ctx context.Context, srcHandle *sql.DB, tgtConn *sql.Conn, eng, qSrcTbl, qTgtTbl string) (int64, error) {
	rows, err := srcHandle.QueryContext(ctx, "SELECT * FROM "+qSrcTbl)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	if len(cols) == 0 {
		return 0, nil
	}

	tx, err := tgtConn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	batch := make([]any, 0, mysqlCloneBatchSize*len(cols))
	batchRows := 0
	var total int64

	flush := func() error {
		if batchRows == 0 {
			return nil
		}
		stmt, err := buildMySQLInsertSQL(eng, qTgtTbl, cols, batchRows)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, stmt, batch...); err != nil {
			return err
		}
		total += int64(batchRows)
		batch = batch[:0]
		batchRows = 0
		return nil
	}

	scanVals := make([]any, len(cols))
	scanPtrs := make([]any, len(cols))
	for i := range scanVals {
		scanPtrs[i] = &scanVals[i]
	}

	for rows.Next() {
		if err := rows.Scan(scanPtrs...); err != nil {
			return 0, err
		}
		for _, v := range scanVals {
			if b, ok := v.([]byte); ok {
				cp := make([]byte, len(b))
				copy(cp, b)
				batch = append(batch, cp)
			} else {
				batch = append(batch, v)
			}
		}
		batchRows++
		if batchRows >= mysqlCloneBatchSize {
			if err := flush(); err != nil {
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if err := flush(); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	committed = true
	return total, nil
}
