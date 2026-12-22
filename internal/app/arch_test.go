package app

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const internalImportPrefix = "github.com/dev0hq/dev0/internal/"

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("go.mod not found at %s: %v", root, err)
	}
	return root
}

// TestArchWindowsOtherPairs enforces OS build-tag symmetry so non-Windows builds keep clean stubs.
func TestArchWindowsOtherPairs(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "build", "bindings", "frontend":
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasSuffix(name, "_windows.go"):
			peer := strings.TrimSuffix(path, "_windows.go") + "_other.go"
			if _, statErr := os.Stat(peer); statErr != nil {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s is missing matching _other.go stub (%s)", filepath.ToSlash(rel), filepath.Base(peer))
			}
		case strings.HasSuffix(name, "_other.go"):
			peer := strings.TrimSuffix(path, "_other.go") + "_windows.go"
			if _, statErr := os.Stat(peer); statErr != nil {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s is missing matching _windows.go peer (%s)", filepath.ToSlash(rel), filepath.Base(peer))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}

// TestArchInternalImportBoundaries enforces a clean acyclic DAG under internal/:
// - no package outside internal/app may import internal/app
// - foundation packages (fsutil, registry, winproc) may not import other internal packages
// - no import cycles between internal packages
func TestArchInternalImportBoundaries(t *testing.T) {
	root := repoRoot(t)
	internalDir := filepath.Join(root, "internal")
	fset := token.NewFileSet()

	foundation := map[string]bool{
		"fsutil":   true,
		"registry": true,
		"winproc":  true,
	}
	deps := make(map[string]map[string]bool)

	err := filepath.WalkDir(internalDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(internalDir, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		topPkg := strings.Split(pkg, "/")[0]

		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		if deps[pkg] == nil {
			deps[pkg] = make(map[string]bool)
		}
		for _, imp := range file.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(impPath, internalImportPrefix) {
				continue
			}
			target := strings.TrimPrefix(impPath, internalImportPrefix)
			relFile, _ := filepath.Rel(root, path)

			if topPkg != "app" && (target == "app" || strings.HasPrefix(target, "app/")) {
				t.Errorf("%s imports %s (subsystems must not depend on internal/app)", filepath.ToSlash(relFile), impPath)
			}
			if foundation[topPkg] && !strings.HasPrefix(target, topPkg+"/") && target != topPkg {
				t.Errorf("%s imports %s (foundation package internal/%s must stay dependency-free)", filepath.ToSlash(relFile), impPath, topPkg)
			}
			if target != pkg {
				deps[pkg][target] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}

	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int)
	var stack []string
	var visit func(pkg string)
	visit = func(pkg string) {
		state[pkg] = visiting
		stack = append(stack, pkg)
		targets := make([]string, 0, len(deps[pkg]))
		for dep := range deps[pkg] {
			targets = append(targets, dep)
		}
		sort.Strings(targets)
		for _, dep := range targets {
			switch state[dep] {
			case visiting:
				t.Errorf("import cycle detected under internal/: %s -> %s", strings.Join(stack, " -> "), dep)
			case unvisited:
				visit(dep)
			}
		}
		stack = stack[:len(stack)-1]
		state[pkg] = visited
	}

	pkgs := make([]string, 0, len(deps))
	for pkg := range deps {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		if state[pkg] == unvisited {
			visit(pkg)
		}
	}
}

// TestArchModuleIDsMatchFrontend ensures builtinModules() IDs stay 1:1 with frontend/src/modules/<id>/.
func TestArchModuleIDsMatchFrontend(t *testing.T) {
	root := repoRoot(t)
	feModulesDir := filepath.Join(root, "frontend", "src", "modules")

	entries, err := os.ReadDir(feModulesDir)
	if err != nil {
		t.Fatalf("read frontend/src/modules: %v", err)
	}
	feIDs := make(map[string]bool)
	for _, entry := range entries {
		if entry.IsDir() {
			feIDs[entry.Name()] = true
		}
	}

	beIDs := make(map[string]bool)
	for _, mod := range builtinModules(nil) {
		id := mod.Manifest().ID
		if id == "" {
			t.Errorf("backend module %T returned empty ID", mod)
			continue
		}
		if beIDs[id] {
			t.Errorf("duplicate backend module ID %q", id)
		}
		beIDs[id] = true
		if !feIDs[id] {
			t.Errorf("backend module %q has no matching directory frontend/src/modules/%s", id, id)
		}
	}

	for id := range feIDs {
		if !beIDs[id] {
			t.Errorf("frontend module directory frontend/src/modules/%s has no matching entry in builtinModules()", id)
		}
	}
}

// TestArchNoRawWriteFileOutsideScaffolding ensures config/state writes use fsutil.WriteAtomicTemp.
func TestArchNoRawWriteFileOutsideScaffolding(t *testing.T) {
	root := repoRoot(t)
	internalDir := filepath.Join(root, "internal")
	fset := token.NewFileSet()

	allowlisted := map[string]string{
		"internal/app/mod_sites.go":     "creates brand-new user project files during site scaffolding",
		"internal/scaffold/scaffold.go": "creates brand-new user project files during app scaffolding",
	}

	err := filepath.WalkDir(internalDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if _, ok := allowlisted[relSlash]; ok {
			return nil
		}

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if ok && ident.Name == "os" && sel.Sel.Name == "WriteFile" {
				pos := fset.Position(call.Pos())
				t.Errorf("%s:%d uses os.WriteFile; use fsutil.WriteAtomicTemp for config/state writes", relSlash, pos.Line)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}
}

// TestArchFileNaming enforces Go, Svelte, TS, CSS, and module-folder naming conventions.
func TestArchFileNaming(t *testing.T) {
	root := repoRoot(t)
	reGoDir := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	reGoFile := regexp.MustCompile(`^[a-z0-9_]+\.go$`)
	reSvelteFile := regexp.MustCompile(`^[A-Z][A-Za-z0-9]*\.svelte$`)
	reLibTSFile := regexp.MustCompile(`^[a-z][a-zA-Z0-9]*(\.(test|svelte))?\.ts$`)
	reCSSFile := regexp.MustCompile(`^[a-z][a-z0-9-]*\.css$`)
	reModuleDir := regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

	internalDir := filepath.Join(root, "internal")
	if err := filepath.WalkDir(internalDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == internalDir {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if !reGoDir.MatchString(d.Name()) {
				t.Errorf("%s: Go package directory must be lowercase snake_case", filepath.ToSlash(rel))
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".go") && !reGoFile.MatchString(d.Name()) {
			t.Errorf("%s: Go file must be snake_case", filepath.ToSlash(rel))
		}
		return nil
	}); err != nil {
		t.Fatalf("walk internal/: %v", err)
	}

	feSrcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(feSrcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if strings.HasSuffix(d.Name(), ".svelte") && !reSvelteFile.MatchString(d.Name()) {
			t.Errorf("%s: Svelte component file must be PascalCase", filepath.ToSlash(rel))
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}

	libDir := filepath.Join(feSrcDir, "lib")
	libEntries, err := os.ReadDir(libDir)
	if err != nil {
		t.Fatalf("read frontend/src/lib: %v", err)
	}
	for _, entry := range libEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".ts") {
			continue
		}
		if !reLibTSFile.MatchString(entry.Name()) {
			t.Errorf("frontend/src/lib/%s: lib TypeScript file must be camelCase", entry.Name())
		}
	}

	stylesDir := filepath.Join(feSrcDir, "styles")
	if styleEntries, err := os.ReadDir(stylesDir); err == nil {
		for _, entry := range styleEntries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".css") && !reCSSFile.MatchString(entry.Name()) {
				t.Errorf("frontend/src/styles/%s: stylesheet file must be kebab-case", entry.Name())
			}
		}
	}

	modulesDir := filepath.Join(feSrcDir, "modules")
	modEntries, err := os.ReadDir(modulesDir)
	if err != nil {
		t.Fatalf("read frontend/src/modules: %v", err)
	}
	requiredModuleFiles := []string{"index.ts", "api.ts", "View.svelte"}
	for _, entry := range modEntries {
		if !entry.IsDir() {
			continue
		}
		if !reModuleDir.MatchString(entry.Name()) {
			t.Errorf("frontend/src/modules/%s: module directory must be lowercase kebab-case", entry.Name())
		}
		for _, req := range requiredModuleFiles {
			if _, statErr := os.Stat(filepath.Join(modulesDir, entry.Name(), req)); statErr != nil {
				t.Errorf("frontend/src/modules/%s is missing required file %s", entry.Name(), req)
			}
		}
	}
}

// TestArchMaxGoFileLOC prevents new > 800 LOC non-test Go source files outside
// an explicit grandfathered list of legacy files so future modules stay cohesive.
func TestArchMaxGoFileLOC(t *testing.T) {
	const maxGoFileLOC = 800
	root := repoRoot(t)

	// Explicit legacy allowlist. Keep empty once monoliths are split; remove entries as files shrink.
	grandfathered := map[string]string{}

	countLines := func(data []byte) int {
		if len(data) == 0 {
			return 0
		}
		n := bytes.Count(data, []byte("\n"))
		if data[len(data)-1] != '\n' {
			n++
		}
		return n
	}

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "build", "bindings", "frontend":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if _, allowed := grandfathered[relSlash]; allowed {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if lines := countLines(data); lines > maxGoFileLOC {
			t.Errorf("%s has %d LOC (limit %d); split into smaller cohesive files", relSlash, lines, maxGoFileLOC)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}

// TestArchMaxSvelteFileLOC enforces a <= 450 LOC ceiling across every frontend/src/**/*.svelte
// component so views stay decomposed and reviewable.
func TestArchMaxSvelteFileLOC(t *testing.T) {
	const maxSvelteFileLOC = 450
	root := repoRoot(t)
	feSrcDir := filepath.Join(root, "frontend", "src")

	// Temporary Wave 4 peer-owned files (refactored in parallel branches; clear to empty on integration).
	grandfathered := map[string]string{
		"frontend/src/modules/workspaces/View.svelte":           "owned by v40-daemon-schema",
		"frontend/src/views/SshView.svelte":                     "owned by v40-remote-plugins-mcp",
		"frontend/src/views/database/DbConnectionsPanel.svelte": "owned by v40-data-http-reviews",
		"frontend/src/views/redis/RedisStreamsPanel.svelte":     "owned by v40-data-http-reviews",
		"frontend/src/views/settings/SettingsAiMcpTab.svelte":   "owned by v40-remote-plugins-mcp",
		"frontend/src/views/ssh/SshTunnelsTab.svelte":           "owned by v40-remote-plugins-mcp",
		"frontend/src/views/ssh/SshWorkspacePane.svelte":        "owned by v40-remote-plugins-mcp",
	}

	countLines := func(data []byte) int {
		if len(data) == 0 {
			return 0
		}
		n := bytes.Count(data, []byte("\n"))
		if data[len(data)-1] != '\n' {
			n++
		}
		return n
	}

	err := filepath.WalkDir(feSrcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".svelte") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := countLines(data)
		if _, allowed := grandfathered[relSlash]; allowed {
			if lines <= maxSvelteFileLOC {
				t.Errorf("%s is now %d LOC (<= %d); remove stale entry from TestArchMaxSvelteFileLOC allowlist", relSlash, lines, maxSvelteFileLOC)
			}
			return nil
		}
		if lines > maxSvelteFileLOC {
			t.Errorf("%s has %d LOC (limit %d); split into smaller cohesive components or helpers", relSlash, lines, maxSvelteFileLOC)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}
