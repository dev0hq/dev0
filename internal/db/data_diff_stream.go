package db

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultStreamPreviewRows = 200
	maxStreamPreviewRows     = 1000
	defaultStreamSyncCap     = 5000
	maxStreamSyncCap         = 20000
	maxSelfDiffBufferRows    = 50000
)

// DataDiffStreamOptions configures a streaming cursor/hash row diff beyond the legacy 5,000-row cap.
type DataDiffStreamOptions struct {
	SourceDatabase    string   `json:"sourceDatabase,omitempty"`
	TargetDatabase    string   `json:"targetDatabase,omitempty"`
	Table             string   `json:"table"`
	KeyColumns        []string `json:"keyColumns,omitempty"`
	Where             string   `json:"where,omitempty"`
	MaxRows           int      `json:"maxRows,omitempty"` // 0 = stream all rows (no 5,000 cap; self-diffs cap at maxSelfDiffBufferRows)
	MaxPreviewRows    int      `json:"maxPreviewRows,omitempty"`
	MaxSyncStatements int      `json:"maxSyncStatements,omitempty"`
	Bidirectional     bool     `json:"bidirectional,omitempty"`
}

// DataDiffStreamResult holds exact streaming counts, rolling SHA-256 dataset hashes,
// bounded preview slices, and optional bidirectional sync SQL statements.
type DataDiffStreamResult struct {
	Table           string              `json:"table"`
	KeyColumns      []string            `json:"keyColumns"`
	Columns         []string            `json:"columns"`
	Where           string              `json:"where,omitempty"`
	AddedRows       []map[string]any    `json:"addedRows"`
	RemovedRows     []map[string]any    `json:"removedRows"`
	ChangedRows     []DataDiffRowChange `json:"changedRows"`
	Summary         DataDiffSummary     `json:"summary"`
	TotalSourceRows int64               `json:"totalSourceRows"`
	TotalTargetRows int64               `json:"totalTargetRows"`
	SourceHash      string              `json:"sourceHash"`
	TargetHash      string              `json:"targetHash"`
	SyncSQL         []string            `json:"syncSql"`
	ReverseSyncSQL  []string            `json:"reverseSyncSql,omitempty"`
	PreviewCapped   bool                `json:"previewCapped,omitempty"`
	SyncTruncated   bool                `json:"syncTruncated,omitempty"`
	Truncated       bool                `json:"truncated,omitempty"`
	DurationMs      int64               `json:"durationMs"`
}

func normalizeStreamPreviewLimit(n int) int {
	if n <= 0 {
		return defaultStreamPreviewRows
	}
	if n > maxStreamPreviewRows {
		return maxStreamPreviewRows
	}
	return n
}

func normalizeStreamSyncCap(n int) int {
	if n <= 0 {
		return defaultStreamSyncCap
	}
	if n > maxStreamSyncCap {
		return maxStreamSyncCap
	}
	return n
}

func effectiveSelfDiffLimit(requested, capLimit int) int {
	if capLimit <= 0 {
		capLimit = maxSelfDiffBufferRows
	}
	if requested <= 0 || requested > capLimit {
		return capLimit
	}
	return requested
}

