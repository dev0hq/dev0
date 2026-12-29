package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// RedisModule owns the cursor-based Redis explorer, dedicated Redis connections, telemetry, and safe-mode console.
type RedisModule struct {
	mu                sync.RWMutex
	deps              Deps
	client            *redisx.Client
	daemonEndpoint    string
	daemonMonitors    map[string]*daemonRedisMonitor
	monitorWG         sync.WaitGroup
	dbOverrides       map[string]int
	telemetryCancel   context.CancelFunc
	telemetryConnID   string
	telemetryInterval time.Duration
	telemetryWG       sync.WaitGroup
	api               *RedisAPI
}

// NewRedisModule constructs the Redis module with its bound Wails RPC struct.
func NewRedisModule() *RedisModule {
	m := &RedisModule{dbOverrides: make(map[string]int)}
	m.api = &RedisAPI{m: m}
	return m
}

func (m *RedisModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "redis",
		Label:          "Redis",
		Description:    "Cursor-based SCAN namespace viewer, TTL editor, safe-mode console",
		Icon:           "redis",
		Order:          60,
		DefaultEnabled: true,
	}
}

// EnsureRedisTopologyColumns idempotently adds Redis Sentinel/Cluster columns
// to db_connections using store.ApplyModuleMigrations scoped to the "redis" module.
func EnsureRedisTopologyColumns(db *store.DB) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	cols := []struct {
		name string
		ddl  string
	}{
		{"redis_mode", `ALTER TABLE db_connections ADD COLUMN redis_mode TEXT NOT NULL DEFAULT '';`},
		{"redis_master_name", `ALTER TABLE db_connections ADD COLUMN redis_master_name TEXT NOT NULL DEFAULT '';`},
		{"sentinel_addrs", `ALTER TABLE db_connections ADD COLUMN sentinel_addrs TEXT NOT NULL DEFAULT '[]';`},
		{"cluster_addrs", `ALTER TABLE db_connections ADD COLUMN cluster_addrs TEXT NOT NULL DEFAULT '[]';`},
	}
	var missing []string
	for _, col := range cols {
		hasCol, err := tableHasColumn(db, "db_connections", col.name)
		if err != nil {
			return err
		}
		if !hasCol {
			missing = append(missing, col.ddl)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return db.ApplyModuleMigrations("redis", []store.Migration{
		{
			Version: 1,
			DDL:     strings.Join(missing, "\n"),
		},
	})
}

func (m *RedisModule) Init(deps Deps) error {
	if deps.DB != nil {
		if err := EnsureRedisTopologyColumns(deps.DB); err != nil {
			return err
		}
		if err := EnsureRedisConsoleHistoryTable(deps.DB); err != nil {
			return err
		}
		if err := deps.DB.MigrateRedisConnections(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.deps = deps
	m.client = redisx.NewClient(deps.DialSSH)
	if m.dbOverrides == nil {
		m.dbOverrides = make(map[string]int)
	}
	if m.telemetryInterval <= 0 {
		m.telemetryInterval = 2 * time.Second
	}
	m.mu.Unlock()
	return nil
}

func (m *RedisModule) resolveConn(deps Deps, connID string) (store.DBConnection, string, error) {
	var (
		c   store.DBConnection
		pw  string
		err error
	)
	if deps.DB != nil {
		rc, found, gerr := deps.DB.GetRedisConnection(connID)
		if gerr != nil {
			return store.DBConnection{}, "", gerr
		}
		if found {
			c = rc.ToDBConnection()
			if rc.SecretRef != "" && deps.Secrets != nil {
				if secret, serr := deps.Secrets.Get(rc.SecretRef); serr == nil {
					pw = secret
				}
			}
		} else if deps.ResolveConn != nil {
			c, pw, err = deps.ResolveConn(connID)
			if err != nil {
				return store.DBConnection{}, "", err
			}
		} else {
			return store.DBConnection{}, "", fmt.Errorf("redis connection %q not found", connID)
		}
	} else {
		c, pw, err = deps.ResolveConn(connID)
		if err != nil {
			return store.DBConnection{}, "", err
		}
	}
	if !strings.EqualFold(strings.TrimSpace(c.Mode), "cluster") {
		m.mu.RLock()
		if dbIdx, ok := m.dbOverrides[connID]; ok {
			c.DatabaseName = strconv.Itoa(dbIdx)
		}
		m.mu.RUnlock()
	}
	return c, pw, nil
}

func (m *RedisModule) Close() error {
	m.stopTelemetry()
	m.stopAllDaemonMonitors()
	m.mu.Lock()
	client := m.client
	m.client = nil
	m.mu.Unlock()
	if client != nil {
		client.StopAllMonitors()
		client.ClosePools()
	}
	return nil
}

func (m *RedisModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "redis",
			Summary: "List configured Redis connections",
			Run: func(_ []string) (any, error) {
				_, deps, err := m.state()
				if err != nil {
					return nil, err
				}
				return deps.DB.ListRedisConnections()
			},
		},
	}
}

func (m *RedisModule) Service() application.Service { return application.NewService(m.api) }

func (m *RedisModule) state() (*redisx.Client, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.client == nil {
		return nil, Deps{}, moduleDisabledError("redis")
	}
	return m.client, m.deps, nil
}

// RedisAPI exposes Redis explorer RPC methods to Wails.
type RedisAPI struct {
	m *RedisModule
}

// RedisTestConnection runs PING, topology check, and DBSIZE against a saved Redis connection.
func (api *RedisAPI) RedisTestConnection(id string) (redisx.TestResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.TestResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, id)
	if err != nil {
		return redisx.TestResult{}, err
	}
	return client.TestConnection(c, pw)
}

