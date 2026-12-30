package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

func (m *DBModule) brokerEndpoint() string {
	m.mu.RLock()
	ep := strings.TrimSpace(m.daemonEndpoint)
	m.mu.RUnlock()
	return ep
}

func (m *DBModule) daemonPoolEnabled(deps Deps) bool {
	return deps.Config != nil && deps.Config().Daemon.Enabled
}

func (m *DBModule) ensurePoolEntry(broker *daemon.DBPoolBroker, conn store.DBConnection) daemon.PoolEntry {
	entry := daemon.PoolEntry{
		ID:          conn.ID,
		ConnID:      conn.ID,
		Driver:      conn.Engine,
		Label:       conn.Label,
		ActiveConns: 1,
		LastUsedAt:  time.Now().UTC(),
	}
	if broker != nil {
		if _, err := broker.RecordTelemetry(conn.ID, 0, 1, 0, 0); err != nil {
			_ = broker.Upsert(entry)
		}
	}
	return entry
}

func (m *DBModule) pinPoolTx(deps Deps, conn store.DBConnection, txID string) {
	id := strings.TrimSpace(conn.ID)
	tid := strings.TrimSpace(txID)
	if id == "" || tid == "" {
		return
	}
	broker := m.ensureLocalPoolBroker()
	entry := m.ensurePoolEntry(broker, conn)
	if broker != nil {
		_, _ = broker.PinTx(id, tid)
	}
	if m.daemonPoolEnabled(deps) {
		ep := m.brokerEndpoint()
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			if _, err := PinDaemonDBPoolTx(ctx, ep, id, tid); err != nil {
				_ = UpsertDaemonDBPool(ctx, ep, entry)
				_, _ = PinDaemonDBPoolTx(ctx, ep, id, tid)
			}
		}()
	}
}

func (m *DBModule) unpinPoolTx(deps Deps, connID, txID string) {
	id := strings.TrimSpace(connID)
	tid := strings.TrimSpace(txID)
	if id == "" || tid == "" {
		return
	}
	m.mu.RLock()
	broker := m.poolBroker
	m.mu.RUnlock()
	if broker != nil {
		_, _ = broker.UnpinTx(id, tid)
	}
	if m.daemonPoolEnabled(deps) {
		ep := m.brokerEndpoint()
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			_, _ = UnpinDaemonDBPoolTx(ctx, ep, id, tid)
		}()
	}
}

func (m *DBModule) rollbackAndUnpinTx(sqlMgr *db.Manager, deps Deps, connID string) {
	txID := sqlMgr.GetTxStatus(connID).TxID
	if err := sqlMgr.RollbackTx(connID); err == nil && txID != "" {
		m.unpinPoolTx(deps, connID, txID)
	}
}

func (m *DBModule) nextPoolEntry(conn store.DBConnection, deltaQueries uint64) daemon.PoolEntry {
	id := strings.TrimSpace(conn.ID)
	if id == "" {
		return daemon.PoolEntry{}
	}
	m.poolMu.Lock()
	if m.poolCounts == nil {
		m.poolCounts = make(map[string]uint64)
	}
	m.poolCounts[id] += deltaQueries
	count := m.poolCounts[id]
	m.poolMu.Unlock()

	return daemon.PoolEntry{
		ID:           id,
		ConnID:       id,
		Driver:       conn.Engine,
		Label:        conn.Label,
		ActiveConns:  1,
		TotalQueries: count,
		LastUsedAt:   time.Now().UTC(),
	}
}

func (m *DBModule) recordLocalPoolUsage(conn store.DBConnection, deltaQueries uint64) daemon.PoolEntry {
	id := strings.TrimSpace(conn.ID)
	if id == "" {
		return daemon.PoolEntry{}
	}
	broker := m.ensureLocalPoolBroker()
	if broker == nil {
		return daemon.PoolEntry{}
	}
	entry := m.nextPoolEntry(conn, deltaQueries)
	if _, err := broker.RecordTelemetry(id, deltaQueries, 1, 0, 0); err != nil {
		_ = broker.Upsert(entry)
	}
	return entry
}

