package nodemgr

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func nodeExeName() string {
	if runtime.GOOS == "windows" {
		return "node.exe"
	}
	return "node"
}

func npmExeName() string {
	if runtime.GOOS == "windows" {
		return "npm.cmd"
	}
	return "npm"
}

func TestScanVersionsManagedAndEnvManagers(t *testing.T) {
	runtimesDir := t.TempDir()
	managed22 := filepath.Join(runtimesDir, "node", "v22.12.0")
	if err := os.MkdirAll(managed22, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managed22, nodeExeName()), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managed22, npmExeName()), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	nvmRoot := t.TempDir()
	var nvm20 string
	if runtime.GOOS == "windows" {
		nvm20 = filepath.Join(nvmRoot, "v20.18.0")
		t.Setenv("NVM_HOME", nvmRoot)
	} else {
		nvm20 = filepath.Join(nvmRoot, "versions", "node", "v20.18.0", "bin")
		t.Setenv("NVM_DIR", nvmRoot)
	}
	if err := os.MkdirAll(nvm20, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nvm20, nodeExeName()), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	fnmRoot := t.TempDir()
	var fnm18 string
	if runtime.GOOS == "windows" {
		fnm18 = filepath.Join(fnmRoot, "node-versions", "v18.20.4", "installation")
	} else {
		fnm18 = filepath.Join(fnmRoot, "node-versions", "v18.20.4", "installation", "bin")
	}
	t.Setenv("FNM_DIR", fnmRoot)
	if err := os.MkdirAll(fnm18, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fnm18, nodeExeName()), []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Put managed22 first on PATH so Active flag marks it without overwriting source.
	t.Setenv("PATH", managed22)

	versions := ScanVersions(runtimesDir)
	byVer := make(map[string]NodeVersion, len(versions))
	for _, v := range versions {
		byVer[v.Version] = v
	}

	v22, ok := byVer["22.12.0"]
	if !ok {
		t.Fatalf("expected 22.12.0 in %+v", versions)
	}
	if v22.Source != "managed" || !v22.Active || v22.NpmExe == "" {
		t.Fatalf("unexpected 22.12.0 entry: %+v", v22)
	}

	v20, ok := byVer["20.18.0"]
	if !ok {
		t.Fatalf("expected 20.18.0 in %+v", versions)
	}
	if !strings.HasPrefix(v20.Source, "nvm") {
		t.Fatalf("expected nvm source for 20.18.0, got %+v", v20)
	}

	v18, ok := byVer["18.20.4"]
	if !ok {
		t.Fatalf("expected 18.20.4 in %+v", versions)
	}
	if v18.Source != "fnm" {
		t.Fatalf("expected fnm source for 18.20.4, got %+v", v18)
	}

	// Verify descending semver ordering across all discovered entries (machine may also have system Node).
	for i := 1; i < len(versions); i++ {
		if compareVersionsDesc(versions[i].Version, versions[i-1].Version) {
			t.Fatalf("versions not sorted descending at %d: %+v", i, versions)
		}
	}
}

func TestReadSiteNodeVersion(t *testing.T) {
	dir := t.TempDir()
	if v, s := ReadSiteNodeVersion(dir); v != "" || s != "" {
		t.Fatalf("expected empty on missing files, got %q %q", v, s)
	}

	// .node-version fallback
	nv := filepath.Join(dir, ".node-version")
	if err := os.WriteFile(nv, []byte("# comment\n  v20.11.1 \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, s := ReadSiteNodeVersion(dir); v != "20.11.1" || s != ".node-version" {
		t.Fatalf("expected 20.11.1/.node-version, got %q/%q", v, s)
	}

	// .nvmrc takes precedence over .node-version
	nvmrc := filepath.Join(dir, ".nvmrc")
	if err := os.WriteFile(nvmrc, []byte("\xef\xbb\xbflts/iron\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, s := ReadSiteNodeVersion(dir); v != "lts/iron" || s != ".nvmrc" {
		t.Fatalf("expected lts/iron/.nvmrc, got %q/%q", v, s)
	}

	// Oversized file is ignored safely.
	bigDir := t.TempDir()
	bigContent := strings.Repeat("2", maxNodeVersionFileBytes+10)
	if err := os.WriteFile(filepath.Join(bigDir, ".nvmrc"), []byte(bigContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, s := ReadSiteNodeVersion(bigDir); v != "" || s != "" {
		t.Fatalf("expected oversized .nvmrc ignored, got %q/%q", v, s)
	}

	// Invalid / traversal content is rejected.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, ".nvmrc"), []byte("../../evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, s := ReadSiteNodeVersion(badDir); v != "" || s != "" {
		t.Fatalf("expected traversal .nvmrc rejected, got %q/%q", v, s)
	}
}

func TestIsValidVersionSpec(t *testing.T) {
	for _, ok := range []string{"22.12.0", "20", "lts/*", "lts/iron", "node"} {
		if !IsValidVersionSpec(ok) {
			t.Errorf("expected %q valid", ok)
		}
	}
	for _, bad := range []string{"", " ", "../20", "20\n22", `20\evil`, strings.Repeat("1", 65), "20;rm"} {
		if IsValidVersionSpec(bad) {
			t.Errorf("expected %q invalid", bad)
		}
	}
}
