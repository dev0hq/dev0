package app

import (
	"fmt"
	"strings"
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
				conns, err := deps.DB.ListDBConnections()
				if err != nil {
					return nil, err
				}
				out := make([]any, 0)
				for _, c := range conns {
					if strings.EqualFold(c.Engine, "redis") {
						out = append(out, c)
					}
				}
				return out, nil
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
	return api.RedisExecConfirmed(connID, commandLine, false)
}

func (api *RedisAPI) RedisExecConfirmed(connID, commandLine string, confirmProd bool) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return "", err
	}
	safeMode := deps.Config().SafeModeDefault
	if strings.EqualFold(c.Env, "production") && !confirmProd {
		safeMode = true
	}
	return client.Exec(c, pw, commandLine, safeMode)
}

func (api *RedisAPI) RedisSetKey(connID, key, value string, ttlSeconds int64, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if strings.EqualFold(c.Env, "production") && !confirmProd {
		return fmt.Errorf("production Redis write requires explicit confirmation")
	}
	return client.SetKey(c, pw, key, value, ttlSeconds)
}

func (api *RedisAPI) RedisDeleteKeys(connID string, keys []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return 0, err
	}
	if strings.EqualFold(c.Env, "production") && !confirmProd {
		return 0, fmt.Errorf("production Redis delete requires explicit confirmation")
	}
	return client.DeleteKeys(c, pw, keys)
}

func (api *RedisAPI) RedisRenameKey(connID, oldKey, newKey string, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if strings.EqualFold(c.Env, "production") && !confirmProd {
		return fmt.Errorf("production Redis rename requires explicit confirmation")
	}
	return client.RenameKey(c, pw, oldKey, newKey)
}

func (api *RedisAPI) RedisSetTTL(connID, key string, ttlSeconds int64, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return err
	}
	if strings.EqualFold(c.Env, "production") && !confirmProd {
		return fmt.Errorf("production Redis TTL edit requires explicit confirmation")
	}
	return client.SetTTL(c, pw, key, ttlSeconds)
}

func (api *RedisAPI) RedisInfo(connID, section string) (string, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return "", err
	}
	return client.GetInfo(c, pw, section)
}

func (api *RedisAPI) RedisSlowLog(connID string, limit int64) ([]redisx.SlowLogEntry, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := deps.ResolveConn(connID)
	if err != nil {
		return nil, err
	}
	return client.GetSlowLog(c, pw, limit)
}
