package app

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultGlobalSearchLimit = 30
	maxGlobalSearchLimit     = 60
)

// GlobalSearchHit represents a single ranked, redacted item from GlobalSearchV2.
type GlobalSearchHit struct {
	Kind     string `json:"kind"` // site | service | db_conn | db_query | http_request | ssh_host | workspace
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	ModuleID string `json:"moduleId"`
	TargetID string `json:"targetId,omitempty"`
	Badge    string `json:"badge,omitempty"`
	Score    int    `json:"score"`
}

func scoreSearchMatch(query, title, subtitle string) int {
	if query == "" {
		return 10
	}
	t := strings.ToLower(title)
	s := strings.ToLower(subtitle)
	switch {
	case t == query:
		return 100
	case strings.HasPrefix(t, query):
		return 80
	case strings.Contains(t, query):
		return 60
	case strings.HasPrefix(s, query):
		return 40
	case strings.Contains(s, query):
		return 25
	default:
		return 0
	}
}

// GlobalSearchV2 searches sites, services, DB connections/saved queries, HTTP saved requests,
// SSH hosts, and workspaces, returning ranked, secret-redacted hits capped at 60.
func (s *ShellAPI) GlobalSearchV2(query string, limit int) []GlobalSearchHit {
	if s == nil || s.a == nil {
		return []GlobalSearchHit{}
	}
	return s.a.GlobalSearchV2(query, limit)
}

// GlobalSearchV2 searches across dev0 domains and returns ranked, redacted GlobalSearchHit entries.
func (a *App) GlobalSearchV2(query string, limit int) []GlobalSearchHit {
	if limit <= 0 {
		limit = defaultGlobalSearchLimit
	} else if limit > maxGlobalSearchLimit {
		limit = maxGlobalSearchLimit
	}
	q := strings.ToLower(strings.TrimSpace(query))
	hits := make([]GlobalSearchHit, 0, limit)
	add := func(kind, id, title, subtitle, moduleID, targetID, badge string) {
		score := scoreSearchMatch(q, title, subtitle)
		if score <= 0 {
			return
		}
		hits = append(hits, GlobalSearchHit{
			Kind:     kind,
			ID:       id,
			Title:    store.Redact(title),
			Subtitle: store.Redact(subtitle),
			ModuleID: moduleID,
			TargetID: targetID,
			Badge:    badge,
			Score:    score,
		})
	}

	// Sites
	if a.host != nil {
		if smAny, ok := a.host.Get("sites"); ok {
			if sm, ok := smAny.(*SitesModule); ok {
				for _, site := range sm.ListSites() {
					add("site", site.Domain, site.Domain, site.Runtime+" · "+site.Path, "sites", site.Domain, "site")
				}
			}
		}
		// Services
		if svAny, ok := a.host.Get("services"); ok {
			if sv, ok := svAny.(*ServicesModule); ok {
				for _, st := range sv.ListStatuses() {
					add("service", st.ID, st.Name, st.ID+" · "+st.Status, "services", st.ID, st.Status)
				}
			}
		}
		// Active workspace
		if wsAny, ok := a.host.Get("workspaces"); ok {
			if ws, ok := wsAny.(*WorkspacesModule); ok {
				if active, err := ws.api.ActiveWorkspace(); err == nil && strings.TrimSpace(active) != "" {
					add("workspace", active, filepath.Base(active), active, "workspaces", active, "active")
				}
			}
		}
	}

	if a.db != nil {
		// DB connections
		if conns, err := a.db.ListDBConnections(); err == nil {
			for _, c := range conns {
				mod := "database"
				if strings.EqualFold(c.Engine, "redis") {
					mod = "redis"
				}
				add("db_conn", c.ID, c.Label, c.Engine+" · "+c.Host, mod, c.ID, c.Env)
			}
		}
		// SSH hosts
		if hosts, err := a.db.ListSSHHosts(); err == nil {
			for _, h := range hosts {
				add("ssh_host", h.ID, h.Label, h.Username+"@"+h.Host, "ssh", h.ID, h.Folder)
			}
		}
		// Saved SQL queries & HTTP saved requests
		if a.db.SQL() != nil {
			if rows, err := a.db.SQL().Query(`SELECT id, title, folder, sql_text FROM saved_queries ORDER BY title LIMIT 200`); err == nil {
				for rows.Next() {
					var id, title, folder, sqlText string
					if rows.Scan(&id, &title, &folder, &sqlText) == nil {
						sub := folder
						if sub == "" {
							sub = sqlText
						}
						if len(sub) > 80 {
							sub = sub[:80]
						}
						add("db_query", id, title, sub, "database", id, "query")
					}
				}
				_ = rows.Close()
			}
			if rows, err := a.db.SQL().Query(`SELECT id, name, request_json FROM http_requests ORDER BY name LIMIT 200`); err == nil {
				for rows.Next() {
					var id, name, raw string
					if rows.Scan(&id, &name, &raw) == nil {
						var req httpclient.Request
						sub := ""
						method := "HTTP"
						if json.Unmarshal([]byte(raw), &req) == nil {
							if req.Method != "" {
								method = req.Method
							}
							sub = req.Method + " " + req.URL
						}
						add("http_request", id, name, sub, "http", id, method)
					}
				}
				_ = rows.Close()
			}
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Kind != hits[j].Kind {
			return hits[i].Kind < hits[j].Kind
		}
		return hits[i].Title < hits[j].Title
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
