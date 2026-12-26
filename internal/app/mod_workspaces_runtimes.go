package app

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/nodemgr"
	"github.com/dev0hq/dev0/internal/workspace"
)

var scanNodeVersions = nodemgr.ScanVersions

func phpVersionMatches(installed, want string) bool {
	i := strings.TrimSpace(installed)
	w := strings.TrimSpace(want)
	return strings.EqualFold(i, w) || strings.HasPrefix(strings.ToLower(i), strings.ToLower(w)+".")
}

// resolveWorkspaceRuntimes collects declared runtime versions and optional binary SHA-256
// hashes using only read-only metadata discovery (never executing project commands).
func resolveWorkspaceRuntimes(deps Deps, manifest *config.WorkspaceManifestV8) map[string]workspace.ResolvedRuntime {
	out := make(map[string]workspace.ResolvedRuntime)
	if manifest == nil {
		return out
	}

	if wantPHP := strings.TrimSpace(manifest.Runtimes.PHP); wantPHP != "" {
		rt := workspace.ResolvedRuntime{Version: wantPHP}
		if deps.ListPHPVersions != nil {
			for _, v := range deps.ListPHPVersions() {
				if phpVersionMatches(v.Version, wantPHP) {
					rt.Version = v.Version
					rt.Path = v.PHPExe
					if v.PHPExe != "" {
						if sha, err := workspace.HashFileSHA256(v.PHPExe); err == nil {
							rt.SHA256 = sha
						}
					}
					break
				}
			}
		}
		out["php"] = rt
	}

	if wantNode := strings.TrimSpace(manifest.Runtimes.Node); wantNode != "" {
		out["node"] = resolveWorkspaceNodeRuntime(deps, wantNode)
	}

	if wantComposer := strings.TrimSpace(manifest.Runtimes.Composer); wantComposer != "" {
		rt := workspace.ResolvedRuntime{Version: wantComposer}
		if bin := findRuntimeBinary(deps, "composer.phar", "composer.bat", "composer"); bin != "" {
			rt.Path = bin
			if sha, err := workspace.HashFileSHA256(bin); err == nil {
				rt.SHA256 = sha
			}
		}
		out["composer"] = rt
	}

	return out
}

func findRuntimeBinary(deps Deps, names ...string) string {
	if deps.RuntimeBinDirs == nil {
		return ""
	}
	for _, dir := range deps.RuntimeBinDirs() {
		for _, name := range names {
			cand := filepath.Join(dir, name)
			if info, err := os.Lstat(cand); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
				return cand
			}
		}
	}
	return ""
}

func resolveWorkspaceNodeRuntime(deps Deps, wantNode string) workspace.ResolvedRuntime {
	rt := workspace.ResolvedRuntime{Version: wantNode}
	wantClean := strings.TrimPrefix(strings.TrimPrefix(wantNode, "v"), "V")
	runtimesDir := deps.Paths.RuntimesDir
	if runtimesDir == "" && deps.Config != nil {
		runtimesDir = deps.Config().RuntimeDir
	}
	versions := scanNodeVersions(runtimesDir)
	var matched *nodemgr.NodeVersion
	for i := range versions {
		vClean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(versions[i].Version), "v"), "V")
		if vClean == "" || vClean == "unknown" {
			continue
		}
		if strings.EqualFold(vClean, wantClean) || strings.HasPrefix(vClean, wantClean+".") {
			matched = &versions[i]
			break
		}
	}
	if matched == nil && len(versions) > 0 {
		for i := range versions {
			if versions[i].Active {
				matched = &versions[i]
				break
			}
		}
		if matched == nil {
			matched = &versions[0]
		}
	}
	if matched != nil {
		if matched.Version != "" && matched.Version != "unknown" {
			rt.Version = matched.Version
		}
		rt.Path = matched.NodeExe
		if matched.NodeExe != "" {
			if sha, err := workspace.HashFileSHA256(matched.NodeExe); err == nil {
				rt.SHA256 = sha
			}
		}
	}
	return rt
}
