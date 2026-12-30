package app

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/plugins"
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

// TestArchNoRawWriteFileOutsideScaffolding ensures config/state writes use fsutil.WriteAtomicTemp
// across internal/, cmd/, and main.go, and fails if an allowlisted entry becomes stale.
func TestArchNoRawWriteFileOutsideScaffolding(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()

	allowlisted := map[string]string{
		"internal/scaffold/scaffold.go": "creates brand-new user project files during app scaffolding",
	}
	seenAllowlisted := make(map[string]bool, len(allowlisted))

	checkFile := func(path string) error {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		_, isAllowed := allowlisted[relSlash]

		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		foundRaw := false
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
				foundRaw = true
				if !isAllowed {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d uses os.WriteFile; use fsutil.WriteAtomicTemp for config/state writes", relSlash, pos.Line)
				}
			}
			return true
		})
		if isAllowed && foundRaw {
			seenAllowlisted[relSlash] = true
		}
		return nil
	}

	for _, dir := range []string{"internal", "cmd"} {
		targetDir := filepath.Join(root, dir)
		err := filepath.WalkDir(targetDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			return checkFile(path)
		})
		if err != nil {
			t.Fatalf("walk %s/: %v", dir, err)
		}
	}
	if err := checkFile(filepath.Join(root, "main.go")); err != nil {
		t.Fatalf("check main.go: %v", err)
	}
	for rel := range allowlisted {
		if !seenAllowlisted[rel] {
			t.Errorf("stale allowlist entry %q in TestArchNoRawWriteFileOutsideScaffolding (no raw os.WriteFile found); remove it", rel)
		}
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
// Files >= 90% of the limit (720 LOC) emit a soft warning via t.Logf.
func TestArchMaxGoFileLOC(t *testing.T) {
	const (
		maxGoFileLOC  = 800
		softGoFileLOC = 720 // 90% warning threshold
	)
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
		lines := countLines(data)
		if lines > maxGoFileLOC {
			t.Errorf("%s has %d LOC (limit %d); split into smaller cohesive files", relSlash, lines, maxGoFileLOC)
		} else if lines >= softGoFileLOC {
			t.Logf("WARN: %s has %d LOC (>= 90%% soft threshold %d / hard limit %d)", relSlash, lines, softGoFileLOC, maxGoFileLOC)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
}

// TestArchMaxSvelteFileLOC enforces a <= 450 LOC ceiling across every frontend/src/**/*.svelte
// component so views stay decomposed and reviewable.
// Components >= 90% of the limit (405 LOC) emit a soft warning via t.Logf.
func TestArchMaxSvelteFileLOC(t *testing.T) {
	const (
		maxSvelteFileLOC  = 450
		softSvelteFileLOC = 405 // 90% warning threshold
	)
	root := repoRoot(t)
	feSrcDir := filepath.Join(root, "frontend", "src")

	// Every frontend/src/**/*.svelte component must stay <= 450 LOC (zero exceptions).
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
		} else if lines >= softSvelteFileLOC {
			t.Logf("WARN: %s has %d LOC (>= 90%% soft threshold %d / hard limit %d)", relSlash, lines, softSvelteFileLOC, maxSvelteFileLOC)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}

// TestArchFuzzTargetsRegistered ensures every Go fuzz target is registered in
// .github/workflows/fuzz.yml and every workflow entry resolves to a real target.
func TestArchFuzzTargetsRegistered(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	goTargets := make(map[string]bool)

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
		if !strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return parseErr
		}
		relDir, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil {
			return relErr
		}
		pkg := "./" + filepath.ToSlash(relDir)
		if relDir == "." {
			pkg = "."
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Fuzz") {
				continue
			}
			if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 {
				continue
			}
			star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			sel, ok := star.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "F" {
				continue
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != "testing" {
				continue
			}
			goTargets[pkg+":"+fn.Name.Name] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk Go fuzz targets: %v", err)
	}

	fuzzYMLPath := filepath.Join(root, ".github", "workflows", "fuzz.yml")
	fuzzData, err := os.ReadFile(fuzzYMLPath)
	if err != nil {
		t.Fatalf("read fuzz.yml: %v", err)
	}
	reEntry := regexp.MustCompile(`"(\./[^"]*:Fuzz[A-Za-z0-9_]+)"`)
	matches := reEntry.FindAllStringSubmatch(string(fuzzData), -1)
	if len(matches) == 0 {
		t.Fatalf("no fuzz targets found in .github/workflows/fuzz.yml")
	}

	ymlTargets := make(map[string]bool, len(matches))
	for _, m := range matches {
		entry := m[1]
		if ymlTargets[entry] {
			t.Errorf("duplicate fuzz target %q in .github/workflows/fuzz.yml", entry)
		}
		ymlTargets[entry] = true
		if !goTargets[entry] {
			t.Errorf("fuzz target %q listed in .github/workflows/fuzz.yml does not exist in Go tests", entry)
		}
	}

	for entry := range goTargets {
		if !ymlTargets[entry] {
			t.Errorf("Go fuzz target %q is not registered in .github/workflows/fuzz.yml", entry)
		}
	}
}

// TestArchFrontendTestsListed ensures every frontend/src/**/*.test.ts file is
// executed by frontend/package.json's "test" script (and vice versa).
func TestArchFrontendTestsListed(t *testing.T) {
	root := repoRoot(t)
	feDir := filepath.Join(root, "frontend")
	feSrcDir := filepath.Join(feDir, "src")

	diskTests := make(map[string]bool)
	err := filepath.WalkDir(feSrcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".test.ts") {
			return nil
		}
		rel, relErr := filepath.Rel(feDir, path)
		if relErr != nil {
			return relErr
		}
		diskTests[filepath.ToSlash(rel)] = true
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}

	pkgData, err := os.ReadFile(filepath.Join(feDir, "package.json"))
	if err != nil {
		t.Fatalf("read frontend/package.json: %v", err)
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(pkgData, &pkg); err != nil {
		t.Fatalf("parse frontend/package.json: %v", err)
	}
	testScript := pkg.Scripts["test"]
	if testScript == "" {
		t.Fatalf("frontend/package.json is missing scripts.test")
	}

	reTestFile := regexp.MustCompile(`src/[^\s'"]+\.test\.ts`)
	listed := reTestFile.FindAllString(testScript, -1)
	if len(listed) == 0 {
		t.Fatalf("no *.test.ts files found in frontend/package.json scripts.test")
	}

	scriptTests := make(map[string]bool, len(listed))
	for _, f := range listed {
		norm := filepath.ToSlash(f)
		if scriptTests[norm] {
			t.Errorf("duplicate frontend test %q in frontend/package.json scripts.test", norm)
		}
		scriptTests[norm] = true
		if !diskTests[norm] {
			t.Errorf("frontend test %q in frontend/package.json scripts.test does not exist on disk", norm)
		}
	}

	for f := range diskTests {
		if !scriptTests[f] {
			t.Errorf("frontend test %q is not listed in frontend/package.json scripts.test", f)
		}
	}
}

// TestArchVersionParity ensures AppVersion stays synchronized across frontend
// fallback metadata, NSIS installer defaults, Windows info.json, and manifest.
func TestArchVersionParity(t *testing.T) {
	root := repoRoot(t)
	appVer := AppVersion
	baseVer := strings.SplitN(appVer, "-", 2)[0]
	fileVer := baseVer + ".0"

	checkMatch := func(relPath string, pattern string, want string, label string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relPath)))
		if err != nil {
			t.Fatalf("read %s: %v", relPath, err)
		}
		re := regexp.MustCompile(pattern)
		m := re.FindStringSubmatch(string(data))
		if len(m) < 2 {
			t.Fatalf("%s: could not find %s matching %s", relPath, label, pattern)
		}
		if m[1] != want {
			t.Errorf("%s %s = %q, want %q (AppVersion=%q)", relPath, label, m[1], want, appVer)
		}
	}

	checkMatch(
		"frontend/src/lib/version.ts",
		`export\s+const\s+FALLBACK_APP_VERSION\s*=\s*['"]([^'"]+)['"]`,
		appVer,
		"FALLBACK_APP_VERSION",
	)
	fePkgData, err := os.ReadFile(filepath.Join(root, "frontend", "package.json"))
	if err != nil {
		t.Fatalf("read frontend/package.json: %v", err)
	}
	var fePkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(fePkgData, &fePkg); err != nil {
		t.Fatalf("parse frontend/package.json: %v", err)
	}
	if fePkg.Version != appVer {
		t.Errorf("frontend/package.json version = %q, want %q (AppVersion=%q)", fePkg.Version, appVer, appVer)
	}
	checkMatch(
		"build/windows/installer/dev0.nsi",
		`!define\s+APP_VERSION\s+"([^"]+)"`,
		appVer,
		"APP_VERSION",
	)
	checkMatch(
		"build/windows/installer/dev0.nsi",
		`!define\s+APP_FILE_VERSION\s+"([^"]+)"`,
		fileVer,
		"APP_FILE_VERSION",
	)

	infoData, err := os.ReadFile(filepath.Join(root, "build", "windows", "info.json"))
	if err != nil {
		t.Fatalf("read build/windows/info.json: %v", err)
	}
	var info struct {
		Fixed struct {
			FileVersion string `json:"file_version"`
		} `json:"fixed"`
		Info map[string]struct {
			ProductVersion string `json:"ProductVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(infoData, &info); err != nil {
		t.Fatalf("parse build/windows/info.json: %v", err)
	}
	if info.Fixed.FileVersion != baseVer {
		t.Errorf("build/windows/info.json fixed.file_version = %q, want %q", info.Fixed.FileVersion, baseVer)
	}
	if info.Info["0000"].ProductVersion != appVer {
		t.Errorf("build/windows/info.json info.0000.ProductVersion = %q, want %q", info.Info["0000"].ProductVersion, appVer)
	}

	checkMatch(
		"build/windows/wails.exe.manifest",
		`<assemblyIdentity[^>]*\bname="com\.dev0hq\.dev0"[^>]*\bversion="([^"]+)"`,
		fileVer,
		"assemblyIdentity version",
	)
	checkMatch(
		"cmd/dev0d/main.go",
		`var\s+version\s*=\s*"([^"]+)"`,
		appVer+"-dev",
		"dev0d version",
	)
	checkMatch(
		"internal/daemon/server.go",
		`cfg\.Version\s*=\s*"([^"]+)"`,
		appVer+"-dev",
		"daemon ServerConfig default version",
	)
}

