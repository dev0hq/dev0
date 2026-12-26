package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzParseLockfile(f *testing.F) {
	seeds := []string{
		`{"version":2,"portable":true,"manifestSha256":"abc123","generatedAt":"2026-01-01T00:00:00Z","runtimes":{"php":{"version":"8.4.0","path":"/usr/bin/php"}}}`,
		`{"version":1,"manifestSha256":"deadbeef","runtimes":{"node":{"version":"22.0.0","sha256":"00"}}}`,
		`{"version":3,"manifestSha256":"abc"}`,
		`{"version":2,"manifestSha256":""}`,
		`{"version":2,"manifestSha256":"abc","runtimes":null}`,
		`{`,
		``,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	dir, err := os.MkdirTemp("", "dev0-fuzz-lock-")
	if err != nil {
		f.Fatalf("mkdir temp: %v", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	lockPath := filepath.Join(dir, LockfileName)

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 32<<10 {
			return
		}
		if werr := os.WriteFile(lockPath, []byte(raw), 0o600); werr != nil {
			t.Fatalf("write seed lockfile: %v", werr)
		}
		lf, rerr := ReadLockfile(dir)
		if rerr != nil || lf == nil {
			return
		}
		if lf.Version != LockfileVersion && lf.Version != LockfileVersionV1 {
			t.Fatalf("ReadLockfile accepted unsupported version %d", lf.Version)
		}
		if lf.Version == LockfileVersion {
			for k, rt := range lf.Runtimes {
				if rt.Path != "" {
					t.Fatalf("v2 lockfile retained non-empty path for runtime %q: %q", k, rt.Path)
				}
			}
		}
		_ = CheckLockDrift(lf, lf.ManifestSHA256, lf.Runtimes)
	})
}
