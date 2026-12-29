package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/store"
)

var _ Migrator = (*ReviewsModule)(nil)

// Migrations creates the SQLite reviews_inbox_cache table for instant offline/startup inbox hydration.
func (m *ReviewsModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS reviews_inbox_cache (
				cache_key TEXT PRIMARY KEY,
				account_id TEXT NOT NULL,
				scope TEXT NOT NULL,
				payload_json TEXT NOT NULL,
				updated_at TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_reviews_inbox_cache_scope ON reviews_inbox_cache(scope, updated_at DESC);`,
		},
	}
}

// PullRequestCursorBatch returns cursor-paginated PR/MR results alongside per-account errors.
type PullRequestCursorBatch struct {
	Items      []githost.PullRequest `json:"items"`
	Errors     []string              `json:"errors,omitempty"`
	NextCursor string                `json:"nextCursor,omitempty"`
	HasMore    bool                  `json:"hasMore"`
	FromCache  bool                  `json:"fromCache,omitempty"`
	CachedAt   string                `json:"cachedAt,omitempty"`
}

func reviewsCacheKey(accountID, scope string) string {
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == "" {
		s = "all"
	}
	return strings.TrimSpace(accountID) + ":" + s
}

func upsertReviewsInboxCache(deps Deps, accountID, scope string, items []githost.PullRequest) {
	if deps.DB == nil || deps.DB.SQL() == nil || strings.TrimSpace(accountID) == "" {
		return
	}
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == "" {
		s = "all"
	}
	if items == nil {
		items = []githost.PullRequest{}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return
	}
	_, _ = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO reviews_inbox_cache (cache_key, account_id, scope, payload_json, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(cache_key) DO UPDATE SET payload_json=excluded.payload_json, updated_at=excluded.updated_at`,
		reviewsCacheKey(accountID, s), strings.TrimSpace(accountID), s, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
}

func deleteReviewsInboxCacheForAccount(deps Deps, accountID string) {
	if deps.DB == nil || deps.DB.SQL() == nil || strings.TrimSpace(accountID) == "" {
		return
	}
	_, _ = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM reviews_inbox_cache WHERE account_id = ?`, strings.TrimSpace(accountID))
}

// ListCachedPullRequests hydrates the PR/MR inbox instantaneously from SQLite reviews_inbox_cache
// for zero-latency startup and offline inspection (never stores tokens).
func (api *ReviewsAPI) ListCachedPullRequests(scope string) (PullRequestCursorBatch, error) {
	deps, err := api.m.state()
	if err != nil {
		return PullRequestCursorBatch{}, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return PullRequestCursorBatch{Items: []githost.PullRequest{}, FromCache: true}, nil
	}
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == "" {
		s = "all"
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(),
		`SELECT payload_json, updated_at FROM reviews_inbox_cache WHERE scope = ? ORDER BY updated_at DESC`,
		s,
	)
	if err != nil {
		return PullRequestCursorBatch{Items: []githost.PullRequest{}, FromCache: true}, nil
	}
	defer func() { _ = rows.Close() }()

	items := make([]githost.PullRequest, 0)
	latestAt := ""
	for rows.Next() {
		var payload, updatedAt string
		if rows.Scan(&payload, &updatedAt) != nil {
			continue
		}
		if latestAt == "" || updatedAt > latestAt {
			latestAt = updatedAt
		}
		var chunk []githost.PullRequest
		if json.Unmarshal([]byte(payload), &chunk) == nil {
			items = append(items, chunk...)
		}
	}
	if err := rows.Err(); err != nil {
		return PullRequestCursorBatch{}, err
	}
	return PullRequestCursorBatch{
		Items:     items,
		FromCache: true,
		CachedAt:  latestAt,
	}, nil
}

const multiCursorPrefix = "multi:"

func decodeMultiAccountCursor(cursor string) (map[string]string, bool) {
	trimmed := strings.TrimSpace(cursor)
	if !strings.HasPrefix(trimmed, multiCursorPrefix) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(trimmed, multiCursorPrefix))
	if err != nil {
		return nil, false
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return nil, false
	}
	return m, true
}

func encodeMultiAccountCursor(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	return multiCursorPrefix + base64.RawURLEncoding.EncodeToString(raw)
}

// ListPullRequestsCursor fetches open PRs/MRs across enabled accounts using ForgeV2 cursor pagination
// and updates reviews_inbox_cache on first-page fetches.
func (api *ReviewsAPI) ListPullRequestsCursor(scope, cursor string, limit int) (PullRequestCursorBatch, error) {
	deps, err := api.m.state()
	if err != nil {
		return PullRequestCursorBatch{}, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	accts, err := deps.DB.ListGitAccounts()
	if err != nil {
		return PullRequestCursorBatch{}, err
	}
	cleanCursor := strings.TrimSpace(cursor)
	perAcctCursor, isMulti := decodeMultiAccountCursor(cleanCursor)
	enabled := make([]store.GitAccount, 0, len(accts))
	for _, acct := range accts {
		if !acct.Enabled {
			continue
		}
		if isMulti {
			if c, ok := perAcctCursor[acct.ID]; !ok || strings.TrimSpace(c) == "" {
				continue
			}
		}
		enabled = append(enabled, acct)
	}
	if len(enabled) == 0 {
		return PullRequestCursorBatch{Items: []githost.PullRequest{}}, nil
	}

	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 20*time.Second)
	defer cancel()

	type acctRes struct {
		acctID string
		page   githost.CursorPage
		err    string
	}
	results := make([]acctRes, len(enabled))
	var wg sync.WaitGroup
	wg.Add(len(enabled))
	for i, acct := range enabled {
		acctCursor := cleanCursor
		if isMulti {
			acctCursor = perAcctCursor[acct.ID]
		}
		go func(idx int, a store.GitAccount, c string) {
			defer wg.Done()
			results[idx].acctID = a.ID
			tok, gerr := deps.Secrets.Get(a.SecretRef)
			if gerr != nil || tok == "" {
				results[idx].err = fmt.Sprintf("%s: access token missing", a.Label)
				return
			}
			pg, lerr := githost.ListPullRequestsCursor(ctx, a, tok, scope, c, limit)
			if lerr != nil {
				results[idx].err = fmt.Sprintf("%s: %v", a.Label, lerr)
				return
			}
			results[idx].page = pg
			if c == "" {
				upsertReviewsInboxCache(deps, a.ID, scope, pg.Items)
			}
		}(i, acct, acctCursor)
	}
	wg.Wait()

	out := make([]githost.PullRequest, 0)
	errs := make([]string, 0)
	nextMap := make(map[string]string)
	for _, r := range results {
		if r.err != "" {
			errs = append(errs, r.err)
			continue
		}
		out = append(out, r.page.Items...)
		if r.page.HasMore && strings.TrimSpace(r.page.NextCursor) != "" {
			nextMap[r.acctID] = strings.TrimSpace(r.page.NextCursor)
		}
	}
	var nextCursor string
	if len(nextMap) == 1 && len(enabled) == 1 {
		for _, c := range nextMap {
			nextCursor = c
		}
	} else {
		nextCursor = encodeMultiAccountCursor(nextMap)
	}
	return PullRequestCursorBatch{
		Items:      out,
		Errors:     errs,
		NextCursor: nextCursor,
		HasMore:    nextCursor != "",
	}, nil
}

// ListPRCheckAnnotations returns file+line CI check-run annotations for overlaying in ReviewsDiffPane.
func (api *ReviewsAPI) ListPRCheckAnnotations(accountID, repo string, number int) ([]githost.CheckAnnotation, error) {
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 20*time.Second)
	defer cancel()
	return githost.ListCheckAnnotations(ctx, acct, tok, strings.TrimSpace(repo), number)
}
