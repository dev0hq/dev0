package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
)

const (
	defaultGlobalSearchLimit = 30
	maxGlobalSearchLimit     = 60
	wsQueryCacheTTL          = 15 * time.Second
)

type cachedWSQueries struct {
	queriesDir string
	loadedAt   time.Time
	items      []workspace.WorkspaceSQLQuery
}

var (
	wsQueryCacheMu sync.Mutex
	wsQueryCache   = make(map[string]cachedWSQueries)
)

func loadCachedWorkspaceQueries(dir string) (queriesDir string, items []workspace.WorkspaceSQLQuery) {
	key := strings.ToLower(filepath.Clean(dir))
	now := time.Now()
	wsQueryCacheMu.Lock()
	if ent, ok := wsQueryCache[key]; ok && now.Sub(ent.loadedAt) < wsQueryCacheTTL {
		wsQueryCacheMu.Unlock()
		return ent.queriesDir, ent.items
	}
	wsQueryCacheMu.Unlock()

	relDir := workspace.QueriesRelDir
	if mf, _, err := config.LoadWorkspaceManifestV8(dir); err == nil && mf != nil && strings.TrimSpace(mf.QueriesDir) != "" {
		relDir = strings.TrimSpace(mf.QueriesDir)
	}
	var list []workspace.WorkspaceSQLQuery
	if relDir == workspace.QueriesRelDir {
		list, _ = workspace.ListWorkspaceQueries(dir)
	} else {
		list = scanCustomQueriesDir(dir, relDir)
	}
	wsQueryCacheMu.Lock()
	wsQueryCache[key] = cachedWSQueries{queriesDir: relDir, loadedAt: now, items: list}
	wsQueryCacheMu.Unlock()
	return relDir, list
}

func scanCustomQueriesDir(dir, relDir string) []workspace.WorkspaceSQLQuery {
	meta, err := config.CollectWorkspaceQueriesForBundle(dir, relDir)
	if err != nil {
		return nil
	}
	out := make([]workspace.WorkspaceSQLQuery, 0, len(meta))
	for _, m := range meta {
		out = append(out, workspace.WorkspaceSQLQuery{
			FileName:    m.FileName,
			Name:        m.Name,
			Description: m.Description,
		})
	}
	return out
}

