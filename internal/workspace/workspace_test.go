package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestLockfileRoundTripAndDrift(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, config.WorkspaceManifestFilename), `{"schemaVersion":3,"name":"demo","runtimes":{"php":"8.3","node":"22"}}`)

	// Missing lockfile reports drift.
	missingReport := CheckLockDrift(nil, "abc", nil)
	if missingReport.InSync || missingReport.LockExists || len(missingReport.Items) != 1 {
		t.Fatalf("unexpected missing lock drift report: %+v", missingReport)
	}

	runtimes := map[string]ResolvedRuntime{
		"php":  {Version: "8.3.10", SHA256: "aaaa"},
		"node": {Version: "22.11.0", SHA256: "bbbb"},
	}
	lf, err := BuildLockfile(dir, runtimes)
	if err != nil {
		t.Fatalf("BuildLockfile: %v", err)
	}
	if err := WriteLockfile(dir, lf); err != nil {
		t.Fatalf("WriteLockfile: %v", err)
	}

	readBack, err := ReadLockfile(dir)
	if err != nil {
		t.Fatalf("ReadLockfile: %v", err)
	}
	if readBack == nil || readBack.ManifestSHA256 != lf.ManifestSHA256 {
		t.Fatalf("lockfile round-trip mismatch: got %+v want %+v", readBack, lf)
	}

	// Exact match -> in sync.
	inSync := CheckLockDrift(readBack, lf.ManifestSHA256, runtimes)
	if !inSync.InSync || len(inSync.Items) != 0 {
		t.Fatalf("expected in-sync report, got %+v", inSync)
	}

	// Manifest hash + version + SHA drift.
	driftedRuntimes := map[string]ResolvedRuntime{
		"php":  {Version: "8.4.0", SHA256: "aaaa"},
		"node": {Version: "22.11.0", SHA256: "cccc"},
	}
	drifted := CheckLockDrift(readBack, "differenthash", driftedRuntimes)
	if drifted.InSync || len(drifted.Items) != 3 {
		t.Fatalf("expected 3 drift items, got %+v", drifted)
	}
}

func TestTrustStoreFailClosed(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	writeFile(t, manifestPath, `{"schemaVersion":3,"name":"trust-demo"}`)

	// Nil backend must fail closed.
	nilStore := NewTrustStore(nil)
	ts, err := nilStore.Verify(dir)
	if err != nil || ts.Trusted {
		t.Fatalf("nil backend should fail closed: status=%+v err=%v", ts, err)
	}

	store := NewTrustStore(NewMemoryTrustBackend())

	// Untrusted before approval.
	ts, err = store.Verify(dir)
	if err != nil || ts.Trusted {
		t.Fatalf("expected untrusted before Trust(), got status=%+v err=%v", ts, err)
	}

	// Approve exact manifest hash.
	rec, err := store.Trust(dir)
	if err != nil {
		t.Fatalf("Trust: %v", err)
	}
	ts, err = store.Verify(dir)
	if err != nil || !ts.Trusted || ts.ApprovedSHA256 != rec.ManifestSHA256 {
		t.Fatalf("expected trusted after Trust(), got status=%+v err=%v", ts, err)
	}

	// ANY single-byte modification invalidates trust!
	writeFile(t, manifestPath, `{"schemaVersion":3,"name":"trust-demo"} `)
	ts, err = store.Verify(dir)
	if err != nil || ts.Trusted {
		t.Fatalf("expected trust invalidated after 1-byte change, got status=%+v err=%v", ts, err)
	}

	// Re-trust then revoke.
	if _, err := store.Trust(dir); err != nil {
		t.Fatalf("re-Trust: %v", err)
	}
	if err := store.Revoke(dir); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	ts, err = store.Verify(dir)
	if err != nil || ts.Trusted {
		t.Fatalf("expected untrusted after Revoke(), got status=%+v err=%v", ts, err)
	}
}

func TestInspectDoctorAndEnvDiff(t *testing.T) {
	dir := t.TempDir()
	// v2 manifest with a malicious command that Doctor must NEVER execute.
	marker := filepath.Join(dir, "pwned.txt")
	writeFile(t, filepath.Join(dir, config.WorkspaceManifestFilename),
		`{"schemaVersion":2,"name":"doc-demo","runtimes":{"php":"8.3"},"watchers":[{"name":"bad","command":"cmd /c echo pwn > `+strings.ReplaceAll(marker, `\`, `\\`)+`"}],"hooks":{"preStart":"echo evil"}}`)
	writeFile(t, filepath.Join(dir, ".env.example"), "# comment\nAPP_KEY=\nexport DB_HOST=127.0.0.1\nSECRET_TOKEN=example\n")
	writeFile(t, filepath.Join(dir, ".env"), "DB_HOST=127.0.0.1\nEXTRA_VAR=super-secret-value\n")

	trust := NewTrustStore(NewMemoryTrustBackend())
	insp, err := Inspect(dir, trust)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if !insp.HasManifest || !insp.MigratedFromV1 || insp.Trust.Trusted {
		t.Fatalf("unexpected inspection: %+v", insp)
	}

	report, err := Doctor(dir, map[string]ResolvedRuntime{"php": {Version: "8.3"}}, trust)
	if err != nil {
		t.Fatalf("Doctor: %v", err)
	}
	if !report.OK {
		t.Fatalf("expected Doctor OK=true (warnings only), got %+v", report)
	}
	wantMissing := []string{"APP_KEY", "SECRET_TOKEN"}
	wantExtra := []string{"EXTRA_VAR"}
	if !reflect.DeepEqual(report.MissingEnvKeys, wantMissing) {
		t.Fatalf("missing env keys mismatch: got %v want %v", report.MissingEnvKeys, wantMissing)
	}
	if !reflect.DeepEqual(report.ExtraEnvKeys, wantExtra) {
		t.Fatalf("extra env keys mismatch: got %v want %v", report.ExtraEnvKeys, wantExtra)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Doctor must never execute manifest commands")
	}

	if err := Validate(dir); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestHashFileSHA256(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "bin.txt")
	writeFile(t, f, "hello")
	got, err := HashFileSHA256(f)
	if err != nil {
		t.Fatalf("HashFileSHA256: %v", err)
	}
	const want = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if got != want {
		t.Fatalf("hash mismatch: got %q want %q", got, want)
	}
}
