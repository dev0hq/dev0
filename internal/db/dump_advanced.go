package db

import (
	"bufio"
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultInsertBatchSize = 100
	minInsertBatchSize     = 1
	maxInsertBatchSize     = 1000
)

// SQLExportOptions configures pure-Go streaming SQL schema and data dumps.
type SQLExportOptions struct {
	Database           string   `json:"database,omitempty"`
	Tables             []string `json:"tables,omitempty"`
	IncludeCreateDB    bool     `json:"includeCreateDb"`
	IncludeDropTable   bool     `json:"includeDropTable"`
	IncludeCreateTable bool     `json:"includeCreateTable"`
	IncludeTruncate    bool     `json:"includeTruncate"`
	IncludeData        bool     `json:"includeData"`
	InsertBatchSize    int      `json:"insertBatchSize"`
	Gzip               bool     `json:"gzip"`
	OutPath            string   `json:"outPath"`
}

type rawCountingWriter struct {
	w     io.Writer
	bytes int64
}

func (c *rawCountingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.bytes += int64(n)
	return n, err
}

func normalizeInsertBatchSize(n int) int {
	if n <= 0 {
		return defaultInsertBatchSize
	}
	if n < minInsertBatchSize {
		return minInsertBatchSize
	}
	if n > maxInsertBatchSize {
		return maxInsertBatchSize
	}
	return n
}

func listBaseTablesForDump(ctx context.Context, handle *sql.DB, engine string) ([]string, error) {
	switch engine {
	case "sqlite":
		rows, err := handle.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make([]string, 0)
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	case "mysql", "mariadb":
		rows, err := handle.QueryContext(
			ctx,
			`SELECT table_name FROM information_schema.tables
			 WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'
			 ORDER BY table_name`,
		)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make([]string, 0)
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return nil, err
			}
			out = append(out, name)
		}
		return out, rows.Err()
	case "postgres":
		q := fmt.Sprintf(
			`SELECT table_schema, table_name FROM information_schema.tables
			 WHERE table_schema %s AND table_type = 'BASE TABLE'
			 ORDER BY CASE WHEN table_schema = 'public' THEN 0 ELSE 1 END, table_schema, table_name`,
			fmt.Sprintf(pgUserSchemaFilter, "table_schema", "table_schema"),
		)
		rows, err := handle.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		out := make([]string, 0)
		for rows.Next() {
			var schemaName, tableName string
			if err := rows.Scan(&schemaName, &tableName); err != nil {
				return nil, err
			}
			out = append(out, formatPGQualifiedTable(schemaName, tableName))
		}
		return out, rows.Err()
	default:
		return nil, fmt.Errorf("unsupported database engine %q", engine)
	}
}

