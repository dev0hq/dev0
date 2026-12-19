package app

import (
	"sync"

	"github.com/dev0hq/dev0/internal/redisx"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// RedisModule owns the cursor-based Redis explorer and safe-mode console.
type RedisModule struct {
	mu     sync.RWMutex
	deps   Deps
	client *redisx.Client
	api    *RedisAPI
}

// NewRedisModule constructs the Redis module with its bound Wails RPC struct.
func NewRedisModule() *RedisModule {
	m := &RedisModule{}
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

func (m *RedisModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.client = redisx.NewClient(deps.DialSSH)
	m.mu.Unlock()
	return nil
}

func (m *RedisModule) Close() error {
	m.mu.Lock()
	client := m.client
	m.client = nil
	m.mu.Unlock()
	if client != nil {
		client.ClosePools()
	}
	return nil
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

func (api *RedisAPI) RedisScan(connID, pattern string, cursor uint64, count int64) (redisx.ScanResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.ScanResult{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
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
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return redisx.KeyDetail{}, err
	}
	return client.GetKey(c, pw, key)
}

func (api *RedisAPI) RedisExec(connID, commandLine string) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return "", err
	}
	return client.Exec(c, pw, commandLine, deps.Config().SafeModeDefault)
}
