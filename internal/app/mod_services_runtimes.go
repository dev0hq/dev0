package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/nodemgr"
	"github.com/dev0hq/dev0/internal/phpmgr"
)

func (m *ServicesModule) matchDiscoveredPHPByExe(phpExe string, cfg config.Config) (phpmgr.PHPVersion, error) {
	clean := strings.TrimSpace(phpExe)
	if clean == "" {
		return phpmgr.PHPVersion{}, fmt.Errorf("php executable path is required")
	}
	target, err := canonicalPath(clean)
	if err != nil {
		return phpmgr.PHPVersion{}, fmt.Errorf("resolve php executable path: %w", err)
	}
	for _, v := range phpmgr.ScanVersions(cfg.RuntimeDir, nil) {
		if strings.TrimSpace(v.PHPExe) == "" {
			continue
		}
		cand, cerr := canonicalPath(v.PHPExe)
		if cerr != nil {
			continue
		}
		if sameCanonicalPath(target, cand) {
			return v, nil
		}
	}
	return phpmgr.PHPVersion{}, fmt.Errorf("php executable %q does not match any discovered PHP version", phpExe)
}

func (m *ServicesModule) matchDiscoveredPHPByDir(phpDir string, cfg config.Config) (phpmgr.PHPVersion, error) {
	clean := strings.TrimSpace(phpDir)
	if clean == "" {
		return phpmgr.PHPVersion{}, fmt.Errorf("php directory path is required")
	}
	target, err := canonicalPath(clean)
	if err != nil {
		return phpmgr.PHPVersion{}, fmt.Errorf("resolve php directory path: %w", err)
	}
	for _, v := range phpmgr.ScanVersions(cfg.RuntimeDir, nil) {
		if strings.TrimSpace(v.Dir) == "" {
			continue
		}
		cand, cerr := canonicalPath(v.Dir)
		if cerr != nil {
			continue
		}
		if sameCanonicalPath(target, cand) {
			return v, nil
		}
	}
	return phpmgr.PHPVersion{}, fmt.Errorf("php directory %q does not match any discovered PHP version", phpDir)
}

func sameCanonicalPath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// ListNodeVersions discovers local Node.js runtimes from managed storage, nvm/fnm/volta, and PATH.
func (api *ServicesAPI) ListNodeVersions() []nodemgr.NodeVersion {
	_, deps, err := api.m.state()
	if err != nil || deps.Config == nil {
		return []nodemgr.NodeVersion{}
	}
	return nodemgr.ScanVersions(deps.Config().RuntimeDir)
}

// GetSiteNodeVersion returns the pinned Node.js version from sitePath's .nvmrc or .node-version.
func (api *ServicesAPI) GetSiteNodeVersion(sitePath string) nodemgr.SiteNodeVersion {
	_, deps, err := api.m.state()
	if err != nil || deps.Config == nil {
		return nodemgr.SiteNodeVersion{}
	}
	cleanDir, verr := validateDirInRoots(sitePath, deps.Config().WWWRoots)
	if verr != nil {
		return nodemgr.SiteNodeVersion{}
	}
	ver, src := nodemgr.ReadSiteNodeVersion(cleanDir)
	return nodemgr.SiteNodeVersion{Version: ver, Source: src}
}

// SetSiteNodeVersion persists a per-site Node.js version override in config.json.
// Passing an empty version clears the override for siteKey.
func (api *ServicesAPI) SetSiteNodeVersion(siteKey, version string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	key := strings.TrimSpace(siteKey)
	if key == "" || len(key) > 260 || strings.ContainsAny(key, "\x00\r\n") || isUNCOrDevicePath(key) {
		return fmt.Errorf("invalid site key %q", siteKey)
	}
	ver := strings.TrimSpace(version)
	if ver != "" && !nodemgr.IsValidVersionSpec(ver) {
		return fmt.Errorf("invalid Node.js version %q", version)
	}
	if deps.SaveConfig == nil || deps.Config == nil {
		return fmt.Errorf("configuration persistence is unavailable")
	}
	next := deps.Config().Clone()
	if ver == "" {
		delete(next.SiteNodeVersions, key)
		if len(next.SiteNodeVersions) == 0 {
			next.SiteNodeVersions = nil
		}
	} else {
		if next.SiteNodeVersions == nil {
			next.SiteNodeVersions = make(map[string]string)
		}
		next.SiteNodeVersions[key] = ver
	}
	if _, err := deps.SaveConfig(next); err != nil {
		return err
	}
	if ver == "" {
		deps.Log("node", "info", fmt.Sprintf("cleared Node.js override for %s", key))
	} else {
		deps.Log("node", "ok", fmt.Sprintf("pinned Node.js %s for %s", ver, key))
	}
	return nil
}

