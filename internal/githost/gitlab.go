package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

type gitlabAuthMode int

const (
	gitlabAuthPrivateToken gitlabAuthMode = iota
	gitlabAuthBearer
)

type gitlabCachedUser struct {
	accountID string
	id        int64
	username  string
	authMode  gitlabAuthMode
	expiresAt time.Time
}

type gitlabAuthCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]gitlabCachedUser
	now     func() time.Time
}

func newGitLabAuthCache(ttl time.Duration) *gitlabAuthCache {
	return &gitlabAuthCache{
		ttl:     ttl,
		entries: make(map[string]gitlabCachedUser),
		now:     time.Now,
	}
}

func gitlabCacheKey(accountID, token string) string {
	return accountID + "\x00" + tokenDigest(token)
}

func (c *gitlabAuthCache) get(accountID, token string) (gitlabCachedUser, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := gitlabCacheKey(accountID, token)
	entry, ok := c.entries[key]
	if !ok {
		return gitlabCachedUser{}, false
	}
	if !c.now().Before(entry.expiresAt) {
		delete(c.entries, key)
		return gitlabCachedUser{}, false
	}
	return entry, true
}

func (c *gitlabAuthCache) setMode(accountID, token string, mode gitlabAuthMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := gitlabCacheKey(accountID, token)
	entry := c.entries[key]
	entry.accountID = accountID
	entry.authMode = mode
	entry.expiresAt = c.now().Add(c.ttl)
	c.entries[key] = entry
}

func (c *gitlabAuthCache) setUser(accountID, token string, id int64, username string, mode gitlabAuthMode) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= 64 {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= 64 {
			for k := range c.entries {
				delete(c.entries, k)
				break
			}
		}
	}
	c.entries[gitlabCacheKey(accountID, token)] = gitlabCachedUser{
		accountID: accountID,
		id:        id,
		username:  username,
		authMode:  mode,
		expiresAt: now.Add(c.ttl),
	}
}

func (c *gitlabAuthCache) evictAccount(accountID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if v.accountID == accountID {
			delete(c.entries, k)
		}
	}
}

type gitlabProvider struct{ client *http.Client }

type gitlabMRItem struct {
	ID           int    `json:"id"`
	IID          int    `json:"iid"`
	ProjectID    int    `json:"project_id"`
	Title        string `json:"title"`
	State        string `json:"state"`
	Draft        bool   `json:"draft"`
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch"`
	WebURL       string `json:"web_url"`
	UpdatedAt    string `json:"updated_at"`
	Author       struct {
		Username string `json:"username"`
	} `json:"author"`
	References struct {
		Full string `json:"full"`
	} `json:"references"`
	HeadPipeline *struct {
		Status string `json:"status"`
	} `json:"head_pipeline"`
}

func (g *gitlabProvider) httpClient() *http.Client {
	if g.client != nil {
		return g.client
	}
	return newGitLabClient()
}

func (g *gitlabProvider) apiBase(acct store.GitAccount) (string, error) {
	b := strings.TrimRight(strings.TrimSpace(acct.BaseURL), "/")
	if b == "" {
		b = "https://gitlab.com"
	}
	for strings.HasSuffix(strings.ToLower(b), "/api/v4") {
		b = strings.TrimRight(b[:len(b)-len("/api/v4")], "/")
	}
	validated, err := ValidateBaseURLForProvider("gitlab", b)
	if err != nil {
		return "", err
	}
	return validated + "/api/v4", nil
}

func gitlabHeadersForMode(token string, mode gitlabAuthMode) map[string]string {
	if mode == gitlabAuthBearer {
		return map[string]string{
			"Authorization": "Bearer " + token,
			"User-Agent":    "dev0",
		}
	}
	return map[string]string{
		"PRIVATE-TOKEN": token,
		"User-Agent":    "dev0",
	}
}

func (g *gitlabProvider) preferredAuthMode(accountID, token string) gitlabAuthMode {
	if cached, ok := glAuthCache.get(accountID, token); ok {
		return cached.authMode
	}
	return gitlabAuthPrivateToken
}

