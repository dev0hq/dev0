package redisx

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestSnapshotRedactAndDiff(t *testing.T) {
	prev, hash, redacted := redactSnapshotPreview("auth:token:user1", "super-secret-value")
	if !redacted || prev != "[REDACTED]" || hash != "" {
		t.Fatalf("expected sensitive key redacted, got prev=%q hash=%q redacted=%v", prev, hash, redacted)
	}
	prev2, hash2, redacted2 := redactSnapshotPreview("cache:home", "hello world")
	if redacted2 || prev2 != "hello world" || hash2 == "" {
		t.Fatalf("expected normal key preserved, got prev=%q hash=%q redacted=%v", prev2, hash2, redacted2)
	}

	line := func(e SnapshotKeyEntry) string {
		b, _ := json.Marshal(e)
		return string(b)
	}
	base := strings.Join([]string{
		line(SnapshotKeyEntry{Key: "a", Type: "string", TTLMs: 1000, ValuePreview: "1", ValueHash: "h1"}),
		line(SnapshotKeyEntry{Key: "b", Type: "hash", TTLMs: -1}),
		line(SnapshotKeyEntry{Key: "c", Type: "string", TTLMs: 5000, ValuePreview: "same", ValueHash: "hs"}),
	}, "\n")
	cand := strings.Join([]string{
		line(SnapshotKeyEntry{Key: "a", Type: "string", TTLMs: 900, ValuePreview: "2", ValueHash: "h2"}),
		line(SnapshotKeyEntry{Key: "c", Type: "string", TTLMs: 4000, ValuePreview: "same", ValueHash: "hs"}),
		line(SnapshotKeyEntry{Key: "d", Type: "list", TTLMs: -1}),
	}, "\n")

	diff, err := DiffKeyspaceSnapshots(base, cand, true)
	if err != nil {
		t.Fatalf("DiffKeyspaceSnapshots: %v", err)
	}
	if diff.Added != 1 || diff.Removed != 1 || diff.Changed != 1 || diff.UnchangedCount != 1 {
		t.Fatalf("unexpected diff counts (ignoreTTL=true): %+v", diff)
	}
	diffTTL, err := DiffKeyspaceSnapshots(base, cand, false)
	if err != nil {
		t.Fatalf("DiffKeyspaceSnapshots(ignoreTTL=false): %v", err)
	}
	if diffTTL.Changed != 2 || diffTTL.UnchangedCount != 0 {
		t.Fatalf("unexpected diff counts (ignoreTTL=false): %+v", diffTTL)
	}
}

func TestWriteKeyspaceSnapshotFileAtomicAndNoSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "snap.jsonl")
	content := `{"key":"k1","type":"string","ttlMs":-1}`
	if err := WriteKeyspaceSnapshotFile(path, content); err != nil {
		t.Fatalf("WriteKeyspaceSnapshotFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != content {
		t.Fatalf("unexpected snapshot contents: %q err=%v", string(got), err)
	}
	loaded, err := ReadKeyspaceSnapshotFile(path)
	if err != nil || loaded != content {
		t.Fatalf("ReadKeyspaceSnapshotFile: got=%q err=%v", loaded, err)
	}
}

func TestStartClusterShardMonitorRequiresShardAddr(t *testing.T) {
	c := NewClient(nil)
	err := c.StartClusterShardMonitor(context.Background(), "cid", store.DBConnection{
		ID: "cid", Mode: "cluster", Host: "127.0.0.1", Port: 7000,
	}, "", "", nil)
	if err == nil || !strings.Contains(err.Error(), "shard address is required") {
		t.Fatalf("expected missing shard address error, got %v", err)
	}
}
