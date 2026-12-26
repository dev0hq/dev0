package scaffold

import (
	"archive/zip"
	"crypto/sha1"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/workspace"
)

func TestCreatePHPAndUpsertEnv(t *testing.T) {
	root := t.TempDir()
	res, err := Create(Request{
		Name:       "billing-app",
		Template:   "php",
		WWWRoot:    root,
		TLD:        "test",
		PHPVersion: "8.3",
		Editor:     "phpstorm",
		CreateDB:   true,
		DBEngine:   "mysql",
		EnableTLS:  true,
	}, "")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if res.Domain != "billing-app.test" || res.DBName != "billing_app" {
		t.Fatalf("unexpected result: %+v", res)
	}
	envBytes, err := os.ReadFile(filepath.Join(res.Dir, ".env"))
	if err != nil {
		t.Fatalf("expected .env: %v", err)
	}
	env := string(envBytes)
	for _, want := range []string{"APP_URL=https://billing-app.test", "DB_CONNECTION=mysql", "DB_DATABASE=billing_app"} {
		if !strings.Contains(env, want) {
			t.Errorf(".env missing %q:\n%s", want, env)
		}
	}
	manifestBytes, err := os.ReadFile(filepath.Join(res.Dir, ".dev0.json"))
	if err != nil {
		t.Fatalf("expected .dev0.json: %v", err)
	}
	if !strings.Contains(string(manifestBytes), `"schemaVersion": 4`) ||
		!strings.Contains(string(manifestBytes), `"php": "8.3"`) ||
		!strings.Contains(string(manifestBytes), `"editor": "phpstorm"`) {
		t.Fatalf("unexpected manifest: %s", string(manifestBytes))
	}
	parsed, migrated, err := config.LoadWorkspaceManifest(res.Dir)
	if err != nil || parsed == nil || migrated {
		t.Fatalf("LoadWorkspaceManifest failed: parsed=%+v migrated=%v err=%v", parsed, migrated, err)
	}
	if parsed.SchemaVersion != config.WorkspaceSchemaVersionV4 || parsed.Runtimes.PHP != "8.3" {
		t.Fatalf("unexpected parsed v4 manifest: %+v", parsed)
	}
	insp, err := workspace.Inspect(res.Dir, nil)
	if err != nil || !insp.HasManifest || !insp.NeedsMigration {
		t.Fatalf("workspace.Inspect failed: insp=%+v err=%v", insp, err)
	}
	doc, err := workspace.Doctor(res.Dir, nil, nil)
	if err != nil || !doc.OK {
		t.Fatalf("workspace.Doctor failed: doc=%+v err=%v", doc, err)
	}
}

func TestValidateNameRejectsTraversal(t *testing.T) {
	for _, bad := range []string{"", "../evil", `a\b`, "bad name", ".hidden"} {
		if _, err := ValidateName(bad); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
	}
}

func TestCappedOutputBufferHeadAndTail(t *testing.T) {
	b := newCappedOutputBuffer(10)
	_, _ = b.Write([]byte("01234"))
	_, _ = b.Write([]byte("56789ABCDEF"))
	got := b.String()
	if !strings.HasPrefix(got, "01234") || !strings.HasSuffix(got, "BCDEF") || !strings.Contains(got, "truncated") {
		t.Fatalf("unexpected head/tail output: %q", got)
	}
}

func TestExtractWPZipStagingAndZipSlip(t *testing.T) {
	makeZip := func(path string, entries map[string]string) {
		f, err := os.Create(path)
		if err != nil {
			t.Fatalf("create zip: %v", err)
		}
		zw := zip.NewWriter(f)
		for name, body := range entries {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatalf("zip create %s: %v", name, err)
			}
			_, _ = w.Write([]byte(body))
		}
		_ = zw.Close()
		_ = f.Close()
	}

	tmp := t.TempDir()
	goodZip := filepath.Join(tmp, "good.zip")
	makeZip(goodZip, map[string]string{"wordpress/index.php": "<?php echo 1;"})
	goodDest := filepath.Join(tmp, "good")
	_ = os.MkdirAll(goodDest, 0o755)
	if err := extractWPZip(goodZip, goodDest); err != nil {
		t.Fatalf("extractWPZip good failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(goodDest, "index.php")); err != nil {
		t.Fatalf("expected extracted index.php: %v", err)
	}
	entries, _ := os.ReadDir(goodDest)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".wp-stage-") {
			t.Fatalf("leftover staging dir: %s", e.Name())
		}
	}

	badZip := filepath.Join(tmp, "bad.zip")
	makeZip(badZip, map[string]string{
		"wordpress/ok.php":    "ok",
		"wordpress/../bad.sh": "evil",
	})
	badDest := filepath.Join(tmp, "bad")
	_ = os.MkdirAll(badDest, 0o755)
	if err := extractWPZip(badZip, badDest); err == nil {
		t.Fatal("expected zip-slip error")
	}
	badEntries, _ := os.ReadDir(badDest)
	if len(badEntries) != 0 {
		t.Fatalf("expected clean destDir after failed extract, got %+v", badEntries)
	}
}

