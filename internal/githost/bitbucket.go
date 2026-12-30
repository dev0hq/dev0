package githost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	forgeMaxBodyBytes = 4 * 1024 * 1024
	forgeMaxLogBytes  = 256 * 1024
	forgeMaxErrBytes  = 512
)

func init() {
	_ = RegisterProvider("bitbucket", &bitbucketProvider{client: newProviderClient()})
}

// bitbucketProvider implements Provider, PaginatedProvider, and ReviewWriter for Bitbucket Cloud 2.0.
// Auth uses Bearer tokens (workspace/repository/project access tokens or OAuth tokens).
type bitbucketProvider struct {
	client *http.Client
}

func (b *bitbucketProvider) httpClient() *http.Client {
	if b.client != nil {
		return b.client
	}
	return newProviderClient()
}

func (b *bitbucketProvider) apiBase(acct store.GitAccount) (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(acct.BaseURL), "/")
	if raw == "" || strings.EqualFold(raw, "https://bitbucket.org") {
		return "https://api.bitbucket.org/2.0", nil
	}
	return ValidateBaseURL(raw)
}

func (b *bitbucketProvider) authHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/json",
		"User-Agent":    "dev0",
	}
}

func (b *bitbucketProvider) ListPRs(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return b.ListPRsPage(ctx, acct, token, scope, 1)
}

func (b *bitbucketProvider) ListPRsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	items, _, err := b.ListPRsPageWithLimit(ctx, acct, token, scope, page, defaultCursorLimit)
	return items, err
}

