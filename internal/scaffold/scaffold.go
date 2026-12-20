package scaffold

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	maxEnvBytes         = 2 << 20  // 2 MiB
	maxWPZipBytes       = 64 << 20 // 64 MiB
	maxWPFiles          = 15000
	maxWPFileBytes      = 64 << 20  // 64 MiB
	maxWPTotalBytes     = 512 << 20 // 512 MiB
	maxWPRedirects      = 5
	scaffoldCmdTimeout  = 4 * time.Minute
	scaffoldWaitDelay   = 2 * time.Second
	maxScaffoldOutBytes = 256 << 10 // 256 KiB
)

type cappedOutputBuffer struct {
	mu        sync.Mutex
	head      []byte
	headMax   int
	tail      []byte
	tailMax   int
	truncated bool
}

func newCappedOutputBuffer(totalLimit int) *cappedOutputBuffer {
	headMax := totalLimit / 2
	return &cappedOutputBuffer{headMax: headMax, tailMax: totalLimit - headMax}
}

func (b *cappedOutputBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	origLen := len(p)
	if len(b.head) < b.headMax {
		take := b.headMax - len(b.head)
		if take > len(p) {
			take = len(p)
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 || b.tailMax <= 0 {
		return origLen, nil
	}
	if len(b.tail)+len(p) <= b.tailMax {
		b.tail = append(b.tail, p...)
	} else {
		b.truncated = true
		if len(p) >= b.tailMax {
			b.tail = append(b.tail[:0], p[len(p)-b.tailMax:]...)
		} else {
			drop := len(b.tail) + len(p) - b.tailMax
			copy(b.tail, b.tail[drop:])
			b.tail = append(b.tail[:len(b.tail)-drop], p...)
		}
	}
	return origLen, nil
}

func (b *cappedOutputBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.truncated {
		return string(b.head) + string(b.tail)
	}
	return string(b.head) + "\n... [output truncated] ...\n" + string(b.tail)
}

func runScaffoldCmd(dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), scaffoldCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = scaffoldWaitDelay
	out := newCappedOutputBuffer(maxScaffoldOutBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.String(), err
}

func cleanDirContents(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

// Request configures a Quick App scaffold operation.
type Request struct {
	Name       string `json:"name"`
	Template   string `json:"template"` // php | laravel | wordpress | vite | go | static | react | vue | svelte | nextjs | symfony | express | django
	WWWRoot    string `json:"wwwRoot"`
	TLD        string `json:"tld"`
	PHPVersion string `json:"phpVersion,omitempty"`
	Editor     string `json:"editor,omitempty"`
	CreateDB   bool   `json:"createDb,omitempty"`
	DBName     string `json:"dbName,omitempty"`
	EnableTLS  bool   `json:"enableTls,omitempty"`
	DBEngine   string `json:"dbEngine,omitempty"` // sqlite | mysql | postgres
}

// Result reports what Quick App created.
type Result struct {
	Name   string `json:"name"`
	Dir    string `json:"dir"`
	Domain string `json:"domain"`
	DBName string `json:"dbName,omitempty"`
	Notes  string `json:"notes,omitempty"`
}

var (
	validNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
	validTLDRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

func validateTLD(raw string) (string, error) {
	tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), ".")
	if tld == "" {
		return "test", nil
	}
	if !validTLDRe.MatchString(tld) {
		return "", fmt.Errorf("invalid TLD %q", raw)
	}
	return tld, nil
}

func isContainedDir(root, dir string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absDir)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// SupportedTemplates returns all scaffold template identifiers in display order.
func SupportedTemplates() []string {
	return []string{
		"php", "laravel", "wordpress", "vite", "go", "static",
		"react", "vue", "svelte", "nextjs", "symfony", "express", "django",
	}
}

// ValidateName ensures folder names stay safe and single-segment inside wwwRoot.
func ValidateName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if !validNameRe.MatchString(clean) {
		return "", fmt.Errorf("invalid project name %q (use letters, numbers, hyphens, underscores)", name)
	}
	return clean, nil
}

// Create scaffolds a local project directory, writes .dev0.json, and optionally patches .env.
func Create(req Request, phpExe string) (Result, error) {
	name, err := ValidateName(req.Name)
	if err != nil {
		return Result{}, err
	}
	tld, err := validateTLD(req.TLD)
	if err != nil {
		return Result{}, err
	}
	rootRaw := strings.TrimSpace(req.WWWRoot)
	if rootRaw == "" {
		return Result{}, fmt.Errorf("project root folder is required")
	}
	root := filepath.Clean(rootRaw)
	if root == "" || root == "." {
		return Result{}, fmt.Errorf("project root folder is required")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Result{}, fmt.Errorf("ensure root dir: %w", err)
	}
	dir := filepath.Join(root, name)
	if !isContainedDir(root, dir) {
		return Result{}, fmt.Errorf("refusing path outside wwwRoot")
	}
	if _, err := os.Lstat(dir); err == nil {
		return Result{}, fmt.Errorf("folder %s already exists", dir)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, err
	}
	domain := strings.ToLower(name) + "." + tld
	tmpl := strings.ToLower(strings.TrimSpace(req.Template))
	if tmpl == "" {
		tmpl = "php"
	}
	scheme := "http"
	if req.EnableTLS {
		scheme = "https"
	}
	appURL := scheme + "://" + domain

	notes := ""
	manifest := config.ProjectManifest{
		Name:       name,
		Domain:     domain,
		PHPVersion: strings.TrimSpace(req.PHPVersion),
		Editor:     strings.TrimSpace(req.Editor),
	}

	switch tmpl {
	case "laravel":
		manifest.Runtime = "php"
		manifest.DocRoot = "public"
		manifest.Services = []string{"nginx", "php"}
		manifest.Watchers = []config.WatcherSpec{
			{Name: "queue", Command: "php artisan queue:work"},
			{Name: "vite", Command: "npm run dev"},
		}
		if composer, err := exec.LookPath("composer"); err == nil {
			if out, err := runScaffoldCmd(dir, composer, "create-project", "laravel/laravel", ".", "--no-interaction"); err != nil {
				cleanDirContents(dir)
				notes = fmt.Sprintf("composer fallback (created stub): %s", truncate(out, 180))
				writePHPStub(dir, name)
			} else {
				notes = "Created with composer create-project laravel/laravel"
			}
		} else {
			writePHPStub(dir, name)
			notes = "composer not found on PATH; created Laravel-shaped PHP stub (public/index.php)"
		}
	case "wordpress":
		manifest.Runtime = "php"
		manifest.Services = []string{"nginx", "php", "mysql"}
		if err := downloadAndExtractWP(dir); err != nil {
			cleanDirContents(dir)
			writePHPStubRoot(dir, name)
			notes = fmt.Sprintf("WordPress download unavailable (%v); created PHP stub", err)
		} else {
			notes = "Downloaded official WordPress latest.zip"
		}
	case "vite":
		manifest.Runtime = "node"
		manifest.ProxyPort = 5173
		manifest.Watchers = []config.WatcherSpec{{Name: "vite", Command: "npm run dev", AutoStart: true}}
		if npm, err := exec.LookPath("npm"); err == nil {
			if _, err := runScaffoldCmd(dir, npm, "create", "--yes", "vite@latest", ".", "--", "--template", "vanilla"); err != nil {
				cleanDirContents(dir)
				writeStaticStub(dir, name)
				notes = "npm create vite failed; created static stub"
			} else {
				notes = "Created with npm create vite@latest (run npm install)"
			}
		} else {
			writeStaticStub(dir, name)
			notes = "npm not found on PATH; created static stub"
		}
	case "go":
		manifest.Runtime = "go"
		manifest.ProxyPort = 8080
		manifest.Watchers = []config.WatcherSpec{{Name: "api", Command: "go run ."}}
		_ = os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+strings.ToLower(name)+"\n\ngo 1.25\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"net/http\"\n)\n\nfunc main() {\n\thttp.HandleFunc(\"/\", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, \""+name+"\") })\n\t_ = http.ListenAndServe(\"127.0.0.1:8080\", nil)\n}\n"), 0o644)
		notes = "Created Go HTTP starter on 127.0.0.1:8080"
	case "static":
		manifest.Runtime = "static"
		manifest.Services = []string{"nginx"}
		writeStaticStub(dir, name)
		notes = "Created static HTML starter"
	case "react":
		manifest.Runtime = "node"
		manifest.ProxyPort = 5173
		manifest.Watchers = []config.WatcherSpec{{Name: "dev", Command: "npm run dev", AutoStart: true}}
		if err := writeReactStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold react: %w", err)
		}
		notes = "Created React + Vite starter (run npm install)"
	case "vue":
		manifest.Runtime = "node"
		manifest.ProxyPort = 5173
		manifest.Watchers = []config.WatcherSpec{{Name: "dev", Command: "npm run dev", AutoStart: true}}
		if err := writeVueStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold vue: %w", err)
		}
		notes = "Created Vue + Vite starter (run npm install)"
	case "svelte":
		manifest.Runtime = "node"
		manifest.ProxyPort = 5173
		manifest.Watchers = []config.WatcherSpec{{Name: "dev", Command: "npm run dev", AutoStart: true}}
		if err := writeSvelteStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold svelte: %w", err)
		}
		notes = "Created Svelte + Vite starter (run npm install)"
	case "nextjs":
		manifest.Runtime = "node"
		manifest.ProxyPort = 3000
		manifest.Watchers = []config.WatcherSpec{{Name: "dev", Command: "npm run dev", AutoStart: true}}
		if err := writeNextJSStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold nextjs: %w", err)
		}
		notes = "Created Next.js App Router starter (run npm install)"
	case "symfony":
		manifest.Runtime = "php"
		manifest.DocRoot = "public"
		manifest.Services = []string{"nginx", "php"}
		manifest.Watchers = []config.WatcherSpec{{Name: "server", Command: "php -S 127.0.0.1:8000 -t public"}}
		if err := writeSymfonyStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold symfony: %w", err)
		}
		notes = "Created Symfony-shaped PHP starter (public/index.php)"
	case "express":
		manifest.Runtime = "node"
		manifest.ProxyPort = 3000
		manifest.Watchers = []config.WatcherSpec{{Name: "dev", Command: "npm run dev", AutoStart: true}}
		if err := writeExpressStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold express: %w", err)
		}
		notes = "Created Express API starter on 127.0.0.1:3000 (run npm install)"
	case "django":
		manifest.Runtime = "python"
		manifest.ProxyPort = 8000
		manifest.Watchers = []config.WatcherSpec{{Name: "runserver", Command: "python manage.py runserver 127.0.0.1:8000", AutoStart: true}}
		if err := writeDjangoStarter(dir, name); err != nil {
			return Result{}, fmt.Errorf("scaffold django: %w", err)
		}
		notes = "Created Django starter on 127.0.0.1:8000 (pip install -r requirements.txt)"
	default:
		manifest.Runtime = "php"
		manifest.DocRoot = "public"
		manifest.Services = []string{"nginx", "php"}
		writePHPStub(dir, name)
		notes = "Created PHP starter (public/index.php)"
	}

	if phpExe != "" && (tmpl == "laravel" || tmpl == "symfony") {
		notes = strings.TrimSpace(notes + " (PHP: " + filepath.Base(filepath.Dir(phpExe)) + ")")
	}

	dbName := ""
	if req.CreateDB {
		dbName = sanitizeDBName(req.DBName, name)
		if err := UpsertEnv(filepath.Join(dir, ".env"), appURL, req.DBEngine, dbName); err != nil {
			notes = strings.TrimSpace(notes + "; .env write failed: " + err.Error())
		}
	} else if tmpl == "laravel" || tmpl == "symfony" || tmpl == "php" {
		if err := UpsertEnv(filepath.Join(dir, ".env"), appURL, "", ""); err != nil {
			notes = strings.TrimSpace(notes + "; .env write failed: " + err.Error())
		}
	}

	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Result{}, fmt.Errorf("marshal .dev0.json: %w", err)
	}
	if err := fsutil.WriteAtomicTemp(dir, ".dev0.json.tmp-*", filepath.Join(dir, ".dev0.json"), data, 0o644); err != nil {
		return Result{}, fmt.Errorf("write .dev0.json: %w", err)
	}

	return Result{Name: name, Dir: dir, Domain: domain, DBName: dbName, Notes: notes}, nil
}

