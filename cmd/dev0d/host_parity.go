package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func newVaultEnvResolver(secrets store.SecretStore) func(serviceID string, keys []string) map[string]string {
	if secrets == nil {
		return nil
	}
	return func(serviceID string, keys []string) map[string]string {
		out := make(map[string]string, len(keys))
		for _, k := range keys {
			if val, err := secrets.Get("dev0/service/" + serviceID + "/" + k); err == nil && val != "" {
				out[k] = val
			} else if val, err := secrets.Get("dev0/vault/" + k); err == nil && val != "" {
				out[k] = val
			}
		}
		return out
	}
}

func collectDaemonRuntimeBinDirs(paths config.Paths, mgr *services.Manager) []string {
	cfg, err := config.Load(paths)
	if err != nil {
		cfg = config.Defaults(paths)
	}
	var dirs []string
	versions := phpmgr.ScanVersions(paths.RuntimesDir, nil)
	for _, v := range versions {
		if cfg.ActivePHP != "" && v.Version == cfg.ActivePHP {
			dirs = append(dirs, v.Dir)
			break
		}
	}
	if len(dirs) == 0 && len(versions) > 0 {
		dirs = append(dirs, versions[0].Dir)
	}
	if mgr != nil {
		for _, bin := range mgr.BinaryPaths() {
			if strings.TrimSpace(bin) != "" {
				dirs = append(dirs, filepath.Dir(bin))
			}
		}
	}
	return dirs
}

func newSSHProxyCommandLookup(storeDB *store.DB) ssh.ProxyCommandLookup {
	return func(hostID string) (ssh.ProxyCommandConfig, error) {
		cleanID := strings.TrimSpace(hostID)
		if cleanID == "" || storeDB == nil || storeDB.SQL() == nil {
			return ssh.ProxyCommandConfig{}, nil
		}
		var cmd, sha string
		err := storeDB.SQL().QueryRow(
			`SELECT proxy_command, proxy_command_sha256 FROM ssh_host_options WHERE host_id = ?`,
			cleanID,
		).Scan(&cmd, &sha)
		if errors.Is(err, sql.ErrNoRows) {
			return ssh.ProxyCommandConfig{}, nil
		}
		if err != nil {
			// Table may not exist yet on fresh installs before GUI module migrations run.
			if strings.Contains(strings.ToLower(err.Error()), "no such table") {
				return ssh.ProxyCommandConfig{}, nil
			}
			return ssh.ProxyCommandConfig{}, err
		}
		return ssh.ProxyCommandConfig{
			Command: cmd,
			SHA256:  sha,
		}, nil
	}
}

func loadDaemonSiteAliasesMap(storeDB *store.DB) map[string][]string {
	out := make(map[string][]string)
	if storeDB == nil || storeDB.SQL() == nil {
		return out
	}
	rows, err := storeDB.SQL().Query(`SELECT id, aliases_json FROM sites`)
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

func daemonSitesWithAliases(sites []vhosts.Site, storeDB *store.DB) []vhosts.Site {
	aliasesByID := loadDaemonSiteAliasesMap(storeDB)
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
