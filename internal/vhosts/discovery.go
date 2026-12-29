package vhosts

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/gitlocal"
)

const (
	maxDirEntries     = 500
	maxNestedDepth    = 2
	gitInspectWorkers = 4
	sitesCacheTTL     = 5 * time.Second
)

var skipNestedDirs = map[string]struct{}{
	"node_modules": {},
	"vendor":       {},
	"dist":         {},
	"build":        {},
	"storage":      {},
	"cache":        {},
	"target":       {},
	"__pycache__":  {},
	"public":       {},
	"assets":       {},
	"tmp":          {},
	"logs":         {},
}

type sitesCacheEntry struct {
	sites     []Site
	expiresAt time.Time
	gen       uint64
}

type sitesFlight struct {
	done  chan struct{}
	sites []Site
}

var (
	validDomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	validAliasRe  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

	sitesCacheGen atomic.Uint64
	sitesCacheMu  sync.Mutex
	sitesCache    = make(map[string]sitesCacheEntry)
	sitesFlights  = make(map[string]*sitesFlight)
)

// InvalidateSitesCache drops cached DiscoverSites results so the next lookup rescans disk.
func InvalidateSitesCache() {
	sitesCacheGen.Add(1)
	sitesCacheMu.Lock()
	clear(sitesCache)
	sitesCacheMu.Unlock()
}

func cloneSites(in []Site) []Site {
	out := make([]Site, len(in))
	copy(out, in)
	for i := range out {
		if len(in[i].Aliases) > 0 {
			out[i].Aliases = make([]string, len(in[i].Aliases))
			copy(out[i].Aliases, in[i].Aliases)
		}
	}
	return out
}

// GitStatus aliases gitlocal.Status so site payloads stay backwards-compatible.
type GitStatus = gitlocal.Status

// Site describes an auto-discovered or manually configured local project.
type Site struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	Domain     string                  `json:"domain"`
	Aliases    []string                `json:"aliases,omitempty"`
	Path       string                  `json:"path"`
	DocRoot    string                  `json:"docRoot"`
	Runtime    string                  `json:"runtime"` // php, node, go, static, proxy
	ProxyPort  int                     `json:"proxyPort"`
	TLSEnabled bool                    `json:"tlsEnabled"`
	HasEnv     bool                    `json:"hasEnv"`
	Manual     bool                    `json:"manual,omitempty"`
	Git        GitStatus               `json:"git"`
	Manifest   *config.ProjectManifest `json:"manifest,omitempty"`
}

// DiscoverSites scans all configured wwwRoots for project folders and enriches them with
// .dev0.json manifests, runtime detection, Git badges, and TLS cert state.
// Results are cached briefly and concurrent scans for the same inputs are coalesced.
func DiscoverSites(wwwRoots []string, tld, certsDir string) []Site {
	tld = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(tld)), ".")
	if tld == "" {
		tld = "test"
	}
	cacheKey := tld + "\x00" + certsDir + "\x00" + strings.Join(wwwRoots, "\x00")
	for {
		now := time.Now()
		gen := sitesCacheGen.Load()
		sitesCacheMu.Lock()
		if entry, ok := sitesCache[cacheKey]; ok && entry.gen == gen && now.Before(entry.expiresAt) {
			out := cloneSites(entry.sites)
			sitesCacheMu.Unlock()
			return out
		}
		if f, ok := sitesFlights[cacheKey]; ok {
			sitesCacheMu.Unlock()
			<-f.done
			if sitesCacheGen.Load() == gen {
				return cloneSites(f.sites)
			}
			continue
		}
		f := &sitesFlight{done: make(chan struct{})}
		sitesFlights[cacheKey] = f
		sitesCacheMu.Unlock()

		sites := discoverSitesUncached(wwwRoots, tld, certsDir)

		sitesCacheMu.Lock()
		if sitesCacheGen.Load() == gen {
			if len(sitesCache) > 32 {
				for k, v := range sitesCache {
					if now.After(v.expiresAt) {
						delete(sitesCache, k)
					}
				}
			}
			sitesCache[cacheKey] = sitesCacheEntry{
				sites:     sites,
				expiresAt: time.Now().Add(sitesCacheTTL),
				gen:       gen,
			}
		}
		f.sites = sites
		delete(sitesFlights, cacheKey)
		close(f.done)
		sitesCacheMu.Unlock()
		return cloneSites(sites)
	}
}

