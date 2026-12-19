package importer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestScanAndApplyXAMPPImport(t *testing.T) {
	root := t.TempDir()
	htdocs := filepath.Join(root, "htdocs")
	_ = os.MkdirAll(filepath.Join(htdocs, "wp-blog"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "apache", "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "apache", "bin", "httpd.exe"), []byte("x"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "php"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "php", "php-cgi.exe"), []byte("x"), 0o644)

	stack := inspectStackDir(root, "xampp")
	if stack.SiteCount != 1 || stack.Services["apache"] == "" {
		t.Fatalf("unexpected stack scan: %+v", stack)
	}

	svcDir := filepath.Join(t.TempDir(), "services.d")
	cfg := config.Config{WWWRoots: []string{htdocs}}
	next, apacheInstalled, err := ApplyImport(cfg, svcDir, stack, true, true, 8080)
	if err != nil {
		t.Fatalf("ApplyImport failed: %v", err)
	}
	if !apacheInstalled {
		t.Fatal("expected apache preset installed")
	}
	if len(next.WWWRoots) != 1 {
		t.Fatalf("expected deduped wwwRoots, got %+v", next.WWWRoots)
	}
	manifests, err := config.LoadServiceManifests(svcDir)
	if err != nil {
		t.Fatalf("LoadServiceManifests failed: %v", err)
	}
	foundApache := false
	for _, m := range manifests {
		if m.ID == "apache" && m.DefaultPorts[0] == 8080 {
			foundApache = true
		}
	}
	if !foundApache {
		t.Fatalf("apache manifest missing from %+v", manifests)
	}
}
