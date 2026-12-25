package vhosts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestApplyEnvRewritePreservesStructure(t *testing.T) {
	input := strings.Join([]string{
		"# App settings",
		"APP_NAME=Demo",
		"APP_URL=http://demo.test",
		"APP_URL_EXTRA=https://keep.me",
		"DB_DATABASE=demo",
		"export SECRET_KEY=stay-put",
		"",
	}, "\n")

	out, err := ApplyEnvRewrite(input, EnvRewriteOptions{
		AppURL:      "https://feat-login.demo.test",
		DBDatabase:  "demo_wt_feat_login",
		RedisPrefix: "feat_login_",
	})
	if err != nil {
		t.Fatalf("ApplyEnvRewrite: %v", err)
	}

	for _, want := range []string{
		"# App settings",
		"APP_NAME=Demo",
		"APP_URL=https://feat-login.demo.test",
		"APP_URL_EXTRA=https://keep.me",
		"DB_DATABASE=demo_wt_feat_login",
		"export SECRET_KEY=stay-put",
		"REDIS_PREFIX=feat_login_",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
}

func TestApplyEnvRewriteCRLFAndQuoting(t *testing.T) {
	input := "APP_URL=http://old.test\r\nREDIS_PREFIX=old_\r\n"
	out, err := ApplyEnvRewrite(input, EnvRewriteOptions{
		AppURL:     "http://new.test",
		DBDatabase: `C:\My Apps\demo.sqlite`,
	})
	if err != nil {
		t.Fatalf("ApplyEnvRewrite: %v", err)
	}
	if !strings.Contains(out, "\r\n") {
		t.Fatalf("expected CRLF line endings preserved, got %q", out)
	}
	if !strings.Contains(out, `DB_DATABASE="C:\\My Apps\\demo.sqlite"`) {
		t.Fatalf("expected quoted Windows path, got %q", out)
	}
	if !strings.Contains(out, "REDIS_PREFIX=old_") {
		t.Fatalf("expected empty RedisPrefix option to leave existing value untouched, got %q", out)
	}
}

func TestApplyEnvRewriteRejectsControlChars(t *testing.T) {
	cases := []EnvRewriteOptions{
		{AppURL: "http://evil.test\nINJECT=1"},
		{DBDatabase: "db\r\nEVIL=1"},
		{RedisPrefix: "bad\x00prefix"},
	}
	for _, tc := range cases {
		if _, err := ApplyEnvRewrite("", tc); err == nil {
			t.Errorf("expected validation error for %+v", tc)
		}
	}
}

func TestRewriteEnvCreatesBackupWithAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	orig := "APP_URL=http://site.test\nDB_DATABASE=site\nKEEP=1\n"
	if _, err := WriteEnv(dir, orig); err != nil {
		t.Fatalf("seed .env: %v", err)
	}

	bakPath, err := RewriteEnv(dir, EnvRewriteOptions{
		AppURL:      "https://wt.site.test",
		DBDatabase:  "site_wt",
		RedisPrefix: "wt_",
	})
	if err != nil {
		t.Fatalf("RewriteEnv: %v", err)
	}
	if bakPath == "" {
		t.Fatal("expected backup path when overwriting existing .env")
	}
	bakData, err := os.ReadFile(bakPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(bakData) != orig {
		t.Fatalf("backup mismatch: got %q want %q", string(bakData), orig)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(bakPath)
		if err != nil {
			t.Fatalf("stat backup: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 backup perms, got %o", info.Mode().Perm())
		}
		envInfo, err := os.Stat(envPath)
		if err != nil {
			t.Fatalf("stat .env: %v", err)
		}
		if envInfo.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 .env perms, got %o", envInfo.Mode().Perm())
		}
	}

	got, err := os.ReadFile(envPath)
	if err != nil {
		t.Fatalf("read rewritten .env: %v", err)
	}
	for _, want := range []string{"APP_URL=https://wt.site.test", "DB_DATABASE=site_wt", "REDIS_PREFIX=wt_", "KEEP=1"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("rewritten .env missing %q:\n%s", want, string(got))
		}
	}
}
