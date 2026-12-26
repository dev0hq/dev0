package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxEncryptedBackupRawBytes = 128 << 20 // 128 MiB gzipped blob cap
	maxRestoredSQLBytes        = 64 << 20  // 64 MiB decompressed SQL cap
	defaultCatalogLimit        = 20
	maxCatalogLimit            = 50
)

// DBCatalogHit represents a connection, database, or table returned by catalog search.
type DBCatalogHit struct {
	Kind      string `json:"kind"` // connection | database | table
	ConnID    string `json:"connId"`
	ConnLabel string `json:"connLabel"`
	Engine    string `json:"engine"`
	Database  string `json:"database,omitempty"`
	Name      string `json:"name"`
	Folder    string `json:"folder,omitempty"`
	Env       string `json:"env,omitempty"`
}

// DiffDBTableData compares rows between two connections/tables and generates sync SQL.
func (api *DBAPI) DiffDBTableData(srcConnID, tgtConnID string, opts db.DataDiffOptions) (db.DataDiffResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.DataDiffResult{}, err
	}
	sc, spw, err := deps.ResolveConn(srcConnID)
	if err != nil {
		return db.DataDiffResult{}, err
	}
	tc, tpw, err := deps.ResolveConn(tgtConnID)
	if err != nil {
		return db.DataDiffResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	defer cancel()
	return sqlMgr.DiffTableData(ctx, sc, spw, tc, tpw, opts)
}

