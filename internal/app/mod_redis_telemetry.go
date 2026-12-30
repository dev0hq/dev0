package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

var _ ProfileSection = (*RedisModule)(nil)

// ProfileKey identifies dedicated Redis connections inside exported/imported profiles.
func (m *RedisModule) ProfileKey() string { return "redisConns" }

// ExportProfile exports secret-free Redis connection profiles.
func (m *RedisModule) ExportProfile() (any, error) {
	_, deps, err := m.state()
	if err != nil {
		return nil, err
	}
	conns, err := deps.DB.ListRedisConnections()
	if err != nil {
		return nil, err
	}
	for i := range conns {
		conns[i].SecretRef = ""
	}
	return conns, nil
}

// ImportProfile imports secret-free Redis connection profiles while preserving local SecretRefs.
func (m *RedisModule) ImportProfile(raw json.RawMessage) error {
	_, deps, err := m.state()
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var conns []store.RedisConnection
	if err := json.Unmarshal(raw, &conns); err != nil {
		return fmt.Errorf("decode redisConns: %w", err)
	}
	for _, c := range conns {
		c.SecretRef = ""
		if existing, found, gerr := deps.DB.GetRedisConnection(c.ID); gerr == nil && found {
			c.SecretRef = existing.SecretRef
		}
		if err := deps.DB.SaveRedisConnection(c); err != nil {
			return fmt.Errorf("import redis connection %q: %w", c.Label, err)
		}
		redisx.EvictPool(c.ID)
	}
	return nil
}

// ListRedisConnections returns all saved Redis connections from the dedicated redis_connections table.
func (api *RedisAPI) ListRedisConnections() ([]store.RedisConnection, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListRedisConnections()
}

// SaveRedisConnection creates or updates a dedicated Redis connection profile,
// storing any supplied password exclusively in the OS keyring.
func (api *RedisAPI) SaveRedisConnection(c store.RedisConnection, password string) (store.RedisConnection, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.RedisConnection{}, err
	}
	if strings.TrimSpace(c.Label) == "" {
		return store.RedisConnection{}, fmt.Errorf("redis connection label required")
	}
	var existingRef string
	if strings.TrimSpace(c.ID) == "" {
		id, err := store.NewSecretRef("rds")
		if err != nil {
			return store.RedisConnection{}, err
		}
		c.ID = id
	} else if existing, ok, err := deps.DB.GetRedisConnection(c.ID); err != nil {
		return store.RedisConnection{}, err
	} else if ok {
		existingRef = existing.SecretRef
	}
	c.SecretRef = existingRef

	createdSecret := false
	if password != "" {
		if c.SecretRef == "" {
			ref, err := store.NewSecretRef("rsec")
			if err != nil {
				return store.RedisConnection{}, err
			}
			c.SecretRef = ref
			createdSecret = true
		}
		if err := deps.Secrets.Set(c.SecretRef, password); err != nil {
			return store.RedisConnection{}, fmt.Errorf("store redis password: %w", err)
		}
	}
	if err := deps.DB.SaveRedisConnection(c); err != nil {
		if createdSecret {
			_ = deps.Secrets.Delete(c.SecretRef)
		}
		return store.RedisConnection{}, err
	}
	api.m.evictRedisPool(deps, c.ID)
	return c, nil
}

// DeleteRedisConnection removes a Redis connection, stops active MONITOR/telemetry, deletes its OS keyring secret, and evicts its pool.
func (api *RedisAPI) DeleteRedisConnection(id string) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	api.m.mu.RLock()
	activeTelConn := api.m.telemetryConnID
	api.m.mu.RUnlock()
	if activeTelConn == id {
		api.m.stopTelemetry()
	}
	if client != nil {
		client.StopMonitor(id)
	}
	api.m.stopDaemonMonitor(id)
	if c, ok, err := deps.DB.GetRedisConnection(id); err == nil && ok && c.SecretRef != "" {
		_ = deps.Secrets.Delete(c.SecretRef)
	}
	api.m.evictRedisPool(deps, id)
	return deps.DB.DeleteRedisConnection(id)
}

// RedisDetectModules queries MODULE LIST to detect RedisJSON, RediSearch, and other server modules.
func (api *RedisAPI) RedisDetectModules(connID string) ([]redisx.ModuleInfo, error) {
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
	ctx, cancel := context.WithTimeout(parentCtx, 6*time.Second)
	defer cancel()
	return client.DetectModules(ctx, c, pw)
}

func (m *RedisModule) stopTelemetry() {
	m.mu.Lock()
	cancel := m.telemetryCancel
	m.telemetryCancel = nil
	m.telemetryConnID = ""
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.telemetryWG.Wait()
}

// StartRedisTelemetry starts a 2-second sampled MEMORY/INFO telemetry loop for connID,
// publishing TelemetrySample frames on the EventBus topic "redis:telemetry".
func (api *RedisAPI) StartRedisTelemetry(connID string) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(connID)
	if id == "" {
		return fmt.Errorf("redis connection id required")
	}
	if _, _, err := api.m.resolveConn(deps, id); err != nil {
		return err
	}

	api.m.stopTelemetry()

	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(parentCtx)

	api.m.mu.Lock()
	interval := api.m.telemetryInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	api.m.telemetryCancel = cancel
	api.m.telemetryConnID = id
	api.m.mu.Unlock()

	api.m.telemetryWG.Add(1)
	go func() {
		defer api.m.telemetryWG.Done()
		emitSample := func() {
			c, pw, rerr := api.m.resolveConn(deps, id)
			if rerr != nil {
				return
			}
			sCtx, sCancel := context.WithTimeout(ctx, 4*time.Second)
			sample, serr := client.SampleTelemetry(sCtx, c, pw)
			sCancel()
			if serr != nil {
				return
			}
			Publish(deps.Bus, "redis:telemetry", sample)
			if deps.EventsEmit != nil {
				deps.EventsEmit("redis:telemetry", sample)
			}
		}

		emitSample()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				emitSample()
			}
		}
	}()
	return nil
}

// StopRedisTelemetry stops any active live Redis telemetry sampling stream.
func (api *RedisAPI) StopRedisTelemetry() {
	api.m.stopTelemetry()
}