func (m *DBModule) reportPoolTelemetry(deps Deps, conn store.DBConnection, deltaQueries uint64) {
	id := strings.TrimSpace(conn.ID)
	if id == "" {
		return
	}
	var entry daemon.PoolEntry
	if !m.daemonPoolEnabled(deps) {
		entry = m.recordLocalPoolUsage(conn, deltaQueries)
	} else {
		m.mu.RLock()
		hasLocal := m.poolBroker != nil
		m.mu.RUnlock()
		if hasLocal {
			entry = m.recordLocalPoolUsage(conn, deltaQueries)
		} else {
			entry = m.nextPoolEntry(conn, deltaQueries)
		}
	}
	if entry.ID == "" {
		return
	}
	if m.daemonPoolEnabled(deps) {
		ep := m.brokerEndpoint()
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			if _, err := ReportDaemonDBPoolTelemetry(ctx, ep, id, deltaQueries, 1, 0, 0); err != nil {
				_ = UpsertDaemonDBPool(ctx, ep, entry)
			}
		}()
	}
}

func (m *DBModule) evictPoolV2(deps Deps, connID string, force bool) (bool, error) {
	id := strings.TrimSpace(connID)
	if id == "" {
		return false, nil
	}
	m.mu.RLock()
	broker := m.poolBroker
	m.mu.RUnlock()
	evicted := false
	if broker != nil {
		var err error
		evicted, err = broker.EvictV2(id, force)
		if err != nil {
			// Honor DBPoolBroker v2 ErrPoolPinned: never bypass broker protection.
			return false, err
		}
	}
	if !evicted {
		db.EvictPool(id)
	}
	redisx.EvictPool(id)
	m.poolMu.Lock()
	delete(m.poolCounts, id)
	m.poolMu.Unlock()
	if m.daemonPoolEnabled(deps) {
		ep := m.brokerEndpoint()
		useDP := DaemonOwnDataPlane(deps.Config().Daemon)
		m.bgWG.Add(1)
		go func() {
			defer m.bgWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			if useDP {
				if _, err := EvictDaemonDataPlanePool(ctx, ep, id, force); err == nil || !shouldFallbackDataPlaneErr(err) {
					return
				}
			}
			_, _ = EvictDaemonDBPoolForce(ctx, ep, id, force)
		}()
	}
	return evicted, nil
}

// DiscoveredDBSource represents a workspace (.dev0.json) or remote-tunneled database
// surfaced alongside saved SQL connections and db:driver plugins in the DB sidebar.
type DiscoveredDBSource struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // workspace | remote
	Label        string `json:"label"`
	Engine       string `json:"engine"` // mysql | postgres | sqlite
	Host         string `json:"host"`
	Port         int    `json:"port"`
	DatabaseName string `json:"databaseName,omitempty"`
	SourceName   string `json:"sourceName"`
	Env          string `json:"env"`
	ReadOnly     bool   `json:"readOnly"`
}

// BeginDBTx starts an opt-in pinned session transaction on connID (5-minute idle auto-rollback).
func (api *DBAPI) BeginDBTx(connID string) (db.TxStatus, error) {
	return api.BeginDBTxWithOptions(connID, db.TxOptions{})
}