func (g *gitlabProvider) doGETWithAuth(ctx context.Context, acct store.GitAccount, token, reqURL string) ([]byte, gitlabAuthMode, error) {
	mode := g.preferredAuthMode(acct.ID, token)
	body, err := doCachedGET(ctx, g.httpClient(), acct.ID, reqURL, gitlabHeadersForMode(token, mode))
	if err == nil {
		return body, mode, nil
	}
	if mode == gitlabAuthPrivateToken && isHTTPStatus(err, http.StatusUnauthorized) {
		bearerBody, bearerErr := doCachedGET(ctx, g.httpClient(), acct.ID, reqURL, gitlabHeadersForMode(token, gitlabAuthBearer))
		if bearerErr == nil {
			glAuthCache.setMode(acct.ID, token, gitlabAuthBearer)
			return bearerBody, gitlabAuthBearer, nil
		}
		return nil, gitlabAuthBearer, bearerErr
	}
	return nil, mode, err
}

func (g *gitlabProvider) currentUser(ctx context.Context, acct store.GitAccount, token, base string) (int64, string, error) {
	if cached, ok := glAuthCache.get(acct.ID, token); ok && (cached.id > 0 || cached.username != "") {
		return cached.id, cached.username, nil
	}
	body, usedMode, err := g.doGETWithAuth(ctx, acct, token, base+"/user")
	if err != nil {
		return 0, "", err
	}
	var u struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(body, &u); err != nil {
		return 0, "", fmt.Errorf("parse GitLab user response: %w", err)
	}
	glAuthCache.setUser(acct.ID, token, u.ID, u.Username, usedMode)
	return u.ID, u.Username, nil
}

func (g *gitlabProvider) doGETHeadersOnce(ctx context.Context, reqURL string, headers map[string]string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := g.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, &httpStatusError{
			StatusCode: resp.StatusCode,
			Host:       req.Host,
			Body:       store.Redact(string(body)),
		}
	}
	return body, resp.Header.Clone(), nil
}

func (g *gitlabProvider) fetchMRsWithNextPage(ctx context.Context, acct store.GitAccount, token, reqURL string) ([]gitlabMRItem, string, error) {
	mode := g.preferredAuthMode(acct.ID, token)
	body, hdrs, err := g.doGETHeadersOnce(ctx, reqURL, gitlabHeadersForMode(token, mode))
	if err != nil && mode == gitlabAuthPrivateToken && isHTTPStatus(err, http.StatusUnauthorized) {
		bearerBody, bearerHdrs, bearerErr := g.doGETHeadersOnce(ctx, reqURL, gitlabHeadersForMode(token, gitlabAuthBearer))
		if bearerErr == nil {
			glAuthCache.setMode(acct.ID, token, gitlabAuthBearer)
			body, hdrs, err = bearerBody, bearerHdrs, nil
		} else {
			err = bearerErr
		}
	}
	if err != nil {
		return nil, "", err
	}
	var mrs []gitlabMRItem
	if err := json.Unmarshal(body, &mrs); err != nil {
		return nil, "", err
	}
	return mrs, strings.TrimSpace(hdrs.Get("X-Next-Page")), nil
}

func (g *gitlabProvider) fetchMRs(ctx context.Context, acct store.GitAccount, token, reqURL string) ([]gitlabMRItem, error) {
	body, _, err := g.doGETWithAuth(ctx, acct, token, reqURL)
	if err != nil {
		return nil, err
	}
	var mrs []gitlabMRItem
	if err := json.Unmarshal(body, &mrs); err != nil {
		return nil, err
	}
	return mrs, nil
}

func gitlabMRsToPullRequests(mrs []gitlabMRItem, accountID, scope string) []PullRequest {
	out := make([]PullRequest, 0, len(mrs))
	for _, mr := range mrs {
		ci := "unknown"
		if mr.HeadPipeline != nil {
			ci = mr.HeadPipeline.Status
		}
		repo := fmt.Sprintf("%d", mr.ProjectID)
		if mr.References.Full != "" {
			if idx := strings.Index(mr.References.Full, "!"); idx > 0 {
				repo = mr.References.Full[:idx]
			}
		}
		out = append(out, PullRequest{
			ID:         fmt.Sprintf("%s!%d", repo, mr.IID),
			Number:     mr.IID,
			Title:      mr.Title,
			Repo:       repo,
			Author:     mr.Author.Username,
			State:      mr.State,
			Draft:      mr.Draft,
			HeadBranch: mr.SourceBranch,
			BaseBranch: mr.TargetBranch,
			CIStatus:   ci,
			WebURL:     mr.WebURL,
			UpdatedAt:  mr.UpdatedAt,
			AccountID:  accountID,
			Provider:   "gitlab",
			Scope:      scope,
		})
	}
	return out
}

