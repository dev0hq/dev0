package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

func (api *PluginsAPI) verifyPlugins(targetID string) ([]PluginVerifyResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	var list []plugins.DiscoveredPlugin
	if targetID != "" {
		p, err := findDiscoveredPlugin(deps.Paths.BaseDir, targetID)
		if err != nil {
			return nil, err
		}
		list = []plugins.DiscoveredPlugin{p}
	} else {
		list, err = plugins.DiscoverPlugins(deps.Paths.BaseDir)
		if err != nil {
			return nil, err
		}
	}
	approvals, err := loadPluginApprovals(deps.DB)
	if err != nil {
		return nil, err
	}
	results := make([]PluginVerifyResult, 0, len(list))
	for _, p := range list {
		res := PluginVerifyResult{ID: p.Manifest.ID}
		if err := plugins.VerifyPluginBinarySHA256(p.Dir, p.Manifest); err != nil {
			res.Error = err.Error()
		} else {
			res.DigestOK = true
		}
		if app, ok := approvals[p.Manifest.ID]; ok {
			res.Approved = true
			res.CapsOK = slices.Equal(normalizeCapabilities(app.Capabilities), normalizeCapabilities(p.Manifest.Capabilities))
			if res.DigestOK && !digestsEqual(app.SHA256, p.Manifest.SHA256) {
				res.DigestOK = false
				res.Error = fmt.Sprintf("plugin %q digest differs from approved sha256", p.Manifest.ID)
			} else if res.DigestOK && !res.CapsOK {
				res.Error = fmt.Sprintf("plugin %q capabilities differ from approved set", p.Manifest.ID)
			}
		}
		results = append(results, res)
	}
	return results, nil
}

func findDiscoveredPlugin(baseDir, id string) (plugins.DiscoveredPlugin, error) {
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	list, err := plugins.DiscoverPlugins(baseDir)
	if err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	for _, p := range list {
		if p.Manifest.ID == cleanID {
			return p, nil
		}
	}
	return plugins.DiscoveredPlugin{}, fmt.Errorf("plugin %q not found", cleanID)
}

func checkPluginApproved(db *store.DB, plugin plugins.DiscoveredPlugin) error {
	approval, ok, err := getPluginApproval(db, plugin.Manifest.ID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s", ErrPluginNotApproved, plugin.Manifest.ID)
	}
	if !digestsEqual(approval.SHA256, plugin.Manifest.SHA256) {
		return fmt.Errorf("plugin %q sha256 does not match approved digest", plugin.Manifest.ID)
	}
	if !slices.Equal(normalizeCapabilities(approval.Capabilities), normalizeCapabilities(plugin.Manifest.Capabilities)) {
		return fmt.Errorf("plugin %q capabilities do not match approved set", plugin.Manifest.ID)
	}
	return plugins.VerifyPluginBinarySHA256(plugin.Dir, plugin.Manifest)
}

func getPluginApproval(db *store.DB, id string) (PluginApproval, bool, error) {
	if db == nil || db.SQL() == nil {
		return PluginApproval{}, false, fmt.Errorf("plugin database is unavailable")
	}
	var a PluginApproval
	var capsJSON string
	var autoStartInt int
	err := db.SQL().QueryRowContext(context.Background(),
		`SELECT id, sha256, capabilities_json, approved_at, COALESCE(auto_start, 0) FROM plugin_approvals WHERE id = ?`,
		id,
	).Scan(&a.ID, &a.SHA256, &capsJSON, &a.ApprovedAt, &autoStartInt)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginApproval{}, false, nil
	}
	if err != nil {
		return PluginApproval{}, false, fmt.Errorf("query plugin approval: %w", err)
	}
	a.AutoStart = autoStartInt != 0
	if err := json.Unmarshal([]byte(capsJSON), &a.Capabilities); err != nil {
		return PluginApproval{}, false, fmt.Errorf("decode approved capabilities: %w", err)
	}
	return a, true, nil
}

func loadPluginApprovals(db *store.DB) (map[string]PluginApproval, error) {
	out := make(map[string]PluginApproval)
	if db == nil || db.SQL() == nil {
		return out, nil
	}
	rows, err := db.SQL().QueryContext(context.Background(), `SELECT id, sha256, capabilities_json, approved_at, COALESCE(auto_start, 0) FROM plugin_approvals`)
	if err != nil {
		return nil, fmt.Errorf("list plugin approvals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a PluginApproval
		var capsJSON string
		var autoStartInt int
		if err := rows.Scan(&a.ID, &a.SHA256, &capsJSON, &a.ApprovedAt, &autoStartInt); err != nil {
			return nil, fmt.Errorf("scan plugin approval: %w", err)
		}
		a.AutoStart = autoStartInt != 0
		if err := json.Unmarshal([]byte(capsJSON), &a.Capabilities); err != nil {
			return nil, fmt.Errorf("decode approved capabilities for %s: %w", a.ID, err)
		}
		out[a.ID] = a
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate plugin approvals: %w", err)
	}
	return out, nil
}

func normalizeCapabilities(caps []string) []string {
	if len(caps) == 0 {
		return []string{}
	}
	out := make([]string, len(caps))
	copy(out, caps)
	slices.Sort(out)
	return out
}

func digestsEqual(a, b string) bool {
	aa := strings.ToLower(strings.TrimSpace(a))
	bb := strings.ToLower(strings.TrimSpace(b))
	if len(aa) != len(bb) || len(aa) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(aa), []byte(bb)) == 1
}
