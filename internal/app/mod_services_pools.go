package app

import (
	"fmt"
	"os"
	"strings"

	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func (m *ServicesModule) buildPHPPoolSpecs(deps Deps) []services.PHPPoolSpec {
	cfg := deps.Config()
	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	} else {
		versions = phpmgr.ScanVersions(cfg.RuntimeDir, nil)
	}

	siteCounts := make(map[string]int)
	active := strings.TrimSpace(cfg.ActivePHP)
	sites := vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, deps.Paths.CertsDir)
	if deps.DB != nil {
		if registered, rerr := deps.DB.ListRegisteredSites(); rerr == nil && len(registered) > 0 {
			seen := make(map[string]bool, len(sites))
			for _, s := range sites {
				seen[strings.ToLower(s.Domain)] = true
			}
			for _, rs := range registered {
				if seen[strings.ToLower(rs.Domain)] {
					continue
				}
				if _, serr := os.Stat(rs.Path); serr != nil {
					continue
				}
				seen[strings.ToLower(rs.Domain)] = true
				sites = append(sites, vhosts.BuildSiteFromPath(rs.ID, rs.Domain, rs.Path, rs.Runtime, rs.ProxyPort, rs.TLSEnabled, cfg.TLD, deps.Paths.CertsDir, true))
			}
		}
	}
	for _, s := range sites {
		if !strings.EqualFold(s.Runtime, "php") {
			continue
		}
		ver := active
		if s.Manifest != nil && strings.TrimSpace(s.Manifest.PHPVersion) != "" {
			ver = strings.TrimSpace(s.Manifest.PHPVersion)
		}
		if ver != "" {
			siteCounts[ver]++
		} else if len(versions) > 0 {
			siteCounts[versions[0].Version]++
		}
	}

	specs := make([]services.PHPPoolSpec, 0, len(versions))
	for i, v := range versions {
		port := v.Port
		if port < 1024 || port > 65535 {
			port = 9080 + i
		}
		count := siteCounts[v.Version]
		for sv, n := range siteCounts {
			if sv != v.Version && strings.HasPrefix(v.Version, sv) {
				count += n
			}
		}
		specs = append(specs, services.PHPPoolSpec{
			Version:   v.Version,
			CGIExe:    v.CGIExe,
			Port:      port,
			SiteCount: count,
		})
	}
	return specs
}

// ListPHPPools returns all detected concurrent PHP-CGI pools with live status and telemetry.
func (api *ServicesAPI) ListPHPPools() []services.PHPPoolStatus {
	mgr, deps, err := api.m.state()
	if err != nil {
		return []services.PHPPoolStatus{}
	}
	return mgr.ListPHPPools(api.m.buildPHPPoolSpecs(deps))
}

// StartPHPPool starts a dedicated loopback PHP-CGI pool for version.
func (api *ServicesAPI) StartPHPPool(version string) (services.PHPPoolStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return services.PHPPoolStatus{}, err
	}
	target := strings.TrimSpace(version)
	if target == "" {
		return services.PHPPoolStatus{}, fmt.Errorf("PHP version is required")
	}
	for _, sp := range api.m.buildPHPPoolSpecs(deps) {
		if strings.EqualFold(sp.Version, target) || strings.HasPrefix(sp.Version, target) {
			st, serr := mgr.StartPHPPool(sp.Version, sp.CGIExe, sp.Port)
			if serr != nil {
				return st, serr
			}
			st.SiteCount = sp.SiteCount
			return st, nil
		}
	}
	return services.PHPPoolStatus{}, fmt.Errorf("PHP version %q not detected", version)
}

// StopPHPPool stops a running concurrent PHP-CGI pool for version.
func (api *ServicesAPI) StopPHPPool(version string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.StopPHPPool(version)
}

// SyncSitePHPPools starts PHP-CGI pools for all versions referenced by discovered PHP sites.
func (api *ServicesAPI) SyncSitePHPPools() ([]services.PHPPoolStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	specs := api.m.buildPHPPoolSpecs(deps)
	pools, serr := mgr.SyncPHPPools(specs)
	if serr != nil {
		deps.Log("services", "warn", fmt.Sprintf("PHP pool sync warning: %v", serr))
	} else {
		deps.Log("services", "ok", fmt.Sprintf("synced %d PHP pool(s)", len(pools)))
	}
	return pools, serr
}