// GetComposerStatus detects Composer in dev0 managed runtimes or on PATH.
func (api *ServicesAPI) GetComposerStatus() nodemgr.ComposerStatus {
	_, deps, err := api.m.state()
	if err != nil || deps.Config == nil {
		return nodemgr.ComposerStatus{}
	}
	return nodemgr.DetectComposer(deps.Config().RuntimeDir)
}

// InstallComposer downloads and SHA-256 verifies Composer's PHAR into runtimes/composer/.
func (api *ServicesAPI) InstallComposer(expectedSHA256 string) (nodemgr.ComposerStatus, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nodemgr.ComposerStatus{}, err
	}
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, 2*time.Minute)
	defer cancel()
	st, err := nodemgr.InstallComposer(ctx, deps.Config().RuntimeDir, strings.TrimSpace(expectedSHA256))
	if err != nil {
		deps.Log("composer", "err", fmt.Sprintf("Composer install failed: %v", err))
		return nodemgr.ComposerStatus{}, err
	}
	short := st.SHA256
	if len(short) > 12 {
		short = short[:12]
	}
	deps.Log("composer", "ok", fmt.Sprintf("installed Composer PHAR (sha256 %s...)", short))
	return st, nil
}

// InspectPHPABI parses `php -i` ABI metadata for a discovered PHP executable.
func (api *ServicesAPI) InspectPHPABI(phpExe string) (phpmgr.PHPABI, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return phpmgr.PHPABI{}, err
	}
	matched, err := api.m.matchDiscoveredPHPByExe(phpExe, deps.Config())
	if err != nil {
		return phpmgr.PHPABI{}, err
	}
	return phpmgr.InspectABI(matched.PHPExe)
}

// ListPHPExtensionDLLs lists php_*.dll files installed in a discovered PHP version's ext/ directory.
func (api *ServicesAPI) ListPHPExtensionDLLs(phpDir string) ([]phpmgr.PHPExtensionDLL, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	matched, err := api.m.matchDiscoveredPHPByDir(phpDir, deps.Config())
	if err != nil {
		return nil, err
	}
	return phpmgr.ListExtensionDLLs(matched.Dir)
}

// InstallPHPExtensionDLL validates and installs a local .dll or .zip extension into a discovered PHP version's ext/ directory.
func (api *ServicesAPI) InstallPHPExtensionDLL(phpDir, sourcePath string, enableInIni bool) (phpmgr.PHPExtensionDLL, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return phpmgr.PHPExtensionDLL{}, err
	}
	matched, err := api.m.matchDiscoveredPHPByDir(phpDir, deps.Config())
	if err != nil {
		return phpmgr.PHPExtensionDLL{}, err
	}
	cleanSrc, err := validateRegularFilePath("extension source", sourcePath)
	if err != nil {
		return phpmgr.PHPExtensionDLL{}, err
	}
	abi, err := phpmgr.InspectABI(matched.PHPExe)
	if err != nil {
		return phpmgr.PHPExtensionDLL{}, fmt.Errorf("inspect PHP ABI: %w", err)
	}
	installed, err := phpmgr.InstallExtensionDLL(matched.Dir, cleanSrc, abi, enableInIni)
	if err != nil {
		deps.Log("php", "err", fmt.Sprintf("extension DLL install failed: %v", err))
		return phpmgr.PHPExtensionDLL{}, err
	}
	deps.Log("php", "ok", fmt.Sprintf("installed extension %s into PHP %s", installed.FileName, matched.Version))
	return installed, nil
}
