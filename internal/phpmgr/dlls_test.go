package phpmgr

import (
	"archive/zip"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeFakePE(machine uint16) []byte {
	buf := make([]byte, 0x80)
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], 0x40)
	copy(buf[0x40:0x44], []byte{'P', 'E', 0, 0})
	binary.LittleEndian.PutUint16(buf[0x44:0x46], machine)
	return buf
}

func writeZip(t *testing.T, zipPath string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			_ = zw.Close()
			_ = f.Close()
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestParsePHPInfoABI(t *testing.T) {
	sample := strings.Join([]string{
		"phpinfo()",
		"PHP Version => 8.3.16",
		"Compiler => Visual C++ 2019",
		"Architecture => x64",
		"Thread Safety => enabled",
		"PHP Extension Build => API20230831,TS,VS16",
		`extension_dir => C:\php83\ext => C:\php83\ext`,
	}, "\r\n")

	abi, err := ParsePHPInfoABI(sample)
	if err != nil {
		t.Fatalf("ParsePHPInfoABI failed: %v", err)
	}
	if abi.Version != "8.3.16" || abi.MajorMinor != "8.3" {
		t.Fatalf("unexpected version: %+v", abi)
	}
	if abi.ThreadSafety != "TS" || abi.Architecture != "x64" || abi.Compiler != "VS16" {
		t.Fatalf("unexpected ABI fields: %+v", abi)
	}
	if abi.ExtDir != `C:\php83\ext` {
		t.Fatalf("unexpected ExtDir: %q", abi.ExtDir)
	}

	ntsSample := strings.Join([]string{
		"PHP Version => 8.4.2",
		"Thread Safety => disabled",
		"Architecture => arm64",
		"PHP Extension Build => API20240924,NTS,VS17",
	}, "\n")
	abi2, err := ParsePHPInfoABI(ntsSample)
	if err != nil {
		t.Fatalf("ParsePHPInfoABI NTS failed: %v", err)
	}
	if abi2.ThreadSafety != "NTS" || abi2.Architecture != "arm64" || abi2.Compiler != "VS17" {
		t.Fatalf("unexpected NTS ABI: %+v", abi2)
	}

	if _, err := ParsePHPInfoABI("not php info"); err == nil {
		t.Fatal("expected error for invalid php -i output")
	}
}

func TestListExtensionDLLs(t *testing.T) {
	phpDir := t.TempDir()
	extDir := filepath.Join(phpDir, "ext")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(extDir, "php_redis.dll"), []byte("r"), 0o755)
	_ = os.WriteFile(filepath.Join(extDir, "php_xdebug.dll"), []byte("x"), 0o755)
	_ = os.WriteFile(filepath.Join(extDir, "php_curl.dll"), []byte("c"), 0o755)
	_ = os.WriteFile(filepath.Join(extDir, "not_a_php_ext.dll"), []byte("n"), 0o755)
	_ = os.WriteFile(filepath.Join(extDir, "php_BAD.dll"), []byte("b"), 0o755)
	_ = os.WriteFile(filepath.Join(phpDir, "php.ini"), []byte("extension=redis\n;extension=curl\nzend_extension=php_xdebug.dll\n"), 0o644)

	list, err := ListExtensionDLLs(phpDir)
	if err != nil {
		t.Fatalf("ListExtensionDLLs failed: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 valid php_*.dll entries, got %d: %+v", len(list), list)
	}
	byName := map[string]PHPExtensionDLL{}
	for _, e := range list {
		byName[e.Name] = e
	}
	if !byName["redis"].Enabled || byName["curl"].Enabled || !byName["xdebug"].Enabled || byName["xdebug"].LineKind != "zend_extension" {
		t.Fatalf("unexpected enabled/kind flags: %+v", byName)
	}
}