func (api *RedisAPI) RedisScan(connID, pattern string, cursor uint64, count int64) (redisx.ScanResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.ScanResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.ScanResult{}, err
	}
	return client.Scan(c, pw, pattern, cursor, count)
}

func (api *RedisAPI) RedisGetKey(connID, key string) (redisx.KeyDetail, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.KeyDetail{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.KeyDetail{}, err
	}
	return client.GetKey(c, pw, key)
}

func (api *RedisAPI) RedisExec(connID, commandLine string) (string, error) {
	return api.RedisExecConfirmed(connID, commandLine, false)
}

func (api *RedisAPI) RedisExecConfirmed(connID, commandLine string, confirmProd bool) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return "", err
	}
	safeMode := deps.Config().SafeModeDefault
	if db.IsProdEnv(c.Env) && !confirmProd {
		safeMode = true
	}
	start := time.Now()
	out, execErr := api.m.execRedisCommand(deps, client, connID, c, pw, commandLine, safeMode)
	durMs := time.Since(start).Milliseconds()
	api.m.recordConsoleHistory(deps, connID, commandLine, execErr == nil)
	recordRedisTraceActivity(deps, connID, commandLine, durMs, execErr)
	return out, execErr
}

func (api *RedisAPI) RedisSetKey(connID, key, value string, ttlSeconds int64, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production Redis write requires explicit confirmation")
	}
	return client.SetKey(c, pw, key, value, ttlSeconds)
}

func (api *RedisAPI) RedisDeleteKeys(connID string, keys []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return 0, fmt.Errorf("production Redis delete requires explicit confirmation")
	}
	return client.DeleteKeys(c, pw, keys)
}

func (api *RedisAPI) RedisRenameKey(connID, oldKey, newKey string, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production Redis rename requires explicit confirmation")
	}
	return client.RenameKey(c, pw, oldKey, newKey)
}

func (api *RedisAPI) RedisSetTTL(connID, key string, ttlSeconds int64, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if db.IsProdEnv(c.Env) && !confirmProd {
		return fmt.Errorf("production Redis TTL edit requires explicit confirmation")
	}
	return client.SetTTL(c, pw, key, ttlSeconds)
}

func (api *RedisAPI) RedisInfo(connID, section string) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return "", err
	}
	return client.GetInfo(c, pw, section)
}

func (api *RedisAPI) RedisStreamRange(connID, key, start, end string, count int64) (redisx.StreamRangeResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.StreamRangeResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.StreamRangeResult{}, err
	}
	return client.StreamRange(c, pw, key, start, end, count)
}

func (api *RedisAPI) RedisStreamAdd(connID, key, id string, fields map[string]string, confirmProd bool) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return "", err
	}
	safeMode := deps.Config().SafeModeDefault
	if db.IsProdEnv(c.Env) && !confirmProd {
		return "", fmt.Errorf("production Redis stream write requires explicit confirmation")
	}
	return client.StreamAdd(c, pw, key, id, fields, safeMode)
}

func (api *RedisAPI) RedisStreamDel(connID, key string, ids []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if db.IsProdEnv(c.Env) && !confirmProd {
		return 0, fmt.Errorf("production Redis stream delete requires explicit confirmation")
	}
	return client.StreamDel(c, pw, key, ids, safeMode)
}

func (api *RedisAPI) RedisPFCount(connID string, keys []string) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	return client.PFCount(c, pw, keys)
}

func (api *RedisAPI) RedisPFAdd(connID, key string, elements []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if db.IsProdEnv(c.Env) && !confirmProd {
		return 0, fmt.Errorf("production Redis PFADD requires explicit confirmation")
	}
	return client.PFAdd(c, pw, key, elements, safeMode)
}

func (api *RedisAPI) RedisBitCount(connID, key string, start, end int64, useBit bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	return client.BitCount(c, pw, key, start, end, useBit)
}