func (b *bitbucketProvider) ListPRsPageWithLimit(ctx context.Context, acct store.GitAccount, token, scope string, page, limit int) ([]PullRequest, string, error) {
	if page < 1 {
		page = 1
	}
	limit = normalizeCursorLimit(limit)
	base, err := b.apiBase(acct)
	if err != nil {
		return nil, "", err
	}
	headers := b.authHeaders(token)
	client := b.httpClient()

	userBody, err := doCachedGET(ctx, client, acct.ID, base+"/user", headers)
	if err != nil {
		return nil, "", err
	}
	var user struct {
		UUID      string `json:"uuid"`
		AccountID string `json:"account_id"`
		Username  string `json:"username"`
		Nickname  string `json:"nickname"`
	}
	if err := json.Unmarshal(userBody, &user); err != nil {
		return nil, "", fmt.Errorf("parse bitbucket user: %w", err)
	}
	userRef := firstNonEmpty(user.UUID, user.Username, user.Nickname, user.AccountID)
	if userRef == "" {
		return nil, "", fmt.Errorf("bitbucket user response missing identifier")
	}

	normScope := normalizeScope(scope)
	params := url.Values{}
	params.Set("state", "OPEN")
	params.Set("page", fmt.Sprintf("%d", page))
	params.Set("pagelen", fmt.Sprintf("%d", limit))
	switch normScope {
	case "review":
		switch {
		case user.UUID != "":
			params.Set("q", fmt.Sprintf(`reviewers.uuid="%s"`, user.UUID))
		case user.AccountID != "":
			params.Set("q", fmt.Sprintf(`reviewers.account_id="%s"`, user.AccountID))
		case user.Username != "":
			params.Set("q", fmt.Sprintf(`reviewers.username="%s"`, user.Username))
		}
	case "authored":
		switch {
		case user.UUID != "":
			params.Set("q", fmt.Sprintf(`author.uuid="%s"`, user.UUID))
		case user.AccountID != "":
			params.Set("q", fmt.Sprintf(`author.account_id="%s"`, user.AccountID))
		case user.Username != "":
			params.Set("q", fmt.Sprintf(`author.username="%s"`, user.Username))
		}
	default: // "all" — return every open PR involving/accessible to the user
	}

	reqURL := fmt.Sprintf("%s/pullrequests/%s?%s", base, url.PathEscape(userRef), params.Encode())
	body, err := doCachedGET(ctx, client, acct.ID, reqURL, headers)
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Next   string `json:"next"`
		Values []struct {
			ID        int    `json:"id"`
			Title     string `json:"title"`
			State     string `json:"state"`
			UpdatedOn string `json:"updated_on"`
			Author    struct {
				DisplayName string `json:"display_name"`
				Nickname    string `json:"nickname"`
				Username    string `json:"username"`
			} `json:"author"`
			Source struct {
				Branch struct {
					Name string `json:"name"`
				} `json:"branch"`
				Repository struct {
					FullName string `json:"full_name"`
				} `json:"repository"`
			} `json:"source"`
			Destination struct {
				Branch struct {
					Name string `json:"name"`
				} `json:"branch"`
				Repository struct {
					FullName string `json:"full_name"`
				} `json:"repository"`
			} `json:"destination"`
			Links struct {
				HTML struct {
					Href string `json:"href"`
				} `json:"html"`
			} `json:"links"`
		} `json:"values"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", fmt.Errorf("parse bitbucket pull requests: %w", err)
	}

	out := make([]PullRequest, 0, len(parsed.Values))
	for _, it := range parsed.Values {
		repo := firstNonEmpty(it.Destination.Repository.FullName, it.Source.Repository.FullName)
		out = append(out, PullRequest{
			ID:         fmt.Sprintf("%s#%d", repo, it.ID),
			Number:     it.ID,
			Title:      it.Title,
			Repo:       repo,
			Author:     firstNonEmpty(it.Author.Nickname, it.Author.Username, it.Author.DisplayName),
			State:      strings.ToLower(it.State),
			HeadBranch: it.Source.Branch.Name,
			BaseBranch: it.Destination.Branch.Name,
			CIStatus:   "unknown",
			WebURL:     it.Links.HTML.Href,
			UpdatedAt:  it.UpdatedOn,
			AccountID:  acct.ID,
			Provider:   "bitbucket",
			Scope:      normScope,
		})
	}

	// Best-effort CI status enrichment using a bounded worker pool.
	if len(out) > 0 {
		workers := min(len(out), 4)
		jobs := make(chan int, len(out))
		for i := range out {
			jobs <- i
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for i := range jobs {
					pr := &out[i]
					if _, _, rerr := forgeValidateRepo(pr.Repo); rerr != nil || pr.Number <= 0 {
						continue
					}
					statusURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/statuses", base, pr.Repo, pr.Number)
					raw, serr := doCachedGET(ctx, client, acct.ID, statusURL, headers)
					if serr != nil {
						continue
					}
					pr.CIStatus = bitbucketAggregateCI(raw)
				}
			}()
		}
		wg.Wait()
	}
	nextCursor := ""
	if strings.TrimSpace(parsed.Next) != "" {
		nextCursor = formatPageCursor(page + 1)
	}
	return out, nextCursor, nil
}

func bitbucketAggregateCI(raw []byte) string {
	var parsed struct {
		Values []struct {
			State string `json:"state"`
		} `json:"values"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.Values) == 0 {
		return "unknown"
	}
	hasPending := false
	hasSuccess := false
	for _, s := range parsed.Values {
		switch strings.ToUpper(s.State) {
		case "FAILED", "STOPPED":
			return "failed"
		case "INPROGRESS":
			hasPending = true
		case "SUCCESSFUL":
			hasSuccess = true
		}
	}
	if hasPending {
		return "pending"
	}
	if hasSuccess {
		return "success"
	}
	return "unknown"
}

func (b *bitbucketProvider) GetDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	base, err := b.apiBase(acct)
	if err != nil {
		return nil, err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return nil, fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return nil, err
	}
	headers := b.authHeaders(token)
	headers["Accept"] = "text/plain"
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/diff", base, repo, number)
	diffText, err := forgeDoGETText(ctx, b.httpClient(), reqURL, headers, forgeMaxBodyBytes, token, "pullrequest:read")
	if err != nil {
		return nil, err
	}
	return forgeParseUnifiedDiff(diffText), nil
}

