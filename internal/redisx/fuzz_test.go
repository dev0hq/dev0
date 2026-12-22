package redisx

import (
	"strconv"
	"testing"
)

func FuzzRedisClusterCursor(f *testing.F) {
	f.Add("")
	f.Add("0")
	f.Add("42")
	f.Add("0:0")
	f.Add("2:18446744073709551615")
	f.Add("-1:0")
	f.Add("1:-5")
	f.Add("abc:123")
	f.Add("1:2:3")
	f.Add(":::")
	f.Add("   3:999   ")
	f.Add("999999999999999999999999:0")

	f.Fuzz(func(t *testing.T, token string) {
		shardIdx, cur, err := ParseClusterCursor(token)
		if err != nil {
			return
		}
		if shardIdx < 0 {
			t.Fatalf("negative shardIdx %d for token %q", shardIdx, token)
		}
		// Round-trip formatted composite cursor must always parse back identically.
		formatted := FormatClusterCursor(shardIdx, cur)
		gotShard, gotCur, rerr := ParseClusterCursor(formatted)
		if rerr != nil {
			t.Fatalf("round-trip FormatClusterCursor(%d, %d) = %q failed: %v", shardIdx, cur, formatted, rerr)
		}
		if gotShard != shardIdx || gotCur != cur {
			t.Fatalf("round-trip mismatch: got (%d, %d), want (%d, %d)", gotShard, gotCur, shardIdx, cur)
		}
		// Plain uint64 formatting must also parse back cleanly with shard 0.
		plain := strconv.FormatUint(cur, 10)
		pShard, pCur, perr := ParseClusterCursor(plain)
		if perr != nil || pShard != 0 || pCur != cur {
			t.Fatalf("plain cursor %q parsed as (%d, %d, %v)", plain, pShard, pCur, perr)
		}
	})
}
