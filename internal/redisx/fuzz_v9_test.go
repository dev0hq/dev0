package redisx

import (
	"testing"
)

func FuzzRedisSnapshotDiff(f *testing.F) {
	base := `{"format":"dev0-redis-snapshot/v1","key":"user:1","type":"string","ttlMs":60000,"valuePreview":"alice","valueHash":"a1b2c3d4"}` + "\n" +
		`{"format":"dev0-redis-snapshot/v1","key":"session:99","type":"hash","ttlMs":-1,"valuePreview":"[REDACTED]","redacted":true}`
	cand := `{"format":"dev0-redis-snapshot/v1","key":"user:1","type":"string","ttlMs":45000,"valuePreview":"alice2","valueHash":"e5f60718"}` + "\n" +
		`{"format":"dev0-redis-snapshot/v1","key":"cart:2","type":"list","ttlMs":10000,"valuePreview":"[]","valueHash":"00000000"}`

	f.Add(base, cand, false)
	f.Add(base, cand, true)
	f.Add("", "", false)
	f.Add(`{"type":"string"}`, "", false)
	f.Add(`not-json`, cand, true)
	f.Add(`{"key":"a","type":"string","ttlMs":10}`, `{"key":"a","type":"hash","ttlMs":10}`, true)

	f.Fuzz(func(t *testing.T, baseJSONL, candJSONL string, ignoreTTL bool) {
		if len(baseJSONL) > 32<<10 || len(candJSONL) > 32<<10 {
			return
		}
		res, err := DiffKeyspaceSnapshots(baseJSONL, candJSONL, ignoreTTL)
		if err != nil {
			return
		}
		if res.Added < 0 || res.Removed < 0 || res.Changed < 0 || res.UnchangedCount < 0 {
			t.Fatalf("negative diff counts: %+v", res)
		}
		if len(res.Entries) > defaultDiffCap {
			t.Fatalf("entries len %d exceeded cap %d", len(res.Entries), defaultDiffCap)
		}
		_, _, _ = redactSnapshotPreview("token:abc", baseJSONL)
	})
}