// ExportSQLAdvanced writes a pure-Go streaming SQL dump for SQLite, MySQL, or Postgres
// with batched multi-row INSERTs, optional DDL/truncate statements, and optional gzip compression.
// Output is written atomically via a temp file in the destination directory and renamed into place.
func (m *Manager) ExportSQLAdvanced(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	opts SQLExportOptions,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	eng := strings.ToLower(strings.TrimSpace(conn.Engine))
	switch eng {
	case "sqlite", "mysql", "mariadb", "postgres":
	default:
		return ExportResult{}, fmt.Errorf("unsupported database engine %q", conn.Engine)
	}
	if strings.ContainsAny(opts.OutPath, "\x00\r\n") || strings.TrimSpace(opts.OutPath) == "" {
		return ExportResult{}, fmt.Errorf("invalid export output path")
	}
	cleanOut := filepath.Clean(strings.TrimSpace(opts.OutPath))
	dir := filepath.Dir(cleanOut)
	info, err := os.Stat(dir)
	if err != nil {
		return ExportResult{}, fmt.Errorf("export destination directory: %w", err)
	}
	if !info.IsDir() {
		return ExportResult{}, fmt.Errorf("export destination parent is not a directory")
	}

	connCopy := conn
	if eng != "sqlite" && strings.TrimSpace(opts.Database) != "" {
		connCopy.DatabaseName = strings.TrimSpace(opts.Database)
	}

	// Validate any caller-supplied table names before acquiring/creating files.
	selectedTables := make([]string, 0, len(opts.Tables))
	for _, t := range opts.Tables {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		if _, qerr := quoteTableIdent(eng, trimmed); qerr != nil {
			return ExportResult{}, qerr
		}
		selectedTables = append(selectedTables, trimmed)
	}

	handle, release, err := m.acquire(connCopy, password)
	if err != nil {
		return ExportResult{}, scrubErrSecret(err, password)
	}
	defer release()

	tables := selectedTables
	if len(tables) == 0 {
		tables, err = listBaseTablesForDump(ctx, handle, eng)
		if err != nil {
			return ExportResult{}, scrubErrSecret(err, password)
		}
	}

	batchSize := normalizeInsertBatchSize(opts.InsertBatchSize)
	formatName := "sql"
	if opts.Gzip {
		formatName = "sql.gz"
	}

	start := time.Now()
	tmp, err := os.CreateTemp(dir, ".dev0-sqldump-*.tmp")
	if err != nil {
		return ExportResult{}, fmt.Errorf("create temp dump file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}

	fileCW := &rawCountingWriter{w: tmp}
	var (
		gzw *gzip.Writer
		bw  *bufio.Writer
	)
	if opts.Gzip {
		gzw = gzip.NewWriter(fileCW)
		bw = bufio.NewWriterSize(gzw, exportBufSize)
	} else {
		bw = bufio.NewWriterSize(fileCW, exportBufSize)
	}
	cw := &countingWriter{bw: bw}

	var totalRows int64
	emit := func(done bool) {
		if onProgress == nil {
			return
		}
		byteCount := cw.bytes
		if opts.Gzip {
			byteCount = fileCW.bytes
		}
		onProgress(ExportProgress{
			Rows:    totalRows,
			Bytes:   byteCount,
			Format:  formatName,
			OutPath: cleanOut,
			Done:    done,
		})
	}

	abort := func(cause error) (ExportResult, error) {
		if gzw != nil {
			_ = gzw.Close()
		}
		_ = tmp.Close()
		return ExportResult{}, scrubErrSecret(cause, password)
	}

	dbLabel := connCopy.DatabaseName
	if eng == "sqlite" && dbLabel == "" {
		dbLabel = filepath.Base(connCopy.FilePath)
	}
	if _, err := fmt.Fprintf(cw, "-- dev0 SQL dump (%s)\n-- database: %s\n-- generated: %s\n\n",
		eng,
		sanitizeSQLComment(dbLabel),
		time.Now().UTC().Format(time.RFC3339),
	); err != nil {
		return abort(err)
	}

	if opts.IncludeCreateDB && eng != "sqlite" && strings.TrimSpace(connCopy.DatabaseName) != "" {
		qDB, qerr := quoteIdent(eng, strings.TrimSpace(connCopy.DatabaseName))
		if qerr != nil {
			return abort(qerr)
		}
		switch eng {
		case "mysql", "mariadb":
			if _, err := fmt.Fprintf(cw, "CREATE DATABASE IF NOT EXISTS %s;\nUSE %s;\n\n", qDB, qDB); err != nil {
				return abort(err)
			}
		case "postgres":
			if _, err := fmt.Fprintf(cw, "CREATE DATABASE %s;\n\n", qDB); err != nil {
				return abort(err)
			}
		}
	}

	for _, tbl := range tables {
		if err := ctx.Err(); err != nil {
			return abort(err)
		}
		n, terr := dumpSingleTableSQL(ctx, handle, eng, tbl, opts, batchSize, cw, func(delta int64) {
			totalRows += delta
			emit(false)
		})
		if terr != nil {
			return abort(terr)
		}
		totalRows += n
	}

	if err := bw.Flush(); err != nil {
		return abort(err)
	}
	if gzw != nil {
		if err := gzw.Close(); err != nil {
			return abort(err)
		}
	}
	if err := tmp.Sync(); err != nil {
		return abort(err)
	}
	if err := tmp.Close(); err != nil {
		return ExportResult{}, err
	}
	if err := os.Rename(tmpName, cleanOut); err != nil {
		return ExportResult{}, err
	}
	cleanup = false

	writtenBytes := fileCW.bytes
	if !opts.Gzip {
		writtenBytes = cw.bytes
	}
	emit(true)

	return ExportResult{
		OutPath:    cleanOut,
		Format:     formatName,
		Rows:       totalRows,
		Bytes:      writtenBytes,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

func dumpSingleTableSQL(
	ctx context.Context,
	handle *sql.DB,
	engine string,
	table string,
	opts SQLExportOptions,
	batchSize int,
	cw *countingWriter,
	onChunk func(delta int64),
) (int64, error) {
	qTbl, err := quoteTableIdent(engine, table)
	if err != nil {
		return 0, err
	}
	if _, err := fmt.Fprintf(cw, "-- Table: %s\n", sanitizeSQLComment(table)); err != nil {
		return 0, err
	}
	if opts.IncludeDropTable {
		if _, err := fmt.Fprintf(cw, "DROP TABLE IF EXISTS %s;\n", qTbl); err != nil {
			return 0, err
		}
	}
	if opts.IncludeCreateTable {
		ddl, derr := getTableDDLWithHandle(ctx, handle, engine, table)
		if derr != nil {
			return 0, derr
		}
		stmt := strings.TrimSpace(ddl.CreateSQL)
		if stmt != "" {
			if !strings.HasSuffix(stmt, ";") {
				stmt += ";"
			}
			if _, err := cw.WriteString(stmt + "\n"); err != nil {
				return 0, err
			}
		}
		if engine == "sqlite" {
			for _, idx := range ddl.Indexes {
				if idx.Primary || strings.TrimSpace(idx.DDL) == "" {
					continue
				}
				idxStmt := strings.TrimSpace(idx.DDL)
				if !strings.HasSuffix(idxStmt, ";") {
					idxStmt += ";"
				}
				if _, err := cw.WriteString(idxStmt + "\n"); err != nil {
					return 0, err
				}
			}
		}
	}
	if opts.IncludeTruncate {
		if engine == "sqlite" {
			if _, err := fmt.Fprintf(cw, "DELETE FROM %s;\n", qTbl); err != nil {
				return 0, err
			}
		} else {
			if _, err := fmt.Fprintf(cw, "TRUNCATE TABLE %s;\n", qTbl); err != nil {
				return 0, err
			}
		}
	}
	if !opts.IncludeData {
		if _, err := cw.WriteString("\n"); err != nil {
			return 0, err
		}
		return 0, nil
	}

	rows, err := handle.QueryContext(ctx, "SELECT * FROM "+qTbl)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	qCols := make([]string, len(cols))
	for i, c := range cols {
		qCols[i] = quoteExportIdent(engine, c)
	}
	insertHead := "INSERT INTO " + qTbl + " (" + strings.Join(qCols, ", ") + ") VALUES "

	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}

	var (
		batch      = make([]string, 0, batchSize)
		tableRows  int64
		sinceEmit  int64
		tupleBuild strings.Builder
	)
	flushBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		if len(batch) == 1 {
			if _, err := cw.WriteString(insertHead + batch[0] + ";\n"); err != nil {
				return err
			}
		} else {
			if _, err := cw.WriteString(insertHead + "\n  " + strings.Join(batch, ",\n  ") + ";\n"); err != nil {
				return err
			}
		}
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return tableRows, err
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return tableRows, err
		}
		tupleBuild.Reset()
		tupleBuild.WriteByte('(')
		for i, v := range raw {
			if i > 0 {
				tupleBuild.WriteString(", ")
			}
			tupleBuild.WriteString(formatSQLLiteral(engine, v))
		}
		tupleBuild.WriteByte(')')
		batch = append(batch, tupleBuild.String())
		tableRows++
		sinceEmit++
		if len(batch) >= batchSize {
			if err := flushBatch(); err != nil {
				return tableRows, err
			}
		}
		if sinceEmit >= exportProgressEvery {
			onChunk(sinceEmit)
			sinceEmit = 0
		}
	}
	if err := rows.Err(); err != nil {
		return tableRows, err
	}
	if err := flushBatch(); err != nil {
		return tableRows, err
	}
	if _, err := cw.WriteString("\n"); err != nil {
		return sinceEmit, err
	}
	return sinceEmit, nil
}