func (b *bitbucketProvider) Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := b.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/approve", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, b.httpClient(), http.MethodPost, reqURL, b.authHeaders(token), nil, token, "pullrequest:write"); err != nil {
		return err
	}
	defer EvictAccount(acct.ID)
	if strings.TrimSpace(body) != "" {
		return b.postCommentNoEvict(ctx, base, token, repo, number, body)
	}
	return nil
}

func (b *bitbucketProvider) RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := b.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/request-changes", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, b.httpClient(), http.MethodPost, reqURL, b.authHeaders(token), nil, token, "pullrequest:write"); err != nil {
		return err
	}
	defer EvictAccount(acct.ID)
	if strings.TrimSpace(body) != "" {
		return b.postCommentNoEvict(ctx, base, token, repo, number, body)
	}
	return nil
}

func (b *bitbucketProvider) PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := b.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	if err := b.postCommentNoEvict(ctx, base, token, repo, number, body); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (b *bitbucketProvider) postCommentNoEvict(ctx context.Context, base, token, repo string, number int, body string) error {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("comment body must not be empty")
	}
	payload := map[string]any{
		"content": map[string]string{
			"raw": trimmed,
		},
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/comments", base, repo, number)
	_, _, err := forgeDoJSON(ctx, b.httpClient(), http.MethodPost, reqURL, b.authHeaders(token), payload, token, "pullrequest:write")
	return err
}

