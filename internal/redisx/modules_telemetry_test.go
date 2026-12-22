package redisx

import (
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestBuildUniversalOptionsProtocolToggle(t *testing.T) {
	base := store.DBConnection{ID: "r1", Host: "127.0.0.1", Port: 6379, TLSMode: "disable"}

	opts2, _, err := buildUniversalOptions(base, "", nil)
	if err != nil {
		t.Fatalf("default RESP2: %v", err)
	}
	if opts2.Protocol != 2 {
		t.Fatalf("expected default protocol 2, got %d", opts2.Protocol)
	}

	resp3 := base
	resp3.Protocol = 3
	opts3, _, err := buildUniversalOptions(resp3, "", nil)
	if err != nil {
		t.Fatalf("opt-in RESP3: %v", err)
	}
	if opts3.Protocol != 3 {
		t.Fatalf("expected protocol 3, got %d", opts3.Protocol)
	}
	if hashRedisConfig(base, "") == hashRedisConfig(resp3, "") {
		t.Fatal("expected distinct pool config hashes for RESP2 vs RESP3")
	}
}

func TestParseModuleListAndDetectors(t *testing.T) {
	raw := []any{
		[]any{"name", "ReJSON", "ver", int64(20609)},
		map[string]any{"name": "search", "ver": int64(20811)},
		[]any{"name", "bf", "ver", int64(20612)},
	}
	mods := ParseModuleList(raw)
	if len(mods) != 3 {
		t.Fatalf("expected 3 modules, got %+v", mods)
	}
	if !HasRedisJSON(mods) {
		t.Fatalf("expected HasRedisJSON=true for %+v", mods)
	}
	if !HasRediSearch(mods) {
		t.Fatalf("expected HasRediSearch=true for %+v", mods)
	}
}

func TestParseTelemetryInfo(t *testing.T) {
	info := `# Memory
used_memory:1048576
used_memory_peak:2097152
# Stats
instantaneous_ops_per_sec:420
keyspace_hits:750
keyspace_misses:250
# Clients
connected_clients:12
# Keyspace
db0:keys=100,expires=10,avg_ttl=5000
db1:keys=50,expires=0,avg_ttl=0
`
	s := ParseTelemetryInfo("r-1", info)
	if s.ConnID != "r-1" || s.UsedMemoryBytes != 1048576 || s.PeakMemoryBytes != 2097152 {
		t.Fatalf("unexpected memory fields: %+v", s)
	}
	if s.OpsPerSec != 420 || s.ConnectedClients != 12 || s.TotalKeys != 150 {
		t.Fatalf("unexpected ops/clients/keys: %+v", s)
	}
	if s.HitRate != 75.0 {
		t.Fatalf("expected HitRate 75.0, got %v", s.HitRate)
	}
}