func TestValidateTLDAndUpsertEnvRejectsCRLF(t *testing.T) {
	for _, good := range []string{"", "test", ".local", "dev-1"} {
		if _, err := validateTLD(good); err != nil {
			t.Errorf("expected valid TLD %q, got %v", good, err)
		}
	}
	for _, bad := range []string{"-bad", "bad-", "a.b", "bad/tld", "bad\ntld"} {
		if _, err := validateTLD(bad); err == nil {
			t.Errorf("expected invalid TLD %q to fail", bad)
		}
	}
	envPath := filepath.Join(t.TempDir(), ".env")
	if err := UpsertEnv(envPath, "https://app.test\nEVIL=1", "", ""); err == nil {
		t.Fatal("expected CRLF rejection in UpsertEnv appURL")
	}
	if err := UpsertEnv(envPath, "https://app.test", "mysql", "db\r\nOTHER=1"); err == nil {
		t.Fatal("expected CRLF rejection in UpsertEnv dbName")
	}
}

func TestIsContainedDirHandlesDriveRoot(t *testing.T) {
	root := t.TempDir()
	if !isContainedDir(root, filepath.Join(root, "app")) {
		t.Fatalf("expected child inside root")
	}
	if isContainedDir(root, root) {
		t.Fatalf("expected root itself not strictly contained")
	}
	if isContainedDir(root, filepath.Join(root, "..", "escape")) {
		t.Fatalf("expected parent traversal rejected")
	}
}

func TestDownloadWPArchiveVerifiesSHA1AndRedirects(t *testing.T) {
	payload := []byte("fake-zip-payload")
	sumBytes := sha1.Sum(payload)
	goodSHA1 := hex.EncodeToString(sumBytes[:])
	badSHA1 := strings.Repeat("0", 40)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/wp.zip":
			_, _ = w.Write(payload)
		case "/good.sha1":
			_, _ = w.Write([]byte(goodSHA1 + "\n"))
		case "/bad.sha1":
			_, _ = w.Write([]byte(badSHA1 + "\n"))
		case "/err.sha1":
			w.WriteHeader(http.StatusInternalServerError)
		case "/redir-http":
			http.Redirect(w, r, "http://example.invalid/wp.zip", http.StatusFound)
		}
	}))
	defer srv.Close()

	client := srv.Client()
	client.CheckRedirect = newWPHTTPClient().CheckRedirect

	tmp, err := downloadWPArchive(client, srv.URL+"/wp.zip", srv.URL+"/good.sha1")
	if err != nil {
		t.Fatalf("expected matching SHA-1 to pass, got %v", err)
	}
	_ = os.Remove(tmp)

	if _, err := downloadWPArchive(client, srv.URL+"/wp.zip", srv.URL+"/bad.sha1"); err == nil || !strings.Contains(err.Error(), "SHA-1 mismatch") {
		t.Fatalf("expected SHA-1 mismatch error, got %v", err)
	}
	if _, err := downloadWPArchive(client, srv.URL+"/wp.zip", srv.URL+"/err.sha1"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("expected .sha1 fetch failure to fail closed, got %v", err)
	}
	if _, err := downloadWPArchive(client, srv.URL+"/redir-http", ""); err == nil || !strings.Contains(err.Error(), "non-HTTPS") {
		t.Fatalf("expected non-HTTPS redirect rejection, got %v", err)
	}
}

