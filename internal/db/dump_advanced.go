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
	case "mssql":
		rows, err := handle.QueryContext(
			ctx,
			`SELECT TABLE_SCHEMA, TABLE_NAME FROM INFORMATION_SCHEMA.TABLES
			 WHERE TABLE_TYPE = 'BASE TABLE'
			 ORDER BY CASE WHEN TABLE_SCHEMA = 'dbo' THEN 0 ELSE 1 END, TABLE_SCHEMA, TABLE_NAME`,
		)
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
			out = append(out, formatMSSQLQualifiedTable(schemaName, tableName))
		}
		return out, rows.Err()
	default:
		return nil, fmt.Errorf("unsupported database engine %q", engine)
	}
}

func validateSQLExportEngine(engine string) (string, error) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	switch eng {
	case "sqlite", "mysql", "mariadb", "postgres", "mssql":
		return eng, nil
	default:
		return "", fmt.Errorf("unsupported database engine %q", engine)
	}
}

func validateSQLExportTables(eng string, tables []string) ([]string, error) {
	selectedTables := make([]string, 0, len(tables))
	for _, t := range tables {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		if _, qerr := quoteTableIdent(eng, trimmed); qerr != nil {
			return nil, qerr
		}
		selectedTables = append(selectedTables, trimmed)
	}
	return selectedTables, nil
}

func validateExportOutPath(outPath string) (cleanOut, dir string, err error) {
	if strings.ContainsAny(outPath, "\x00\r\n") || strings.TrimSpace(outPath) == "" {
		return "", "", fmt.Errorf("invalid export output path")
	}
	cleanOut = filepath.Clean(strings.TrimSpace(outPath))
	dir = filepath.Dir(cleanOut)
	info, err := os.Stat(dir)
	if err != nil {
		return "", "", fmt.Errorf("export destination directory: %w", err)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("export destination parent is not a directory")
	}
	return cleanOut, dir, nil
}

