package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/store"
)

func init() {
	_ = RegisterProvider("gitea", &giteaProvider{name: "gitea", client: newProviderClient()})
	_ = RegisterProvider("forgejo", &giteaProvider{name: "forgejo", client: newProviderClient()})
}

// giteaProvider implements Provider, PaginatedProvider, and ReviewWriter for Gitea and Forgejo instances.
// Auth uses "Authorization: token <PAT>".
type giteaProvider struct {
	name   string
	client *http.Client
}

func (g *giteaProvider) httpClient() *http.Client {
	if g.client != nil {
		return g.client
	}
	return newProviderClient()
}

func (g *giteaProvider) apiBase(acct store.GitAccount) (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(acct.BaseURL), "/")
	if raw == "" {
		return "", fmt.Errorf("%s requires a base URL", g.name)
	}
	validated, err := ValidateBaseURL(raw)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(strings.ToLower(validated), "/api/v1") {
		return validated, nil
	}
	return validated + "/api/v1", nil
}

func (g *giteaProvider) authHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization": "token " + token,
		"Accept":        "application/json",
		"User-Agent":    "dev0",
	}
}

func (g *giteaProvider) ListPRs(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return g.ListPRsPage(ctx, acct, token, scope, 1)
}

func (g *giteaProvider) ListPRsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	items, _, err := g.ListPRsPageWithLimit(ctx, acct, token, scope, page, defaultCursorLimit)
	return items, err
}

func (g *giteaProvider) ListPRsPageWithLimit(ctx context.Context, acct store.GitAccount, token, scope string, page, limit int) ([]PullRequest, string, error) {
	if page < 1 {
		page = 1
	}
	limit = normalizeCursorLimit(limit)
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, "", err
	}
	normScope := normalizeScope(scope)
	params := url.Values{}
	params.Set("type", "pulls")
	params.Set("state", "open")
	params.Set("limit", fmt.Sprintf("%d", limit))
	params.Set("page", fmt.Sprintf("%d", page))
	switch normScope {
	case "review":
		params.Set("review_requested", "true")
	case "authored":
		params.Set("created", "true")
	default: // "all" — return all accessible open PRs
	}
	reqURL := fmt.Sprintf("%s/repos/issues/search?%s", base, params.Encode())
	headers := g.authHeaders(token)
	client := g.httpClient()
	body, respHdr, err := doCachedGETWithHeaders(ctx, client, acct.ID, reqURL, headers)
	if err != nil {
		return nil, "", err
	}
	var items []struct {
		Number    int    `json:"number"`
		Title     string `json:"title"`
		State     string `json:"state"`
		HTMLURL   string `json:"html_url"`
		UpdatedAt string `json:"updated_at"`
		User      struct {
			Login string `json:"login"`
		} `json:"user"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		PullRequest *struct {
			Draft bool `json:"draft"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, "", fmt.Errorf("parse %s pull requests: %w", g.name, err)
	}
	out := make([]PullRequest, 0, len(items))
	for _, it := range items {
		repo := it.Repository.FullName
		draft := it.PullRequest != nil && it.PullRequest.Draft
		out = append(out, PullRequest{
			ID:        fmt.Sprintf("%s#%d", repo, it.Number),
			Number:    it.Number,
			Title:     it.Title,
			Repo:      repo,
			Author:    it.User.Login,
			State:     it.State,
			Draft:     draft,
			CIStatus:  "unknown",
			WebURL:    it.HTMLURL,
			UpdatedAt: it.UpdatedAt,
			AccountID: acct.ID,
			Provider:  g.name,
			Scope:     normScope,
		})
	}

	// Best-effort branch & commit status enrichment in a bounded worker pool.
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
					detailURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, pr.Repo, pr.Number)
					raw, derr := doCachedGET(ctx, client, acct.ID, detailURL, headers)
					if derr != nil {
						continue
					}
					var detail struct {
						Draft bool `json:"draft"`
						Head  struct {
							Ref string `json:"ref"`
							SHA string `json:"sha"`
						} `json:"head"`
						Base struct {
							Ref string `json:"ref"`
						} `json:"base"`
					}
					if json.Unmarshal(raw, &detail) != nil {
						continue
					}
					pr.Draft = pr.Draft || detail.Draft
					pr.HeadBranch = detail.Head.Ref
					pr.BaseBranch = detail.Base.Ref
					if detail.Head.SHA != "" {
						statusURL := fmt.Sprintf("%s/repos/%s/commits/%s/status", base, pr.Repo, url.PathEscape(detail.Head.SHA))
						if sraw, serr := doCachedGET(ctx, client, acct.ID, statusURL, headers); serr == nil {
							var status struct {
								State string `json:"state"`
							}
							if json.Unmarshal(sraw, &status) == nil {
								pr.CIStatus = giteaMapCIState(status.State)
							}
						}
					}
				}
			}()
		}
		wg.Wait()
	}
	nextCursor := ""
	if nextPage, ok := parseNextPageFromLinkHeader(respHdr.Get("Link")); ok {
		nextCursor = formatPageCursor(nextPage)
	} else if len(out) >= limit {
		nextCursor = formatPageCursor(page + 1)
	}
	return out, nextCursor, nil
}

func giteaMapCIState(state string) string {
	switch strings.ToLower(state) {
	case "success":
		return "success"
	case "failure", "error":
		return "failed"
	case "pending", "warning":
		return "pending"
	default:
		return "unknown"
	}
}