// ApplyDBDataSync executes row-diff sync SQL inside a transaction after enforcing
// read-only, Safe Mode, and production confirmation guards.
func (api *DBAPI) ApplyDBDataSync(tgtConnID, database string, statements []string, confirmProd bool) error {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(tgtConnID)
	if err != nil {
		return err
	}
	if c.ReadOnly {
		return fmt.Errorf("blocked by read-only lock: connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("blocked: data sync on production connection %q requires explicit confirmation", c.Label)
	}
	if len(statements) == 0 {
		return fmt.Errorf("no sync SQL statements provided")
	}
	safeMode := deps.Config().SafeModeDefault
	for i, s := range statements {
		if err := db.ValidateQuery(s, c.ReadOnly, safeMode); err != nil {
			return fmt.Errorf("sync statement %d blocked: %w", i+1, err)
		}
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
	defer cancel()
	if err := sqlMgr.ApplyDataSync(ctx, c, pw, database, statements); err != nil {
		return err
	}
	deps.Log("db", "ok", fmt.Sprintf("applied %d data sync statement(s) to %s", len(statements), c.Label))
	return nil
}

// ExportEncryptedDBBackup exports a gzipped SQL dump and atomically encrypts it to opts.OutPath
// using the caller-supplied passphrase (never persisted or logged).
func (api *DBAPI) ExportEncryptedDBBackup(connID string, opts db.SQLExportOptions, passphrase string) (db.ExportResult, error) {
	if strings.TrimSpace(passphrase) == "" {
		return db.ExportResult{}, fmt.Errorf("backup encryption passphrase is required")
	}
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ExportResult{}, err
	}
	cleanOut, err := validateExportOutputPath(opts.OutPath)
	if err != nil {
		return db.ExportResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ExportResult{}, err
	}

	dir := filepath.Dir(cleanOut)
	tmpFile, err := os.CreateTemp(dir, ".dev0-encstage-*.sql.gz")
	if err != nil {
		return db.ExportResult{}, fmt.Errorf("create staging backup file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	stageOpts := opts
	stageOpts.Gzip = true
	stageOpts.OutPath = tmpPath

	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 5*time.Minute)
	defer cancel()

	start := time.Now()
	expRes, err := sqlMgr.ExportSQLAdvanced(ctx, c, pw, stageOpts, func(p db.ExportProgress) {
		if deps.EventsEmit != nil {
			p.OutPath = cleanOut
			p.Format = "sql.gz.enc"
			deps.EventsEmit("db:export-progress", p)
		}
	})
	if err != nil {
		return db.ExportResult{}, err
	}

	gzBytes, err := fsutil.ReadFileCapped(tmpPath, maxEncryptedBackupRawBytes)
	if err != nil {
		return db.ExportResult{}, fmt.Errorf("read staged backup: %w", err)
	}
	if err := db.WriteEncryptedBackupFile(cleanOut, gzBytes, passphrase); err != nil {
		return db.ExportResult{}, err
	}
	encBytes := int64(len(gzBytes))
	if st, serr := os.Stat(cleanOut); serr == nil {
		encBytes = st.Size()
	}
	res := db.ExportResult{
		OutPath:    cleanOut,
		Format:     "sql.gz.enc",
		Rows:       expRes.Rows,
		Bytes:      encBytes,
		DurationMs: time.Since(start).Milliseconds(),
	}
	if deps.EventsEmit != nil {
		deps.EventsEmit("db:export-progress", db.ExportProgress{
			Rows:    res.Rows,
			Bytes:   res.Bytes,
			Format:  res.Format,
			OutPath: cleanOut,
			Done:    true,
		})
	}
	deps.Log("backup", "ok", fmt.Sprintf("exported encrypted backup %s (%d rows, %d ms)", filepath.Base(cleanOut), res.Rows, res.DurationMs))
	return res, nil
}

// RestoreEncryptedDBBackup decrypts a DEV0ENC1 or DEV0ENC2 .sql.gz.enc archive, safely decompresses
// it with a 64 MiB cap, and imports the SQL statements into connID.
func (api *DBAPI) RestoreEncryptedDBBackup(connID, encPath, passphrase string, confirmProd bool) (db.ImportResult, error) {
	if strings.TrimSpace(passphrase) == "" {
		return db.ImportResult{}, fmt.Errorf("backup decryption passphrase is required")
	}
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ImportResult{}, err
	}
	cleanPath, err := validateRegularFilePath("encrypted backup file", encPath)
	if err != nil {
		return db.ImportResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.ImportResult{}, err
	}
	if c.ReadOnly {
		return db.ImportResult{}, fmt.Errorf("blocked by read-only lock: connection %q is read-only", c.Label)
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return db.ImportResult{}, fmt.Errorf("blocked: restoring encrypted backup to production connection %q requires explicit confirmation", c.Label)
	}

	var gzBuf bytes.Buffer
	if _, err := db.ReadEncryptedBackupStreamFile(cleanPath, &gzBuf, passphrase); err != nil {
		return db.ImportResult{}, err
	}
	gzr, err := gzip.NewReader(bytes.NewReader(gzBuf.Bytes()))
	if err != nil {
		return db.ImportResult{}, fmt.Errorf("open decrypted gzip stream: %w", err)
	}
	defer func() { _ = gzr.Close() }()

	sqlBytes, err := io.ReadAll(io.LimitReader(gzr, maxRestoredSQLBytes+1))
	if err != nil {
		return db.ImportResult{}, fmt.Errorf("decompress backup stream: %w", err)
	}
	if int64(len(sqlBytes)) > maxRestoredSQLBytes {
		return db.ImportResult{}, fmt.Errorf("decompressed backup exceeds 64 MiB safety limit")
	}
	res, err := sqlMgr.ImportSQLText(c, pw, filepath.Base(cleanPath), string(sqlBytes))
	if err != nil {
		return db.ImportResult{}, err
	}
	res.FilePath = cleanPath
	deps.Log("backup", "ok", fmt.Sprintf("restored encrypted backup %s (%d statements, %d ms)", filepath.Base(cleanPath), res.Statements, res.DurationMs))
	return res, nil
}

// SearchDBCatalog searches connections and quick table lists across saved SQL connections.
func (api *DBAPI) SearchDBCatalog(query string, limit int) ([]DBCatalogHit, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultCatalogLimit
	} else if limit > maxCatalogLimit {
		limit = maxCatalogLimit
	}
	q := strings.ToLower(strings.TrimSpace(query))
	conns, err := deps.DB.ListDBConnections()
	if err != nil {
		return nil, err
	}
	hits := make([]DBCatalogHit, 0, min(limit, len(conns)))
	matches := func(fields ...string) bool {
		if q == "" {
			return true
		}
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), q) {
				return true
			}
		}
		return false
	}

	for _, c := range conns {
		if len(hits) >= limit {
			break
		}
		if strings.EqualFold(c.Engine, "redis") {
			continue
		}
		if matches(c.Label, c.Engine, c.Folder, c.DatabaseName, c.Host) {
			hits = append(hits, DBCatalogHit{
				Kind:      "connection",
				ConnID:    c.ID,
				ConnLabel: c.Label,
				Engine:    c.Engine,
				Database:  c.DatabaseName,
				Name:      c.Label,
				Folder:    c.Folder,
				Env:       c.Env,
			})
		}
		if len(hits) >= limit {
			break
		}
		if q == "" {
			continue
		}
		_, pw, rerr := deps.ResolveConn(c.ID)
		if rerr != nil {
			continue
		}
		tables, terr := sqlMgr.ListTables(c, pw)
		if terr != nil {
			continue
		}
		for _, tbl := range tables {
			if len(hits) >= limit {
				break
			}
			if matches(tbl, c.DatabaseName) {
				hits = append(hits, DBCatalogHit{
					Kind:      "table",
					ConnID:    c.ID,
					ConnLabel: c.Label,
					Engine:    c.Engine,
					Database:  c.DatabaseName,
					Name:      tbl,
					Folder:    c.Folder,
					Env:       c.Env,
				})
			}
		}
	}
	return hits, nil
}