// UpsertEnv updates APP_URL and optional DB_* keys in .env without dropping existing entries.
func UpsertEnv(envPath, appURL, dbEngine, dbName string) error {
	updates := map[string]string{
		"APP_URL": appURL,
	}
	if dbName != "" {
		switch strings.ToLower(dbEngine) {
		case "postgres":
			updates["DB_CONNECTION"] = "pgsql"
			updates["DB_HOST"] = "127.0.0.1"
			updates["DB_PORT"] = "5432"
			updates["DB_DATABASE"] = dbName
		case "mysql":
			updates["DB_CONNECTION"] = "mysql"
			updates["DB_HOST"] = "127.0.0.1"
			updates["DB_PORT"] = "3306"
			updates["DB_DATABASE"] = dbName
		default:
			updates["DB_CONNECTION"] = "sqlite"
			updates["DB_DATABASE"] = dbName + ".sqlite"
		}
	}

	for k, v := range updates {
		if strings.ContainsAny(k, "\r\n=\x00") || strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("invalid control or newline character in .env entry %q", k)
		}
	}

	existing := ""
	raw, err := fsutil.ReadFileCapped(envPath, maxEnvBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		existing = string(raw)
	}
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	seen := make(map[string]bool)
	for i, line := range lines {
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		if val, ok := updates[k]; ok {
			lines[i] = k + "=" + val
			seen[k] = true
		}
	}
	for _, k := range []string{"APP_URL", "DB_CONNECTION", "DB_HOST", "DB_PORT", "DB_DATABASE"} {
		if val, ok := updates[k]; ok && !seen[k] {
			lines = append(lines, k+"="+val)
		}
	}
	content := []byte(strings.Join(lines, "\n") + "\n")
	return fsutil.WriteAtomicTemp(filepath.Dir(envPath), ".env.tmp-*", envPath, content, 0o600)
}