func TestCreateNewFrameworkScaffolds(t *testing.T) {
	cases := []struct {
		template    string
		name        string
		wantRuntime string
		wantFiles   []string
	}{
		{
			template:    "react",
			name:        "my-react-app",
			wantRuntime: `"runtime": "node"`,
			wantFiles:   []string{"package.json", "vite.config.js", "index.html", "src/main.jsx", "src/App.jsx", ".dev0.json"},
		},
		{
			template:    "vue",
			name:        "my-vue-app",
			wantRuntime: `"runtime": "node"`,
			wantFiles:   []string{"package.json", "vite.config.js", "index.html", "src/main.js", "src/App.vue", ".dev0.json"},
		},
		{
			template:    "svelte",
			name:        "my-svelte-app",
			wantRuntime: `"runtime": "node"`,
			wantFiles:   []string{"package.json", "vite.config.js", "index.html", "src/main.js", "src/App.svelte", ".dev0.json"},
		},
		{
			template:    "nextjs",
			name:        "my-next-app",
			wantRuntime: `"runtime": "node"`,
			wantFiles:   []string{"package.json", "next.config.mjs", "app/layout.jsx", "app/page.jsx", ".dev0.json"},
		},
		{
			template:    "symfony",
			name:        "my-symfony-app",
			wantRuntime: `"runtime": "php"`,
			wantFiles:   []string{"composer.json", "public/index.php", "src/Controller/HomeController.php", "config/routes.yaml", ".env", ".dev0.json"},
		},
		{
			template:    "express",
			name:        "my-express-api",
			wantRuntime: `"runtime": "node"`,
			wantFiles:   []string{"package.json", "server.js", ".dev0.json"},
		},
		{
			template:    "django",
			name:        "my-django-app",
			wantRuntime: `"runtime": "python"`,
			wantFiles:   []string{"requirements.txt", "manage.py", "my_django_app/__init__.py", "my_django_app/settings.py", "my_django_app/urls.py", "my_django_app/wsgi.py", ".dev0.json"},
		},
	}

	root := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.template, func(t *testing.T) {
			res, err := Create(Request{
				Name:     tc.name,
				Template: tc.template,
				WWWRoot:  root,
				TLD:      "test",
			}, "")
			if err != nil {
				t.Fatalf("Create(%s) failed: %v", tc.template, err)
			}
			if res.Domain != tc.name+".test" {
				t.Fatalf("unexpected domain %q", res.Domain)
			}
			for _, rel := range tc.wantFiles {
				p := filepath.Join(res.Dir, filepath.FromSlash(rel))
				if _, err := os.Stat(p); err != nil {
					t.Errorf("missing scaffold file %s: %v", rel, err)
				}
			}
			manifest, err := os.ReadFile(filepath.Join(res.Dir, ".dev0.json"))
			if err != nil {
				t.Fatalf("read .dev0.json: %v", err)
			}
			if !strings.Contains(string(manifest), tc.wantRuntime) {
				t.Errorf("manifest missing %s:\n%s", tc.wantRuntime, string(manifest))
			}
			if !strings.Contains(string(manifest), `"schemaVersion": 4`) {
				t.Errorf("manifest missing schemaVersion 4:\n%s", string(manifest))
			}
			if insp, err := workspace.Inspect(res.Dir, nil); err != nil || !insp.HasManifest || !insp.NeedsMigration {
				t.Errorf("workspace.Inspect(%s) failed: insp=%+v err=%v", tc.template, insp, err)
			}
			if doc, err := workspace.Doctor(res.Dir, nil, nil); err != nil || !doc.OK {
				t.Errorf("workspace.Doctor(%s) failed: doc=%+v err=%v", tc.template, doc, err)
			}
		})
	}
}

func TestCreateNewScaffoldsRejectInvalidNameAndRoot(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"../escape", "-dash", "bad name", "a/b", `a\b`, "a;rm -rf /", ""} {
		if _, err := Create(Request{Name: bad, Template: "react", WWWRoot: root}, ""); err == nil {
			t.Errorf("expected rejection for invalid name %q", bad)
		}
	}
	if _, err := Create(Request{Name: "valid-app", Template: "django", WWWRoot: "   "}, ""); err == nil {
		t.Fatal("expected rejection for empty WWWRoot")
	}
	if err := writeScaffoldFiles(root, map[string]string{"../escape.txt": "nope"}); err == nil {
		t.Fatal("expected writeScaffoldFiles to reject path traversal")
	}
}
