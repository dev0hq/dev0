package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/vhosts"
)

var validSitePHPVersionRe = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}(?:\.[0-9]{1,3})?$`)

func (m *SitesModule) validateSitePath(sitePath string, deps Deps) (string, error) {
	cfg := deps.Config()
	if clean, err := validateDirInRoots(sitePath, cfg.WWWRoots); err == nil {
		return clean, nil
	}
	clean, err := validateExistingLocalDir(sitePath)
	if err != nil {
		return "", err
	}
	if deps.DB != nil {
		if regs, rerr := deps.DB.ListRegisteredSites(); rerr == nil {
			for _, rs := range regs {
				if cand, cerr := canonicalPath(rs.Path); cerr == nil && sameCanonicalPath(clean, cand) {
					return clean, nil
				}
			}
		}
	}
	return "", fmt.Errorf("site path %q is outside configured project roots", sitePath)
}

func (m *SitesModule) enrichSitesPHPVersionFromV3(sites []vhosts.Site) {
	for i := range sites {
		if sites[i].Manifest != nil && strings.TrimSpace(sites[i].Manifest.PHPVersion) != "" {
			continue
		}
		ws, _, err := config.LoadWorkspaceManifest(sites[i].Path)
		if err != nil || ws == nil {
			continue
		}
		phpVer := strings.TrimSpace(ws.Runtimes.PHP)
		if phpVer == "" {
			continue
		}
		if sites[i].Manifest == nil {
			sites[i].Manifest = &config.ProjectManifest{}
		}
		sites[i].Manifest.PHPVersion = phpVer
	}
}

// SetSitePHPVersion persists a per-site PHP version override inside <sitePath>/.dev0.json.
// Passing an empty phpVersion clears the override.
func (api *SitesAPI) SetSitePHPVersion(sitePath, phpVersion string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	cleanDir, err := api.m.validateSitePath(sitePath, deps)
	if err != nil {
		return err
	}
	ver := strings.TrimSpace(phpVersion)
	if ver != "" && !validSitePHPVersionRe.MatchString(ver) {
		return fmt.Errorf("invalid PHP version %q", phpVersion)
	}

	manifestPath := filepath.Join(cleanDir, config.WorkspaceManifestFilename)
	rawMap := make(map[string]any)
	existed := false
	if info, lerr := os.Lstat(manifestPath); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to modify symlinked %s", config.WorkspaceManifestFilename)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", config.WorkspaceManifestFilename)
		}
		data, rerr := fsutil.ReadFileCapped(manifestPath, 1<<20)
		if rerr != nil {
			return rerr
		}
		if err := json.Unmarshal(data, &rawMap); err != nil {
			return fmt.Errorf("parse %s: %w", config.WorkspaceManifestFilename, err)
		}
		existed = true
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return lerr
	}

	if !existed {
		if ver == "" {
			return nil
		}
		cfg := deps.Config()
		tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TLD)), ".")
		if tld == "" {
			tld = "test"
		}
		name := filepath.Base(cleanDir)
		rawMap["schemaVersion"] = config.WorkspaceSchemaVersionV8
		rawMap["name"] = name
		rawMap["runtime"] = "php"
		rawMap["services"] = []string{"nginx", "php"}
		if dom := strings.ToLower(name) + "." + tld; vhosts.ValidateLocalDomain(dom, tld) == nil {
			rawMap["domain"] = dom
		}
	}

	if _, hasSchema := rawMap["schemaVersion"]; !hasSchema {
		rawMap["schemaVersion"] = config.WorkspaceSchemaVersionV8
	}

	runtimes, _ := rawMap["runtimes"].(map[string]any)
	if ver == "" {
		delete(rawMap, "phpVersion")
		if runtimes != nil {
			delete(runtimes, "php")
			if len(runtimes) == 0 {
				delete(rawMap, "runtimes")
			} else {
				rawMap["runtimes"] = runtimes
			}
		}
	} else {
		rawMap["phpVersion"] = ver
		if runtimes == nil {
			runtimes = make(map[string]any)
		}
		runtimes["php"] = ver
		rawMap["runtimes"] = runtimes
	}

	encoded, err := json.MarshalIndent(rawMap, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if _, _, verr := config.ParseWorkspaceManifest(encoded); verr != nil {
		return fmt.Errorf("validate %s: %w", config.WorkspaceManifestFilename, verr)
	}
	if err := fsutil.WriteAtomicTemp(cleanDir, ".dev0.json.tmp-*", manifestPath, encoded, 0o644); err != nil {
		return err
	}

	vhosts.InvalidateSitesCache()
	api.m.reloadNativeProxyIfRunning()
	if ver == "" {
		deps.Log("sites", "info", fmt.Sprintf("cleared PHP version override for %s", filepath.Base(cleanDir)))
	} else {
		deps.Log("sites", "ok", fmt.Sprintf("pinned PHP %s for %s", ver, filepath.Base(cleanDir)))
	}
	return nil
}
