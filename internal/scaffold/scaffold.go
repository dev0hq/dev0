package scaffold

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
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
	manifest := config.WorkspaceManifestV3{
		SchemaVersion: config.WorkspaceSchemaVersionV3,
		Name:          name,
		Domain:        domain,
		Editor:        strings.TrimSpace(req.Editor),
		Runtimes: config.WorkspaceRuntimesV2{
			PHP: strings.TrimSpace(req.PHPVersion),
		},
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

	if err := manifest.Validate(); err != nil {
		return Result{}, fmt.Errorf("validate .dev0.json: %w", err)
	}
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Result{}, fmt.Errorf("marshal .dev0.json: %w", err)
	}
	data = append(data, '\n')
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
