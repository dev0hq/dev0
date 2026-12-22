package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func setupTxSQLite(t *testing.T) (*Manager, store.DBConnection) {
	t.Helper()
	dbFile := filepath.Join(t.TempDir(), "tx_test.sqlite")
	conn := store.DBConnection{
		ID:       "tx-sqlite-1",
		Label:    "TX SQLite",
		Engine:   "sqlite",
		FilePath: dbFile,
	}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)
	if _, err := mgr.ImportSQLText(conn, "", "init.sql", `CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL);`); err != nil {
		t.Fatalf("seed sqlite: %v", err)
	}
	return mgr, conn
}

func TestPinnedTxCommitAndRollback(t *testing.T) {
	mgr, conn := setupTxSQLite(t)

	// Commit path
	st, err := mgr.BeginTx(context.Background(), conn, "")
	if err != nil || !st.Active || st.TxID == "" {
		t.Fatalf("BeginTx: st=%+v err=%v", st, err)
	}
	if _, err := mgr.BeginTx(context.Background(), conn, ""); err == nil {
		t.Fatal("expected error on double BeginTx")
	}
	if _, err := mgr.RunQuery("q1", conn, "", `INSERT INTO items (id, name) VALUES (1, 'committed')`, false, 0, 0); err != nil {
		t.Fatalf("insert in tx: %v", err)
	}
	if st := mgr.GetTxStatus(conn.ID); !st.Active || st.StatementCount != 1 {
		t.Fatalf("expected active tx with 1 statement, got %+v", st)
	}
	if err := mgr.CommitTx(conn.ID); err != nil {
		t.Fatalf("CommitTx: %v", err)
	}
	if st := mgr.GetTxStatus(conn.ID); st.Active {
		t.Fatalf("expected inactive tx after commit, got %+v", st)
	}
	res, err := mgr.RunQuery("q2", conn, "", `SELECT COUNT(*) FROM items`, true, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(1) {
		t.Fatalf("expected 1 committed row, got res=%+v err=%v", res, err)
	}

	// Rollback path
	if _, err := mgr.BeginTx(context.Background(), conn, ""); err != nil {
		t.Fatalf("BeginTx #2: %v", err)
	}
	if _, err := mgr.RunQuery("q3", conn, "", `INSERT INTO items (id, name) VALUES (2, 'rolled-back')`, false, 0, 0); err != nil {
		t.Fatalf("insert in rollback tx: %v", err)
	}
	if err := mgr.RollbackTx(conn.ID); err != nil {
		t.Fatalf("RollbackTx: %v", err)
	}
	res, err = mgr.RunQuery("q4", conn, "", `SELECT COUNT(*) FROM items`, true, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(1) {
		t.Fatalf("expected rollback to leave 1 row, got res=%+v err=%v", res, err)
	}
}

func TestPinnedTxIdleAutoRollbackAndReadOnlyGuard(t *testing.T) {
	mgr, conn := setupTxSQLite(t)

	ro := conn
	ro.ReadOnly = true
	if _, err := mgr.BeginTx(context.Background(), ro, ""); err == nil {
		t.Fatal("expected read-only BeginTx rejection")
	}

	mgr.SetTxIdleTimeout(80 * time.Millisecond)
	if _, err := mgr.BeginTx(context.Background(), conn, ""); err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := mgr.RunQuery("q1", conn, "", `INSERT INTO items (id, name) VALUES (10, 'ephemeral')`, false, 0, 0); err != nil {
		t.Fatalf("insert in tx: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for mgr.GetTxStatus(conn.ID).Active && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if mgr.GetTxStatus(conn.ID).Active {
		t.Fatal("expected idle transaction to auto-rollback")
	}

	res, err := mgr.RunQuery("q2", conn, "", `SELECT COUNT(*) FROM items`, true, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(0) {
		t.Fatalf("expected 0 rows after idle auto-rollback, got res=%+v err=%v", res, err)
	}
}

func TestPinnedTxShutdownRollback(t *testing.T) {
	mgr, conn := setupTxSQLite(t)
	if _, err := mgr.BeginTx(context.Background(), conn, ""); err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	if _, err := mgr.RunQuery("q1", conn, "", `INSERT INTO items (id, name) VALUES (99, 'uncommitted')`, false, 0, 0); err != nil {
		t.Fatalf("insert in tx: %v", err)
	}
	mgr.ClosePools()

	verifyMgr := NewManager(nil)
	defer verifyMgr.ClosePools()
	res, err := verifyMgr.RunQuery("q2", conn, "", `SELECT COUNT(*) FROM items`, true, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(0) {
		t.Fatalf("expected 0 rows after shutdown rollback, got res=%+v err=%v", res, err)
	}
}
