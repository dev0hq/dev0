package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

var (
	sitesDNSMu      sync.Mutex
	sitesDNSServers = make(map[*SitesModule]*vhosts.DNSServer)
)

const sitesAliasesMigrationDDL = `ALTER TABLE sites ADD COLUMN aliases_json TEXT NOT NULL DEFAULT '[]';`

// EnsureSitesAliasesColumn idempotently adds aliases_json to the sites table
// using store.ApplyModuleMigrations scoped to the "sites" module.
func EnsureSitesAliasesColumn(db *store.DB) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	hasCol, err := tableHasColumn(db, "sites", "aliases_json")
	if err != nil {
		return err
	}
	if hasCol {
		return nil
	}
	return db.ApplyModuleMigrations("sites", []store.Migration{
		{
			Version: 1,
			DDL:     sitesAliasesMigrationDDL,
		},
	})
}

func tableHasColumn(db *store.DB, table, column string) (bool, error) {
	rows, err := db.SQL().QueryContext(context.Background(), fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// StopSitesDNS stops the loopback DNS server associated with m, if running.
func StopSitesDNS(m *SitesModule) {
	sitesDNSMu.Lock()
	srv := sitesDNSServers[m]
	delete(sitesDNSServers, m)
	sitesDNSMu.Unlock()
	if srv != nil {
		_ = srv.Stop()
	}
}

func (m *SitesModule) loadAliasesMap(db *store.DB) map[string][]string {
	out := make(map[string][]string)
	if db == nil || db.SQL() == nil {
		return out
	}
	if err := EnsureSitesAliasesColumn(db); err != nil {
		return out
	}
	rows, err := db.SQL().QueryContext(context.Background(), `SELECT id, aliases_json FROM sites`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			continue
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var aliases []string
		if err := json.Unmarshal([]byte(raw), &aliases); err == nil && len(aliases) > 0 {
			out[id] = aliases
		}
	}
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

func (m *SitesModule) sitesWithAliases(deps Deps) []vhosts.Site {
	sites := m.ListSites()
	aliasesByID := m.loadAliasesMap(deps.DB)
	if len(aliasesByID) == 0 {
		return sites
	}
	for i := range sites {
		if len(sites[i].Aliases) == 0 {
			if aliases, ok := aliasesByID[sites[i].ID]; ok {
				sites[i].Aliases = aliases
			}
		}
	}
	return sites
}

// syncWebServerForStart writes vhost configuration for an explicitly started external web server
// ("nginx", "caddy", or "apache") even when the active proxy engine is "native".
func (m *SitesModule) syncWebServerForStart(server string) {
	_, deps, err := m.state()
	if err != nil || deps.Paths.BaseDir == "" || deps.Config == nil {
		return
	}
	target := strings.ToLower(strings.TrimSpace(server))
	if target != "nginx" && target != "caddy" && target != "apache" {
		return
	}
	if _, sErr := m.api.GenerateWebServerConfig(target); sErr != nil && deps.Log != nil {
		deps.Log("vhosts", "warn", fmt.Sprintf("auto-sync %s vhosts failed: %v", target, sErr))
	}
}

func (m *SitesModule) autoSyncWebServer(reload bool) {
	_, deps, err := m.state()
	if err != nil || deps.Paths.BaseDir == "" || deps.Config == nil {
		return
	}
	cfg := deps.Config()
	if isNativeProxyActive(cfg) {
		if daemonOwnsProxy(deps, cfg) {
			ctx := deps.StopCtx
			if ctx == nil {
				ctx = context.Background()
			}
			if _, dErr := ReloadDaemonProxy(ctx, ""); dErr != nil && deps.Log != nil {
				deps.Log("proxy", "warn", fmt.Sprintf("auto-reload dev0d proxy failed: %v", dErr))
			}
			return
		}
		m.reloadNativeProxyIfRunning()
		return
	}
	if _, sErr := m.api.SyncVhostsNow(reload); sErr != nil && deps.Log != nil {
		deps.Log("vhosts", "warn", fmt.Sprintf("auto-sync vhosts failed: %v", sErr))
	}
}

func (m *SitesModule) refreshRunningDNSDomains(deps Deps) {
	sitesDNSMu.Lock()
	srv := sitesDNSServers[m]
	sitesDNSMu.Unlock()
	if srv == nil {
		return
	}
	cfg := deps.Config()
	srv.SetTLD(cfg.TLD)
	srv.SetDomains(vhosts.CollectSiteDomains(m.sitesWithAliases(deps)))
}

// GetSiteAliases returns the persisted subdomain aliases for a registered site ID.
func (api *SitesAPI) GetSiteAliases(siteID string) ([]string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(siteID)
	if id == "" {
		return nil, fmt.Errorf("site id is required")
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil, fmt.Errorf("database unavailable")
	}
	if err := EnsureSitesAliasesColumn(deps.DB); err != nil {
		return nil, err
	}
	var raw string
	if err := deps.DB.SQL().QueryRowContext(context.Background(), `SELECT aliases_json FROM sites WHERE id = ?`, id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			for _, s := range api.m.ListSites() {
				if s.ID == id {
					if s.Aliases == nil {
						return []string{}, nil
					}
					return s.Aliases, nil
				}
			}
		}
		return nil, fmt.Errorf("site %q not found: %w", id, err)
	}
	var aliases []string
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &aliases); err != nil {
			return nil, fmt.Errorf("decode aliases for %q: %w", id, err)
		}
	}
	if aliases == nil {
		aliases = []string{}
	}
	return aliases, nil
}