// ExportSQLAdvancedWriter streams a pure-Go SQL dump for SQLite, MySQL, MariaDB, Postgres, or MSSQL
// directly into w with batched multi-row INSERTs, optional DDL/truncate statements, and optional gzip compression.
func (m *Manager) ExportSQLAdvancedWriter(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	opts SQLExportOptions,
	w io.Writer,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	if w == nil {
		return ExportResult{}, fmt.Errorf("export writer is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	eng, err := validateSQLExportEngine(conn.Engine)
	if err != nil {
		return ExportResult{}, err
	}
	selectedTables, err := validateSQLExportTables(eng, opts.Tables)
	if err != nil {
		return ExportResult{}, err
	}

	connCopy := conn
	if eng != "sqlite" && strings.TrimSpace(opts.Database) != "" {
		connCopy.DatabaseName = strings.TrimSpace(opts.Database)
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
	outLabel := ""
	if strings.TrimSpace(opts.OutPath) != "" {
		outLabel = filepath.Clean(strings.TrimSpace(opts.OutPath))
	}

	start := time.Now()
	fileCW := &rawCountingWriter{w: w}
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
			OutPath: outLabel,
			Done:    done,
		})
	}

	abort := func(cause error) (ExportResult, error) {
		if gzw != nil {
			_ = gzw.Close()
		}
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
		case "mssql":
			if _, err := fmt.Fprintf(cw, "IF DB_ID(N%s) IS NULL CREATE DATABASE %s;\n\n",
				quoteSQLString("mssql", strings.TrimSpace(connCopy.DatabaseName)), qDB); err != nil {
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

	writtenBytes := fileCW.bytes
	if !opts.Gzip {
		writtenBytes = cw.bytes
	}
	emit(true)

	return ExportResult{
		OutPath:    outLabel,
		Format:     formatName,
		Rows:       totalRows,
		Bytes:      writtenBytes,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// ExportSQLAdvanced writes a pure-Go streaming SQL dump for SQLite, MySQL, MariaDB, Postgres, or MSSQL
// with batched multi-row INSERTs, optional DDL/truncate statements, and optional gzip compression.
// Output is written atomically via a temp file in the destination directory and renamed into place.
func (m *Manager) ExportSQLAdvanced(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	opts SQLExportOptions,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	eng, err := validateSQLExportEngine(conn.Engine)
	if err != nil {
		return ExportResult{}, err
	}
	cleanOut, dir, err := validateExportOutPath(opts.OutPath)
	if err != nil {
		return ExportResult{}, err
	}
	if _, err := validateSQLExportTables(eng, opts.Tables); err != nil {
		return ExportResult{}, err
	}
	opts.OutPath = cleanOut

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

	res, err := m.ExportSQLAdvancedWriter(ctx, conn, password, opts, tmp, onProgress)
	if err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return ExportResult{}, scrubErrSecret(err, password)
	}
	if err := tmp.Close(); err != nil {
		return ExportResult{}, err
	}
	if err := os.Rename(tmpName, cleanOut); err != nil {
		return ExportResult{}, err
	}
	cleanup = false
	return res, nil
}

// ExportEncryptedSQLStream pipes a gzipped pure-Go SQL dump directly through io.Pipe into
// WriteEncryptedBackupStreamFile as a chunked AEAD DEV0ENC2 archive so zero plaintext .sql or .sql.gz
// temp files ever hit disk.
func (m *Manager) ExportEncryptedSQLStream(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	opts SQLExportOptions,
	passphrase string,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	if strings.TrimSpace(passphrase) == "" {
		return ExportResult{}, fmt.Errorf("backup encryption passphrase is required")
	}
	eng, err := validateSQLExportEngine(conn.Engine)
	if err != nil {
		return ExportResult{}, err
	}
	cleanOut, _, err := validateExportOutPath(opts.OutPath)
	if err != nil {
		return ExportResult{}, err
	}
	if _, err := validateSQLExportTables(eng, opts.Tables); err != nil {
		return ExportResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pipeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	streamOpts := opts
	streamOpts.Gzip = true
	streamOpts.OutPath = cleanOut

	start := time.Now()
	pr, pwPipe := io.Pipe()
	type expOutcome struct {
		res ExportResult
		err error
	}
	expErrCh := make(chan expOutcome, 1)
	go func() {
		res, eerr := m.ExportSQLAdvancedWriter(pipeCtx, conn, password, streamOpts, pwPipe, func(p ExportProgress) {
			if onProgress == nil || p.Done {
				return
			}
			p.OutPath = cleanOut
			p.Format = "sql.gz.enc"
			onProgress(p)
		})
		if eerr != nil {
			_ = pwPipe.CloseWithError(eerr)
		} else {
			_ = pwPipe.Close()
		}
		expErrCh <- expOutcome{res: res, err: eerr}
	}()

	_, encErr := WriteEncryptedBackupStreamFile(cleanOut, pr, passphrase)
	if encErr != nil {
		cancel()
		_ = pr.CloseWithError(encErr)
	} else {
		_ = pr.Close()
	}
	expOut := <-expErrCh
	if expOut.err != nil {
		return ExportResult{}, scrubErrSecret(scrubErrSecret(expOut.err, password), passphrase)
	}
	if encErr != nil {
		return ExportResult{}, scrubErrSecret(encErr, passphrase)
	}

	var encBytes int64
	if st, serr := os.Stat(cleanOut); serr == nil {
		encBytes = st.Size()
	}
	res := ExportResult{
		OutPath:    cleanOut,
		Format:     "sql.gz.enc",
		Rows:       expOut.res.Rows,
		Bytes:      encBytes,
		DurationMs: time.Since(start).Milliseconds(),
	}
	if onProgress != nil {
		onProgress(ExportProgress{
			Rows:    res.Rows,
			Bytes:   res.Bytes,
			Format:  res.Format,
			OutPath: cleanOut,
			Done:    true,
		})
	}
	return res, nil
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