func (b *bitbucketProvider) MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	base, err := b.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	var strategy string
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "merge", "merge_commit":
		strategy = "merge_commit"
	case "squash":
		strategy = "squash"
	case "fast_forward", "fast-forward":
		strategy = "fast_forward"
	default:
		return fmt.Errorf("unsupported Bitbucket merge strategy %q (use merge_commit, squash, or fast_forward)", method)
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/merge", base, repo, number)
	payload := map[string]string{"merge_strategy": strategy}
	if _, _, err := forgeDoJSON(ctx, b.httpClient(), http.MethodPost, reqURL, b.authHeaders(token), payload, token, "pullrequest:write"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (b *bitbucketProvider) GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	base, err := b.apiBase(acct)
	if err != nil {
		return "", err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return "", fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return "", err
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/statuses", base, repo, number)
	raw, err := forgeDoGETText(ctx, b.httpClient(), reqURL, b.authHeaders(token), forgeMaxLogBytes, token, "pullrequest:read")
	if err != nil {
		return "", err
	}
	var parsed struct {
		Values []struct {
			State       string `json:"state"`
			Key         string `json:"key"`
			Name        string `json:"name"`
			Description string `json:"description"`
			URL         string `json:"url"`
		} `json:"values"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return "", fmt.Errorf("parse bitbucket CI statuses: %w", err)
	}
	if len(parsed.Values) == 0 {
		return "No CI build statuses reported.", nil
	}
	var sb strings.Builder
	for _, s := range parsed.Values {
		label := firstNonEmpty(s.Name, s.Key, "status")
		fmt.Fprintf(&sb, "[%s] %s", strings.ToUpper(s.State), label)
		if s.Description != "" {
			fmt.Fprintf(&sb, ": %s", s.Description)
		}
		if s.URL != "" {
			fmt.Fprintf(&sb, " — %s", s.URL)
		}
		sb.WriteByte('\n')
	}
	return forgeTruncate(sb.String(), forgeMaxLogBytes), nil
}

// --- Shared package-private helpers for multi-forge providers (prefixed forge* to avoid collisions) ---

func forgeValidatePRNumber(number int) error {
	if number <= 0 {
		return fmt.Errorf("invalid pull request number %d", number)
	}
	return nil
}

func forgeValidateRepo(repo string) (string, string, error) {
	if !githubRepoRe.MatchString(repo) {
		return "", "", fmt.Errorf("expected owner/repo format")
	}
	parts := strings.Split(repo, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return "", "", fmt.Errorf("path traversal segment is not allowed")
	}
	return parts[0], parts[1], nil
}

func forgeRedactErr(body, token string) string {
	out := store.Redact(body)
	if token != "" {
		out = strings.ReplaceAll(out, token, "[REDACTED]")
		b64 := base64.StdEncoding.EncodeToString([]byte(":" + token))
		out = strings.ReplaceAll(out, b64, "[REDACTED]")
	}
	return forgeTruncate(strings.TrimSpace(out), forgeMaxErrBytes)
}

func forgeTruncate(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n... (truncated)"
}

func forgeDoJSON(ctx context.Context, client *http.Client, method, reqURL string, headers map[string]string, payload any, token, scopeHint string) ([]byte, int, error) {
	var bodyReader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("encode request JSON: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if payload != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, forgeMaxBodyBytes))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, resp.StatusCode, fmt.Errorf("HTTP 403 from %s: missing required token scope (%s): %s", req.Host, scopeHint, forgeRedactErr(string(body), token))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, req.Host, forgeRedactErr(string(body), token))
	}
	return body, resp.StatusCode, nil
}

func forgeDoGETText(ctx context.Context, client *http.Client, reqURL string, headers map[string]string, maxBytes int64, token, scopeHint string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusForbidden {
		return "", fmt.Errorf("HTTP 403 from %s: missing required token scope (%s): %s", req.Host, scopeHint, forgeRedactErr(string(raw), token))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, req.Host, forgeRedactErr(string(raw), token))
	}
	return string(raw), nil
}

func forgeParseUnifiedDiff(raw string) []DiffFile {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.TrimSpace(raw) == "" {
		return []DiffFile{}
	}
	lines := strings.Split(raw, "\n")
	var files []DiffFile
	var curPath string
	var curPatch strings.Builder

	flush := func() {
		if curPath == "" && curPatch.Len() == 0 {
			return
		}
		files = append(files, DiffFile{
			Path:  curPath,
			Patch: strings.TrimRight(curPatch.String(), "\n"),
		})
		curPath = ""
		curPatch.Reset()
	}

	var oldPath, newPath string
	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flush()
			oldPath, newPath = forgeParseDiffGitHeader(line)
			curPath = forgeChooseDiffPath(oldPath, newPath)
			curPatch.WriteString(line)
			curPatch.WriteByte('\n')
			continue
		}
		if strings.HasPrefix(line, "--- ") {
			p := forgeTrimDiffPrefix(strings.TrimPrefix(line, "--- "), "a/")
			if p != "" {
				oldPath = p
			}
		} else if strings.HasPrefix(line, "+++ ") {
			p := forgeTrimDiffPrefix(strings.TrimPrefix(line, "+++ "), "b/")
			if p != "" {
				newPath = p
			}
			curPath = forgeChooseDiffPath(oldPath, newPath)
		}
		if curPath != "" || curPatch.Len() > 0 {
			curPatch.WriteString(line)
			curPatch.WriteByte('\n')
		}
	}
	flush()
	if files == nil {
		return []DiffFile{}
	}
	return files
}

func forgeParseDiffGitHeader(line string) (string, string) {
	rest := strings.TrimPrefix(line, "diff --git ")
	idx := strings.Index(rest, " b/")
	if idx > 0 {
		a := forgeTrimDiffPrefix(strings.TrimSpace(rest[:idx]), "a/")
		b := forgeTrimDiffPrefix(strings.TrimSpace(rest[idx+1:]), "b/")
		return a, b
	}
	parts := strings.Fields(rest)
	if len(parts) >= 2 {
		return forgeTrimDiffPrefix(parts[0], "a/"), forgeTrimDiffPrefix(parts[1], "b/")
	}
	return "", ""
}

func forgeTrimDiffPrefix(p, prefix string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, `"`)
	if p == "/dev/null" {
		return "/dev/null"
	}
	return strings.TrimPrefix(p, prefix)
}

func forgeChooseDiffPath(oldPath, newPath string) string {
	if newPath != "" && newPath != "/dev/null" {
		return newPath
	}
	if oldPath != "" && oldPath != "/dev/null" {
		return oldPath
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