func isProjectDir(dir string) bool {
	markers := []string{".dev0.json", "composer.json", "package.json", "go.mod", "index.php", "public/index.php", "index.html", ".env"}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

func scanProjectDirs(root string, depth int, out *[]string) {
	entries, err := fsutil.ReadDirCapped(root, maxDirEntries)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if depth > 0 {
			if _, skip := skipNestedDirs[strings.ToLower(entry.Name())]; skip {
				continue
			}
		}
		fullPath := filepath.Join(root, entry.Name())
		if depth == 0 && (isProjectDir(fullPath) || !hasChildDirs(fullPath)) {
			*out = append(*out, fullPath)
			continue
		}
		if isProjectDir(fullPath) {
			*out = append(*out, fullPath)
			continue
		}
		if depth+1 < maxNestedDepth {
			scanProjectDirs(fullPath, depth+1, out)
		} else if depth == 0 {
			*out = append(*out, fullPath)
		}
	}
}

func hasChildDirs(dir string) bool {
	entries, err := fsutil.ReadDirCapped(dir, 50)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			if _, skip := skipNestedDirs[strings.ToLower(e.Name())]; !skip {
				return true
			}
		}
	}
	return false
}

// BuildSiteFromPath builds a Site record from an explicit folder path and optional overrides.
func BuildSiteFromPath(id, domain, fullPath, runtimeOverride string, proxyPortOverride int, tlsOverride bool, tld, certsDir string, manual bool) Site {
	manifest, _ := config.LoadProjectManifest(fullPath)
	name := filepath.Base(fullPath)
	slug := sanitizeSlug(name)
	if strings.TrimSpace(id) != "" {
		slug = strings.TrimSpace(id)
	}
	cleanDomain := strings.ToLower(strings.TrimSpace(domain))
	if cleanDomain == "" {
		cleanDomain = slug + "." + tld
		if manifest != nil && strings.TrimSpace(manifest.Domain) != "" {
			cand := strings.ToLower(strings.TrimSpace(manifest.Domain))
			if ValidateLocalDomain(cand, tld) == nil {
				cleanDomain = cand
			}
		}
	}
	rt, docRoot, proxyPort := detectProjectRuntime(fullPath, manifest)
	if strings.TrimSpace(runtimeOverride) != "" && !strings.EqualFold(runtimeOverride, "auto") {
		rt = strings.TrimSpace(strings.ToLower(runtimeOverride))
	}
	if proxyPortOverride > 0 {
		proxyPort = proxyPortOverride
	}
	_, envErr := os.Stat(filepath.Join(fullPath, ".env"))
	_, certErr := os.Stat(filepath.Join(certsDir, cleanDomain+".crt"))
	return Site{
		ID:         slug,
		Name:       name,
		Domain:     cleanDomain,
		Path:       fullPath,
		DocRoot:    docRoot,
		Runtime:    rt,
		ProxyPort:  proxyPort,
		TLSEnabled: tlsOverride || certErr == nil,
		HasEnv:     envErr == nil,
		Manual:     manual,
		Manifest:   manifest,
	}
}

func discoverSitesUncached(wwwRoots []string, tld, certsDir string) []Site {
	seen := make(map[string]struct{})
	sites := make([]Site, 0, 12)

	for _, root := range wwwRoots {
		var projectDirs []string
		scanProjectDirs(root, 0, &projectDirs)
		for _, fullPath := range projectDirs {
			s := BuildSiteFromPath("", "", fullPath, "", 0, false, tld, certsDir, false)
			if _, dup := seen[s.Domain]; dup {
				continue
			}
			seen[s.Domain] = struct{}{}
			sites = append(sites, s)
		}
	}

	if len(sites) > 0 {
		workers := gitInspectWorkers
		if len(sites) < workers {
			workers = len(sites)
		}
		jobs := make(chan int, len(sites))
		for i := range sites {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for i := range jobs {
					sites[i].Git = gitlocal.Inspect(sites[i].Path)
				}
			}()
		}
		wg.Wait()
	}

	sort.Slice(sites, func(i, j int) bool { return sites[i].Domain < sites[j].Domain })
	return sites
}

func sanitizeSlug(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "site"
	}
	return res
}

