package phpmgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAndPatchPHPIni(t *testing.T) {
	raw := strings.Join([]string{
		"[PHP]",
		"memory_limit = 128M",
		"upload_max_filesize = 2M",
		";extension=gd",
		"extension=intl",
		";extension=php_pdo_pgsql.dll",
		";zend_extension=xdebug",
		"extension=curl",
	}, "\n")

	parsed := ParsePHPIni(raw, `C:\php\php.ini`)
	if parsed.Directives["memory_limit"] != "128M" {
		t.Fatalf("expected memory_limit 128M, got %q", parsed.Directives["memory_limit"])
	}
	findExt := func(name string) PHPExtension {
		for _, e := range parsed.Extensions {
			if e.Name == name {
				return e
			}
		}
		t.Fatalf("missing ext %s", name)
		return PHPExtension{}
	}
	if !findExt("intl").Enabled || findExt("gd").Enabled || findExt("pdo_pgsql").Enabled {
		t.Fatalf("unexpected extension states: %+v", parsed.Extensions)
	}

	out, err := ApplyPHPIniPatch(raw, PHPIniPatch{
		Extensions: map[string]bool{
			"gd":        true,
			"intl":      false,
			"pdo_pgsql": true,
			"xdebug":    true,
			"redis":     true,
		},
		Directives: map[string]string{
			"memory_limit":        "512M",
			"upload_max_filesize": "64M",
			"date.timezone":       "UTC",
		},
	})
	if err != nil {
		t.Fatalf("ApplyPHPIniPatch failed: %v", err)
	}
	after := ParsePHPIni(out, `C:\php\php.ini`)
	for _, want := range []string{"extension=gd", ";extension=intl", "extension=php_pdo_pgsql.dll", "zend_extension=xdebug", "extension=redis", "memory_limit = 512M", "upload_max_filesize = 64M", "date.timezone = UTC"} {
		if !strings.Contains(out, want) {
			t.Errorf("patched ini missing %q:\n%s", want, out)
		}
	}
	if after.Directives["memory_limit"] != "512M" {
		t.Fatalf("re-parsed memory_limit mismatch: %q", after.Directives["memory_limit"])
	}
}

func TestApplyPHPIniPatchNoDuplicateWhenCommentedAboveActive(t *testing.T) {
	raw := strings.Join([]string{
		"[PHP]",
		";memory_limit = 128M",
		"memory_limit = 256M",
	}, "\n")
	out, err := ApplyPHPIniPatch(raw, PHPIniPatch{
		Directives: map[string]string{"memory_limit": "512M"},
	})
	if err != nil {
		t.Fatalf("ApplyPHPIniPatch failed: %v", err)
	}
	activeCount := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "memory_limit") {
			activeCount++
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly 1 active memory_limit line, got %d:\n%s", activeCount, out)
	}
	if !strings.Contains(out, ";memory_limit = 128M") || !strings.Contains(out, "memory_limit = 512M") {
		t.Fatalf("expected commented template preserved and active updated:\n%s", out)
	}
}

func TestApplyPHPIniPatchRejectsInjection(t *testing.T) {
	_, err := ApplyPHPIniPatch("memory_limit = 128M", PHPIniPatch{
		Directives: map[string]string{"memory_limit": "512M\nextension=evil"},
	})
	if err == nil {
		t.Fatal("expected injection rejection")
	}
	_, err = ApplyPHPIniPatch("memory_limit = 128M", PHPIniPatch{
		Directives: map[string]string{"disable_functions": ""},
	})
	if err == nil {
		t.Fatal("expected unsupported directive rejection")
	}
	for _, badExt := range []string{"evil", "gd\nextension=evil", "../gd", "gd-ext", "opcache", "  gd  "} {
		if _, err := ApplyPHPIniPatch("", PHPIniPatch{Extensions: map[string]bool{badExt: true}}); err == nil {
			t.Fatalf("expected extension %q to be rejected", badExt)
		}
	}
}