func (g *giteaProvider) GetDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return nil, fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return nil, err
	}
	headers := g.authHeaders(token)
	headers["Accept"] = "text/plain"
	reqURL := fmt.Sprintf("%s/repos/%s/pulls/%d.diff", base, repo, number)
	diffText, err := forgeDoGETText(ctx, g.httpClient(), reqURL, headers, forgeMaxBodyBytes, token, "read:repository")
	if err != nil {
		return nil, err
	}
	return forgeParseUnifiedDiff(diffText), nil
}

func (g *giteaProvider) Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	payload := map[string]string{
		"event": "APPROVED",
		"body":  strings.TrimSpace(body),
	}
	reqURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, g.httpClient(), http.MethodPost, reqURL, g.authHeaders(token), payload, token, "write:repository"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *giteaProvider) RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("request changes requires a non-empty review comment")
	}
	payload := map[string]string{
		"event": "REQUEST_CHANGES",
		"body":  trimmed,
	}
	reqURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, g.httpClient(), http.MethodPost, reqURL, g.authHeaders(token), payload, token, "write:repository"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *giteaProvider) PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("comment body must not be empty")
	}
	payload := map[string]string{"body": trimmed}
	reqURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, g.httpClient(), http.MethodPost, reqURL, g.authHeaders(token), payload, token, "write:issue"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *giteaProvider) MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	var doMethod string
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "merge":
		doMethod = "merge"
	case "squash":
		doMethod = "squash"
	case "rebase":
		doMethod = "rebase"
	default:
		return fmt.Errorf("unsupported %s merge method %q (use merge, squash, or rebase)", g.name, method)
	}
	payload := map[string]string{"Do": doMethod}
	reqURL := fmt.Sprintf("%s/repos/%s/pulls/%d/merge", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, g.httpClient(), http.MethodPost, reqURL, g.authHeaders(token), payload, token, "write:repository"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *giteaProvider) GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return "", err
	}
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return "", fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return "", err
	}
	headers := g.authHeaders(token)
	client := g.httpClient()

	detailURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	detailRaw, err := forgeDoGETText(ctx, client, detailURL, headers, forgeMaxBodyBytes, token, "read:repository")
	if err != nil {
		return "", err
	}
	var detail struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal([]byte(detailRaw), &detail); err != nil {
		return "", fmt.Errorf("parse %s pull request detail: %w", g.name, err)
	}
	if detail.Head.SHA == "" {
		return "No head commit SHA found for PR.", nil
	}

	statusURL := fmt.Sprintf("%s/repos/%s/commits/%s/status", base, repo, url.PathEscape(detail.Head.SHA))
	statusRaw, err := forgeDoGETText(ctx, client, statusURL, headers, forgeMaxLogBytes, token, "read:repository")
	if err != nil {
		return "", err
	}
	var status struct {
		State    string `json:"state"`
		Statuses []struct {
			Status      string `json:"status"`
			Context     string `json:"context"`
			Description string `json:"description"`
			TargetURL   string `json:"target_url"`
		} `json:"statuses"`
	}
	if err := json.Unmarshal([]byte(statusRaw), &status); err != nil {
		return "", fmt.Errorf("parse %s commit status: %w", g.name, err)
	}

	var sb strings.Builder
	if status.State != "" {
		fmt.Fprintf(&sb, "Combined status: %s\n", status.State)
	}
	for _, s := range status.Statuses {
		fmt.Fprintf(&sb, "[%s] %s", strings.ToUpper(s.Status), firstNonEmpty(s.Context, "check"))
		if s.Description != "" {
			fmt.Fprintf(&sb, ": %s", s.Description)
		}
		if s.TargetURL != "" {
			fmt.Fprintf(&sb, " — %s", s.TargetURL)
		}
		sb.WriteByte('\n')
	}

	// Best-effort Gitea/Forgejo Actions runs summary.
	runsURL := fmt.Sprintf("%s/repos/%s/actions/runs?head_sha=%s", base, repo, url.QueryEscape(detail.Head.SHA))
	if runsRaw, rerr := forgeDoGETText(ctx, client, runsURL, headers, forgeMaxLogBytes, token, "read:repository"); rerr == nil {
		var runs struct {
			WorkflowRuns []struct {
				RunNumber  int    `json:"run_number"`
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
				HTMLURL    string `json:"html_url"`
			} `json:"workflow_runs"`
		}
		if json.Unmarshal([]byte(runsRaw), &runs) == nil && len(runs.WorkflowRuns) > 0 {
			sb.WriteString("Action runs:\n")
			for _, run := range runs.WorkflowRuns {
				state := run.Status
				if run.Conclusion != "" {
					state = state + "/" + run.Conclusion
				}
				fmt.Fprintf(&sb, "[%s] %s (#%d)", strings.ToUpper(state), firstNonEmpty(run.Name, "workflow"), run.RunNumber)
				if run.HTMLURL != "" {
					fmt.Fprintf(&sb, " — %s", run.HTMLURL)
				}
				sb.WriteByte('\n')
			}
		}
	}

	if sb.Len() == 0 {
		return "No CI statuses or action runs reported.", nil
	}
	return forgeTruncate(sb.String(), forgeMaxLogBytes), nil
}
