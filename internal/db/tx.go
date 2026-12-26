package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const defaultTxIdleTimeout = 5 * time.Minute

var savepointIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// txKey scopes a pinned session transaction to a (connection, database) pair.
type txKey struct {
	connID   string
	database string
}

func makeTxKey(connID, database string) txKey {
	return txKey{
		connID:   strings.TrimSpace(connID),
		database: strings.TrimSpace(database),
	}
}

// TxOptions configures isolation level and read-only mode for a pinned session transaction.
type TxOptions struct {
	Isolation string `json:"isolation,omitempty"` // default | read_uncommitted | read_committed | repeatable_read | serializable
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// TxStatus summarizes the state of an opt-in pinned session transaction on a connection/database.
type TxStatus struct {
	Active         bool     `json:"active"`
	ConnID         string   `json:"connId"`
	Database       string   `json:"database,omitempty"`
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
	opMu           sync.Mutex // serializes savepoint ops against commit/rollback/auto-rollback
	id             string
	connID         string
	database       string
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
		Database:       p.database,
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

// BeginTxWithOptions opens a pinned session transaction keyed by (conn.ID, conn.DatabaseName)
// with configurable isolation level and read-only mode.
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
	dbName := strings.TrimSpace(conn.DatabaseName)
	if strings.EqualFold(conn.Engine, "sqlite") {
		dbName = ""
	}
	key := makeTxKey(connID, dbName)

	m.txMu.Lock()
	if m.txs == nil {
		m.txs = make(map[txKey]*pinnedTx)
	}
	if existing, ok := m.txs[key]; ok && !existing.done {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("a transaction is already active for connection %q", conn.Label)
	}
	timeout := m.effectiveTxIdleTimeoutLocked()
	m.txMu.Unlock()

	handle, _, err := m.acquire(conn, password)
	if err != nil {
		return TxStatus{}, err
	}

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
		database:       dbName,
		engine:         strings.ToLower(strings.TrimSpace(conn.Engine)),
		tx:             tx,
		isolation:      isoName,
		readOnly:       opts.ReadOnly,
		startedAt:      now,
		lastActivityAt: now,
		idleTimeout:    timeout,
	}

	m.txMu.Lock()
	if existing, ok := m.txs[key]; ok && !existing.done {
		m.txMu.Unlock()
		_ = tx.Rollback()
		return TxStatus{}, fmt.Errorf("a transaction is already active for connection %q", conn.Label)
	}
	entry.timer = time.AfterFunc(timeout, func() {
		m.autoRollbackTx(key, id)
	})
	m.txs[key] = entry
	st := entry.statusLocked()
	m.txMu.Unlock()
	return st, nil
}

// resolveTxLocked returns the active tx matching (connID, dbName). When dbName is empty and no
// exact match exists, it falls back if exactly one transaction is active on connID.
func (m *Manager) resolveTxLocked(connID, dbName string) (txKey, *pinnedTx, bool) {
	key := makeTxKey(connID, dbName)
	if entry, ok := m.txs[key]; ok && entry != nil && !entry.done {
		return key, entry, true
	}
	if key.database != "" {
		return txKey{}, nil, false
	}
	var (
		foundKey   txKey
		foundEntry *pinnedTx
		matches    int
	)
	for k, e := range m.txs {
		if k.connID == key.connID && e != nil && !e.done {
			foundKey = k
			foundEntry = e
			matches++
		}
	}
	if matches == 1 {
		return foundKey, foundEntry, true
	}
	return txKey{}, nil, false
}

func (m *Manager) autoRollbackTx(key txKey, txID string) {
	m.txMu.Lock()
	entry, ok := m.txs[key]
	if !ok || entry.done || entry.id != txID {
		m.txMu.Unlock()
		return
	}
	m.txMu.Unlock()

	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	cur, ok := m.txs[key]
	if !ok || cur != entry || entry.done || entry.id != txID {
		m.txMu.Unlock()
		return
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, key)
	tx := entry.tx
	m.txMu.Unlock()

	if tx != nil {
		_ = tx.Rollback()
	}
}