func sanitizeDBName(raw, fallback string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		s = strings.ToLower(fallback)
	}
	s = strings.ReplaceAll(s, "-", "_")
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "app_db"
	}
	return b.String()
}

func writePHPStub(dir, name string) {
	_ = os.MkdirAll(filepath.Join(dir, "public"), 0o755)
	writePHPStubRoot(filepath.Join(dir, "public"), name)
}

func writePHPStubRoot(dir, name string) {
	_ = os.WriteFile(filepath.Join(dir, "index.php"), []byte("<?php\necho '<h1>"+name+"</h1><p>Running on dev0 with PHP '.PHP_VERSION.'</p>';\n"), 0o644)
}

func writeStaticStub(dir, name string) {
	escaped := html.EscapeString(name)
	_ = os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><head><meta charset='utf-8'><title>"+escaped+"</title></head><body><h1>"+escaped+"</h1></body></html>\n"), 0o644)
}

func writeScaffoldFiles(dir string, files map[string]string) error {
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if !isContainedDir(dir, full) {
			return fmt.Errorf("refusing path outside scaffold dir: %s", rel)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func writeJSONString(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b) + "\n"
}

func writeReactStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"dependencies": map[string]string{
			"react":     "^19.0.0",
			"react-dom": "^19.0.0",
		},
		"devDependencies": map[string]string{
			"@vitejs/plugin-react": "^4.3.0",
			"vite":                 "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport react from '@vitejs/plugin-react';\n\nexport default defineConfig({\n  plugins: [react()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"root\"></div><script type=\"module\" src=\"/src/main.jsx\"></script></body>\n</html>\n",
		"src/main.jsx":   "import { StrictMode } from 'react';\nimport { createRoot } from 'react-dom/client';\nimport App from './App.jsx';\n\ncreateRoot(document.getElementById('root')).render(\n  <StrictMode><App /></StrictMode>,\n);\n",
		"src/App.jsx":    "export default function App() {\n  return (\n    <main>\n      <h1>" + escaped + "</h1>\n      <p>React + Vite running on dev0.</p>\n    </main>\n  );\n}\n",
	})
}

func writeVueStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"dependencies": map[string]string{
			"vue": "^3.5.0",
		},
		"devDependencies": map[string]string{
			"@vitejs/plugin-vue": "^5.2.0",
			"vite":               "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport vue from '@vitejs/plugin-vue';\n\nexport default defineConfig({\n  plugins: [vue()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"app\"></div><script type=\"module\" src=\"/src/main.js\"></script></body>\n</html>\n",
		"src/main.js":    "import { createApp } from 'vue';\nimport App from './App.vue';\n\ncreateApp(App).mount('#app');\n",
		"src/App.vue":    "<script setup>\nimport { ref } from 'vue';\nconst count = ref(0);\n</script>\n\n<template>\n  <main>\n    <h1>" + escaped + "</h1>\n    <p>Vue + Vite running on dev0.</p>\n    <button type=\"button\" @click=\"count++\">Count: {{ count }}</button>\n  </main>\n</template>\n",
	})
}

func writeSvelteStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":     "vite --host 127.0.0.1 --port 5173",
			"build":   "vite build",
			"preview": "vite preview --host 127.0.0.1 --port 5173",
		},
		"devDependencies": map[string]string{
			"@sveltejs/vite-plugin-svelte": "^5.0.0",
			"svelte":                       "^5.0.0",
			"vite":                         "^6.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":   writeJSONString(pkg),
		"vite.config.js": "import { defineConfig } from 'vite';\nimport { svelte } from '@sveltejs/vite-plugin-svelte';\n\nexport default defineConfig({\n  plugins: [svelte()],\n  server: { host: '127.0.0.1', port: 5173 },\n});\n",
		"index.html":     "<!doctype html>\n<html lang=\"en\">\n  <head><meta charset=\"UTF-8\" /><meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\" /><title>" + escaped + "</title></head>\n  <body><div id=\"app\"></div><script type=\"module\" src=\"/src/main.js\"></script></body>\n</html>\n",
		"src/main.js":    "import { mount } from 'svelte';\nimport App from './App.svelte';\n\nmount(App, { target: document.getElementById('app') });\n",
		"src/App.svelte": "<script>\n  let count = $state(0);\n</script>\n\n<main>\n  <h1>" + escaped + "</h1>\n  <p>Svelte 5 + Vite running on dev0.</p>\n  <button type=\"button\" onclick={() => count++}>Count: {count}</button>\n</main>\n",
	})
}

func writeNextJSStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"scripts": map[string]string{
			"dev":   "next dev -H 127.0.0.1 -p 3000",
			"build": "next build",
			"start": "next start -H 127.0.0.1 -p 3000",
		},
		"dependencies": map[string]string{
			"next":      "^15.0.0",
			"react":     "^19.0.0",
			"react-dom": "^19.0.0",
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"package.json":    writeJSONString(pkg),
		"next.config.mjs": "/** @type {import('next').NextConfig} */\nconst nextConfig = {};\nexport default nextConfig;\n",
		"app/layout.jsx":  "export const metadata = { title: '" + escaped + "' };\n\nexport default function RootLayout({ children }) {\n  return (\n    <html lang=\"en\">\n      <body>{children}</body>\n    </html>\n  );\n}\n",
		"app/page.jsx":    "export default function HomePage() {\n  return (\n    <main>\n      <h1>" + escaped + "</h1>\n      <p>Next.js running on dev0.</p>\n    </main>\n  );\n}\n",
	})
}

func writeSymfonyStarter(dir, name string) error {
	escaped := html.EscapeString(name)
	composer := map[string]any{
		"name":        "app/" + strings.ToLower(name),
		"type":        "project",
		"description": "Symfony starter scaffolded by dev0",
		"require": map[string]string{
			"php": ">=8.2",
		},
		"autoload": map[string]any{
			"psr-4": map[string]string{
				"App\\": "src/",
			},
		},
	}
	return writeScaffoldFiles(dir, map[string]string{
		"composer.json":                     writeJSONString(composer),
		"public/index.php":                  "<?php\n\ndeclare(strict_types=1);\n\nrequire_once dirname(__DIR__) . '/src/Controller/HomeController.php';\n\n$controller = new App\\Controller\\HomeController();\necho $controller->index();\n",
		"src/Controller/HomeController.php": "<?php\n\ndeclare(strict_types=1);\n\nnamespace App\\Controller;\n\nfinal class HomeController\n{\n    public function index(): string\n    {\n        return '<h1>" + escaped + "</h1><p>Symfony starter running on dev0 with PHP ' . PHP_VERSION . '</p>';\n    }\n}\n",
		"config/routes.yaml":                "home:\n  path: /\n  controller: App\\Controller\\HomeController::index\n",
	})
}

func writeExpressStarter(dir, name string) error {
	safeName, _ := json.Marshal(name)
	pkg := map[string]any{
		"name":    strings.ToLower(name),
		"private": true,
		"version": "0.1.0",
		"type":    "module",
		"scripts": map[string]string{
			"dev":   "node --watch server.js",
			"start": "node server.js",
		},
		"dependencies": map[string]string{
			"express": "^4.21.0",
		},
	}
	serverJS := "import express from 'express';\n\n" +
		"const app = express();\n" +
		"const port = Number(process.env.PORT || 3000);\n\n" +
		"app.use(express.json());\n\n" +
		"app.get('/', (_req, res) => {\n" +
		"  res.json({ name: " + string(safeName) + ", status: 'ok' });\n" +
		"});\n\n" +
		"app.listen(port, '127.0.0.1', () => {\n" +
		"  console.log(`Listening on http://127.0.0.1:${port}`);\n" +
		"});\n"
	return writeScaffoldFiles(dir, map[string]string{
		"package.json": writeJSONString(pkg),
		"server.js":    serverJS,
	})
}

