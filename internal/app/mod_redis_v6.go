package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

// RedisMonitorEvent is emitted on EventBus and Wails EventsEmit topic "redis:monitor-line".
type RedisMonitorEvent struct {
	ConnID    string `json:"connId"`
	Line      string `json:"line"`
	Timestamp string `json:"timestamp"`
}

// RedisTestConnectionDetailed runs a detailed PING/INFO/DBSIZE check against a saved Redis connection.
func (api *RedisAPI) RedisTestConnectionDetailed(id string) (redisx.RedisTestResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.RedisTestResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, id)
	if err != nil {
		return redisx.RedisTestResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	return client.TestConnectionDetailed(ctx, c, pw)
}

// RedisTestConnectionDraft tests an unsaved or edited Redis connection profile.
// When password is empty and c.ID references a saved connection, its stored keyring secret is reused.
func (api *RedisAPI) RedisTestConnectionDraft(c store.RedisConnection, password string) (redisx.RedisTestResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.RedisTestResult{}, err
	}
	c.ID = strings.TrimSpace(c.ID)
	c.Host = strings.TrimSpace(c.Host)
	c.Username = strings.TrimSpace(c.Username)
	c.SSHHostID = strings.TrimSpace(c.SSHHostID)
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if strings.ContainsAny(c.Host, " \t\r\n/@") {
		return redisx.RedisTestResult{}, fmt.Errorf("invalid Redis host %q", c.Host)
	}
	if c.Port < 0 || c.Port > 65535 {
		return redisx.RedisTestResult{}, fmt.Errorf("invalid port %d (expected 1-65535)", c.Port)
	}

	if password == "" && c.ID != "" && deps.DB != nil {
		existing, ok, gerr := deps.DB.GetRedisConnection(c.ID)
		if gerr != nil {
			return redisx.RedisTestResult{}, gerr
		}
		if ok && existing.SecretRef != "" && deps.Secrets != nil {
			sec, serr := deps.Secrets.Get(existing.SecretRef)
			if serr != nil {
				if !store.IsSecretNotFound(serr) {
					return redisx.RedisTestResult{}, fmt.Errorf("read saved password for %q from Credential Manager: %w", existing.Label, serr)
				}
			} else {
				password = sec
			}
		}
	}

	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	// Clear ID so draft testing never overwrites/evicts the saved connection's pool.
	dbConn := c.ToDBConnection()
	dbConn.ID = ""
	return client.TestConnectionDetailed(ctx, dbConn, password)
}

// SetRedisConnectionFolder assigns a grouping folder label to a saved Redis connection.
func (api *RedisAPI) SetRedisConnectionFolder(id, folder string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil {
		return fmt.Errorf("database unavailable")
	}
	return deps.DB.SetRedisConnectionFolder(id, folder)
}

// ListRedisConnectionFolders returns saved folder assignments keyed by Redis connection ID.
func (api *RedisAPI) ListRedisConnectionFolders() (map[string]string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil {
		return map[string]string{}, nil
	}
	return deps.DB.ListRedisConnectionFolders()
}

// RedisEvalLua executes a Lua script honoring ReadOnly (EVAL_RO) and production confirmation.
func (api *RedisAPI) RedisEvalLua(connID, script string, keys, args []string, confirmProd bool) (any, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	safeMode := true
	if deps.Config != nil {
		safeMode = deps.Config().SafeModeDefault
	}
	if !c.ReadOnly {
		if err := checkRedisProdConfirm(c, confirmProd, "EVAL"); err != nil {
			return nil, err
		}
	}
	effectiveRO := c.ReadOnly || (safeMode && !confirmProd)
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	return client.EvalLua(ctx, c, pw, script, keys, args, effectiveRO)
}

// RedisRunPipeline validates and runs up to 100 Redis commands honoring ReadOnly and production confirmation.
func (api *RedisAPI) RedisRunPipeline(connID string, commands []string, confirmProd bool) ([]redisx.PipelineCmdResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	effectiveRO := c.ReadOnly || (db.IsProdEnv(c.Env) && !confirmProd)
	if !c.ReadOnly && db.IsProdEnv(c.Env) && !confirmProd {
		// Still allow strictly read-only pipelines without confirmation; mutating ones fail inside RunPipeline or return confirm error.
		for _, raw := range commands {
			line := strings.TrimSpace(raw)
			if line == "" {
				continue
			}
			if verr := redisx.ValidateCommand(line, true, true); verr != nil {
				return nil, fmt.Errorf("production Redis pipeline requires explicit confirmation (%s)", redactRedisCommand(line))
			}
		}
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return client.RunPipeline(ctx, c, pw, commands, effectiveRO)
}

// RedisAnalyzePrefixMemory samples up to 2,000 keys via SCAN + MEMORY USAGE and returns a prefix memory tree.
func (api *RedisAPI) RedisAnalyzePrefixMemory(connID, sep string, maxKeys int) ([]redisx.PrefixMemNode, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return client.AnalyzePrefixMemory(ctx, c, pw, sep, maxKeys)
}

// RedisStartMonitor starts a bounded (5-min auto-stop), redacted MONITOR stream emitting "redis:monitor-line".
func (api *RedisAPI) RedisStartMonitor(connID string, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(connID)
	if id == "" {
		return fmt.Errorf("redis connection id required")
	}
	c, pw, err := api.m.resolveConn(deps, id)
	if err != nil {
		return err
	}
	if err := redisx.ValidateCommand("MONITOR", c.ReadOnly, false); err != nil {
		return err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "MONITOR"); err != nil {
		return err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if handled, dpErr := api.m.startDaemonMonitor(parentCtx, deps, id, confirmProd); handled {
		return dpErr
	}
	return client.StartMonitor(parentCtx, id, c, pw, func(line string) {
		ev := RedisMonitorEvent{
			ConnID:    id,
			Line:      line,
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		}
		Publish(deps.Bus, "redis:monitor-line", ev)
		if deps.EventsEmit != nil {
			deps.EventsEmit("redis:monitor-line", ev)
		}
	})
}

// RedisStopMonitor stops any active Redis MONITOR stream for connID.
func (api *RedisAPI) RedisStopMonitor(connID string) error {
	client, _, err := api.m.state()
	if err != nil {
		return err
	}
	api.m.stopDaemonMonitor(connID)
	client.StopMonitor(connID)
	return nil
}