func extractStructJSONTags(t *testing.T, path string, structName string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	tags := make(map[string]bool)
	found := false
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != structName {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				t.Fatalf("%s: %s is not a struct", path, structName)
			}
			found = true
			for _, field := range st.Fields.List {
				if field.Tag == nil {
					continue
				}
				raw, unqErr := strconv.Unquote(field.Tag.Value)
				if unqErr != nil {
					continue
				}
				reTag := regexp.MustCompile(`json:"([^"]+)"`)
				m := reTag.FindStringSubmatch(raw)
				if len(m) < 2 {
					continue
				}
				name := strings.Split(m[1], ",")[0]
				if name == "" || name == "-" {
					continue
				}
				tags[name] = true
			}
		}
	}
	if !found {
		t.Fatalf("struct %s not found in %s", structName, path)
	}
	return tags
}

// TestArchJSONSchemaParity ensures published JSON schemas exist, parse as valid JSON Schema,
// and recursively match the Go struct json tags for config v10, workspace v10, service v2/v3, and plugin v9.
func TestArchJSONSchemaParity(t *testing.T) {
	root := repoRoot(t)

	type schemaNode struct {
		goFile   string
		goStruct string
		nested   map[string]schemaNode
	}

	type schemaSpec struct {
		relPath   string
		root      schemaNode
		schemaVer int
	}

	specs := []schemaSpec{
		{
			relPath:   "docs/public/schemas/config.v11.schema.json",
			schemaVer: 11,
			root: schemaNode{
				goFile:   "internal/config/schema_v11.go",
				goStruct: "configFileV11",
				nested: map[string]schemaNode{
					"ui":      {goFile: "internal/config/schema_v8.go", goStruct: "configUISection"},
					"network": {goFile: "internal/config/schema_v8.go", goStruct: "configNetworkSection"},
					"runtimes": {goFile: "internal/config/schema_v8.go", goStruct: "configRuntimesSection", nested: map[string]schemaNode{
						"customEditors": {goFile: "internal/config/config.go", goStruct: "EditorConfig"},
						"profiles":      {goFile: "internal/config/config.go", goStruct: "StackProfile"},
					}},
					"backupsAndLogs": {goFile: "internal/config/schema_v8.go", goStruct: "configBackupsLogsSection"},
					"desktop":        {goFile: "internal/config/schema_v8.go", goStruct: "configDesktopSection"},
					"safety":         {goFile: "internal/config/schema_v8.go", goStruct: "configSafetySection"},
					"mcp": {goFile: "internal/config/config.go", goStruct: "MCPConfig", nested: map[string]schemaNode{
						"policy": {goFile: "internal/config/schema_v6.go", goStruct: "MCPPolicyConfig"},
					}},
					"modules":    {goFile: "internal/config/schema_v8.go", goStruct: "configModulesSection"},
					"overrides":  {goFile: "internal/config/schema_v8.go", goStruct: "configOverridesSection"},
					"daemon":     {goFile: "internal/config/config.go", goStruct: "DaemonConfig"},
					"remotes":    {goFile: "internal/config/config.go", goStruct: "RemotesConfig"},
					"proxy":      {goFile: "internal/config/config.go", goStruct: "ProxyConfig"},
					"windowSync": {goFile: "internal/config/schema_v5.go", goStruct: "WindowSyncConfig"},
					"worktrees":  {goFile: "internal/config/schema_v6.go", goStruct: "WorktreesConfig"},
				},
			},
		},
		{
			relPath:   "docs/public/schemas/dev0.v11.schema.json",
			schemaVer: 11,
			root: schemaNode{
				goFile:   "internal/config/workspace_v11.go",
				goStruct: "WorkspaceManifestV11",
				nested: map[string]schemaNode{
					"runtimes": {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceRuntimes"},
					"watchers": {goFile: "internal/config/config_clone.go", goStruct: "WatcherSpec"},
					"tasks":    {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceTask"},
					"database": {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceDatabase"},
					"routes":   {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceRoute"},
					"remote":   {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceRemote"},
					"proxy":    {goFile: "internal/config/workspace_base.go", goStruct: "WorkspaceProxy"},
					"overlays": {goFile: "internal/config/workspace_v5.go", goStruct: "WorkspaceOverlay"},
					"worktree": {goFile: "internal/config/workspace_v7.go", goStruct: "WorkspaceWorktreeTemplateV7"},
				},
			},
		},
		{
			relPath: "docs/public/schemas/service.v2.schema.json",
			root: schemaNode{
				goFile:   "internal/config/services.go",
				goStruct: "ServiceManifest",
				nested: map[string]schemaNode{
					"readiness": {goFile: "internal/config/services.go", goStruct: "ServiceReadiness"},
				},
			},
		},
		{
			relPath: "docs/public/schemas/service.v3.schema.json",
			root: schemaNode{
				goFile:   "internal/config/services.go",
				goStruct: "ServiceManifest",
				nested: map[string]schemaNode{
					"readiness": {goFile: "internal/config/services.go", goStruct: "ServiceReadiness"},
				},
			},
		},
		{
			relPath: "docs/public/schemas/plugin.v10.schema.json",
			root: schemaNode{
				goFile:   "internal/plugins/manifest.go",
				goStruct: "PluginManifest",
			},
		},
	}

	compareKeys := func(label string, schemaProps map[string]json.RawMessage, goTags map[string]bool) {
		for k := range goTags {
			if _, ok := schemaProps[k]; !ok {
				t.Errorf("%s: Go json tag %q is missing from JSON schema properties", label, k)
			}
		}
		for k := range schemaProps {
			if !goTags[k] {
				t.Errorf("%s: JSON schema property %q does not exist in Go struct json tags", label, k)
			}
		}
	}

	extractChildProps := func(raw json.RawMessage) (map[string]json.RawMessage, error) {
		var sub struct {
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
			Items      struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"items"`
			AdditionalProperties json.RawMessage `json:"additionalProperties"`
		}
		if err := json.Unmarshal(raw, &sub); err != nil {
			return nil, err
		}
		if len(sub.Properties) > 0 {
			return sub.Properties, nil
		}
		if sub.Type == "array" && len(sub.Items.Properties) > 0 {
			return sub.Items.Properties, nil
		}
		if len(sub.AdditionalProperties) > 0 {
			var ap struct {
				Properties map[string]json.RawMessage `json:"properties"`
			}
			if json.Unmarshal(sub.AdditionalProperties, &ap) == nil && len(ap.Properties) > 0 {
				return ap.Properties, nil
			}
		}
		return sub.Properties, nil
	}

	var checkNode func(label string, props map[string]json.RawMessage, node schemaNode)
	checkNode = func(label string, props map[string]json.RawMessage, node schemaNode) {
		goTags := extractStructJSONTags(t, filepath.Join(root, filepath.FromSlash(node.goFile)), node.goStruct)
		compareKeys(label, props, goTags)

		propNames := make([]string, 0, len(node.nested))
		for prop := range node.nested {
			propNames = append(propNames, prop)
		}
		sort.Strings(propNames)
		for _, prop := range propNames {
			child := node.nested[prop]
			rawProp, ok := props[prop]
			if !ok {
				t.Errorf("%s missing nested property %q", label, prop)
				continue
			}
			subProps, err := extractChildProps(rawProp)
			if err != nil {
				t.Errorf("%s.%s decode error: %v", label, prop, err)
				continue
			}
			checkNode(label+"."+prop, subProps, child)
		}
	}

	for _, spec := range specs {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(spec.relPath)))
		if err != nil {
			t.Fatalf("read %s: %v", spec.relPath, err)
		}
		var doc struct {
			Schema     string                     `json:"$schema"`
			ID         string                     `json:"$id"`
			Type       string                     `json:"type"`
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatalf("parse %s: %v", spec.relPath, err)
		}
		if doc.Schema == "" || doc.ID == "" || doc.Type != "object" || len(doc.Properties) == 0 {
			t.Fatalf("%s is missing required JSON Schema fields ($schema, $id, type=object, properties)", spec.relPath)
		}
		if spec.schemaVer > 0 {
			var sv struct {
				Const int `json:"const"`
			}
			rawSV, ok := doc.Properties["schemaVersion"]
			if !ok {
				t.Fatalf("%s is missing properties.schemaVersion", spec.relPath)
			}
			if err := json.Unmarshal(rawSV, &sv); err != nil || sv.Const != spec.schemaVer {
				t.Errorf("%s properties.schemaVersion.const = %d, want %d", spec.relPath, sv.Const, spec.schemaVer)
			}
		}

		checkNode(spec.relPath, doc.Properties, spec.root)

		if spec.relPath == "docs/public/schemas/plugin.v10.schema.json" {
			var caps struct {
				Items struct {
					Enum []string `json:"enum"`
				} `json:"items"`
			}
			if err := json.Unmarshal(doc.Properties["capabilities"], &caps); err != nil {
				t.Fatalf("parse plugin.v10.schema.json capabilities: %v", err)
			}
			want := plugins.AllowedCapabilities()
			got := append([]string(nil), caps.Items.Enum...)
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("plugin.v10.schema.json capabilities enum = %v, want %v", got, want)
			}

			var proto struct {
				Enum []int `json:"enum"`
			}
			rawProto, ok := doc.Properties["protocolVersion"]
			if !ok {
				t.Fatalf("plugin.v10.schema.json is missing properties.protocolVersion")
			}
			if err := json.Unmarshal(rawProto, &proto); err != nil {
				t.Fatalf("parse plugin.v10.schema.json protocolVersion: %v", err)
			}
			wantProto := []int{plugins.ProtocolVersionV8, plugins.ProtocolVersionV9, plugins.ProtocolVersionV10}
			if len(proto.Enum) != len(wantProto) {
				t.Errorf("plugin.v10.schema.json protocolVersion.enum = %v, want %v", proto.Enum, wantProto)
			} else {
				for i := range wantProto {
					if proto.Enum[i] != wantProto[i] {
						t.Errorf("plugin.v10.schema.json protocolVersion.enum = %v, want %v", proto.Enum, wantProto)
						break
					}
				}
				if proto.Enum[0] != plugins.MinPluginProtocolVersion {
					t.Errorf("plugin.v10.schema.json protocolVersion.enum[0] = %d, want MinPluginProtocolVersion=%d", proto.Enum[0], plugins.MinPluginProtocolVersion)
				}
			}
		}

		if spec.relPath == "docs/public/schemas/config.v11.schema.json" {
			var daemonSec struct {
				Properties map[string]struct {
					Default *bool `json:"default"`
				} `json:"properties"`
			}
			rawDaemon, ok := doc.Properties["daemon"]
			if !ok {
				t.Fatalf("config.v11.schema.json is missing properties.daemon")
			}
			if err := json.Unmarshal(rawDaemon, &daemonSec); err != nil {
				t.Fatalf("parse config.v11.schema.json daemon: %v", err)
			}
			defs := config.Defaults(config.Paths{})
			wantDefaults := map[string]bool{
				"ownMCP":       defs.Daemon.OwnMCP,
				"ownDataPlane": defs.Daemon.OwnDataPlane,
			}
			for key, want := range wantDefaults {
				prop, exists := daemonSec.Properties[key]
				if !exists {
					t.Errorf("config.v11.schema.json daemon.properties.%s missing", key)
					continue
				}
				if prop.Default == nil || *prop.Default != want {
					t.Errorf("config.v11.schema.json daemon.properties.%s.default = %v, want %v", key, prop.Default, want)
				}
			}
		}
	}
}

// TestArchNoRawWailsCallByName ensures frontend/src uses generated Wails v3 bindings instead of raw Call.ByName.
func TestArchNoRawWailsCallByName(t *testing.T) {
	root := repoRoot(t)
	feSrcDir := filepath.Join(root, "frontend", "src")
	err := filepath.WalkDir(feSrcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(d.Name(), ".ts") && !strings.HasSuffix(d.Name(), ".svelte") && !strings.HasSuffix(d.Name(), ".js") {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if bytes.Contains(data, []byte("Call.ByName(")) {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("%s uses raw Call.ByName(); use generated frontend/bindings/ wrappers instead", filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}

// TestArchBindingsSurfaceParity ensures generated Wails v3 service bindings match the
// imports and method calls used by frontend/src/modules/*/api.ts and frontend/src/lib/coreApi.ts.
func TestArchBindingsSurfaceParity(t *testing.T) {
	root := repoRoot(t)
	bindingsDir := filepath.Join(root, "frontend", "bindings", "github.com", "dev0hq", "dev0", "internal", "app")

	entries, err := os.ReadDir(bindingsDir)
	if err != nil {
		t.Fatalf("read generated bindings dir: %v", err)
	}
	serviceExports := make(map[string]map[string]bool)
	reExportFn := regexp.MustCompile(`(?m)^export\s+function\s+([A-Za-z0-9_]+)\s*\(`)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "api.ts") {
			continue
		}
		svcName := strings.TrimSuffix(entry.Name(), ".ts")
		data, readErr := os.ReadFile(filepath.Join(bindingsDir, entry.Name()))
		if readErr != nil {
			t.Fatalf("read binding %s: %v", entry.Name(), readErr)
		}
		exports := make(map[string]bool)
		for _, m := range reExportFn.FindAllStringSubmatch(string(data), -1) {
			exports[m[1]] = true
		}
		serviceExports[svcName] = exports
	}
	if len(serviceExports) == 0 {
		t.Fatal("no *api.ts generated service bindings found")
	}

	reNsImport := regexp.MustCompile(`import\s+\*\s+as\s+([A-Za-z0-9_]+)\s+from\s+['"][^'"]*bindings/github\.com/dev0hq/dev0/internal/app/([a-z0-9_]+)['"]`)
	reDynImport := regexp.MustCompile(`import\(['"][^'"]*bindings/github\.com/dev0hq/dev0/internal/app/([a-z0-9_]+)['"]\)`)
	usedServices := make(map[string]bool)

	checkFile := func(path string) {
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatalf("read %s: %v", relSlash, readErr)
		}
		text := string(data)
		for _, m := range reNsImport.FindAllStringSubmatch(text, -1) {
			alias, svc := m[1], m[2]
			usedServices[svc] = true
			exports, ok := serviceExports[svc]
			if !ok {
				t.Errorf("%s imports missing binding service %q", relSlash, svc)
				continue
			}
			reCall := regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\.([A-Za-z0-9_]+)\s*\(`)
			for _, cm := range reCall.FindAllStringSubmatch(text, -1) {
				method := cm[1]
				if !exports[method] {
					t.Errorf("%s calls %s.%s(), which is not exported by %s.ts", relSlash, alias, method, svc)
				}
			}
		}
		for _, m := range reDynImport.FindAllStringSubmatch(text, -1) {
			svc := m[1]
			usedServices[svc] = true
			if _, ok := serviceExports[svc]; !ok {
				t.Errorf("%s dynamically imports missing binding service %q", relSlash, svc)
			}
		}
	}

	modulesDir := filepath.Join(root, "frontend", "src", "modules")
	modEntries, err := os.ReadDir(modulesDir)
	if err != nil {
		t.Fatalf("read frontend/src/modules: %v", err)
	}
	for _, entry := range modEntries {
		if entry.IsDir() {
			checkFile(filepath.Join(modulesDir, entry.Name(), "api.ts"))
		}
	}
	checkFile(filepath.Join(root, "frontend", "src", "lib", "coreApi.ts"))

	for svc := range serviceExports {
		if !usedServices[svc] {
			t.Errorf("generated service binding %s.ts is not imported by any module api.ts or coreApi.ts", svc)
		}
	}
}

// TestArchWorkflowHygiene ensures GitHub Actions workflows stay SHA-pinned, tab-free,
// and free of known PowerShell backtick-chaining bugs.
func TestArchWorkflowHygiene(t *testing.T) {
	root := repoRoot(t)
	wfDir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	if err != nil {
		t.Fatalf("read .github/workflows: %v", err)
	}

	reUses := regexp.MustCompile(`^\s*(?:-\s*)?uses:\s*['"]?([^\s'"#]+)`)
	rePinned := regexp.MustCompile(`@[0-9a-f]{40}$`)
	reBadBacktick := regexp.MustCompile("`\\s*\\r?\\n\\s*\\.[A-Za-z]")

	for _, entry := range entries {
		if entry.IsDir() || (!strings.HasSuffix(entry.Name(), ".yml") && !strings.HasSuffix(entry.Name(), ".yaml")) {
			continue
		}
		relPath := filepath.ToSlash(filepath.Join(".github", "workflows", entry.Name()))
		data, readErr := os.ReadFile(filepath.Join(wfDir, entry.Name()))
		if readErr != nil {
			t.Fatalf("read %s: %v", relPath, readErr)
		}
		text := string(data)
		if !strings.Contains(text, "\nname:") && !strings.HasPrefix(text, "name:") {
			t.Errorf("%s is missing top-level name:", relPath)
		}
		if !strings.Contains(text, "\non:") && !strings.HasPrefix(text, "on:") {
			t.Errorf("%s is missing top-level on:", relPath)
		}
		if !strings.Contains(text, "\njobs:") && !strings.HasPrefix(text, "jobs:") {
			t.Errorf("%s is missing top-level jobs:", relPath)
		}
		if reBadBacktick.MatchString(text) {
			t.Errorf("%s contains a PowerShell backtick line-continuation before .Method() (breaks pwsh parser)", relPath)
		}

		for i, line := range strings.Split(text, "\n") {
			lineNo := i + 1
			if strings.HasPrefix(line, "\t") || strings.Contains(strings.TrimRight(line, " \r"), "\t") {
				if strings.TrimLeft(line, " ") != strings.TrimLeft(line, " \t") {
					t.Errorf("%s:%d uses tab indentation in YAML", relPath, lineNo)
				}
			}
			m := reUses.FindStringSubmatch(line)
			if len(m) < 2 {
				continue
			}
			ref := m[1]
			if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "docker://") {
				continue
			}
			if !rePinned.MatchString(ref) {
				t.Errorf("%s:%d action %q is not pinned to a 40-char lowercase commit SHA", relPath, lineNo, ref)
			}
		}
	}
}