func djangoPackageName(name string) string {
	pkg := sanitizeDBName(name, "app")
	if pkg[0] >= '0' && pkg[0] <= '9' {
		pkg = "app_" + pkg
	}
	return pkg
}

func writeDjangoStarter(dir, name string) error {
	pkg := djangoPackageName(name)
	escaped := html.EscapeString(name)
	managePy := "#!/usr/bin/env python\n" +
		"import os\nimport sys\n\n" +
		"def main():\n" +
		"    os.environ.setdefault('DJANGO_SETTINGS_MODULE', '" + pkg + ".settings')\n" +
		"    from django.core.management import execute_from_command_line\n" +
		"    execute_from_command_line(sys.argv)\n\n" +
		"if __name__ == '__main__':\n" +
		"    main()\n"
	settingsPy := "from pathlib import Path\nimport os\n\n" +
		"BASE_DIR = Path(__file__).resolve().parent.parent\n" +
		"SECRET_KEY = os.environ.get('DJANGO_SECRET_KEY', 'dev0-local-insecure-key-change-in-production')\n" +
		"DEBUG = True\n" +
		"ALLOWED_HOSTS = ['127.0.0.1', 'localhost', '.test']\n\n" +
		"INSTALLED_APPS = [\n" +
		"    'django.contrib.contenttypes',\n" +
		"    'django.contrib.staticfiles',\n" +
		"]\n" +
		"MIDDLEWARE = ['django.middleware.common.CommonMiddleware']\n" +
		"ROOT_URLCONF = '" + pkg + ".urls'\n" +
		"WSGI_APPLICATION = '" + pkg + ".wsgi.application'\n" +
		"DATABASES = {'default': {'ENGINE': 'django.db.backends.sqlite3', 'NAME': BASE_DIR / 'db.sqlite3'}}\n" +
		"STATIC_URL = 'static/'\n"
	urlsPy := "from django.http import HttpResponse\nfrom django.urls import path\n\n" +
		"def home(_request):\n" +
		"    return HttpResponse('<h1>" + escaped + "</h1><p>Django running on dev0.</p>')\n\n" +
		"urlpatterns = [path('', home)]\n"
	wsgiPy := "import os\nfrom django.core.wsgi import get_wsgi_application\n\n" +
		"os.environ.setdefault('DJANGO_SETTINGS_MODULE', '" + pkg + ".settings')\n" +
		"application = get_wsgi_application()\n"
	return writeScaffoldFiles(dir, map[string]string{
		"requirements.txt":   "Django>=5.1,<6.0\n",
		"manage.py":          managePy,
		pkg + "/__init__.py": "",
		pkg + "/settings.py": settingsPy,
		pkg + "/urls.py":     urlsPy,
		pkg + "/wsgi.py":     wsgiPy,
	})
}

func newWPHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = netguard.NewDialContext(15*time.Second, 30*time.Second, false)
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxWPRedirects {
				return fmt.Errorf("stopped after %d redirects", maxWPRedirects)
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing non-HTTPS redirect to %q", req.URL.String())
			}
			if req.URL.User != nil {
				return fmt.Errorf("refusing redirect URL with userinfo")
			}
			return nil
		},
	}
}