// SetSiteAliases validates and persists subdomain aliases for a registered site ID.
func (api *SitesAPI) SetSiteAliases(siteID string, aliases []string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(siteID)
	if id == "" {
		return fmt.Errorf("site id is required")
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("database unavailable")
	}
	cfg := deps.Config()
	validated, err := vhosts.ValidateAliases(aliases)
	if err != nil {
		return err
	}
	for _, a := range validated {
		if err := vhosts.ValidateLocalDomain(a, cfg.TLD); err != nil {
			return err
		}
	}
	if validated == nil {
		validated = []string{}
	}
	if err := EnsureSitesAliasesColumn(deps.DB); err != nil {
		return err
	}
	encoded, err := json.Marshal(validated)
	if err != nil {
		return err
	}
	var matchedSite *vhosts.Site
	for _, s := range api.m.ListSites() {
		if s.ID == id {
			cp := s
			matchedSite = &cp
			break
		}
	}
	res, err := deps.DB.SQL().ExecContext(context.Background(), `UPDATE sites SET aliases_json = ? WHERE id = ?`, string(encoded), id)
	if err != nil {
		return err
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		if matchedSite == nil {
			return fmt.Errorf("registered site %q not found", id)
		}
		if serr := deps.DB.SaveRegisteredSite(store.RegisteredSite{
			ID:         matchedSite.ID,
			Domain:     matchedSite.Domain,
			Path:       matchedSite.Path,
			Runtime:    matchedSite.Runtime,
			ProxyPort:  matchedSite.ProxyPort,
			TLSEnabled: matchedSite.TLSEnabled,
		}); serr != nil {
			return serr
		}
		if _, uerr := deps.DB.SQL().ExecContext(context.Background(), `UPDATE sites SET aliases_json = ? WHERE id = ?`, string(encoded), id); uerr != nil {
			return uerr
		}
	}
	if matchedSite != nil && matchedSite.TLSEnabled {
		if _, _, renewed, tlsErr := vhosts.EnsureSiteCert(deps.Paths.CertsDir, matchedSite.Domain, validated, cfg.TLD); tlsErr != nil {
			deps.Log("tls", "warn", fmt.Sprintf("cert SAN refresh skipped for %s: %v", matchedSite.Domain, tlsErr))
		} else if renewed {
			deps.Log("tls", "ok", fmt.Sprintf("renewed TLS cert SANs for %s", matchedSite.Domain))
		}
	}
	vhosts.InvalidateSitesCache()
	api.m.refreshRunningDNSDomains(deps)
	api.m.autoSyncWebServer(true)
	deps.Log("sites", "ok", fmt.Sprintf("updated %d alias(es) for site %s", len(validated), id))
	return nil
}

