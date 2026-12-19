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
	gitInspectWorkers = 4
	sitesCacheTTL     = 5 * time.Second
)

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
	return out
}

// GitStatus aliases gitlocal.Status so site payloads stay backwards-compatible.
type GitStatus = gitlocal.Status

// Site describes an auto-discovered or manually configured local project.
type Site struct {
	ID         string                  `json:"id"`
	Name       string                  `json:"name"`
	Domain     string                  `json:"domain"`
	Path       string                  `json:"path"`
	DocRoot    string                  `json:"docRoot"`
	Runtime    string                  `json:"runtime"` // php, node, go, static, proxy
	ProxyPort  int                     `json:"proxyPort"`
	TLSEnabled bool                    `json:"tlsEnabled"`
	HasEnv     bool                    `json:"hasEnv"`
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

func discoverSitesUncached(wwwRoots []string, tld, certsDir string) []Site {
	seen := make(map[string]struct{})
	sites := make([]Site, 0, 12)

	for _, root := range wwwRoots {
		entries, err := fsutil.ReadDirCapped(root, maxDirEntries)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			fullPath := filepath.Join(root, entry.Name())
			manifest, _ := config.LoadProjectManifest(fullPath)
			slug := sanitizeSlug(entry.Name())
			domain := slug + "." + tld
			if manifest != nil && strings.TrimSpace(manifest.Domain) != "" {
				cand := strings.ToLower(strings.TrimSpace(manifest.Domain))
				if ValidateLocalDomain(cand, tld) == nil {
					domain = cand
				}
			}
			if _, dup := seen[domain]; dup {
				continue
			}
			seen[domain] = struct{}{}

			rt, docRoot, proxyPort := detectProjectRuntime(fullPath, manifest)
			_, envErr := os.Stat(filepath.Join(fullPath, ".env"))
			_, certErr := os.Stat(filepath.Join(certsDir, domain+".crt"))

			sites = append(sites, Site{
				ID:         slug,
				Name:       entry.Name(),
				Domain:     domain,
				Path:       fullPath,
				DocRoot:    docRoot,
				Runtime:    rt,
				ProxyPort:  proxyPort,
				TLSEnabled: certErr == nil,
				HasEnv:     envErr == nil,
				Manifest:   manifest,
			})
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
	if m != nil && m.Runtime != "" {
		if m.DocRoot != "" {
			if safeDocRoot, err := resolveSafeDocRoot(dir, m.DocRoot); err == nil {
				docRoot = safeDocRoot
			}
		}
		return m.Runtime, docRoot, m.ProxyPort
	}
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(dir, rel))
		return err == nil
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
