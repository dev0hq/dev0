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
	writeFile(t, filepath.Join(dir, config.WorkspaceManifestFilename), `{"schemaVersion":8,"name":"demo","runtimes":{"php":"8.3","node":"22"}}`)

	// Missing lockfile reports drift.
	missingReport := CheckLockDrift(nil, "abc", nil)
	if missingReport.InSync || missingReport.LockExists || len(missingReport.Items) != 1 {
		t.Fatalf("unexpected missing lock drift report: %+v", missingReport)
	}

	runtimes := map[string]ResolvedRuntime{
		"php":  {Version: "8.3.10", SHA256: "aaaa", Path: `C:\runtimes\php.exe`},
		"node": {Version: "22.11.0", SHA256: "bbbb", Path: `C:\runtimes\node.exe`},
	}
	lf, err := BuildLockfile(dir, runtimes)
	if err != nil {
		t.Fatalf("BuildLockfile: %v", err)
	}
	if lf.Version != LockfileVersion || LockfileVersion != 2 || !lf.Portable {
		t.Fatalf("expected path-free v2 default lockfile, got %+v", lf)
	}
	for k, rt := range lf.Runtimes {
		if rt.Path != "" || rt.SHA256 != "" {
			t.Fatalf("v2 default lockfile runtime %s must omit path and os-specific sha256, got %+v", k, rt)
		}
	}
	if err := WriteLockfile(dir, lf); err != nil {
		t.Fatalf("WriteLockfile: %v", err)
	}

	readBack, err := ReadLockfile(dir)
	if err != nil {
		t.Fatalf("ReadLockfile: %v", err)
	}
	if readBack == nil || readBack.Version != 2 || readBack.ManifestSHA256 != lf.ManifestSHA256 {
		t.Fatalf("lockfile round-trip mismatch: got %+v want %+v", readBack, lf)
	}

	// Exact match -> in sync (even with different paths/hashes across OSes).
	inSync := CheckLockDrift(readBack, lf.ManifestSHA256, runtimes)
	if !inSync.InSync || len(inSync.Items) != 0 {
		t.Fatalf("expected in-sync report, got %+v", inSync)
	}

	// Manifest hash + version drift.
	driftedRuntimes := map[string]ResolvedRuntime{
		"php":  {Version: "8.4.0", SHA256: "aaaa"},
		"node": {Version: "22.11.0", SHA256: "cccc"},
	}
	drifted := CheckLockDrift(readBack, "differenthash", driftedRuntimes)
	if drifted.InSync || len(drifted.Items) != 2 {
		t.Fatalf("expected 2 drift items (manifestSha256 + php version), got %+v", drifted)
	}

	// Verify v1 lockfile is cleanly rejected in v8.0.0.
	v1Raw := `{"version":1,"manifestSha256":"` + lf.ManifestSHA256 + `","generatedAt":"2026-01-01T00:00:00Z","runtimes":{"php":{"version":"8.3.10","sha256":"aaaa","path":"C:\\php.exe"}}}`
	writeFile(t, filepath.Join(dir, LockfileName), v1Raw)
	if _, err := ReadLockfile(dir); err == nil || !strings.Contains(err.Error(), "unsupported lockfile version 1") {
		t.Fatalf("expected v1 lockfile rejection, got err=%v", err)
	}
}

