package redisx

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

// ModuleInfo describes a loaded Redis server module reported by MODULE LIST.
type ModuleInfo struct {
	Name    string `json:"name"`
	Version int64  `json:"version"`
}

// TelemetrySample captures one 2-second sampled MEMORY/INFO snapshot emitted on redis:telemetry.
type TelemetrySample struct {
	ConnID           string  `json:"connId"`
	Timestamp        string  `json:"timestamp"`
	UsedMemoryBytes  int64   `json:"usedMemoryBytes"`
	PeakMemoryBytes  int64   `json:"peakMemoryBytes"`
	OpsPerSec        int64   `json:"opsPerSec"`
	ConnectedClients int64   `json:"connectedClients"`
	KeyspaceHits     int64   `json:"keyspaceHits"`
	KeyspaceMisses   int64   `json:"keyspaceMisses"`
	HitRate          float64 `json:"hitRate"`
	TotalKeys        int64   `json:"totalKeys"`
}

// HasRedisJSON reports whether the RedisJSON module (ReJSON / json) is loaded.
func HasRedisJSON(modules []ModuleInfo) bool {
	for _, m := range modules {
		low := strings.ToLower(strings.TrimSpace(m.Name))
		if low == "rejson" || low == "redisjson" || low == "json" {
			return true
		}
	}
	return false
}

// HasRediSearch reports whether the RediSearch module (search / searchlight / ft) is loaded.
func HasRediSearch(modules []ModuleInfo) bool {
	for _, m := range modules {
		low := strings.ToLower(strings.TrimSpace(m.Name))
		if low == "search" || low == "searchlight" || low == "redisearch" {
			return true
		}
	}
	return false
}

// ParseModuleList parses the raw RESP2 (nested arrays) or RESP3 (maps) output of MODULE LIST.
func ParseModuleList(raw any) []ModuleInfo {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return []ModuleInfo{}
	}
	out := make([]ModuleInfo, 0, len(items))
	for _, item := range items {
		var name string
		var ver int64
		switch entry := item.(type) {
		case []any:
			for i := 0; i+1 < len(entry); i += 2 {
				k := strings.ToLower(fmt.Sprint(entry[i]))
				switch k {
				case "name":
					name = strings.TrimSpace(fmt.Sprint(entry[i+1]))
				case "ver":
					if n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(entry[i+1])), 10, 64); err == nil {
						ver = n
					}
				}
			}
		case map[any]any:
			for mk, mv := range entry {
				k := strings.ToLower(fmt.Sprint(mk))
				switch k {
				case "name":
					name = strings.TrimSpace(fmt.Sprint(mv))
				case "ver":
					if n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(mv)), 10, 64); err == nil {
						ver = n
					}
				}
			}
		case map[string]any:
			for mk, mv := range entry {
				k := strings.ToLower(mk)
				switch k {
				case "name":
					name = strings.TrimSpace(fmt.Sprint(mv))
				case "ver":
					if n, err := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(mv)), 10, 64); err == nil {
						ver = n
					}
				}
			}
		}
		if name != "" {
			out = append(out, ModuleInfo{Name: name, Version: ver})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func detectModulesWithClient(ctx context.Context, rc redis.UniversalClient) []ModuleInfo {
	raw, err := rc.Do(ctx, "MODULE", "LIST").Result()
	if err != nil {
		return []ModuleInfo{}
	}
	return ParseModuleList(raw)
}

// DetectModules queries MODULE LIST on conn and returns loaded Redis modules (empty if unsupported/restricted).
func (c *Client) DetectModules(ctx context.Context, conn store.DBConnection, password string) ([]ModuleInfo, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := ensureStatsContext(ctx)
	defer cancel()
	return detectModulesWithClient(ctx, rc), nil
}

// ParseTelemetryInfo extracts memory, throughput, client count, hit rate, and total keys from Redis INFO text.
func ParseTelemetryInfo(connID, rawInfo string) TelemetrySample {
	sample := TelemetrySample{
		ConnID:    connID,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
	for _, line := range strings.Split(rawInfo, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "used_memory":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.UsedMemoryBytes = n
			}
		case "used_memory_peak":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.PeakMemoryBytes = n
			}
		case "instantaneous_ops_per_sec":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.OpsPerSec = n
			}
		case "connected_clients":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.ConnectedClients = n
			}
		case "keyspace_hits":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.KeyspaceHits = n
			}
		case "keyspace_misses":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				sample.KeyspaceMisses = n
			}
		}
	}
	totalLookups := sample.KeyspaceHits + sample.KeyspaceMisses
	if totalLookups > 0 {
		sample.HitRate = float64(sample.KeyspaceHits) * 100.0 / float64(totalLookups)
	}
	seenDB := make(map[int]int64)
	for _, dbEntry := range ParseKeyspaceInfo(rawInfo) {
		seenDB[dbEntry.DB] = dbEntry.Keys
	}
	for _, k := range seenDB {
		sample.TotalKeys += k
	}
	return sample
}

// SampleTelemetry reads INFO memory/stats/clients/keyspace for a lightweight live telemetry tick.
func (c *Client) SampleTelemetry(ctx context.Context, conn store.DBConnection, password string) (TelemetrySample, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return TelemetrySample{}, err
	}
	defer release()
	ctx, cancel := ensureStatsContext(ctx)
	defer cancel()

	var sb strings.Builder
	for _, sec := range []string{"memory", "stats", "clients", "keyspace"} {
		part, ierr := rc.Info(ctx, sec).Result()
		if ierr != nil {
			if sec == "memory" {
				// Fallback to single INFO call for servers that reject section args.
				all, aerr := rc.Info(ctx).Result()
				if aerr != nil {
					return TelemetrySample{}, aerr
				}
				return ParseTelemetryInfo(conn.ID, all), nil
			}
			continue
		}
		sb.WriteString(part)
		sb.WriteByte('\n')
	}
	return ParseTelemetryInfo(conn.ID, sb.String()), nil
}
