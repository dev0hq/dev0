package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const defaultTxIdleTimeout = 5 * time.Minute

// TxStatus summarizes the state of an opt-in pinned session transaction on a connection.
type TxStatus struct {
	Active         bool   `json:"active"`
	ConnID         string `json:"connId"`
	TxID           string `json:"txId,omitempty"`
	StartedAt      string `json:"startedAt,omitempty"`
	LastActivityAt string `json:"lastActivityAt,omitempty"`
	IdleTimeoutSec int    `json:"idleTimeoutSec,omitempty"`
	StatementCount int    `json:"statementCount,omitempty"`
}

type pinnedTx struct {
	id             string
	connID         string
	tx             *sql.Tx
	startedAt      time.Time
	lastActivityAt time.Time
	idleTimeout    time.Duration
	statementCount int
	timer          *time.Timer
	done           bool
}

func (p *pinnedTx) statusLocked() TxStatus {
	return TxStatus{
		Active:         !p.done,
		ConnID:         p.connID,
		TxID:           p.id,
		StartedAt:      p.startedAt.UTC().Format(time.RFC3339),
		LastActivityAt: p.lastActivityAt.UTC().Format(time.RFC3339),
		IdleTimeoutSec: int(p.idleTimeout / time.Second),
		StatementCount: p.statementCount,
	}
}

func newTxID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "tx_" + hex.EncodeToString(b[:])
}

// SetTxIdleTimeout overrides the idle auto-rollback timeout (intended for tests; <= 0 resets to 5 minutes).
func (m *Manager) SetTxIdleTimeout(d time.Duration) {
	m.txMu.Lock()
	m.txIdleTimeout = d
	m.txMu.Unlock()
}

func (m *Manager) effectiveTxIdleTimeoutLocked() time.Duration {
	if m.txIdleTimeout > 0 {
		return m.txIdleTimeout
	}
	return defaultTxIdleTimeout
}

// BeginTx opens an opt-in pinned session transaction on conn with automatic 5-minute idle rollback.
func (m *Manager) BeginTx(ctx context.Context, conn store.DBConnection, password string) (TxStatus, error) {
	if conn.ReadOnly {
		return TxStatus{}, fmt.Errorf("cannot begin transaction on read-only connection %q", conn.Label)
	}
	connID := strings.TrimSpace(conn.ID)
	if connID == "" {
		return TxStatus{}, fmt.Errorf("connection id is required to begin a session transaction")
	}

	m.txMu.Lock()
	if m.txs == nil {
		m.txs = make(map[string]*pinnedTx)
	}
	if existing, ok := m.txs[connID]; ok && !existing.done {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("a transaction is already active for connection %q", conn.Label)
	}
	timeout := m.effectiveTxIdleTimeoutLocked()
	m.txMu.Unlock()

	handle, _, err := m.acquire(conn, password)
	if err != nil {
		return TxStatus{}, err
	}

	// Keep the transaction bound to a background context so it outlives the BeginTx RPC call,
	// while still honoring caller cancellation before BEGIN finishes.
	if ctx != nil {
		if cerr := ctx.Err(); cerr != nil {
			return TxStatus{}, cerr
		}
	}
	tx, err := handle.BeginTx(context.Background(), nil)
	if err != nil {
		return TxStatus{}, scrubErrSecret(fmt.Errorf("begin transaction: %w", err), password)
	}

	now := time.Now().UTC()
	id := newTxID()
	entry := &pinnedTx{
		id:             id,
		connID:         connID,
		tx:             tx,
		startedAt:      now,
		lastActivityAt: now,
		idleTimeout:    timeout,
	}

	m.txMu.Lock()
	if existing, ok := m.txs[connID]; ok && !existing.done {
		m.txMu.Unlock()
		_ = tx.Rollback()
		return TxStatus{}, fmt.Errorf("a transaction is already active for connection %q", conn.Label)
	}
	entry.timer = time.AfterFunc(timeout, func() {
		m.autoRollbackTx(connID, id)
	})
	m.txs[connID] = entry
	st := entry.statusLocked()
	m.txMu.Unlock()
	return st, nil
}

func (m *Manager) autoRollbackTx(connID, txID string) {
	m.txMu.Lock()
	entry, ok := m.txs[connID]
	if !ok || entry.done || entry.id != txID {
		m.txMu.Unlock()
		return
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, connID)
	tx := entry.tx
	m.txMu.Unlock()

	if tx != nil {
		_ = tx.Rollback()
	}
}

// CommitTx commits and clears the active pinned session transaction for connID.
func (m *Manager) CommitTx(connID string) error {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	entry, ok := m.txs[id]
	if !ok || entry.done {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, id)
	tx := entry.tx
	m.txMu.Unlock()

	if tx == nil {
		return nil
	}
	return tx.Commit()
}

// RollbackTx rolls back and clears the active pinned session transaction for connID.
func (m *Manager) RollbackTx(connID string) error {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	entry, ok := m.txs[id]
	if !ok || entry.done {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, id)
	tx := entry.tx
	m.txMu.Unlock()

	if tx == nil {
		return nil
	}
	return tx.Rollback()
}

// GetTxStatus returns the current pinned transaction status for connID (Active: false if none).
func (m *Manager) GetTxStatus(connID string) TxStatus {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if entry, ok := m.txs[id]; ok && !entry.done {
		return entry.statusLocked()
	}
	return TxStatus{Active: false, ConnID: id}
}

// RollbackAllTxs safely rolls back every active pinned transaction (used during shutdown).
func (m *Manager) RollbackAllTxs() {
	m.txMu.Lock()
	var pending []*sql.Tx
	for connID, entry := range m.txs {
		if !entry.done {
			entry.done = true
			if entry.timer != nil {
				entry.timer.Stop()
			}
			if entry.tx != nil {
				pending = append(pending, entry.tx)
			}
		}
		delete(m.txs, connID)
	}
	m.txMu.Unlock()

	for _, tx := range pending {
		_ = tx.Rollback()
	}
}

func (m *Manager) activeTx(connID string) (*sql.Tx, bool) {
	id := strings.TrimSpace(connID)
	if id == "" {
		return nil, false
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	entry, ok := m.txs[id]
	if !ok || entry.done || entry.tx == nil {
		return nil, false
	}
	entry.lastActivityAt = time.Now().UTC()
	entry.statementCount++
	if entry.timer != nil {
		entry.timer.Reset(entry.idleTimeout)
	}
	return entry.tx, true
}