func detectProjectRuntime(dir string, m *config.ProjectManifest) (runtime, docRoot string, proxyPort int) {
	docRoot = dir
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(dir, rel))
		return err == nil
	}
	if m != nil && m.Runtime != "" {
		if strings.TrimSpace(m.DocRoot) != "" {
			if safeDocRoot, err := resolveSafeDocRoot(dir, m.DocRoot); err == nil {
				docRoot = safeDocRoot
			}
		} else if strings.EqualFold(m.Runtime, "php") && exists("public/index.php") {
			docRoot = filepath.Join(dir, "public")
		}
		return m.Runtime, docRoot, m.ProxyPort
	}
	if exists("public/index.php") {
		return "php", filepath.Join(dir, "public"), 0
	}
	if exists("index.php") || exists("composer.json") {
		return "php", dir, 0
	}
	if exists("go.mod") {
		return "go", dir, 8080
	}
	if exists("package.json") {
		return "node", dir, 5173
	}
	return "static", dir, 0
}

func validateConfPath(p, label string) error {
	for _, r := range p {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`"';{}$`, r) {
			return fmt.Errorf("invalid %s path %q: contains forbidden character", label, p)
		}
	}
	return nil
}

func resolveSafeDocRoot(dir, rawDocRoot string) (string, error) {
	if err := validateConfPath(rawDocRoot, "docRoot"); err != nil {
		return "", err
	}
	baseAbs, err := filepath.Abs(filepath.Clean(dir))
	if err != nil {
		return "", err
	}
	cand := filepath.Clean(rawDocRoot)
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(baseAbs, cand)
	}
	candAbs, err := filepath.Abs(cand)
	if err != nil {
		return "", err
	}
	if err := ensureWithinDir(baseAbs, candAbs); err != nil {
		return "", err
	}
	baseReal := baseAbs
	if r, err := filepath.EvalSymlinks(baseAbs); err == nil {
		baseReal = r
	}
	if candReal, err := filepath.EvalSymlinks(candAbs); err == nil {
		if err := ensureWithinDir(baseReal, candReal); err != nil {
			return "", err
		}
		return candReal, nil
	}
	return candAbs, nil
}

func ensureWithinDir(baseDir, targetPath string) error {
	rel, err := filepath.Rel(baseDir, targetPath)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return fmt.Errorf("docRoot %q escapes project directory", targetPath)
	}
	return nil
}

// ValidateDomain ensures hostnames written into hosts or Nginx configs are safe.
func ValidateDomain(domain string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	if len(d) > 253 || !validDomainRe.MatchString(d) {
		return fmt.Errorf("invalid domain %q", domain)
	}
	return nil
}

// ValidateLocalDomain ensures domain passes ValidateDomain and stays within tld.
func ValidateLocalDomain(domain, tld string) error {
	d := strings.ToLower(strings.TrimSpace(domain))
	if err := ValidateDomain(d); err != nil {
		return err
	}
	t := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(tld)), ".")
	if t == "" {
		t = "test"
	}
	if d != t && !strings.HasSuffix(d, "."+t) {
		return fmt.Errorf("domain %q must end with .%s", domain, t)
	}
	return nil
}

// ValidateAlias checks a single site alias hostname strictly.
// Aliases must be lowercase ASCII DNS hostnames (max 253 chars, labels max 63 chars),
// without wildcards, whitespace, or control characters.
func ValidateAlias(alias string) error {
	if alias == "" {
		return fmt.Errorf("alias must not be empty")
	}
	if len(alias) > 253 {
		return fmt.Errorf("alias %q exceeds max length 253", alias)
	}
	for _, r := range alias {
		if r <= 0x20 || r == 0x7f || r == '*' {
			return fmt.Errorf("invalid alias %q: contains forbidden character", alias)
		}
	}
	if alias != strings.ToLower(alias) {
		return fmt.Errorf("invalid alias %q: must be lowercase", alias)
	}
	if !validAliasRe.MatchString(alias) {
		return fmt.Errorf("invalid alias %q", alias)
	}
	for _, label := range strings.Split(alias, ".") {
		if len(label) == 0 || len(label) > 63 {
			return fmt.Errorf("invalid alias %q: label exceeds 63 characters", alias)
		}
	}
	return nil
}

// ValidateAliases validates a list of site aliases and rejects duplicates.
func ValidateAliases(aliases []string) ([]string, error) {
	if len(aliases) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(aliases))
	out := make([]string, 0, len(aliases))
	for _, raw := range aliases {
		if err := ValidateAlias(raw); err != nil {
			return nil, err
		}
		if _, dup := seen[raw]; dup {
			return nil, fmt.Errorf("duplicate alias %q", raw)
		}
		seen[raw] = struct{}{}
		out = append(out, raw)
	}
	return out, nil
}