func TestWritePHPIniDevelopmentBasenameAndValidateIniPath(t *testing.T) {
	dir := t.TempDir()
	devIni := filepath.Join(dir, "php.ini-development")
	if err := os.WriteFile(devIni, []byte("memory_limit = 128M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WritePHPIni(devIni, PHPIniPatch{Directives: map[string]string{"memory_limit": "256M"}}); err != nil {
		t.Fatalf("WritePHPIni dev template: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "php.ini")); err != nil {
		t.Fatalf("expected php.ini to be created from php.ini-development: %v", err)
	}

	lookalike := filepath.Join(dir, "fake-php.ini-development")
	if err := os.WriteFile(lookalike, []byte("memory_limit = 128M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bak, err := WritePHPIni(lookalike, PHPIniPatch{Directives: map[string]string{"memory_limit": "256M"}})
	if err != nil {
		t.Fatalf("WritePHPIni lookalike: %v", err)
	}
	if bak == "" {
		t.Fatal("expected in-place update + backup for non-exact basename fake-php.ini-development")
	}

	versions := []PHPVersion{{Version: "8.4", Dir: dir, IniPath: filepath.Join(dir, "php.ini")}}
	if err := ValidateIniPath(filepath.Join(dir, "php.ini"), versions); err != nil {
		t.Fatalf("expected discovered php.ini to validate: %v", err)
	}
	if err := ValidateIniPath(lookalike, versions); err == nil {
		t.Fatal("expected undiscovered ini path to be rejected")
	}
}

func TestCompareVersionsDesc(t *testing.T) {
	if !compareVersionsDesc("8.4.27", "8.4.5") {
		t.Fatal("expected 8.4.27 > 8.4.5 numerically")
	}
	if !compareVersionsDesc("8.4.5", "8.3.16") {
		t.Fatal("expected 8.4.5 > 8.3.16")
	}
}

func TestWritePHPIniPrunesBackups(t *testing.T) {
	dir := t.TempDir()
	ini := filepath.Join(dir, "php.ini")
	if err := os.WriteFile(ini, []byte("memory_limit = 128M\n"), 0o644); err != nil {
		t.Fatalf("seed php.ini: %v", err)
	}
	for i := 0; i < 7; i++ {
		val := "256M"
		if i%2 == 0 {
			val = "512M"
		}
		if _, err := WritePHPIni(ini, PHPIniPatch{Directives: map[string]string{"memory_limit": val}}); err != nil {
			t.Fatalf("WritePHPIni %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	backups := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "php.ini.bak-") {
			backups++
		}
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
	if backups > maxPHPIniBackups {
		t.Fatalf("expected at most %d backups, got %d", maxPHPIniBackups, backups)
	}
}

func TestScanVersionsCacheIsolation(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	_ = os.WriteFile(filepath.Join(dirA, "php.exe"), []byte("x"), 0o644)
	first := ScanVersions("", []string{dirA})
	second := ScanVersions("", []string{dirB})
	hasDir := func(vs []PHPVersion, target string) bool {
		clean := strings.ToLower(filepath.Clean(target))
		for _, v := range vs {
			if strings.ToLower(filepath.Clean(v.Dir)) == clean {
				return true
			}
		}
		return false
	}
	if !hasDir(first, dirA) {
		t.Fatalf("expected dirA in first scan: %+v", first)
	}
	if hasDir(second, dirA) {
		t.Fatalf("cache leaked dirA into second scan: %+v", second)
	}
	first[0].Version = "mutated"
	again := ScanVersions("", []string{dirA})
	for _, v := range again {
		if v.Version == "mutated" {
			t.Fatal("mutating returned slice corrupted cache")
		}
	}
}

func TestHomebrewOptRootsAndVersionLabel(t *testing.T) {
	roots := homebrewOptRoots()
	want := []string{"/opt/homebrew/opt", "/usr/local/opt", "/home/linuxbrew/.linuxbrew/opt"}
	for _, w := range want {
		found := false
		for _, r := range roots {
			if r == w {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected %q in homebrewOptRoots() = %v", w, roots)
		}
	}
	if got := detectVersionLabel(filepath.Join("/usr/local/opt", "php@8.3", "bin")); got != "8.3" {
		t.Fatalf("detectVersionLabel(php@8.3/bin) = %q, want 8.3", got)
	}
	if got := detectVersionLabel(filepath.Join("/home/linuxbrew/.linuxbrew/opt", "php@8.4", "sbin")); got != "8.4" {
		t.Fatalf("detectVersionLabel(php@8.4/sbin) = %q, want 8.4", got)
	}
}