func (api *RedisAPI) RedisGetBit(connID, key string, offset int64) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	return client.GetBit(c, pw, key, offset)
}

func (api *RedisAPI) RedisSetBit(connID, key string, offset int64, value int, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if db.IsProdEnv(c.Env) && !confirmProd {
		return 0, fmt.Errorf("production Redis SETBIT requires explicit confirmation")
	}
	return client.SetBit(c, pw, key, offset, value, safeMode)
}

type redisPubSubCtrlMsg struct {
	Type     string   `json:"type"`
	ConnID   string   `json:"connId,omitempty"`
	Channels []string `json:"channels,omitempty"`
	Patterns []string `json:"patterns,omitempty"`
	Count    int64    `json:"count,omitempty"`
	Message  string   `json:"message,omitempty"`
}

func sendRedisPubSubCtrl(conn *application.StreamConn, mu *sync.Mutex, msg redisPubSubCtrlMsg) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	frame := make([]byte, 1+len(raw))
	frame[0] = streamFrameCtrl
	copy(frame[1:], raw)
	mu.Lock()
	_ = conn.Send(frame)
	mu.Unlock()
}

func (a *App) handleRedisPubSubStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()

	var writeMu sync.Mutex
	raw, err := conn.Receive()
	if err != nil || len(raw) < 2 || raw[0] != streamFrameCtrl {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: "expected open control frame"})
		return
	}
	var openMsg redisPubSubCtrlMsg
	if err := json.Unmarshal(raw[1:], &openMsg); err != nil || openMsg.Type != "open" || strings.TrimSpace(openMsg.ConnID) == "" {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: "invalid Pub/Sub open request"})
		return
	}
	channels, patterns, err := redisx.NormalizePubSubTargets(openMsg.Channels, openMsg.Patterns)
	if err != nil {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: err.Error()})
		return
	}

	modAny, ok := a.host.Get("redis")
	if !ok {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: moduleDisabledError("redis").Error()})
		return
	}
	rm, ok := modAny.(*RedisModule)
	if !ok {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: "redis module unavailable"})
		return
	}
	client, deps, err := rm.state()
	if err != nil {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: err.Error()})
		return
	}
	c, pw, err := rm.resolveConn(deps, openMsg.ConnID)
	if err != nil {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: err.Error()})
		return
	}

	subCtx, cancel := context.WithCancel(conn.Context())
	defer cancel()

	// Cancel subscription immediately on client close frame or WebSocket disconnect.
	go func() {
		for {
			frame, rerr := conn.Receive()
			if rerr != nil || len(frame) == 0 {
				cancel()
				return
			}
			if frame[0] == streamFrameCtrl {
				var ctrl redisPubSubCtrlMsg
				if json.Unmarshal(frame[1:], &ctrl) == nil && ctrl.Type == "close" {
					cancel()
					return
				}
			}
		}
	}()

	ring := redisx.NewPubSubRing(redisx.PubSubQueueCap)
	notify := make(chan struct{}, 1)
	flushDone := make(chan struct{})
	go func() {
		defer close(flushDone)
		ticker := time.NewTicker(60 * time.Millisecond)
		defer ticker.Stop()
		flush := func() bool {
			batch, dropped := ring.Drain(32)
			if dropped > 0 {
				sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "dropped", Count: dropped})
			}
			if len(batch) == 0 {
				return true
			}
			payload, merr := json.Marshal(batch)
			if merr != nil {
				return true
			}
			writeMu.Lock()
			serr := sendStreamData(conn, payload)
			writeMu.Unlock()
			return serr == nil
		}
		for {
			select {
			case <-subCtx.Done():
				_ = flush()
				return
			case <-notify:
				if !flush() {
					cancel()
					return
				}
			case <-ticker.C:
				if !flush() {
					cancel()
					return
				}
			}
		}
	}()

	var subErr error
	onReady := func(ch, pat []string) {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{
			Type:     "ready",
			Channels: ch,
			Patterns: pat,
		})
	}
	onMsg := func(msg redisx.PubSubMessage) {
		ring.Push(msg)
		select {
		case notify <- struct{}{}:
		default:
		}
	}
	if handled, dpErr := rm.runDaemonRedisPubSub(subCtx, deps, openMsg.ConnID, channels, patterns, onReady, onMsg); handled {
		subErr = dpErr
	} else {
		subErr = client.Subscribe(subCtx, c, pw, channels, patterns, onReady, onMsg)
	}
	cancel()
	<-flushDone

	if subErr != nil {
		sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "error", Message: subErr.Error()})
		return
	}
	sendRedisPubSubCtrl(conn, &writeMu, redisPubSubCtrlMsg{Type: "closed"})
}
