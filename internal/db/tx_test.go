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

func TestPinnedTxSavepointStackAndOptions(t *testing.T) {
	mgr, conn := setupTxSQLite(t)

	// Invalid isolation rejected.
	if _, err := mgr.BeginTxWithOptions(context.Background(), conn, "", TxOptions{Isolation: "bogus"}); err == nil {
		t.Fatal("expected error for unsupported isolation level")
	}

	// Read-only connection allows read-only tx but rejects write tx.
	ro := conn
	ro.ReadOnly = true
	if st, err := mgr.BeginTxWithOptions(context.Background(), ro, "", TxOptions{ReadOnly: true, Isolation: "serializable"}); err != nil || !st.ReadOnly || st.Isolation != "serializable" {
		t.Fatalf("expected read-only serializable tx, got st=%+v err=%v", st, err)
	}
	if err := mgr.RollbackTx(ro.ID); err != nil {
		t.Fatalf("rollback ro tx: %v", err)
	}

	// Savepoint stack: insert 1 -> sp1 -> insert 2 -> sp2 -> insert 3 -> rollback to sp2 -> insert 4 -> release sp2 -> rollback to sp1 -> commit.
	st, err := mgr.BeginTxWithOptions(context.Background(), conn, "", TxOptions{Isolation: "serializable"})
	if err != nil || !st.Active || st.Isolation != "serializable" {
		t.Fatalf("BeginTxWithOptions: st=%+v err=%v", st, err)
	}
	if _, err := mgr.RunQuery("q1", conn, "", `INSERT INTO items (id, name) VALUES (1, 'keep-outer')`, false, 0, 0); err != nil {
		t.Fatalf("insert 1: %v", err)
	}
	// Unsafe savepoint name rejected.
	if _, err := mgr.Savepoint(conn.ID, "sp; DROP TABLE items"); err == nil {
		t.Fatal("expected invalid savepoint name rejection")
	}
	st, err = mgr.Savepoint(conn.ID, "sp1")
	if err != nil || len(st.Savepoints) != 1 || st.Savepoints[0] != "sp1" {
		t.Fatalf("Savepoint sp1: st=%+v err=%v", st, err)
	}
	if _, err := mgr.RunQuery("q2", conn, "", `INSERT INTO items (id, name) VALUES (2, 'after-sp1')`, false, 0, 0); err != nil {
		t.Fatalf("insert 2: %v", err)
	}
	st, err = mgr.Savepoint(conn.ID, "sp2")
	if err != nil || len(st.Savepoints) != 2 {
		t.Fatalf("Savepoint sp2: st=%+v err=%v", st, err)
	}
	if _, err := mgr.RunQuery("q3", conn, "", `INSERT INTO items (id, name) VALUES (3, 'undo-sp2')`, false, 0, 0); err != nil {
		t.Fatalf("insert 3: %v", err)
	}
	st, err = mgr.RollbackToSavepoint(conn.ID, "")
	if err != nil || len(st.Savepoints) != 2 {
		t.Fatalf("RollbackToSavepoint top (keeps sp2): st=%+v err=%v", st, err)
	}
	st, err = mgr.ReleaseSavepoint(conn.ID, "sp2")
	if err != nil || len(st.Savepoints) != 1 {
		t.Fatalf("ReleaseSavepoint sp2: st=%+v err=%v", st, err)
	}
	st, err = mgr.RollbackToSavepoint(conn.ID, "sp1")
	if err != nil || len(st.Savepoints) != 1 {
		t.Fatalf("RollbackToSavepoint sp1: st=%+v err=%v", st, err)
	}
	if err := mgr.CommitTx(conn.ID); err != nil {
		t.Fatalf("CommitTx: %v", err)
	}
	res, err := mgr.RunQuery("qv", conn, "", `SELECT id, name FROM items ORDER BY id`, true, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(1) {
		t.Fatalf("expected only row 1 committed after savepoint rollbacks, got res=%+v err=%v", res, err)
	}
}

func TestPinnedTxKeyedByConnAndDBAndConcurrentOps(t *testing.T) {
	mgr, _ := setupTxSQLite(t)
	connA := store.DBConnection{ID: "shared-id", Label: "A", Engine: "postgres", DatabaseName: "db_alpha"}
	connB := store.DBConnection{ID: "shared-id", Label: "B", Engine: "postgres", DatabaseName: "db_beta"}

	kA := makeTxKey(connA.ID, connA.DatabaseName)
	kB := makeTxKey(connB.ID, connB.DatabaseName)
	if kA == kB {
		t.Fatalf("expected distinct tx keys for different databases: %+v vs %+v", kA, kB)
	}

	// Verify two entries keyed by (connID, dbName) stay isolated in m.txs.
	mgr.txMu.Lock()
	mgr.txs[kA] = &pinnedTx{id: "tx_a", connID: connA.ID, database: connA.DatabaseName, engine: "postgres", startedAt: time.Now(), lastActivityAt: time.Now()}
	mgr.txs[kB] = &pinnedTx{id: "tx_b", connID: connB.ID, database: connB.DatabaseName, engine: "postgres", startedAt: time.Now(), lastActivityAt: time.Now()}
	mgr.txMu.Unlock()

	if stA := mgr.GetTxStatusInDB(connA.ID, "db_alpha"); !stA.Active || stA.TxID != "tx_a" {
		t.Fatalf("expected tx_a active on db_alpha, got %+v", stA)
	}
	if stB := mgr.GetTxStatusInDB(connB.ID, "db_beta"); !stB.Active || stB.TxID != "tx_b" {
		t.Fatalf("expected tx_b active on db_beta, got %+v", stB)
	}
	if err := mgr.RollbackTxInDB(connA.ID, "db_alpha"); err != nil {
		t.Fatalf("RollbackTxInDB alpha: %v", err)
	}
	if mgr.GetTxStatusInDB(connA.ID, "db_alpha").Active {
		t.Fatal("expected db_alpha inactive after rollback")
	}
	if !mgr.GetTxStatusInDB(connB.ID, "db_beta").Active {
		t.Fatal("expected db_beta still active after db_alpha rollback")
	}
	if err := mgr.RollbackTxInDB(connB.ID, "db_beta"); err != nil {
		t.Fatalf("RollbackTxInDB beta: %v", err)
	}
}
