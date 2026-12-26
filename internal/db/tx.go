package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const defaultTxIdleTimeout = 5 * time.Minute

var savepointIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// TxOptions configures isolation level and read-only mode for a pinned session transaction.
type TxOptions struct {
	Isolation string `json:"isolation,omitempty"` // default | read_uncommitted | read_committed | repeatable_read | serializable
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// TxStatus summarizes the state of an opt-in pinned session transaction on a connection.
type TxStatus struct {
	Active         bool     `json:"active"`
	ConnID         string   `json:"connId"`
	TxID           string   `json:"txId,omitempty"`
	StartedAt      string   `json:"startedAt,omitempty"`
	LastActivityAt string   `json:"lastActivityAt,omitempty"`
	IdleTimeoutSec int      `json:"idleTimeoutSec,omitempty"`
	StatementCount int      `json:"statementCount,omitempty"`
	Isolation      string   `json:"isolation,omitempty"`
	ReadOnly       bool     `json:"readOnly,omitempty"`
	Savepoints     []string `json:"savepoints,omitempty"`
}

type pinnedTx struct {
	id             string
	connID         string
	engine         string
	tx             *sql.Tx
	isolation      string
	readOnly       bool
	savepoints     []string
	startedAt      time.Time
	lastActivityAt time.Time
	idleTimeout    time.Duration
	statementCount int
	timer          *time.Timer
	done           bool
}

func (p *pinnedTx) statusLocked() TxStatus {
	var sps []string
	if len(p.savepoints) > 0 {
		sps = make([]string, len(p.savepoints))
		copy(sps, p.savepoints)
	}
	return TxStatus{
		Active:         !p.done,
		ConnID:         p.connID,
		TxID:           p.id,
		StartedAt:      p.startedAt.UTC().Format(time.RFC3339),
		LastActivityAt: p.lastActivityAt.UTC().Format(time.RFC3339),
		IdleTimeoutSec: int(p.idleTimeout / time.Second),
		StatementCount: p.statementCount,
		Isolation:      p.isolation,
		ReadOnly:       p.readOnly,
		Savepoints:     sps,
	}
}

func newTxID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "tx_" + hex.EncodeToString(b[:])
}

func parseTxIsolationLevel(raw string) (sql.IsolationLevel, string, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.ReplaceAll(norm, "-", "_")
	norm = strings.ReplaceAll(norm, " ", "_")
	switch norm {
	case "", "default":
		return sql.LevelDefault, "default", nil
	case "read_uncommitted":
		return sql.LevelReadUncommitted, "read_uncommitted", nil
	case "read_committed":
		return sql.LevelReadCommitted, "read_committed", nil
	case "repeatable_read":
		return sql.LevelRepeatableRead, "repeatable_read", nil
	case "serializable":
		return sql.LevelSerializable, "serializable", nil
	default:
		return sql.LevelDefault, "", fmt.Errorf("unsupported transaction isolation level %q", raw)
	}
}

func validateSavepointName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !savepointIdentRe.MatchString(trimmed) {
		return "", fmt.Errorf("invalid savepoint name %q (use letters, digits, and underscores; max 64 chars)", name)
	}
	return trimmed, nil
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
	return m.BeginTxWithOptions(ctx, conn, password, TxOptions{})
}

