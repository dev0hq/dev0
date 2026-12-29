package db

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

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