func (g *gitlabProvider) ListPRs(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return g.ListPRsPage(ctx, acct, token, scope, 1)
}

func (g *gitlabProvider) ListPRsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	items, _, err := g.ListPRsPageWithLimit(ctx, acct, token, scope, page, 30)
	return items, err
}

func (g *gitlabProvider) ListPRsPageWithLimit(ctx context.Context, acct store.GitAccount, token, scope string, page, limit int) ([]PullRequest, string, error) {
	if page < 1 {
		page = 1
	}
	limit = normalizeCursorLimit(limit)
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, "", err
	}
	normScope := normalizeScope(scope)

	var (
		mrs      []gitlabMRItem
		nextPage string
	)
	switch normScope {
	case "authored":
		u := fmt.Sprintf("%s/merge_requests?state=opened&per_page=%d&page=%d&scope=created_by_me", base, limit, page)
		mrs, nextPage, err = g.fetchMRsWithNextPage(ctx, acct, token, u)
		if err != nil {
			return nil, "", err
		}
	case "review":
		userID, _, uerr := g.currentUser(ctx, acct, token, base)
		if uerr != nil {
			return nil, "", uerr
		}
		var revMRs, assignedMRs []gitlabMRItem
		var revNext, assignedNext string
		var revErr, assignedErr error
		if userID > 0 {
			revURL := fmt.Sprintf("%s/merge_requests?state=opened&scope=all&reviewer_id=%d&per_page=%d&page=%d", base, userID, limit, page)
			revMRs, revNext, revErr = g.fetchMRsWithNextPage(ctx, acct, token, revURL)
		}
		assignedURL := fmt.Sprintf("%s/merge_requests?state=opened&scope=assigned_to_me&per_page=%d&page=%d", base, limit, page)
		assignedMRs, assignedNext, assignedErr = g.fetchMRsWithNextPage(ctx, acct, token, assignedURL)
		if revErr != nil && assignedErr != nil {
			return nil, "", revErr
		}
		if userID == 0 && assignedErr != nil {
			return nil, "", assignedErr
		}
		nextPage = firstNonEmpty(revNext, assignedNext)
		seen := make(map[string]struct{}, len(revMRs)+len(assignedMRs))
		dedup := make([]gitlabMRItem, 0, len(revMRs)+len(assignedMRs))
		addUnique := func(items []gitlabMRItem) {
			for _, mr := range items {
				key := fmt.Sprintf("%d!%d", mr.ProjectID, mr.IID)
				if mr.ProjectID == 0 && mr.ID != 0 {
					key = fmt.Sprintf("id:%d", mr.ID)
				}
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
				dedup = append(dedup, mr)
			}
		}
		addUnique(revMRs)
		addUnique(assignedMRs)
		mrs = dedup
	default: // "all"
		u := fmt.Sprintf("%s/merge_requests?state=opened&scope=all&per_page=%d&page=%d", base, limit, page)
		mrs, nextPage, err = g.fetchMRsWithNextPage(ctx, acct, token, u)
		if err != nil {
			return nil, "", err
		}
	}

	return gitlabMRsToPullRequests(mrs, acct.ID, normScope), nextPage, nil
}

func (g *gitlabProvider) GetDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	escRepo := url.PathEscape(repo)
	// Prefer GitLab 15.7+ /diffs endpoint; fall back to legacy /changes on HTTP 404.
	diffsURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/diffs", base, escRepo, number)
	if body, _, err := g.doGETWithAuth(ctx, acct, token, diffsURL); err == nil {
		var items []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Diff    string `json:"diff"`
		}
		if uerr := json.Unmarshal(body, &items); uerr != nil {
			return nil, uerr
		}
		out := make([]DiffFile, 0, len(items))
		for _, c := range items {
			out = append(out, DiffFile{Path: firstNonEmpty(c.NewPath, c.OldPath), Patch: c.Diff})
		}
		return out, nil
	} else if !isHTTPStatus(err, http.StatusNotFound) {
		return nil, err
	}

	changesURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/changes", base, escRepo, number)
	body, _, err := g.doGETWithAuth(ctx, acct, token, changesURL)
	if err != nil {
		return nil, err
	}
	var res struct {
		Changes []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Diff    string `json:"diff"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	out := make([]DiffFile, 0, len(res.Changes))
	for _, c := range res.Changes {
		out = append(out, DiffFile{Path: firstNonEmpty(c.NewPath, c.OldPath), Patch: c.Diff})
	}
	return out, nil
}