func formatQueryResultTable(res db.QueryResult) string {
	if len(res.Columns) == 0 {
		return fmt.Sprintf("(%d row(s) affected)", res.AffectedRows)
	}
	widths := make([]int, len(res.Columns))
	for i, c := range res.Columns {
		widths[i] = len(c)
	}
	strRows := make([][]string, len(res.Rows))
	for ri, row := range res.Rows {
		sr := make([]string, len(res.Columns))
		for ci := range res.Columns {
			s := "NULL"
			if ci < len(row) && row[ci] != nil {
				s = fmt.Sprint(row[ci])
			}
			if len(s) > widths[ci] {
				widths[ci] = len(s)
			}
			sr[ci] = s
		}
		strRows[ri] = sr
	}
	var b strings.Builder
	writeRow := func(cells []string) {
		b.WriteByte('|')
		for i, c := range cells {
			b.WriteByte(' ')
			b.WriteString(c)
			if pad := widths[i] - len(c); pad > 0 {
				b.WriteString(strings.Repeat(" ", pad))
			}
			b.WriteString(" |")
		}
		b.WriteByte('\n')
	}
	writeRow(res.Columns)
	b.WriteByte('|')
	for _, w := range widths {
		b.WriteString(strings.Repeat("-", w+2))
		b.WriteByte('|')
	}
	b.WriteByte('\n')
	for _, sr := range strRows {
		writeRow(sr)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func runDBQueryCLI(api *DBAPI, args []string) (any, error) {
	if len(args) < 2 || strings.TrimSpace(args[0]) == "" || strings.TrimSpace(args[1]) == "" {
		return nil, fmt.Errorf("usage: db query <connId> <sql> [--format json|csv|table]")
	}
	connID := strings.TrimSpace(args[0])
	sqlText := args[1]
	format := "json"
	for i := 2; i < len(args); i++ {
		if args[i] == "--format" && i+1 < len(args) {
			format = strings.ToLower(strings.TrimSpace(args[i+1]))
			i++
		} else if strings.HasPrefix(args[i], "--format=") {
			format = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(args[i], "--format=")))
		}
	}
	res, err := api.RunDBQuery("", connID, sqlText, 200, 0)
	if err != nil {
		return nil, err
	}
	switch format {
	case "json":
		return res, nil
	case "csv":
		return db.ExportCSV(res)
	case "table":
		return formatQueryResultTable(res), nil
	default:
		return nil, fmt.Errorf("unsupported format %q (expected json, csv, or table)", format)
	}
}