func (m *Manager) lookupActiveTxForSavepoint(connID, dbName string) (*pinnedTx, error) {
	m.txMu.Lock()
	defer m.txMu.Unlock()
	_, entry, ok := m.resolveTxLocked(connID, dbName)
	if !ok || entry.tx == nil {
		return nil, fmt.Errorf("no active transaction for connection %q", strings.TrimSpace(connID))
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

// Savepoint creates a named SAVEPOINT inside the active pinned transaction for connID.
func (m *Manager) Savepoint(connID, name string) (TxStatus, error) {
	return m.SavepointInDB(connID, "", name)
}

// SavepointInDB creates a named SAVEPOINT inside the active pinned transaction for (connID, dbName),
// serialized against commit/rollback via entry.opMu.
func (m *Manager) SavepointInDB(connID, dbName, name string) (TxStatus, error) {
	clean, err := validateSavepointName(name)
	if err != nil {
		return TxStatus{}, err
	}
	entry, err := m.lookupActiveTxForSavepoint(connID, dbName)
	if err != nil {
		return TxStatus{}, err
	}
	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	if entry.done || entry.tx == nil {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("no active transaction for connection %q", strings.TrimSpace(connID))
	}
	m.txMu.Unlock()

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

// ReleaseSavepoint releases the named savepoint (or top of stack when name is empty).
func (m *Manager) ReleaseSavepoint(connID, name string) (TxStatus, error) {
	return m.ReleaseSavepointInDB(connID, "", name)
}

// ReleaseSavepointInDB releases the named savepoint for (connID, dbName), serialized against commit/rollback.
func (m *Manager) ReleaseSavepointInDB(connID, dbName, name string) (TxStatus, error) {
	entry, err := m.lookupActiveTxForSavepoint(connID, dbName)
	if err != nil {
		return TxStatus{}, err
	}
	if isMSSQL(entry.engine) {
		return TxStatus{}, fmt.Errorf("RELEASE SAVEPOINT is not supported on MSSQL")
	}
	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	if entry.done || entry.tx == nil {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("no active transaction for connection %q", strings.TrimSpace(connID))
	}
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

// RollbackToSavepoint rolls back work performed after the named savepoint (or top of stack when name is empty).
func (m *Manager) RollbackToSavepoint(connID, name string) (TxStatus, error) {
	return m.RollbackToSavepointInDB(connID, "", name)
}

// RollbackToSavepointInDB rolls back to a savepoint for (connID, dbName), serialized against commit/rollback.
func (m *Manager) RollbackToSavepointInDB(connID, dbName, name string) (TxStatus, error) {
	entry, err := m.lookupActiveTxForSavepoint(connID, dbName)
	if err != nil {
		return TxStatus{}, err
	}
	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	if entry.done || entry.tx == nil {
		m.txMu.Unlock()
		return TxStatus{}, fmt.Errorf("no active transaction for connection %q", strings.TrimSpace(connID))
	}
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
	return m.CommitTxInDB(connID, "")
}

// CommitTxInDB commits and clears the active pinned session transaction for (connID, dbName).
func (m *Manager) CommitTxInDB(connID, dbName string) error {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	key, entry, ok := m.resolveTxLocked(id, dbName)
	if !ok {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	m.txMu.Unlock()

	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	cur, ok := m.txs[key]
	if !ok || cur != entry || entry.done {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, key)
	tx := entry.tx
	m.txMu.Unlock()

	if tx == nil {
		return nil
	}
	return tx.Commit()
}

// RollbackTx rolls back and clears the active pinned session transaction for connID.
func (m *Manager) RollbackTx(connID string) error {
	return m.RollbackTxInDB(connID, "")
}

// RollbackTxInDB rolls back and clears the active pinned session transaction for (connID, dbName).
func (m *Manager) RollbackTxInDB(connID, dbName string) error {
	id := strings.TrimSpace(connID)
	m.txMu.Lock()
	key, entry, ok := m.resolveTxLocked(id, dbName)
	if !ok {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	m.txMu.Unlock()

	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.txMu.Lock()
	cur, ok := m.txs[key]
	if !ok || cur != entry || entry.done {
		m.txMu.Unlock()
		return fmt.Errorf("no active transaction for connection %q", id)
	}
	entry.done = true
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(m.txs, key)
	tx := entry.tx
	m.txMu.Unlock()

	if tx == nil {
		return nil
	}
	return tx.Rollback()
}

// GetTxStatus returns the current pinned transaction status for connID (Active: false if none).
func (m *Manager) GetTxStatus(connID string) TxStatus {
	return m.GetTxStatusInDB(connID, "")
}

// GetTxStatusInDB returns the current pinned transaction status for (connID, dbName).
func (m *Manager) GetTxStatusInDB(connID, dbName string) TxStatus {
	id := strings.TrimSpace(connID)
	db := strings.TrimSpace(dbName)
	m.txMu.Lock()
	defer m.txMu.Unlock()
	if _, entry, ok := m.resolveTxLocked(id, db); ok {
		return entry.statusLocked()
	}
	return TxStatus{Active: false, ConnID: id, Database: db}
}

// RollbackAllTxs safely rolls back every active pinned transaction (used during shutdown).
func (m *Manager) RollbackAllTxs() {
	m.txMu.Lock()
	entries := make([]*pinnedTx, 0, len(m.txs))
	for key, entry := range m.txs {
		if entry != nil && !entry.done {
			entries = append(entries, entry)
		}
		delete(m.txs, key)
	}
	m.txMu.Unlock()

	for _, entry := range entries {
		entry.opMu.Lock()
		m.txMu.Lock()
		alreadyDone := entry.done
		entry.done = true
		if entry.timer != nil {
			entry.timer.Stop()
		}
		tx := entry.tx
		m.txMu.Unlock()
		if !alreadyDone && tx != nil {
			_ = tx.Rollback()
		}
		entry.opMu.Unlock()
	}
}

func (m *Manager) activeTx(connID string, database ...string) (*sql.Tx, bool) {
	id := strings.TrimSpace(connID)
	if id == "" {
		return nil, false
	}
	dbName := ""
	if len(database) > 0 {
		dbName = strings.TrimSpace(database[0])
	}
	m.txMu.Lock()
	defer m.txMu.Unlock()
	_, entry, ok := m.resolveTxLocked(id, dbName)
	if !ok || entry.tx == nil {
		return nil, false
	}
	entry.lastActivityAt = time.Now().UTC()
	entry.statementCount++
	if entry.timer != nil {
		entry.timer.Reset(entry.idleTimeout)
	}
	return entry.tx, true
}