func TestInstallExtensionDLLValidationAndRejections(t *testing.T) {
	phpDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(phpDir, "php.ini"), []byte(";extension=redis\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	abi := PHPABI{
		Version:      "8.3.16",
		MajorMinor:   "8.3",
		ThreadSafety: "TS",
		Architecture: "x64",
		Compiler:     "VS16",
	}

	srcDir := t.TempDir()

	// Invalid DLL filenames.
	for _, bad := range []string{"evil.dll", "php_UPPER.dll", "php_bad-name.dll", "php_foo.dll.exe"} {
		p := filepath.Join(srcDir, bad)
		_ = os.WriteFile(p, makeFakePE(0x8664), 0o644)
		if _, err := InstallExtensionDLL(phpDir, p, abi, false); err == nil {
			t.Fatalf("expected invalid filename rejection for %q", bad)
		}
	}

	// Zip-slip rejection.
	slipZip := filepath.Join(srcDir, "php_redis-6.0-8.3-ts-vs16-x64.zip")
	writeZip(t, slipZip, map[string][]byte{
		"../php_redis.dll": makeFakePE(0x8664),
	})
	if _, err := InstallExtensionDLL(phpDir, slipZip, abi, false); err == nil {
		t.Fatal("expected zip-slip rejection")
	}

	// Absolute path in zip rejection.
	absZip := filepath.Join(srcDir, "php_redis-abs.zip")
	writeZip(t, absZip, map[string][]byte{
		"/etc/php_redis.dll": makeFakePE(0x8664),
	})
	if _, err := InstallExtensionDLL(phpDir, absZip, abi, false); err == nil {
		t.Fatal("expected absolute path zip rejection")
	}

	// ABI mismatch via zip filename (NTS vs TS, x86 vs x64, VS17 vs VS16, 8.2 vs 8.3).
	mismatchNames := []string{
		"php_redis-6.0-8.3-nts-vs16-x64.zip",
		"php_redis-6.0-8.3-ts-vs16-x86.zip",
		"php_redis-6.0-8.3-ts-vs17-x64.zip",
		"php_redis-6.0-8.2-ts-vs16-x64.zip",
	}
	for _, name := range mismatchNames {
		zp := filepath.Join(srcDir, name)
		writeZip(t, zp, map[string][]byte{"php_redis.dll": makeFakePE(0x8664)})
		if _, err := InstallExtensionDLL(phpDir, zp, abi, false); err == nil {
			t.Fatalf("expected ABI mismatch rejection for %q", name)
		}
	}

	// ABI mismatch via PE header (x86 DLL masquerading as x64).
	badPE := filepath.Join(srcDir, "php_redis.dll")
	_ = os.WriteFile(badPE, makeFakePE(0x014c), 0o644)
	if _, err := InstallExtensionDLL(phpDir, badPE, abi, false); err == nil {
		t.Fatal("expected PE header architecture mismatch rejection")
	}

	// Multiple php_*.dll entries in a single zip are rejected.
	multiZip := filepath.Join(srcDir, "multi.zip")
	writeZip(t, multiZip, map[string][]byte{
		"php_redis.dll":    makeFakePE(0x8664),
		"php_igbinary.dll": makeFakePE(0x8664),
	})
	if _, err := InstallExtensionDLL(phpDir, multiZip, abi, false); err == nil {
		t.Fatal("expected multiple DLL zip rejection")
	}

	// Valid zip install + enable managed extension in php.ini.
	validZip := filepath.Join(srcDir, "php_redis-6.0.2-8.3-ts-vs16-x64.zip")
	writeZip(t, validZip, map[string][]byte{
		"ext/php_redis.dll": makeFakePE(0x8664),
		"README.md":         []byte("info"),
	})
	installed, err := InstallExtensionDLL(phpDir, validZip, abi, true)
	if err != nil {
		t.Fatalf("valid zip install failed: %v", err)
	}
	if installed.Name != "redis" || installed.FileName != "php_redis.dll" || !installed.Enabled {
		t.Fatalf("unexpected installed DLL: %+v", installed)
	}
	if _, err := os.Stat(installed.Path); err != nil {
		t.Fatalf("expected DLL written to %s: %v", installed.Path, err)
	}
	iniBytes, _ := os.ReadFile(filepath.Join(phpDir, "php.ini"))
	if !strings.Contains(string(iniBytes), "extension=redis") || strings.Contains(string(iniBytes), ";extension=redis") {
		t.Fatalf("expected redis enabled in php.ini, got:\n%s", string(iniBytes))
	}

	// Valid raw DLL install for a custom (non-ManagedExtensions) extension + enable in php.ini.
	customDLL := filepath.Join(srcDir, "php_imagick.dll")
	_ = os.WriteFile(customDLL, makeFakePE(0x8664), 0o644)
	installedCustom, err := InstallExtensionDLL(phpDir, customDLL, abi, true)
	if err != nil {
		t.Fatalf("valid custom DLL install failed: %v", err)
	}
	if installedCustom.Name != "imagick" || !installedCustom.Enabled {
		t.Fatalf("unexpected custom DLL: %+v", installedCustom)
	}
	iniBytes, _ = os.ReadFile(filepath.Join(phpDir, "php.ini"))
	if !strings.Contains(string(iniBytes), "extension=imagick") {
		t.Fatalf("expected imagick enabled in php.ini, got:\n%s", string(iniBytes))
	}
}