// BeginDBTxWithOptions starts a pinned session transaction with configurable isolation level and read-only toggle.
func (api *DBAPI) BeginDBTxWithOptions(connID string, opts db.TxOptions) (db.TxStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TxStatus{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return db.TxStatus{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	st, err := sqlMgr.BeginTxWithOptions(ctx, c, pw, opts)
	if err != nil {
		return db.TxStatus{}, err
	}
	api.m.pinPoolTx(deps, c, st.TxID)
	if deps.Log != nil {
		mode := "rw"
		if st.ReadOnly {
			mode = "ro"
		}
		deps.Log("db", "info", fmt.Sprintf("started pinned transaction %s on %s (%s/%s, idle auto-rollback %ds)", st.TxID, c.Label, st.Isolation, mode, st.IdleTimeoutSec))
	}
	return st, nil
}

// SavepointDBTx creates a named SAVEPOINT inside the active pinned transaction for connID.
func (api *DBAPI) SavepointDBTx(connID, name string) (db.TxStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TxStatus{}, err
	}
	st, err := sqlMgr.Savepoint(connID, name)
	if err != nil {
		return db.TxStatus{}, err
	}
	if deps.Log != nil {
		deps.Log("db", "info", fmt.Sprintf("created savepoint %q on %s", strings.TrimSpace(name), connID))
	}
	return st, nil
}

// ReleaseDBSavepoint releases the named savepoint (or top of stack when name is empty).
func (api *DBAPI) ReleaseDBSavepoint(connID, name string) (db.TxStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TxStatus{}, err
	}
	st, err := sqlMgr.ReleaseSavepoint(connID, name)
	if err != nil {
		return db.TxStatus{}, err
	}
	if deps.Log != nil {
		deps.Log("db", "ok", fmt.Sprintf("released savepoint on %s", connID))
	}
	return st, nil
}

// RollbackDBToSavepoint rolls back work after the named savepoint (or top of stack when name is empty).
func (api *DBAPI) RollbackDBToSavepoint(connID, name string) (db.TxStatus, error) {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return db.TxStatus{}, err
	}
	st, err := sqlMgr.RollbackToSavepoint(connID, name)
	if err != nil {
		return db.TxStatus{}, err
	}
	if deps.Log != nil {
		deps.Log("db", "warn", fmt.Sprintf("rolled back to savepoint on %s", connID))
	}
	return st, nil
}

// CommitDBTx commits the active pinned session transaction on connID.
func (api *DBAPI) CommitDBTx(connID string) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	txID := sqlMgr.GetTxStatus(connID).TxID
	if err := sqlMgr.CommitTx(connID); err != nil {
		return err
	}
	api.m.unpinPoolTx(deps, connID, txID)
	if deps.Log != nil {
		deps.Log("db", "ok", fmt.Sprintf("committed pinned transaction on %s", connID))
	}
	return nil
}

// RollbackDBTx rolls back the active pinned session transaction on connID.
func (api *DBAPI) RollbackDBTx(connID string) error {
	sqlMgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	txID := sqlMgr.GetTxStatus(connID).TxID
	if err := sqlMgr.RollbackTx(connID); err != nil {
		return err
	}
	api.m.unpinPoolTx(deps, connID, txID)
	if deps.Log != nil {
		deps.Log("db", "warn", fmt.Sprintf("rolled back pinned transaction on %s", connID))
	}
	return nil
}

// GetDBTxStatus returns the active pinned transaction status for connID.
func (api *DBAPI) GetDBTxStatus(connID string) (db.TxStatus, error) {
	sqlMgr, _, err := api.m.state()
	if err != nil {
		return db.TxStatus{}, err
	}
	return sqlMgr.GetTxStatus(connID), nil
}

