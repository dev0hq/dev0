package app

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func resolveBackupPassphraseFromKeyring(deps Deps, passphraseRef string) (string, error) {
	if deps.Secrets == nil {
		return "", fmt.Errorf("OS keyring secret store is unavailable")
	}
	ref := strings.TrimSpace(passphraseRef)
	if ref == "" || strings.ContainsAny(ref, "\x00\r\n") {
		return "", fmt.Errorf("OS keyring passphraseRef is required")
	}
	passphrase, err := deps.Secrets.Get(ref)
	if err != nil {
		return "", fmt.Errorf("read backup passphrase from OS keyring (%s): %w", ref, err)
	}
	if strings.TrimSpace(passphrase) == "" {
		return "", fmt.Errorf("backup passphrase in OS keyring (%s) is empty", ref)
	}
	return passphrase, nil
}

// InspectEncryptedDBBackup reads the 8-byte header magic (and DEV0ENC2 chunk size) of an encrypted backup file.
func (api *DBAPI) InspectEncryptedDBBackup(encPath string) (db.EncryptedBackupHeaderInfo, error) {
	if _, _, err := api.m.state(); err != nil {
		return db.EncryptedBackupHeaderInfo{}, err
	}
	cleanPath, err := validateRegularFilePath("encrypted backup file", encPath)
	if err != nil {
		return db.EncryptedBackupHeaderInfo{}, err
	}
	return db.DetectEncryptedBackupFormat(cleanPath)
}

// ExportEncryptedDBBackupV2 streams a gzipped SQL dump into a chunked AEAD DEV0ENC2 archive
// using ONLY an OS keyring passphraseRef (no plaintext passphrase accepted, no 128 MiB cap).
func (api *DBAPI) ExportEncryptedDBBackupV2(connID string, opts db.SQLExportOptions, passphraseRef string) (db.ExportResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ExportResult{}, err
	}
	passphrase, err := resolveBackupPassphraseFromKeyring(deps, passphraseRef)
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
	stageFile, err := os.CreateTemp(dir, ".dev0-enc2stage-*.sql.gz")
	if err != nil {
		return db.ExportResult{}, fmt.Errorf("create staging backup file: %w", err)
	}
	stagePath := stageFile.Name()
	_ = stageFile.Chmod(0o600)
	_ = stageFile.Close()
	defer func() { _ = os.Remove(stagePath) }()

	stageOpts := opts
	stageOpts.Gzip = true
	stageOpts.OutPath = stagePath

	parentCtx := nonNilContext(deps.StopCtx)
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Minute)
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

	inFile, err := os.Open(stagePath)
	if err != nil {
		return db.ExportResult{}, fmt.Errorf("open staged backup: %w", err)
	}
	defer func() { _ = inFile.Close() }()

	if _, err := db.WriteEncryptedBackupStreamFile(cleanOut, inFile, passphrase); err != nil {
		return db.ExportResult{}, fmt.Errorf("encrypt streaming backup: %s", store.Redact(strings.ReplaceAll(err.Error(), passphrase, "[REDACTED]")))
	}
	var encBytes int64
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
	if deps.Log != nil {
		deps.Log("backup", "ok", fmt.Sprintf("exported DEV0ENC2 streaming backup %s (%d rows, %d ms)", filepath.Base(cleanOut), res.Rows, res.DurationMs))
	}
	return res, nil
}

// defaultMaxRestoredSQLV2Bytes bounds decompressed SQL staged to os.TempDir() during encrypted backup restore.
const defaultMaxRestoredSQLV2Bytes int64 = 512 << 20 // 512 MiB