func TestTrustStoreFailClosed(t *testing.T) {
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	writeFile(t, manifestPath, `{"schemaVersion":8,"name":"trust-demo"}`)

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
	writeFile(t, manifestPath, `{"schemaVersion":8,"name":"trust-demo"} `)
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
	// v7 manifest with a malicious command that Doctor must NEVER execute.
	marker := filepath.Join(dir, "pwned.txt")
	writeFile(t, filepath.Join(dir, config.WorkspaceManifestFilename),
		`{"schemaVersion":7,"name":"doc-demo","runtimes":{"php":"8.3"},"watchers":[{"name":"bad","command":"cmd /c echo pwn > `+strings.ReplaceAll(marker, `\`, `\\`)+`"}],"hooks":{"preStart":"echo evil"}}`)
	writeFile(t, filepath.Join(dir, ".env.example"), "# comment\nAPP_KEY=\nexport DB_HOST=127.0.0.1\nSECRET_TOKEN=example\n")
	writeFile(t, filepath.Join(dir, ".env"), "DB_HOST=127.0.0.1\nEXTRA_VAR=super-secret-value\n")

	trust := NewTrustStore(NewMemoryTrustBackend())
	insp, err := Inspect(dir, trust)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if !insp.HasManifest || !insp.NeedsMigration || insp.Trust.Trusted {
		t.Fatalf("unexpected inspection (expected NeedsMigration=true for v7 manifest): %+v", insp)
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

func TestPortableLockfileAndPathIndependentDrift(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, config.WorkspaceManifestFilename), `{"schemaVersion":8,"name":"team-app","runtimes":{"php":"8.3","node":"22"}}`)

	machineA := map[string]ResolvedRuntime{
		"php":  {Version: "8.3.12", SHA256: "aaaa", Path: `C:\Users\alice\runtimes\php\php.exe`},
		"node": {Version: "22.12.0", SHA256: "bbbb", Path: `C:\Users\alice\runtimes\node\node.exe`},
	}
	machineB := map[string]ResolvedRuntime{
		"php":  {Version: "8.3.12", SHA256: "dddd", Path: "/opt/homebrew/bin/php"},
		"node": {Version: "22.12.0", SHA256: "eeee", Path: "/usr/local/bin/node"},
	}

	// Non-portable lockfile still ignores machine-local Path differences when SHA matches.
	lfStd, err := BuildLockfile(dir, machineA)
	if err != nil {
		t.Fatalf("BuildLockfile: %v", err)
	}
	sameHashDiffPath := map[string]ResolvedRuntime{
		"php":  {Version: "8.3.12", SHA256: "aaaa", Path: `D:\Other\php.exe`},
		"node": {Version: "22.12.0", SHA256: "bbbb", Path: `D:\Other\node.exe`},
	}
	repStd := CheckLockDrift(&lfStd, lfStd.ManifestSHA256, sameHashDiffPath)
	if !repStd.InSync || len(repStd.Items) != 0 {
		t.Fatalf("expected machine-local Path to be ignored in CheckLockDrift, got %+v", repStd)
	}

	// Portable lockfile omits both Path and OS-specific SHA-256 and validates cleanly across OSes.
	lfPortable, err := BuildLockfilePortable(dir, machineA)
	if err != nil {
		t.Fatalf("BuildLockfilePortable: %v", err)
	}
	if !lfPortable.Portable {
		t.Fatal("expected Portable=true")
	}
	for name, rt := range lfPortable.Runtimes {
		if rt.Path != "" || rt.SHA256 != "" {
			t.Errorf("portable runtime %s should omit Path and SHA256, got %+v", name, rt)
		}
	}
	if err := WriteLockfile(dir, lfPortable); err != nil {
		t.Fatalf("WriteLockfile portable: %v", err)
	}
	readBack, err := ReadLockfile(dir)
	if err != nil || readBack == nil || !readBack.Portable {
		t.Fatalf("ReadLockfile portable: got %+v err=%v", readBack, err)
	}
	repCrossOS := CheckLockDrift(readBack, lfPortable.ManifestSHA256, machineB)
	if !repCrossOS.InSync || len(repCrossOS.Items) != 0 {
		t.Fatalf("expected portable lockfile in sync across OSes, got %+v", repCrossOS)
	}

	// Version mismatch in portable lockfile still triggers drift.
	machineB["php"] = ResolvedRuntime{Version: "8.4.1", SHA256: "dddd", Path: "/opt/homebrew/bin/php"}
	repDrift := CheckLockDrift(readBack, lfPortable.ManifestSHA256, machineB)
	if repDrift.InSync || len(repDrift.Items) != 1 || repDrift.Items[0].Field != "runtime.php.version" {
		t.Fatalf("expected version drift in portable lockfile, got %+v", repDrift)
	}
}

func TestInspectAndDoctorV9Deprecations(t *testing.T) {
	v4Dir := t.TempDir()
	writeFile(t, filepath.Join(v4Dir, config.WorkspaceManifestFilename), `{"schemaVersion":4,"name":"legacy-v4"}`)
	store := NewTrustStore(NewMemoryTrustBackend())

	if _, err := Inspect(v4Dir, store); err == nil || !strings.Contains(err.Error(), "upgrade via v10.x") {
		t.Fatalf("expected Inspect to reject legacy v4 manifest with upgrade-via-v10.x error, got %v", err)
	}

	v8Dir := t.TempDir()
	writeFile(t, filepath.Join(v8Dir, config.WorkspaceManifestFilename), `{"schemaVersion":8,"name":"modern-v8"}`)
	insp8, err := Inspect(v8Dir, store)
	if err != nil {
		t.Fatalf("Inspect v8: %v", err)
	}
	if !insp8.HasManifest || insp8.NeedsMigration {
		t.Fatalf("expected v8 Inspect HasManifest=true NeedsMigration=false, got %+v", insp8)
	}
	if len(insp8.Deprecations) != 0 {
		t.Fatalf("expected 0 deprecations for v8 manifest, got %+v", insp8.Deprecations)
	}
	doc8, err := Doctor(v8Dir, nil, store)
	if err != nil {
		t.Fatalf("Doctor v8: %v", err)
	}
	foundV8OK := false
	for _, c := range doc8.Checks {
		if c.ID == "deprecation" {
			t.Fatalf("expected no deprecation check for v8 manifest, got %+v", c)
		}
		if c.ID == "manifest" && c.Status == "ok" && strings.Contains(c.Message, "schemaVersion 8") {
			foundV8OK = true
		}
	}
	if !foundV8OK {
		t.Fatalf("expected Doctor manifest ok check for schemaVersion 8, got %+v", doc8.Checks)
	}

	v9Dir := t.TempDir()
	writeFile(t, filepath.Join(v9Dir, config.WorkspaceManifestFilename), `{"schemaVersion":9,"name":"modern-v9","activeOverlay":"staging","overlays":{"staging":{"env":"staging"}}}`)
	insp9, err := Inspect(v9Dir, store)
	if err != nil {
		t.Fatalf("Inspect v9: %v", err)
	}
	if !insp9.HasManifest || insp9.NeedsMigration {
		t.Fatalf("expected v9 Inspect HasManifest=true NeedsMigration=false, got %+v", insp9)
	}
	doc9, err := Doctor(v9Dir, nil, store)
	if err != nil {
		t.Fatalf("Doctor v9: %v", err)
	}
	foundOK := false
	for _, c := range doc9.Checks {
		if c.ID == "manifest" && c.Status == "ok" && strings.Contains(c.Message, "schemaVersion 9") {
			foundOK = true
		}
	}
	if !foundOK {
		t.Fatalf("expected Doctor manifest ok check for schemaVersion 9, got %+v", doc9.Checks)
	}
}