// ListUnifiedDBSources discovers workspace (.dev0.json) and remote devbox tunneled database
// endpoints so the DB sidebar can display them alongside saved connections and db:driver plugins.
func (api *DBAPI) ListUnifiedDBSources() ([]DiscoveredDBSource, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	out := make([]DiscoveredDBSource, 0)

	// 1. Discover database blocks declared in site .dev0.json manifests.
	if deps.ListSites != nil {
		for _, site := range deps.ListSites() {
			manifestPath := filepath.Join(site.Path, ".dev0.json")
			raw, rerr := fsutil.ReadFileCapped(manifestPath, 256<<10)
			if rerr != nil {
				continue
			}
			var parsed struct {
				Name     string `json:"name"`
				Database *struct {
					Engine string `json:"engine"`
					Name   string `json:"name"`
					Host   string `json:"host"`
					Port   int    `json:"port"`
				} `json:"database"`
			}
			if json.Unmarshal(raw, &parsed) != nil || parsed.Database == nil {
				continue
			}
			eng := strings.ToLower(strings.TrimSpace(parsed.Database.Engine))
			if eng == "" {
				eng = "mysql"
			}
			if eng != "mysql" && eng != "postgres" && eng != "sqlite" {
				continue
			}
			host := strings.TrimSpace(parsed.Database.Host)
			if host == "" {
				host = "127.0.0.1"
			}
			port := parsed.Database.Port
			if port <= 0 {
				switch eng {
				case "postgres":
					port = 5432
				case "mysql":
					port = 3306
				}
			}
			wsName := strings.TrimSpace(parsed.Name)
			if wsName == "" {
				wsName = site.Name
			}
			dbName := strings.TrimSpace(parsed.Database.Name)
			if dbName == "" {
				dbName = site.Name
			}
			out = append(out, DiscoveredDBSource{
				ID:           "ws:" + site.Name + ":" + eng,
				Kind:         "workspace",
				Label:        fmt.Sprintf("%s (%s)", wsName, dbName),
				Engine:       eng,
				Host:         host,
				Port:         port,
				DatabaseName: dbName,
				SourceName:   wsName,
				Env:          "local",
			})
		}
	}

	// 2. Discover remote devbox SQL database tunnels from remote_devboxes (if table exists).
	if deps.DB != nil && deps.DB.SQL() != nil {
		rows, qerr := deps.DB.SQL().QueryContext(context.Background(), `SELECT id, name, environment, tunnels_json FROM remote_devboxes ORDER BY name`)
		if qerr == nil {
			defer func() { _ = rows.Close() }()
			for rows.Next() {
				var id, name, env, tunnelsJSON string
				if rows.Scan(&id, &name, &env, &tunnelsJSON) != nil {
					continue
				}
				var tunnels []struct {
					Name       string `json:"name"`
					LocalPort  int    `json:"localPort"`
					RemotePort int    `json:"remotePort"`
				}
				if json.Unmarshal([]byte(tunnelsJSON), &tunnels) != nil {
					continue
				}
				for _, tun := range tunnels {
					eng := inferSQLTunnelEngine(tun.Name, tun.RemotePort)
					if eng == "" || tun.LocalPort <= 0 {
						continue
					}
					normEnv := strings.ToLower(strings.TrimSpace(env))
					if normEnv == "" {
						normEnv = "staging"
					}
					tunLabel := strings.TrimSpace(tun.Name)
					if tunLabel == "" {
						tunLabel = eng
					}
					out = append(out, DiscoveredDBSource{
						ID:         fmt.Sprintf("remote:%s:%d", id, tun.LocalPort),
						Kind:       "remote",
						Label:      fmt.Sprintf("%s · %s", name, tunLabel),
						Engine:     eng,
						Host:       "127.0.0.1",
						Port:       tun.LocalPort,
						SourceName: name,
						Env:        normEnv,
						ReadOnly:   db.IsProdEnv(normEnv),
					})
				}
			}
			_ = rows.Err()
		}
	}

	return out, nil
}

func inferSQLTunnelEngine(name string, remotePort int) string {
	low := strings.ToLower(strings.TrimSpace(name))
	switch {
	case remotePort == 5432 || remotePort == 5433 || strings.Contains(low, "postgres") || strings.Contains(low, "psql") || low == "pg":
		return "postgres"
	case remotePort == 3306 || remotePort == 33060 || strings.Contains(low, "mysql") || strings.Contains(low, "mariadb"):
		return "mysql"
	default:
		return ""
	}
}