// restoreEncryptedBackupWithCap decrypts encPath, decompresses gzip with a strict byte cap
// into an os.TempDir() 0600 staging file, and imports it via streaming ImportSQLReader.
func restoreEncryptedBackupWithCap(sqlMgr *db.Manager, c store.DBConnection, pw, cleanPath, passphrase string, maxBytes int64) (db.ImportResult, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxRestoredSQLV2Bytes
	}
	tmpSQL, err := os.CreateTemp("", ".dev0-enc2restore-*.sql")
	if err != nil {
		return db.ImportResult{}, fmt.Errorf("create temp restore file: %w", err)
	}
	tmpSQLPath := tmpSQL.Name()
	_ = tmpSQL.Chmod(0o600)
	defer func() { _ = os.Remove(tmpSQLPath) }()

	pr, pwPipe := io.Pipe()
	decErrCh := make(chan error, 1)
	go func() {
		_, derr := db.ReadEncryptedBackupStreamFile(cleanPath, pwPipe, passphrase)
		if derr != nil {
			_ = pwPipe.CloseWithError(derr)
			decErrCh <- derr
			return
		}
		_ = pwPipe.Close()
		decErrCh <- nil
	}()

	gzr, gzErr := gzip.NewReader(pr)
	if gzErr != nil {
		_ = pr.Close()
		_ = tmpSQL.Close()
		if derr := <-decErrCh; derr != nil {
			return db.ImportResult{}, derr
		}
		return db.ImportResult{}, fmt.Errorf("open decrypted gzip stream: %w", gzErr)
	}
	written, copyErr := io.Copy(tmpSQL, io.LimitReader(gzr, maxBytes+1))
	_ = gzr.Close()
	_ = pr.Close()
	closeErr := tmpSQL.Close()
	decErr := <-decErrCh
	if decErr != nil {
		return db.ImportResult{}, decErr
	}
	if copyErr != nil {
		return db.ImportResult{}, fmt.Errorf("decompress backup stream: %w", copyErr)
	}
	if written > maxBytes {
		return db.ImportResult{}, fmt.Errorf("decompressed backup exceeds %d MiB safety limit", maxBytes>>20)
	}
	if closeErr != nil {
		return db.ImportResult{}, fmt.Errorf("finalize temp restore file: %w", closeErr)
	}

	inSQL, err := os.Open(tmpSQLPath)
	if err != nil {
		return db.ImportResult{}, fmt.Errorf("reopen staged restore file: %w", err)
	}
	defer func() { _ = inSQL.Close() }()
	res, err := sqlMgr.ImportSQLReader(c, pw, filepath.Base(cleanPath), inSQL)
	if err != nil {
		return db.ImportResult{}, err
	}
	res.FilePath = cleanPath
	return res, nil
}

// RestoreEncryptedDBBackupV2 decrypts a DEV0ENC1 or DEV0ENC2 archive using ONLY an OS keyring
// passphraseRef, streams gunzip into an os.TempDir() 0600 staging file with a 512 MiB decompression
// safety cap, and imports it via streaming ImportSQLReader.
func (api *DBAPI) RestoreEncryptedDBBackupV2(connID, encPath, passphraseRef string, confirmProd bool) (db.ImportResult, error) {
	done := BeginCriticalOp()
	defer done()
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.ImportResult{}, err
	}
	passphrase, err := resolveBackupPassphraseFromKeyring(deps, passphraseRef)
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

	res, err := restoreEncryptedBackupWithCap(sqlMgr, c, pw, cleanPath, passphrase, defaultMaxRestoredSQLV2Bytes)
	if err != nil {
		return db.ImportResult{}, err
	}
	if deps.Log != nil {
		deps.Log("backup", "ok", fmt.Sprintf("restored encrypted backup %s (%d statements, %d ms)", filepath.Base(cleanPath), res.Statements, res.DurationMs))
	}
	return res, nil
}

// DiffDBTableDataStream streams ordered cursor/hash row diffs beyond the 5,000-row cap,
// with optional validated WHERE filter and bidirectional sync SQL generation.
func (api *DBAPI) DiffDBTableDataStream(srcConnID, tgtConnID string, opts db.DataDiffStreamOptions) (db.DataDiffStreamResult, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.DataDiffStreamResult{}, err
	}
	sc, spw, err := deps.ResolveConn(srcConnID)
	if err != nil {
		return db.DataDiffStreamResult{}, err
	}
	tc, tpw, err := deps.ResolveConn(tgtConnID)
	if err != nil {
		return db.DataDiffStreamResult{}, err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 2*time.Minute)
	defer cancel()
	return sqlMgr.DiffTableDataStream(ctx, sc, spw, tc, tpw, opts)
}

// ApplyDBDataSyncDirection applies forward (to tgtConnID) or reverse (to srcConnID) sync SQL
// inside a single transaction, strictly enforcing ReadOnly, db.IsProdEnv confirmProd, and db.ValidateQuery.
func (api *DBAPI) ApplyDBDataSyncDirection(srcConnID, tgtConnID, direction, database string, statements []string, confirmProd bool) error {
	dir := strings.ToLower(strings.TrimSpace(direction))
	var destConnID string
	switch dir {
	case "", "forward", "to_target":
		destConnID = tgtConnID
	case "reverse", "to_source":
		destConnID = srcConnID
	default:
		return fmt.Errorf("invalid sync direction %q (expected forward or reverse)", direction)
	}
	return api.ApplyDBDataSync(destConnID, database, statements, confirmProd)
}
