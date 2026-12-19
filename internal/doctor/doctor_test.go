package doctor

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dev0hq/dev0/internal/vhosts"
)

func TestCheckComposerExtensions(t *testing.T) {
	tmp := t.TempDir()
	ini := filepath.Join(tmp, "php.ini")
	_ = os.WriteFile(ini, []byte("extension=curl\n;extension=intl\n;extension=gd\n"), 0o644)

	siteDir := filepath.Join(tmp, "app")
	_ = os.MkdirAll(siteDir, 0o755)
	_ = os.WriteFile(filepath.Join(siteDir, "composer.json"), []byte(`{"require":{"php":"^8.3","ext-curl":"*","ext-intl":"*","ext-gd":"*"}}`), 0o644)

	missing := CheckComposerExtensions([]vhosts.Site{{Path: siteDir}}, ini)
	if len(missing) != 2 || missing[0] != "gd" || missing[1] != "intl" {
		t.Fatalf("expected [gd intl], got %+v", missing)
	}
}

func TestParseHostsSetAndDirSize(t *testing.T) {
	hosts := "127.0.0.1 localhost My-Api.test # comment fake.test\n# 127.0.0.1 disabled.test\n"
	set := parseHostsSet(hosts)
	if _, ok := set["my-api.test"]; !ok {
		t.Fatalf("expected my-api.test in hosts set: %+v", set)
	}
	for _, absent := range []string{"api.test", "fake.test", "disabled.test"} {
		if _, ok := set[absent]; ok {
			t.Fatalf("did not expect %q in hosts set: %+v", absent, set)
		}
	}
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.bin"), []byte("12345"), 0o644)
	if got := dirSize(dir); got != 5 {
		t.Fatalf("expected dirSize 5, got %d", got)
	}
	if got := dirSize(filepath.Join(dir, "missing")); got != 0 {
		t.Fatalf("expected dirSize 0 for missing dir, got %d", got)
	}
}

func TestIsRootCATrustedWin32(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Win32 cert store check runs on Windows")
	}
	trusted, err := isRootCATrusted("dev0-nonexistent-test-ca-9f8e7d")
	if err != nil {
		t.Fatalf("isRootCATrusted failed: %v", err)
	}
	if trusted {
		t.Fatal("expected nonexistent CA not to be reported as trusted")
	}
}