// DiffTableDataStream streams ordered rows from source and target tables in constant memory
// (lifting the legacy 5,000-row cap), computes rolling SHA-256 dataset hashes, supports an
// optional validated WHERE filter, and generates forward & optional reverse sync SQL.
// When source and target share the same DB handle, buffering is bounded to maxSelfDiffBufferRows.
func (m *Manager) DiffTableDataStream(
	ctx context.Context,
	srcConn store.DBConnection,
	srcPw string,
	tgtConn store.DBConnection,
	tgtPw string,
	opts DataDiffStreamOptions,
) (DataDiffStreamResult, error) {
	started := time.Now()
	table := strings.TrimSpace(opts.Table)
	if table == "" {
		return DataDiffStreamResult{}, fmt.Errorf("table name is required for streaming data diff")
	}
	cleanWhere, err := validateDataDiffWhere(opts.Where)
	if err != nil {
		return DataDiffStreamResult{}, err
	}
	srcConn = WithDatabase(srcConn, opts.SourceDatabase)
	tgtConn = WithDatabase(tgtConn, opts.TargetDatabase)
	srcEng := strings.ToLower(strings.TrimSpace(srcConn.Engine))
	tgtEng := strings.ToLower(strings.TrimSpace(tgtConn.Engine))

	if _, err := quoteTableIdent(srcEng, table); err != nil {
		return DataDiffStreamResult{}, err
	}
	if _, err := quoteTableIdent(tgtEng, table); err != nil {
		return DataDiffStreamResult{}, err
	}

	ctx, cancel := ensureDBCtx(ctx, 2*time.Minute)
	defer cancel()

	srcHandle, releaseSrc, err := m.acquire(srcConn, srcPw)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	defer releaseSrc()

	tgtHandle, releaseTgt, err := m.acquire(tgtConn, tgtPw)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}
	defer releaseTgt()

	keyCols, err := resolveDiffKeyColumns(ctx, srcHandle, tgtHandle, srcEng, tgtEng, table, opts.KeyColumns)
	if err != nil {
		return DataDiffStreamResult{}, err
	}

	maxRows := opts.MaxRows
	if maxRows < 0 {
		maxRows = 0
	}
	sameHandle := srcHandle == tgtHandle
	effectiveMax := maxRows
	if sameHandle {
		effectiveMax = effectiveSelfDiffLimit(maxRows, maxSelfDiffBufferRows)
	}

	srcTextKeys := resolveKeyTextMap(ctx, srcHandle, srcEng, table, keyCols)
	tgtTextKeys := resolveKeyTextMap(ctx, tgtHandle, tgtEng, table, keyCols)
	srcCur, err := openDiffCursor(ctx, srcHandle, srcEng, table, keyCols, srcTextKeys, cleanWhere, effectiveMax)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	defer srcCur.Close()

	// Avoid dual open cursors on single-connection SQLite pools during self-diff,
	// strictly bounded to effectiveMax rows to prevent unbounded memory growth.
	if sameHandle {
		if err := srcCur.bufferAndClose(ctx, effectiveMax); err != nil {
			return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
		}
	}

	tgtCur, err := openDiffCursor(ctx, tgtHandle, tgtEng, table, keyCols, tgtTextKeys, cleanWhere, effectiveMax)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}
	defer tgtCur.Close()

	cols := unionDiffColumns(srcCur.cols, tgtCur.cols)
	previewCap := normalizeStreamPreviewLimit(opts.MaxPreviewRows)
	syncCap := normalizeStreamSyncCap(opts.MaxSyncStatements)

	res := DataDiffStreamResult{
		Table:       table,
		KeyColumns:  keyCols,
		Columns:     cols,
		Where:       cleanWhere,
		AddedRows:   make([]map[string]any, 0),
		RemovedRows: make([]map[string]any, 0),
		ChangedRows: make([]DataDiffRowChange, 0),
		SyncSQL:     make([]string, 0),
	}
	if opts.Bidirectional {
		res.ReverseSyncSQL = make([]string, 0)
	}

	appendSync := func(fwdStmt, revStmt string) {
		if fwdStmt != "" {
			if len(res.SyncSQL) < syncCap {
				res.SyncSQL = append(res.SyncSQL, fwdStmt)
			} else {
				res.SyncTruncated = true
			}
		}
		if opts.Bidirectional && revStmt != "" {
			if len(res.ReverseSyncSQL) < syncCap {
				res.ReverseSyncSQL = append(res.ReverseSyncSQL, revStmt)
			} else {
				res.SyncTruncated = true
			}
		}
	}

	if err := srcCur.Next(ctx, cols); err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	if err := tgtCur.Next(ctx, cols); err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}

	var prevSrc, prevTgt map[string]any
	advanceSrc := func() error {
		prevSrc = srcCur.current
		if err := srcCur.Next(ctx, cols); err != nil {
			return scrubErrSecret(err, srcPw)
		}
		if srcCur.current != nil && prevSrc != nil && compareDiffKeys(keyCols, prevSrc, srcCur.current) > 0 {
			return fmt.Errorf("source table %q key ordering mismatch (check collation across engines)", table)
		}
		return nil
	}
	advanceTgt := func() error {
		prevTgt = tgtCur.current
		if err := tgtCur.Next(ctx, cols); err != nil {
			return scrubErrSecret(err, tgtPw)
		}
		if tgtCur.current != nil && prevTgt != nil && compareDiffKeys(keyCols, prevTgt, tgtCur.current) > 0 {
			return fmt.Errorf("target table %q key ordering mismatch (check collation across engines)", table)
		}
		return nil
	}

	for !srcCur.done || !tgtCur.done {
		var cmp int
		switch {
		case tgtCur.done:
			cmp = -1
		case srcCur.done:
			cmp = 1
		default:
			cmp = compareDiffKeys(keyCols, srcCur.current, tgtCur.current)
		}

		switch {
		case cmp < 0:
			row := srcCur.current
			res.Summary.Added++
			if len(res.AddedRows) < previewCap {
				res.AddedRows = append(res.AddedRows, row)
			} else {
				res.PreviewCapped = true
			}
			if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
				fwd := ""
				if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, []map[string]any{row}, nil, nil); len(s) > 0 {
					fwd = s[0]
				}
				rev := ""
				if opts.Bidirectional {
					if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, nil, []map[string]any{row}, nil); len(s) > 0 {
						rev = s[0]
					}
				}
				appendSync(fwd, rev)
			} else {
				res.SyncTruncated = true
			}
			if err := advanceSrc(); err != nil {
				return DataDiffStreamResult{}, err
			}

		case cmp > 0:
			row := tgtCur.current
			res.Summary.Removed++
			if len(res.RemovedRows) < previewCap {
				res.RemovedRows = append(res.RemovedRows, row)
			} else {
				res.PreviewCapped = true
			}
			if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
				fwd := ""
				if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, nil, []map[string]any{row}, nil); len(s) > 0 {
					fwd = s[0]
				}
				rev := ""
				if opts.Bidirectional {
					if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, []map[string]any{row}, nil, nil); len(s) > 0 {
						rev = s[0]
					}
				}
				appendSync(fwd, rev)
			} else {
				res.SyncTruncated = true
			}
			if err := advanceTgt(); err != nil {
				return DataDiffStreamResult{}, err
			}

		default:
			sRow := srcCur.current
			tRow := tgtCur.current
			var changedCols []string
			for _, c := range cols {
				if !diffValuesEqual(tRow[c], sRow[c]) {
					changedCols = append(changedCols, c)
				}
			}
			if len(changedCols) == 0 {
				res.Summary.Unchanged++
			} else {
				sort.Strings(changedCols)
				km := extractKeyMap(keyCols, sRow)
				change := DataDiffRowChange{
					Key:         km,
					Before:      tRow,
					After:       sRow,
					ChangedCols: changedCols,
				}
				res.Summary.Changed++
				if len(res.ChangedRows) < previewCap {
					res.ChangedRows = append(res.ChangedRows, change)
				} else {
					res.PreviewCapped = true
				}
				if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
					fwd := ""
					if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, nil, nil, []DataDiffRowChange{change}); len(s) > 0 {
						fwd = s[0]
					}
					rev := ""
					if opts.Bidirectional {
						revChange := DataDiffRowChange{Key: km, Before: sRow, After: tRow, ChangedCols: changedCols}
						if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, nil, nil, []DataDiffRowChange{revChange}); len(s) > 0 {
							rev = s[0]
						}
					}
					appendSync(fwd, rev)
				} else {
					res.SyncTruncated = true
				}
			}
			if err := advanceSrc(); err != nil {
				return DataDiffStreamResult{}, err
			}
			if err := advanceTgt(); err != nil {
				return DataDiffStreamResult{}, err
			}
		}
	}

	res.TotalSourceRows = srcCur.count
	res.TotalTargetRows = tgtCur.count
	res.SourceHash = srcCur.SumHex()
	res.TargetHash = tgtCur.SumHex()
	res.Truncated = srcCur.trunc || tgtCur.trunc
	res.DurationMs = time.Since(started).Milliseconds()
	return res, nil
}
