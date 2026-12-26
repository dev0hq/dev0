package redisx

import (
	"strings"
	"testing"
)

func FuzzRedactRedisArgs(f *testing.F) {
	seeds := []string{
		"AUTH supersecret",
		"AUTH admin supersecret",
		"HELLO 3 AUTH default secretpass",
		"ACL SETUSER alice on >secretpass +@all",
		"MIGRATE 127.0.0.1 6379 key 0 5000 AUTH mysecret",
		"MIGRATE 127.0.0.1 6379 key 0 5000 AUTH2 user pass",
		"CONFIG SET requirepass hunter2",
		"SET api_token sk-live-123456",
		"MSET user:1 alice auth_token tok123",
		"MSETNX password pw123 other ok",
		"HMSET session cookie_secret abc field val",
		"GET normalkey",
		"",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 4<<10 {
			return
		}
		args := strings.Fields(raw)
		if len(args) == 0 {
			if out := redactRedisArgs(nil); out != nil {
				t.Fatalf("expected nil for empty args, got %v", out)
			}
			return
		}
		orig := append([]string(nil), args...)
		out := redactRedisArgs(args)
		if len(out) != len(orig) {
			t.Fatalf("redactRedisArgs changed arg length: %d -> %d", len(orig), len(out))
		}
		for i := range orig {
			if args[i] != orig[i] {
				t.Fatalf("redactRedisArgs mutated caller slice at index %d", i)
			}
		}
		if strings.EqualFold(orig[0], "AUTH") && len(out) > 1 {
			for i := 1; i < len(out); i++ {
				if out[i] != "[REDACTED]" {
					t.Fatalf("AUTH arg %d was not redacted: %q", i, out[i])
				}
			}
		}
	})
}
