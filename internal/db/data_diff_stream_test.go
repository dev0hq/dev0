package db

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestDiffTableDataStreamBeyondLegacyCapAndBidirectional(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "stream_src.sqlite")
	tgtPath := filepath.Join(dir, "stream_tgt.sqlite")

	src := seedDiffSQLite(t, srcPath, `CREATE TABLE events (id INTEGER PRIMARY KEY, kind TEXT, payload TEXT);`)
	tgt := seedDiffSQLite(t, tgtPath, `CREATE TABLE events (id INTEGER PRIMARY KEY, kind TEXT, payload TEXT);`)

	// Seed 5,500 rows (exceeds legacy hardCapDataDiffMaxRows = 5000).
	srcH, err := openSQLite(src, "", nil)
	if err != nil {
		t.Fatalf("open src: %v", err)
	}
	tgtH, err := openSQLite(tgt, "", nil)
	if err != nil {
		t.Fatalf("open tgt: %v", err)
	}

	txS, _ := srcH.Begin()
	txT, _ := tgtH.Begin()
	stmtS, _ := txS.Prepare(`INSERT INTO events (id, kind, payload) VALUES (?, ?, ?)`)
	stmtT, _ := txT.Prepare(`INSERT INTO events (id, kind, payload) VALUES (?, ?, ?)`)
	for i := 1; i <= 5500; i++ {
		kind := "ok"
		if i%1000 == 0 {
			kind = "warn"
		}
		if _, err := stmtS.Exec(i, kind, fmt.Sprintf("p-%d", i)); err != nil {
			t.Fatalf("seed src %d: %v", i, err)
		}
		if i == 5499 {
			continue // missing in target -> added
		}
		if i == 5500 {
			_, _ = stmtT.Exec(i, "changed", fmt.Sprintf("p-%d", i))
			continue
		}
		if _, err := stmtT.Exec(i, kind, fmt.Sprintf("p-%d", i)); err != nil {
			t.Fatalf("seed tgt %d: %v", i, err)
		}
	}
	// Extra row in target -> removed.
	_, _ = stmtT.Exec(5501, "extra", "only-target")
	defer func() { _ = stmtS.Close() }()
	defer func() { _ = stmtT.Close() }()
	_ = txS.Commit()
	_ = txT.Commit()
	_ = srcH.Close()
	_ = tgtH.Close()

	mgr := NewManager(nil)
	defer mgr.ClosePools()

	res, err := mgr.DiffTableDataStream(context.Background(), src, "", tgt, "", DataDiffStreamOptions{
		Table:          "events",
		Bidirectional:  true,
		MaxPreviewRows: 50,
	})
	if err != nil {
		t.Fatalf("DiffTableDataStream: %v", err)
	}
	if res.Truncated {
		t.Fatal("expected Truncated=false for unlimited streaming diff beyond 5,000 rows")
	}
	if res.TotalSourceRows != 5500 || res.TotalTargetRows != 5500 {
		t.Fatalf("unexpected row totals: src=%d tgt=%d", res.TotalSourceRows, res.TotalTargetRows)
	}
	if res.Summary.Added != 1 || res.Summary.Removed != 1 || res.Summary.Changed != 1 || res.Summary.Unchanged != 5498 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}
	if res.SourceHash == "" || res.TargetHash == "" || res.SourceHash == res.TargetHash {
		t.Fatalf("expected distinct non-empty hashes, src=%q tgt=%q", res.SourceHash, res.TargetHash)
	}
	if len(res.SyncSQL) != 3 || len(res.ReverseSyncSQL) != 3 {
		t.Fatalf("expected 3 forward and 3 reverse sync statements, got fwd=%d rev=%d", len(res.SyncSQL), len(res.ReverseSyncSQL))
	}

	// Apply reverse sync SQL onto source so source matches target; verify identical hashes.
	if err := mgr.ApplyDataSync(context.Background(), src, "", "", res.ReverseSyncSQL); err != nil {
		t.Fatalf("apply reverse sync: %v", err)
	}
	after, err := mgr.DiffTableDataStream(context.Background(), src, "", tgt, "", DataDiffStreamOptions{
		Table: "events",
	})
	if err != nil {
		t.Fatalf("DiffTableDataStream after reverse sync: %v", err)
	}
	if after.SourceHash != after.TargetHash || after.Summary.Added != 0 || after.Summary.Removed != 0 || after.Summary.Changed != 0 {
		t.Fatalf("expected identical tables & hashes after reverse sync, got %+v", after.Summary)
	}
}

