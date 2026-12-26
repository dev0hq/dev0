package db

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestIdleReaperSkipsPinnedTransactions(t *testing.T) {
	mgr, conn := setupTxSQLite(t)
	defer mgr.ClosePools()

	if _, err := mgr.BeginTx(context.Background(), conn, ""); err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	key := dbPoolKey{mgr: mgr, connID: conn.ID, database: conn.DatabaseName}

	// Age the pool entry beyond the 2m idle TTL while the pinned tx is active.
	dbPoolMu.Lock()
	entry, ok := dbPools[key]
	if ok {
		entry.lastUsed = time.Now().Add(-dbPoolIdleTTL - 30*time.Second)
	}
	dbPoolMu.Unlock()
	if !ok {
		t.Fatal("expected pooled handle for active transaction")
	}

	reapIdleDBPools()
	dbPoolMu.Lock()
	_, stillPresent := dbPools[key]
	dbPoolMu.Unlock()
	if !stillPresent {
		t.Fatal("expected idle reaper to preserve pool with active pinned transaction")
	}

	// After committing the tx, the aged pool must be reaped normally.
	if err := mgr.CommitTx(conn.ID); err != nil {
		t.Fatalf("CommitTx: %v", err)
	}
	reapIdleDBPools()
	dbPoolMu.Lock()
	_, afterCommit := dbPools[key]
	dbPoolMu.Unlock()
	if afterCommit {
		t.Fatal("expected idle reaper to reap aged pool after transaction ended")
	}
}

func TestAcquireLRUEvictionSkipsPinnedTransactions(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(nil)
	defer mgr.ClosePools()

	pinnedConn := store.DBConnection{
		ID:       "lru-pinned",
		Label:    "Pinned",
		Engine:   "sqlite",
		FilePath: filepath.Join(dir, "pinned.sqlite"),
	}
	if _, err := mgr.BeginTx(context.Background(), pinnedConn, ""); err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	pinnedKey := dbPoolKey{mgr: mgr, connID: pinnedConn.ID}
	dbPoolMu.Lock()
	if e, ok := dbPools[pinnedKey]; ok {
		e.lastUsed = time.Now().Add(-time.Hour)
	}
	dbPoolMu.Unlock()

	for i := range maxDBPools + 2 {
		c := store.DBConnection{
			ID:       fmt.Sprintf("lru-extra-%d", i),
			Label:    fmt.Sprintf("Extra %d", i),
			Engine:   "sqlite",
			FilePath: filepath.Join(dir, fmt.Sprintf("extra_%d.sqlite", i)),
		}
		if _, release, err := mgr.acquire(c, ""); err != nil {
			t.Fatalf("acquire %s: %v", c.ID, err)
		} else {
			release()
		}
	}

	dbPoolMu.Lock()
	_, stillPinned := dbPools[pinnedKey]
	dbPoolMu.Unlock()
	if !stillPinned {
		t.Fatal("expected acquire LRU eviction to skip pool with active pinned transaction")
	}
	_ = mgr.RollbackTx(pinnedConn.ID)
}
