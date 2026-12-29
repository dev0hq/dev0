package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/nodemgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/workspace"
)

func buildTerminalEnvForDeps(deps Deps, workDir string) []string {
	baseEnv := os.Environ()
	var globalBinDirs []string
	if deps.RuntimeBinDirs != nil {
		globalBinDirs = deps.RuntimeBinDirs()
	}
	cleanDir := strings.TrimSpace(workDir)
	if cleanDir == "" || cleanDir == "." {
		if wd, wdErr := os.Getwd(); wdErr == nil {
			cleanDir = wd
		}
	}
	if canon, cErr := canonicalPath(cleanDir); cErr == nil && canon != "" {
		cleanDir = canon
	}

	cfg := deps.GetConfig()
	site, hasSite := matchSiteForDir(deps.Sites(), cleanDir)

	wsDir := cleanDir
	if hasSite && site.Path != "" {
		wsDir = site.Path
	}

	var wsManifest *config.WorkspaceManifestV9
	if wsDir != "" {
		if mf, _, mErr := config.LoadWorkspaceManifestV9(wsDir); mErr == nil {
			wsManifest = mf
		}
	}

	var prependDirs []string
	// 1. Per-site PHP binary directory takes precedence over global PHP.
	wantPHP := ""
	if wsManifest != nil && strings.TrimSpace(wsManifest.Runtimes.PHP) != "" {
		wantPHP = strings.TrimSpace(wsManifest.Runtimes.PHP)
	} else if hasSite && site.Manifest != nil && strings.TrimSpace(site.Manifest.PHPVersion) != "" {
		wantPHP = strings.TrimSpace(site.Manifest.PHPVersion)
	} else {
		wantPHP = strings.TrimSpace(cfg.ActivePHP)
	}
	if wantPHP != "" && deps.ListPHPVersions != nil {
		for _, pv := range deps.ListPHPVersions() {
			if phpVersionMatches(pv.Version, wantPHP) {
				phpDir := strings.TrimSpace(pv.Dir)
				if phpDir == "" && pv.PHPExe != "" {
					phpDir = filepath.Dir(pv.PHPExe)
				}
				if phpDir != "" {
					prependDirs = append(prependDirs, phpDir)
				}
				break
			}
		}
	}

	// 2. Per-site Node directory from SiteNodeVersions, .nvmrc/.node-version, or .dev0.json.
	wantNode := resolveSiteNodeSpec(cfg, site, hasSite, cleanDir, wsDir, wsManifest)
	if wantNode != "" {
		runtimesDir := deps.Paths.RuntimesDir
		if runtimesDir == "" {
			runtimesDir = cfg.RuntimeDir
		}
		if nodeDir := resolveNodeBinDir(runtimesDir, wantNode); nodeDir != "" {
			prependDirs = append(prependDirs, nodeDir)
		}
	}

	prependDirs = append(prependDirs, globalBinDirs...)
	env := editors.MergePathEnv(baseEnv, prependDirs)

	extra := make(map[string]string)
	if hasSite {
		if strings.TrimSpace(site.Name) != "" {
			extra["DEV0_SITE"] = site.Name
		}
		if strings.TrimSpace(site.Domain) != "" {
			extra["DEV0_DOMAIN"] = site.Domain
		}
	}

	// 3. Inject .dev0.json env map strictly when the workspace is fail-closed trusted.
	if wsManifest != nil && len(wsManifest.Env) > 0 && isWorkspaceDirTrusted(deps, wsDir) {
		for k, v := range wsManifest.Env {
			if isSafeInjectedEnvKey(k) {
				extra[k] = v
			}
		}
	}

	// 4. Inject active workspace overlay metadata (non-secret, redacted, safe-mode aware).
	activeOv := ""
	if wsManifest != nil {
		activeOv = strings.TrimSpace(wsManifest.ActiveOverlay)
	}
	if activeOv == "" {
		activeOv = strings.TrimSpace(cfg.ActiveOverlay)
	}
	if activeOv != "" && isSafeInjectedEnvKey("DEV0_OVERLAY") {
		extra["DEV0_OVERLAY"] = store.Redact(activeOv)
		if wsManifest != nil {
			if ov, ok := wsManifest.Overlays[activeOv]; ok {
				if envVal := strings.TrimSpace(ov.Env); envVal != "" {
					extra["DEV0_OVERLAY_ENV"] = store.Redact(envVal)
				}
				if ov.SafeMode || config.IsProdOverlay(activeOv, ov) {
					extra["DEV0_SAFE_MODE"] = "1"
				}
			}
		}
	}

	if len(extra) > 0 {
		env = mergeEnvVars(env, extra)
	}
	return env
}