func TestDiffTableDataStreamWhereFilterAndGuards(t *testing.T) {
	dir := t.TempDir()
	src := seedDiffSQLite(t, filepath.Join(dir, "w_src.sqlite"), `
		CREATE TABLE orders (id INTEGER PRIMARY KEY, status TEXT, total INT);
		INSERT INTO orders VALUES (1, 'paid', 10), (2, 'open', 20), (3, 'paid', 30);
	`)
	tgt := seedDiffSQLite(t, filepath.Join(dir, "w_tgt.sqlite"), `
		CREATE TABLE orders (id INTEGER PRIMARY KEY, status TEXT, total INT);
		INSERT INTO orders VALUES (1, 'paid', 10), (2, 'open', 99), (3, 'paid', 30);
	`)
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	// Filter only paid rows -> identical!
	res, err := mgr.DiffTableDataStream(context.Background(), src, "", tgt, "", DataDiffStreamOptions{
		Table: "orders",
		Where: "status = 'paid'",
	})
	if err != nil {
		t.Fatalf("filtered diff: %v", err)
	}
	if res.TotalSourceRows != 2 || res.SourceHash != res.TargetHash || res.Summary.Changed != 0 {
		t.Fatalf("expected 2 identical paid rows, got %+v", res)
	}

	// Malicious WHERE filters fail closed.
	for _, bad := range []string{
		"1=1; DROP TABLE orders",
		"status = 'paid' -- comment",
		"status = 'paid' /* block */",
		"status = 'paid'\x00",
		"1=1 INTO OUTFILE '/tmp/x'",
		"(status = 'paid'",
		"status = 'paid'))",
		"status = 'paid') OR (1=1",
		"1=1 UNION SELECT 1",
		"id IN (SELECT id FROM orders)",
		"status = 'paid' # comment",
		"status = 'paid'\nOR 1=1",
		"status = 'paid'\rOR 1=1",
	} {
		if _, err := mgr.DiffTableDataStream(context.Background(), src, "", tgt, "", DataDiffStreamOptions{
			Table: "orders",
			Where: bad,
		}); err == nil {
			t.Fatalf("expected blocked error for WHERE=%q", bad)
		} else if !strings.Contains(err.Error(), "blocked") {
			t.Fatalf("expected blocked message for WHERE=%q, got %v", bad, err)
		}
	}

	// Literal string values containing keywords/parens remain valid.
	for _, okWhere := range []string{
		"(status = 'paid')",
		"status = 'union'",
		"status = 'a)b'",
	} {
		if _, err := validateDataDiffWhere(okWhere); err != nil {
			t.Fatalf("expected WHERE=%q to be allowed, got %v", okWhere, err)
		}
	}

	// Empty table name rejected.
	if _, err := mgr.DiffTableDataStream(context.Background(), store.DBConnection{Engine: "sqlite"}, "", tgt, "", DataDiffStreamOptions{}); err == nil {
		t.Fatal("expected error for empty table name")
	}
}

func TestDiffTableDataStreamCollationSafeOrder(t *testing.T) {
	dir := t.TempDir()
	src := seedDiffSQLite(t, filepath.Join(dir, "ci_src.sqlite"), `
		CREATE TABLE tags (code TEXT PRIMARY KEY COLLATE NOCASE, label TEXT);
		INSERT INTO tags VALUES ('alpha', 'A'), ('Beta', 'B'), ('gamma', 'G');
	`)
	tgt := seedDiffSQLite(t, filepath.Join(dir, "ci_tgt.sqlite"), `
		CREATE TABLE tags (code TEXT PRIMARY KEY COLLATE NOCASE, label TEXT);
		INSERT INTO tags VALUES ('alpha', 'A'), ('Beta', 'B2'), ('gamma', 'G');
	`)
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	res, err := mgr.DiffTableDataStream(context.Background(), src, "", tgt, "", DataDiffStreamOptions{
		Table: "tags",
	})
	if err != nil {
		t.Fatalf("DiffTableDataStream with NOCASE text PK failed: %v", err)
	}
	if res.Summary.Changed != 1 || res.Summary.Unchanged != 2 || res.Summary.Added != 0 || res.Summary.Removed != 0 {
		t.Fatalf("unexpected summary for NOCASE diff: %+v", res.Summary)
	}
}

func TestDiffTableDataStreamSelfDiffBounded(t *testing.T) {
	if got := effectiveSelfDiffLimit(0, maxSelfDiffBufferRows); got != maxSelfDiffBufferRows {
		t.Fatalf("expected default self-diff cap %d, got %d", maxSelfDiffBufferRows, got)
	}
	if got := effectiveSelfDiffLimit(maxSelfDiffBufferRows+999, maxSelfDiffBufferRows); got != maxSelfDiffBufferRows {
		t.Fatalf("expected clamped self-diff cap %d, got %d", maxSelfDiffBufferRows, got)
	}
	if got := effectiveSelfDiffLimit(250, maxSelfDiffBufferRows); got != 250 {
		t.Fatalf("expected explicit self-diff cap 250, got %d", got)
	}

	dir := t.TempDir()
	conn := seedDiffSQLite(t, filepath.Join(dir, "self.sqlite"), `
		CREATE TABLE items (id INTEGER PRIMARY KEY, val TEXT);
		INSERT INTO items VALUES (1, 'a'), (2, 'b'), (3, 'c'), (4, 'd'), (5, 'e');
	`)
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	// Same-handle self-diff with explicit small bound truncates cleanly with identical hashes.
	res, err := mgr.DiffTableDataStream(context.Background(), conn, "", conn, "", DataDiffStreamOptions{
		Table:   "items",
		MaxRows: 3,
	})
	if err != nil {
		t.Fatalf("bounded self-diff failed: %v", err)
	}
	if !res.Truncated {
		t.Fatal("expected Truncated=true when self-diff exceeds bounded window")
	}
	if res.TotalSourceRows != 3 || res.TotalTargetRows != 3 {
		t.Fatalf("expected 3 rows per side, got src=%d tgt=%d", res.TotalSourceRows, res.TotalTargetRows)
	}
	if res.SourceHash == "" || res.SourceHash != res.TargetHash || res.Summary.Unchanged != 3 {
		t.Fatalf("expected identical self-diff hashes & 3 unchanged rows, got %+v", res)
	}

	// Verify bufferAndClose strictly respects limit even when cursor.maxRows is 0.
	handle, err := openSQLite(conn, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = handle.Close() }()
	cur, err := openDiffCursor(context.Background(), handle, "sqlite", "items", []string{"id"}, nil, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := cur.bufferAndClose(context.Background(), 2); err != nil {
		t.Fatalf("bufferAndClose: %v", err)
	}
	if len(cur.buffered) != 2 || !cur.trunc || cur.rows != nil {
		t.Fatalf("expected 2 buffered rows, trunc=true, closed rows; got len=%d trunc=%v rowsNil=%v", len(cur.buffered), cur.trunc, cur.rows == nil)
	}
}