func syncSearchFTSIndex(db *store.DB, docs []GlobalSearchHit) {
	if db == nil || db.SQL() == nil {
		return
	}
	sqlDB := db.SQL()
	_, err := sqlDB.ExecContext(context.Background(), `CREATE VIRTUAL TABLE IF NOT EXISTS search_v2_fts USING fts5(doc_key UNINDEXED, title, subtitle, kind, tokenize='unicode61')`)
	if err != nil {
		return // FTS5 unavailable in this SQLite build; caller falls back to in-memory scoring.
	}
	tx, err := sqlDB.BeginTx(context.Background(), nil)
	if err != nil {
		return
	}
	_, _ = tx.ExecContext(context.Background(), `DELETE FROM search_v2_fts`)
	stmt, err := tx.PrepareContext(context.Background(), `INSERT INTO search_v2_fts (doc_key, title, subtitle, kind) VALUES (?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	defer func() { _ = stmt.Close() }()
	for _, d := range docs {
		_, _ = stmt.ExecContext(context.Background(), d.Kind+":"+d.ID, d.Title, d.Subtitle, d.Kind)
	}
	_ = tx.Commit()
}

// GlobalSearchHit represents a single ranked, redacted item from GlobalSearchV2.
type GlobalSearchHit struct {
	Kind     string `json:"kind"` // site | service | db_conn | redis_conn | db_query | workspace_query | http_request | ssh_host | workspace | worktree | remote
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	ModuleID string `json:"moduleId"`
	TargetID string `json:"targetId,omitempty"`
	Badge    string `json:"badge,omitempty"`
	Score    int    `json:"score"`
}

func fuzzySubsequenceScore(query, target string) int {
	if query == "" || target == "" || len(query) > len(target) {
		return 0
	}
	qi := 0
	prevMatch := -2
	consecutive := 0
	boundaryHits := 0
	for ti := 0; ti < len(target) && qi < len(query); ti++ {
		if target[ti] != query[qi] {
			continue
		}
		if ti == prevMatch+1 {
			consecutive++
		}
		if ti == 0 || target[ti-1] == ' ' || target[ti-1] == '-' || target[ti-1] == '_' || target[ti-1] == '/' || target[ti-1] == '.' {
			boundaryHits++
		}
		prevMatch = ti
		qi++
	}
	if qi != len(query) {
		return 0
	}
	bonus := min(consecutive*2+boundaryHits, 10)
	return 12 + bonus
}

func recencyBonus(updatedAt string, now time.Time) int {
	raw := strings.TrimSpace(updatedAt)
	if raw == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return 0
		}
	}
	age := now.Sub(t)
	if age < 0 {
		return 8
	}
	switch {
	case age <= 24*time.Hour:
		return 8
	case age <= 7*24*time.Hour:
		return 5
	case age <= 30*24*time.Hour:
		return 2
	default:
		return 0
	}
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
	}
	if fz := fuzzySubsequenceScore(query, t); fz > 0 {
		return fz
	}
	if fz := fuzzySubsequenceScore(query, s); fz > 0 {
		return max(fz-4, 8)
	}
	return 0
}

// GlobalSearchV2 searches sites, services, DB & standalone Redis connections, saved SQL queries,
// .dev0/queries/*.sql files, HTTP saved requests, SSH hosts, remote devboxes, worktree stacks, and
// workspaces, returning fuzzy/recency-ranked, secret-redacted hits capped at 60.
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
	now := time.Now().UTC()
	hits := make([]GlobalSearchHit, 0, limit)
	addWithRecency := func(kind, id, title, subtitle, moduleID, targetID, badge, updatedAt string) {
		score := scoreSearchMatch(q, title, subtitle)
		if score <= 0 {
			return
		}
		if q != "" || updatedAt != "" {
			score += recencyBonus(updatedAt, now)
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
	add := func(kind, id, title, subtitle, moduleID, targetID, badge string) {
		addWithRecency(kind, id, title, subtitle, moduleID, targetID, badge, "")
	}

	wsDirs := make([]string, 0, 8)
	seenWSDir := make(map[string]bool)
	recordWSDir := func(dir string) {
		clean := strings.TrimSpace(dir)
		if clean == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(clean))
		if seenWSDir[key] {
			return
		}
		seenWSDir[key] = true
		wsDirs = append(wsDirs, clean)
	}

	if a.host != nil {
		// Sites
		if smAny, ok := a.host.Get("sites"); ok {
			if sm, ok := smAny.(*SitesModule); ok {
				for _, site := range sm.ListSites() {
					add("site", site.Domain, site.Domain, site.Runtime+" · "+site.Path, "sites", site.Domain, "site")
					recordWSDir(site.Path)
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
					recordWSDir(active)
				}
			}
		}
		// Remote devboxes
		if rmAny, ok := a.host.Get("remotes"); ok {
			if rm, ok := rmAny.(*RemotesModule); ok {
				if boxes, err := rm.api.ListRemotes(); err == nil {
					for _, b := range boxes {
						sub := b.Host
						if b.User != "" {
							sub = b.User + "@" + b.Host
						}
						badge := b.Env
						if badge == "" {
							badge = "remote"
						}
						add("remote", b.ID, b.Name, sub, "remotes", b.ID, badge)
					}
				}
			}
		}
	}

	// Repo-local SQL query files (honoring .dev0.json v7 queriesDir, TTL-cached to avoid per-keystroke disk scans).
	for i, dir := range wsDirs {
		if i >= 16 {
			break
		}
		relDir, queries := loadCachedWorkspaceQueries(dir)
		if len(queries) == 0 {
			continue
		}
		baseName := filepath.Base(dir)
		for _, wq := range queries {
			sub := baseName + "/" + relDir + "/" + wq.FileName
			if wq.Description != "" {
				sub = wq.Description + " · " + sub
			}
			addWithRecency("workspace_query", dir+"::"+wq.FileName, wq.Name, sub, "database", wq.FileName, "sql file", wq.UpdatedAt)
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
		// Standalone Redis connections
		if rconns, err := a.db.ListRedisConnections(); err == nil {
			for _, rc := range rconns {
				sub := rc.Host
				if rc.Mode != "" {
					sub = rc.Mode + " · " + rc.Host
				}
				add("redis_conn", rc.ID, rc.Label, sub, "redis", rc.ID, rc.Env)
			}
		}
		// Ephemeral worktree stacks
		if stacks, err := a.db.ListWorktreeStacks(""); err == nil {
			for _, wt := range stacks {
				badge := "worktree"
				if strings.TrimSpace(wt.WorktreePath) != "" {
					if info, serr := os.Stat(wt.WorktreePath); serr != nil || !info.IsDir() {
						badge = "missing"
					}
				}
				addWithRecency("worktree", wt.ID, wt.Domain, wt.Branch+" · "+wt.SiteDomain, "sites", wt.ID, badge, wt.UpdatedAt)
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
			func() {
				rows, err := a.db.SQL().QueryContext(context.Background(), `SELECT id, title, folder, sql_text, updated_at FROM saved_queries ORDER BY updated_at DESC, title LIMIT 200`)
				if err != nil {
					return
				}
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var id, title, folder, sqlText, updatedAt string
					if rows.Scan(&id, &title, &folder, &sqlText, &updatedAt) == nil {
						sub := folder
						if sub == "" {
							sub = sqlText
						}
						if len(sub) > 80 {
							sub = sub[:80]
						}
						addWithRecency("db_query", id, title, sub, "database", id, "query", updatedAt)
					}
				}
				_ = rows.Err()
			}()
			func() {
				rows, err := a.db.SQL().QueryContext(context.Background(), `SELECT id, name, request_json, updated_at FROM http_requests ORDER BY updated_at DESC, name LIMIT 200`)
				if err != nil {
					return
				}
				defer func() { _ = rows.Close() }()
				for rows.Next() {
					var id, name, raw, updatedAt string
					if rows.Scan(&id, &name, &raw, &updatedAt) == nil {
						var req httpclient.Request
						sub := ""
						method := "HTTP"
						if json.Unmarshal([]byte(raw), &req) == nil {
							if req.Method != "" {
								method = req.Method
							}
							sub = req.Method + " " + req.URL
						}
						addWithRecency("http_request", id, name, sub, "http", id, method, updatedAt)
					}
				}
				_ = rows.Err()
			}()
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
	if a.db != nil && q == "" {
		syncSearchFTSIndex(a.db, hits)
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}