// BeginTxWithOptions opens a pinned session transaction with configurable isolation level and read-only mode.
func (m *Manager) BeginTxWithOptions(ctx context.Context, conn store.DBConnection, password string, opts TxOptions) (TxStatus, error) {
	if conn.ReadOnly && !opts.ReadOnly {
		return TxStatus{}, fmt.Errorf("cannot begin write transaction on read-only connection %q", conn.Label)
	}
	isoLevel, isoName, err := parseTxIsolationLevel(opts.Isolation)
	if err != nil {
		return TxStatus{}, err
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
	txOpts := &sql.TxOptions{Isolation: isoLevel, ReadOnly: opts.ReadOnly}
	tx, err := handle.BeginTx(context.Background(), txOpts)
	if err != nil {
		return TxStatus{}, scrubErrSecret(fmt.Errorf("begin transaction: %w", err), password)
	}

	now := time.Now().UTC()
	id := newTxID()
	entry := &pinnedTx{
		id:             id,
		connID:         connID,
		engine:         strings.ToLower(strings.TrimSpace(conn.Engine)),
		tx:             tx,
		isolation:      isoName,
		readOnly:       opts.ReadOnly,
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

func (m *Manager) lookupActiveTxForSavepoint(connID string) (*pinnedTx, error) {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	defer m.txMu.Unlock()
	entry, ok := m.txs[id]
	if !ok || entry.done || entry.tx == nil {
		return nil, fmt.Errorf("no active transaction for connection %q", id)
	}
	return entry, nil
}

func (m *Manager) savepointIdxLocked(entry *pinnedTx, name string) int {
	for i := len(entry.savepoints) - 1; i >= 0; i-- {
		if strings.EqualFold(entry.savepoints[i], name) {
			return i
		}
	}
	return -1
}

// Savepoint creates a named SAVEPOINT inside the active pinned transaction and pushes it onto the stack.
func (m *Manager) Savepoint(connID, name string) (TxStatus, error) {
	clean, err := validateSavepointName(name)
	if err != nil {
		return TxStatus{}, err
	}
	entry, err := m.lookupActiveTxForSavepoint(connID)
	if err != nil {
		return TxStatus{}, err
	}
	stmt := "SAVEPOINT " + clean
	if isMSSQL(entry.engine) {
		stmt = "SAVE TRANSACTION " + clean
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := entry.tx.ExecContext(ctx, stmt); err != nil {
		return TxStatus{}, fmt.Errorf("create savepoint %q: %w", clean, err)
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if entry.done {
		return TxStatus{}, fmt.Errorf("transaction closed before savepoint completed")
	}
	entry.savepoints = append(entry.savepoints, clean)
	entry.lastActivityAt = time.Now().UTC()
	if entry.timer != nil {
		entry.timer.Reset(entry.idleTimeout)
	}
	return entry.statusLocked(), nil
}

// ReleaseSavepoint releases the named savepoint (or top of stack when name is empty) and pops any nested savepoints.
func (m *Manager) ReleaseSavepoint(connID, name string) (TxStatus, error) {
	entry, err := m.lookupActiveTxForSavepoint(connID)
	if err != nil {
		return TxStatus{}, err
	}
	if isMSSQL(entry.engine) {
		return TxStatus{}, fmt.Errorf("RELEASE SAVEPOINT is not supported on MSSQL")
	}
	m.txMu.Lock()
	if len(entry.savepoints) == 0 {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("no active savepoints on transaction")
	}
	target := strings.TrimSpace(name)
	if target == "" {
		target = entry.savepoints[len(entry.savepoints)-1]
	} else {
		clean, verr := validateSavepointName(target)
		if verr != nil {
			m.txMu.Unlock()
			return TxStatus{}, verr
		}
		target = clean
	}
	idx := m.savepointIdxLocked(entry, target)
	if idx < 0 {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("savepoint %q is not active", target)
	}
	canonical := entry.savepoints[idx]
	m.txMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := entry.tx.ExecContext(ctx, "RELEASE SAVEPOINT "+canonical); err != nil {
		return TxStatus{}, fmt.Errorf("release savepoint %q: %w", canonical, err)
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if entry.done {
		return TxStatus{}, fmt.Errorf("transaction closed before savepoint release completed")
	}
	if curIdx := m.savepointIdxLocked(entry, canonical); curIdx >= 0 {
		entry.savepoints = entry.savepoints[:curIdx]
	}
	entry.lastActivityAt = time.Now().UTC()
	if entry.timer != nil {
		entry.timer.Reset(entry.idleTimeout)
	}
	return entry.statusLocked(), nil
}

// RollbackToSavepoint rolls back work performed after the named savepoint (or top of stack when name is empty),
// keeping the target savepoint active and popping any nested savepoints created after it.
func (m *Manager) RollbackToSavepoint(connID, name string) (TxStatus, error) {
	entry, err := m.lookupActiveTxForSavepoint(connID)
	if err != nil {
		return TxStatus{}, err
	}
	m.txMu.Lock()
	if len(entry.savepoints) == 0 {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("no active savepoints on transaction")
	}
	target := strings.TrimSpace(name)
	if target == "" {
		target = entry.savepoints[len(entry.savepoints)-1]
	} else {
		clean, verr := validateSavepointName(target)
		if verr != nil {
			m.txMu.Unlock()
			return TxStatus{}, verr
		}
		target = clean
	}
	idx := m.savepointIdxLocked(entry, target)
	if idx < 0 {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("savepoint %q is not active", target)
	}
	canonical := entry.savepoints[idx]
	m.txMu.Unlock()

	stmt := "ROLLBACK TO SAVEPOINT " + canonical
	if isMSSQL(entry.engine) {
		stmt = "ROLLBACK TRANSACTION " + canonical
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := entry.tx.ExecContext(ctx, stmt); err != nil {
		return TxStatus{}, fmt.Errorf("rollback to savepoint %q: %w", canonical, err)
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if entry.done {
		return TxStatus{}, fmt.Errorf("transaction closed before savepoint rollback completed")
	}
	if curIdx := m.savepointIdxLocked(entry, canonical); curIdx >= 0 {
		entry.savepoints = entry.savepoints[:curIdx+1]
	}
	entry.lastActivityAt = time.Now().UTC()
	if entry.timer != nil {
		entry.timer.Reset(entry.idleTimeout)
	}
	return entry.statusLocked(), nil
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