func matchSiteForDir(sites []vhosts.Site, dir string) (vhosts.Site, bool) {
	if dir == "" || len(sites) == 0 {
		return vhosts.Site{}, false
	}
	var best vhosts.Site
	bestLen := -1
	for _, s := range sites {
		if strings.TrimSpace(s.Path) == "" {
			continue
		}
		sp, err := canonicalPath(s.Path)
		if err != nil {
			sp = filepath.Clean(s.Path)
		}
		ok, pErr := isPathWithin(sp, dir)
		if pErr == nil && ok && len(sp) > bestLen {
			best = s
			bestLen = len(sp)
		}
	}
	return best, bestLen >= 0
}

func resolveSiteNodeSpec(cfg config.Config, site vhosts.Site, hasSite bool, workDir, wsDir string, mf *config.WorkspaceManifestV9) string {
	if len(cfg.SiteNodeVersions) > 0 {
		keys := make([]string, 0, 4)
		if hasSite {
			keys = append(keys, site.Path, site.Domain, site.Name)
		}
		keys = append(keys, workDir)
		for _, wantKey := range keys {
			if strings.TrimSpace(wantKey) == "" {
				continue
			}
			for k, v := range cfg.SiteNodeVersions {
				if strings.TrimSpace(v) == "" {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(k), strings.TrimSpace(wantKey)) ||
					(filepath.IsAbs(k) && filepath.IsAbs(wantKey) && sameWorkspacePath(k, wantKey)) {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	if ver, _ := nodemgr.ReadSiteNodeVersion(workDir); ver != "" {
		return ver
	}
	if wsDir != "" && !sameWorkspacePath(wsDir, workDir) {
		if ver, _ := nodemgr.ReadSiteNodeVersion(wsDir); ver != "" {
			return ver
		}
	}
	if mf != nil && strings.TrimSpace(mf.Runtimes.Node) != "" {
		return strings.TrimSpace(mf.Runtimes.Node)
	}
	return ""
}

func resolveNodeBinDir(runtimesDir, wantNode string) string {
	wantClean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(wantNode), "v"), "V")
	if wantClean == "" {
		return ""
	}
	versions := scanNodeVersions(runtimesDir)
	for _, nv := range versions {
		vClean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(nv.Version), "v"), "V")
		if vClean == "" || vClean == "unknown" {
			continue
		}
		if strings.EqualFold(vClean, wantClean) || strings.HasPrefix(vClean, wantClean+".") {
			if strings.TrimSpace(nv.Dir) != "" {
				return nv.Dir
			}
			if strings.TrimSpace(nv.NodeExe) != "" {
				return filepath.Dir(nv.NodeExe)
			}
		}
	}
	return ""
}

func isWorkspaceDirTrusted(deps Deps, wsDir string) bool {
	if strings.TrimSpace(wsDir) == "" {
		return false
	}
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("workspaces"); ok {
			if wm, ok := modAny.(*WorkspacesModule); ok {
				_, err := wm.RequireTrusted(wsDir)
				return err == nil
			}
		}
	}
	if deps.DB != nil && deps.DB.SQL() != nil {
		st, err := workspace.NewTrustStore(&sqliteTrustBackend{db: deps.DB.SQL()}).Verify(wsDir)
		return err == nil && st.Trusted
	}
	return false
}

func isSafeInjectedEnvKey(k string) bool {
	clean := strings.TrimSpace(k)
	if clean == "" || strings.ContainsAny(clean, "=\x00\r\n") {
		return false
	}
	switch strings.ToUpper(clean) {
	case "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES", "DYLD_LIBRARY_PATH":
		return false
	}
	return true
}

func mergeEnvVars(base []string, extra map[string]string) []string {
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	normKey := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}
	overrides := make(map[string]string, len(extra))
	for k := range extra {
		overrides[normKey(k)] = k
	}
	replaced := make(map[string]bool, len(extra))
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		nk := normKey(k)
		if origK, hit := overrides[nk]; hit {
			if !replaced[nk] {
				out = append(out, origK+"="+extra[origK])
				replaced[nk] = true
			}
			continue
		}
		out = append(out, entry)
	}
	for k, v := range extra {
		nk := normKey(k)
		if !replaced[nk] {
			out = append(out, k+"="+v)
			replaced[nk] = true
		}
	}
	return out
}