func downloadWPArchive(client *http.Client, zipURL, sha1URL string) (string, error) {
	if client == nil {
		client = newWPHTTPClient()
	}
	var expectedSHA1 string
	if sha1URL != "" {
		sResp, err := client.Get(sha1URL)
		if err != nil {
			return "", fmt.Errorf("fetch wordpress sha1: %w", err)
		}
		var raw []byte
		var readErr error
		statusCode := sResp.StatusCode
		func() {
			defer func() { _ = sResp.Body.Close() }()
			if statusCode == http.StatusOK {
				raw, readErr = io.ReadAll(io.LimitReader(sResp.Body, 1024))
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(sResp.Body, 4<<10))
		}()
		if statusCode != http.StatusOK {
			return "", fmt.Errorf("fetch wordpress sha1: HTTP %d", statusCode)
		}
		if readErr != nil {
			return "", fmt.Errorf("read wordpress sha1: %w", readErr)
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 0 || len(fields[0]) != 40 {
			return "", fmt.Errorf("malformed wordpress sha1 checksum")
		}
		cand := strings.ToLower(fields[0])
		if _, derr := hex.DecodeString(cand); derr != nil {
			return "", fmt.Errorf("invalid wordpress sha1 checksum: %w", derr)
		}
		expectedSHA1 = cand
	}

	resp, err := client.Get(zipURL)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp("", "dev0-wp-*.zip")
	if err != nil {
		return "", err
	}
	tmpZip := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpZip)
		}
	}()
	hasher := sha1.New()
	n, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, maxWPZipBytes+1))
	if err != nil {
		_ = f.Close()
		return "", err
	}
	if n > maxWPZipBytes {
		_ = f.Close()
		return "", fmt.Errorf("wordpress archive exceeds %d MiB limit", maxWPZipBytes>>20)
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if expectedSHA1 != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != expectedSHA1 {
			return "", fmt.Errorf("wordpress archive SHA-1 mismatch: expected %s, got %s", expectedSHA1, actual)
		}
	}
	cleanup = false
	return tmpZip, nil
}

func downloadAndExtractWP(destDir string) error {
	tmpZip, err := downloadWPArchive(newWPHTTPClient(), "https://wordpress.org/latest.zip", "https://wordpress.org/latest.zip.sha1")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpZip) }()
	return extractWPZip(tmpZip, destDir)
}

func extractWPZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > maxWPFiles {
		return fmt.Errorf("wordpress archive has too many entries (%d > %d)", len(zr.File), maxWPFiles)
	}

	stagingDir, err := os.MkdirTemp(destDir, ".wp-stage-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	cleanStageRoot := filepath.Clean(stagingDir)
	cleanStagePrefix := cleanStageRoot + string(filepath.Separator)
	fileCount := 0
	var totalBytes int64

	for _, zf := range zr.File {
		if !strings.HasPrefix(zf.Name, "wordpress/") {
			continue
		}
		rel := strings.TrimPrefix(zf.Name, "wordpress/")
		if rel == "" {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" || strings.Contains(rel, ":") || strings.ContainsRune(rel, '\x00') {
			return fmt.Errorf("unsafe zip entry %q", zf.Name)
		}
		normRel := strings.ReplaceAll(rel, `\`, "/")
		for _, seg := range strings.Split(normRel, "/") {
			if seg == ".." {
				return fmt.Errorf("unsafe zip entry %q", zf.Name)
			}
		}
		target := filepath.Join(stagingDir, filepath.FromSlash(normRel))
		cleanTarget := filepath.Clean(target)
		if cleanTarget != cleanStageRoot && !strings.HasPrefix(cleanTarget, cleanStagePrefix) {
			return fmt.Errorf("unsafe zip entry %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
				return err
			}
			continue
		}
		fileCount++
		if fileCount > maxWPFiles {
			return fmt.Errorf("wordpress archive exceeds %d file limit", maxWPFiles)
		}
		if zf.UncompressedSize64 > maxWPFileBytes {
			return fmt.Errorf("zip entry %q exceeds %d MiB limit", zf.Name, maxWPFileBytes>>20)
		}
		if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(cleanTarget)
		if err != nil {
			_ = rc.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, maxWPFileBytes+1))
		closeOutErr := out.Close()
		closeRcErr := rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if written > maxWPFileBytes {
			return fmt.Errorf("zip entry %q exceeds %d MiB limit", zf.Name, maxWPFileBytes>>20)
		}
		totalBytes += written
		if totalBytes > maxWPTotalBytes {
			return fmt.Errorf("extracted wordpress archive exceeds %d MiB limit", maxWPTotalBytes>>20)
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if closeRcErr != nil {
			return closeRcErr
		}
	}

	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return err
	}
	moved := make([]string, 0, len(entries))
	for _, e := range entries {
		dst := filepath.Join(destDir, e.Name())
		if err := os.Rename(filepath.Join(stagingDir, e.Name()), dst); err != nil {
			for _, m := range moved {
				_ = os.RemoveAll(m)
			}
			return err
		}
		moved = append(moved, dst)
	}
	return nil
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