// GetDNSStatus returns the live status of the non-elevated wildcard loopback DNS responder.
func (api *SitesAPI) GetDNSStatus() vhosts.DNSStatus {
	_, deps, err := api.m.state()
	if err != nil {
		return vhosts.DNSStatus{Port: vhosts.DefaultDNSPort, TLD: "test"}
	}
	sitesDNSMu.Lock()
	srv := sitesDNSServers[api.m]
	sitesDNSMu.Unlock()
	if srv != nil {
		return srv.Status()
	}
	cfg := deps.Config()
	port := cfg.DNSPort
	if port == 0 {
		port = vhosts.DefaultDNSPort
	}
	return vhosts.DNSStatus{
		Running: false,
		Port:    port,
		TLD:     cfg.TLD,
	}
}

// SetLoopbackDNS enables or disables the wildcard loopback DNS responder and persists settings.
func (api *SitesAPI) SetLoopbackDNS(enabled bool, port int) (vhosts.DNSStatus, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return vhosts.DNSStatus{}, err
	}
	cfg := deps.Config()
	if port == 0 {
		port = cfg.DNSPort
	}
	if port == 0 {
		port = vhosts.DefaultDNSPort
	}
	if err := vhosts.ValidateDNSPort(port); err != nil {
		return vhosts.DNSStatus{}, err
	}

	var status vhosts.DNSStatus
	if enabled {
		domains := vhosts.CollectSiteDomains(api.m.sitesWithAliases(deps))
		srv, serr := vhosts.NewDNSServerWithBind(cfg.BindAddress, port, cfg.TLD, domains)
		if serr != nil {
			return vhosts.DNSStatus{}, serr
		}
		sitesDNSMu.Lock()
		prev := sitesDNSServers[api.m]
		sitesDNSMu.Unlock()
		samePort := prev != nil && prev.Status().Port == port
		if samePort {
			StopSitesDNS(api.m)
		}
		ctx := deps.StopCtx
		if ctx == nil {
			ctx = context.Background()
		}
		if serr := srv.Start(ctx); serr != nil {
			if samePort {
				deps.Log("dns", "err", fmt.Sprintf("previous loopback DNS on port %d was stopped and failed to restart: %v", port, serr))
			}
			return vhosts.DNSStatus{}, serr
		}
		sitesDNSMu.Lock()
		old := sitesDNSServers[api.m]
		sitesDNSServers[api.m] = srv
		sitesDNSMu.Unlock()
		if old != nil && old != srv {
			_ = old.Stop()
		}
		status = srv.Status()
		deps.Log("dns", "ok", fmt.Sprintf("loopback DNS listening on %s for *.%s", status.ListenAddr, status.TLD))
	} else {
		StopSitesDNS(api.m)
		status = vhosts.DNSStatus{
			Running: false,
			Port:    port,
			TLD:     cfg.TLD,
		}
		deps.Log("dns", "info", "loopback DNS stopped")
	}

	if deps.SaveConfig != nil {
		next := cfg.Clone()
		next.DNSEnabled = enabled
		next.DNSPort = port
		if _, serr := deps.SaveConfig(next); serr != nil {
			deps.Log("dns", "err", fmt.Sprintf("failed to persist DNS settings: %v", serr))
			return status, fmt.Errorf("persist DNS settings: %w", serr)
		}
	}
	return status, nil
}

// GenerateWebServerConfig writes virtual host configuration for the selected web server
// ("nginx", "caddy", or "apache"; defaults to cfg.Proxy.Engine) and returns the generated file content.
func (api *SitesAPI) GenerateWebServerConfig(server string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cfg := deps.Config()
	target := strings.ToLower(strings.TrimSpace(server))
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	}
	if target == "" {
		target = "nginx"
	}

	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	}
	sites := api.m.sitesWithAliases(deps)
	resolvePort := func(s vhosts.Site) int {
		sitePHP := ""
		if s.Manifest != nil {
			sitePHP = s.Manifest.PHPVersion
		}
		return phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
	}

	res, err := vhosts.SyncVhosts(target, deps.Paths.BaseDir, deps.Paths.CertsDir, cfg.BindAddress, sites, resolvePort)
	if err != nil {
		return "", err
	}
	deps.Log("vhosts", "ok", fmt.Sprintf("generated %s config for %d site(s)", target, res.SitesCount))

	switch target {
	case "native":
		return api.m.renderNativeRoutesJSON(deps)
	case "caddy":
		raw, err := os.ReadFile(res.CaddyFile)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	case "apache":
		raw, err := os.ReadFile(res.ApacheFile)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return res.NginxDir, nil
	}
}
