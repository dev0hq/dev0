package redisx

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

// RedisTestResult summarizes a detailed Redis connectivity test including
// latency, server version, topology mode, DB size, SSH tunnel, and TLS status.
type RedisTestResult struct {
	OK            bool   `json:"ok"`
	LatencyMs     int64  `json:"latencyMs"`
	ServerVersion string `json:"serverVersion"`
	Topology      string `json:"topology"`
	DBSize        int64  `json:"dbSize"`
	ViaSSH        bool   `json:"viaSsh"`
	TLSActive     bool   `json:"tlsActive"`
	Message       string `json:"message"`
}

func isRedisTLSActive(conn store.DBConnection) bool {
	mode := normalizeRedisMode(conn.Mode)
	multiHost := mode == "cluster" && len(normalizeAddrList(conn.ClusterAddrs)) > 1 ||
		mode == "sentinel" && len(normalizeAddrList(conn.SentinelAddrs)) > 1
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	if mode == "sentinel" {
		if addrs := normalizeAddrList(conn.SentinelAddrs); len(addrs) > 0 {
			host = splitHostOrRaw(addrs[0])
		}
	} else if mode == "cluster" {
		if addrs := normalizeAddrList(conn.ClusterAddrs); len(addrs) > 0 {
			host = splitHostOrRaw(addrs[0])
		}
	}
	return resolveRedisTLS(conn, host, multiHost) != nil
}

// TestConnectionDetailed runs a bounded PING + INFO server + DBSIZE diagnostic check.
func TestConnectionDetailed(ctx context.Context, conn store.DBConnection, password string) (RedisTestResult, error) {
	return NewClient(nil).TestConnectionDetailed(ctx, conn, password)
}

// TestConnectionDetailed runs a bounded PING + INFO server + DBSIZE diagnostic check
// using Client pooling and optional SSH tunneling.
func (c *Client) TestConnectionDetailed(ctx context.Context, conn store.DBConnection, password string) (RedisTestResult, error) {
	mode := normalizeRedisMode(conn.Mode)
	viaSSH := strings.TrimSpace(conn.SSHHostID) != ""
	tlsActive := isRedisTLSActive(conn)
	base := RedisTestResult{
		OK:        false,
		Topology:  mode,
		ViaSSH:    viaSSH,
		TLSActive: tlsActive,
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		msg := store.Redact(err.Error())
		base.Message = msg
		return base, fmt.Errorf("%s", msg)
	}
	defer release()

	callCtx, cancel := ensureStatsContext(ctx)
	defer cancel()

	start := time.Now()
	if err := rc.Ping(callCtx).Err(); err != nil {
		msg := store.Redact(err.Error())
		base.LatencyMs = time.Since(start).Milliseconds()
		base.Message = msg
		return base, fmt.Errorf("%s", msg)
	}
	latencyMs := time.Since(start).Milliseconds()

	version := ""
	if infoRaw, ierr := rc.Info(callCtx, "server").Result(); ierr == nil {
		for _, line := range strings.Split(infoRaw, "\n") {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, "redis_version:"); ok {
				version = strings.TrimSpace(v)
				break
			}
		}
	}

	var dbSize int64
	if cc, ok := rc.(*redis.ClusterClient); ok {
		if masters, merr := collectClusterMasters(callCtx, cc); merr == nil {
			for _, shard := range masters {
				if n, serr := shard.DBSize(callCtx).Result(); serr == nil {
					dbSize += n
				}
			}
		}
	} else {
		if n, serr := rc.DBSize(callCtx).Result(); serr == nil {
			dbSize = n
		}
	}

	parts := []string{fmt.Sprintf("Connected in %dms", latencyMs)}
	if version != "" {
		parts = append(parts, "Redis "+version)
	}
	parts = append(parts, fmt.Sprintf("mode=%s", mode))
	parts = append(parts, fmt.Sprintf("dbSize=%d", dbSize))
	if viaSSH {
		parts = append(parts, "via SSH")
	}
	if tlsActive {
		parts = append(parts, "TLS")
	}

	return RedisTestResult{
		OK:            true,
		LatencyMs:     latencyMs,
		ServerVersion: version,
		Topology:      mode,
		DBSize:        dbSize,
		ViaSSH:        viaSSH,
		TLSActive:     tlsActive,
		Message:       strings.Join(parts, " · "),
	}, nil
}
