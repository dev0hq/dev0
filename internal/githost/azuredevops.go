package githost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/dev0hq/dev0/internal/store"
)

const adoAPIVersion = "api-version=7.1"

func init() {
	_ = RegisterProvider("azuredevops", &azureDevOpsProvider{client: newProviderClient()})
}

// azureDevOpsProvider implements Provider, PaginatedProvider, and ReviewWriter for Azure DevOps Services/Server.
// Auth uses HTTP Basic with an empty username and the PAT as password: base64(":<PAT>").
type azureDevOpsProvider struct {
	client *http.Client
}

func (a *azureDevOpsProvider) httpClient() *http.Client {
	if a.client != nil {
		return a.client
	}
	return newProviderClient()
}

func (a *azureDevOpsProvider) apiBase(acct store.GitAccount) (string, error) {
	raw := strings.TrimRight(strings.TrimSpace(acct.BaseURL), "/")
	if raw == "" {
		return "", fmt.Errorf("azuredevops requires a base URL (e.g. https://dev.azure.com/{org})")
	}
	validated, err := ValidateBaseURL(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(validated)
	if err != nil {
		return "", err
	}
	if strings.EqualFold(u.Hostname(), "dev.azure.com") && strings.Trim(u.Path, "/") == "" {
		return "", fmt.Errorf("azuredevops base URL must include organization (e.g. https://dev.azure.com/{org})")
	}
	return validated, nil
}

func (a *azureDevOpsProvider) authHeaders(token string) map[string]string {
	cred := base64.StdEncoding.EncodeToString([]byte(":" + token))
	return map[string]string{
		"Authorization": "Basic " + cred,
		"Accept":        "application/json",
		"User-Agent":    "dev0",
	}
}

func adoValidateRepo(repo string) (project, repoName string, err error) {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid Azure DevOps repository %q: expected project/repo format", repo)
	}
	for _, seg := range parts {
		if seg == "" || strings.TrimSpace(seg) != seg {
			return "", "", fmt.Errorf("invalid Azure DevOps repository %q: empty or padded segment", repo)
		}
		if seg == "." || seg == ".." || strings.ContainsAny(seg, `\%?#`) {
			return "", "", fmt.Errorf("invalid Azure DevOps repository %q: disallowed path character", repo)
		}
		for _, r := range seg {
			if unicode.IsControl(r) {
				return "", "", fmt.Errorf("invalid Azure DevOps repository %q: control character", repo)
			}
		}
	}
	return parts[0], parts[1], nil
}

func (a *azureDevOpsProvider) getCurrentUserID(ctx context.Context, base, accountID, token string) (string, error) {
	reqURL := base + "/_apis/connectionData?api-version=7.1-preview"
	body, err := doCachedGET(ctx, a.httpClient(), accountID, reqURL, a.authHeaders(token))
	if err != nil {
		return "", fmt.Errorf("resolve authenticated Azure DevOps user ID: %w", err)
	}
	var parsed struct {
		AuthenticatedUser struct {
			ID string `json:"id"`
		} `json:"authenticatedUser"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", fmt.Errorf("parse Azure DevOps connectionData: %w", err)
	}
	if parsed.AuthenticatedUser.ID == "" {
		return "", fmt.Errorf("azure devops connectionData missing authenticatedUser.id")
	}
	return parsed.AuthenticatedUser.ID, nil
}

func (a *azureDevOpsProvider) ListPRs(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return a.ListPRsPage(ctx, acct, token, scope, 1)
}

func (a *azureDevOpsProvider) ListPRsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	items, _, err := a.ListPRsPageWithLimit(ctx, acct, token, scope, page, defaultCursorLimit)
	return items, err
}

func (a *azureDevOpsProvider) ListPRsPageWithLimit(ctx context.Context, acct store.GitAccount, token, scope string, page, limit int) ([]PullRequest, string, error) {
	if page < 1 {
		page = 1
	}
	limit = normalizeCursorLimit(limit)
	base, err := a.apiBase(acct)
	if err != nil {
		return nil, "", err
	}
	params := url.Values{}
	params.Set("searchCriteria.status", "active")
	params.Set("$top", fmt.Sprintf("%d", limit))
	params.Set("$skip", fmt.Sprintf("%d", (page-1)*limit))
	params.Set("api-version", "7.1")

	normScope := normalizeScope(scope)
	switch normScope {
	case "review":
		if userID, uerr := a.getCurrentUserID(ctx, base, acct.ID, token); uerr == nil && userID != "" {
			params.Set("searchCriteria.reviewerId", userID)
		}
	case "authored":
		if userID, uerr := a.getCurrentUserID(ctx, base, acct.ID, token); uerr == nil && userID != "" {
			params.Set("searchCriteria.creatorId", userID)
		}
	default: // "all" — omit creator/reviewer filters to return all accessible active PRs
	}

	reqURL := fmt.Sprintf("%s/_apis/git/pullrequests?%s", base, params.Encode())
	body, respHdr, err := doCachedGETWithHeaders(ctx, a.httpClient(), acct.ID, reqURL, a.authHeaders(token))
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Value []struct {
			PullRequestID int    `json:"pullRequestId"`
			Title         string `json:"title"`
			Status        string `json:"status"`
			IsDraft       bool   `json:"isDraft"`
			SourceRefName string `json:"sourceRefName"`
			TargetRefName string `json:"targetRefName"`
			CreationDate  string `json:"creationDate"`
			CreatedBy     struct {
				DisplayName string `json:"displayName"`
				UniqueName  string `json:"uniqueName"`
			} `json:"createdBy"`
			Repository struct {
				Name    string `json:"name"`
				WebURL  string `json:"webUrl"`
				Project struct {
					Name string `json:"name"`
				} `json:"project"`
			} `json:"repository"`
		} `json:"value"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, "", fmt.Errorf("parse Azure DevOps pull requests: %w", err)
	}
	out := make([]PullRequest, 0, len(parsed.Value))
	for _, it := range parsed.Value {
		repo := it.Repository.Name
		if it.Repository.Project.Name != "" {
			repo = it.Repository.Project.Name + "/" + it.Repository.Name
		}
		webURL := ""
		if it.Repository.WebURL != "" {
			webURL = fmt.Sprintf("%s/pullrequest/%d", strings.TrimRight(it.Repository.WebURL, "/"), it.PullRequestID)
		}
		out = append(out, PullRequest{
			ID:         fmt.Sprintf("%s#%d", repo, it.PullRequestID),
			Number:     it.PullRequestID,
			Title:      it.Title,
			Repo:       repo,
			Author:     firstNonEmpty(it.CreatedBy.DisplayName, it.CreatedBy.UniqueName),
			State:      strings.ToLower(it.Status),
			Draft:      it.IsDraft,
			HeadBranch: strings.TrimPrefix(it.SourceRefName, "refs/heads/"),
			BaseBranch: strings.TrimPrefix(it.TargetRefName, "refs/heads/"),
			CIStatus:   "unknown",
			WebURL:     webURL,
			UpdatedAt:  it.CreationDate,
			AccountID:  acct.ID,
			Provider:   "azuredevops",
			Scope:      normScope,
		})
	}
	nextCursor := ""
	if strings.TrimSpace(respHdr.Get("X-Ms-Continuationtoken")) != "" || len(out) >= limit {
		nextCursor = formatPageCursor(page + 1)
	}
	return out, nextCursor, nil
}

func (a *azureDevOpsProvider) GetDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	base, err := a.apiBase(acct)
	if err != nil {
		return nil, err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return nil, err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return nil, err
	}
	headers := a.authHeaders(token)
	client := a.httpClient()
	prBase := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d", base, url.PathEscape(proj), url.PathEscape(repoName), number)

	iterRaw, err := forgeDoGETText(ctx, client, prBase+"/iterations?"+adoAPIVersion, headers, forgeMaxBodyBytes, token, "Code (Read)")
	if err != nil {
		return nil, err
	}
	var iters struct {
		Value []struct {
			ID int `json:"id"`
		} `json:"value"`
	}
	if err := json.Unmarshal([]byte(iterRaw), &iters); err != nil {
		return nil, fmt.Errorf("parse Azure DevOps PR iterations: %w", err)
	}
	if len(iters.Value) == 0 {
		return []DiffFile{}, nil
	}
	latestID := iters.Value[0].ID
	for _, it := range iters.Value[1:] {
		if it.ID > latestID {
			latestID = it.ID
		}
	}

	changesURL := fmt.Sprintf("%s/iterations/%d/changes?%s", prBase, latestID, adoAPIVersion)
	changesRaw, err := forgeDoGETText(ctx, client, changesURL, headers, forgeMaxBodyBytes, token, "Code (Read)")
	if err != nil {
		return nil, err
	}
	var changes struct {
		ChangeEntries []struct {
			ChangeType   string `json:"changeType"`
			OriginalPath string `json:"originalPath"`
			Item         struct {
				Path string `json:"path"`
			} `json:"item"`
		} `json:"changeEntries"`
	}
	if err := json.Unmarshal([]byte(changesRaw), &changes); err != nil {
		return nil, fmt.Errorf("parse Azure DevOps PR changes: %w", err)
	}
	out := make([]DiffFile, 0, len(changes.ChangeEntries))
	for _, c := range changes.ChangeEntries {
		p := strings.TrimPrefix(firstNonEmpty(c.Item.Path, c.OriginalPath), "/")
		if p == "" {
			continue
		}
		patch := fmt.Sprintf("@@ %s: %s @@", firstNonEmpty(c.ChangeType, "edit"), p)
		if c.OriginalPath != "" && c.OriginalPath != c.Item.Path {
			patch = fmt.Sprintf("@@ %s: %s -> %s @@", firstNonEmpty(c.ChangeType, "rename"), strings.TrimPrefix(c.OriginalPath, "/"), p)
		}
		out = append(out, DiffFile{
			Path:  p,
			Patch: patch,
		})
	}
	return out, nil
}

func (a *azureDevOpsProvider) setVote(ctx context.Context, base, accountID, token, proj, repoName string, number, vote int) error {
	reviewerID, err := a.getCurrentUserID(ctx, base, accountID, token)
	if err != nil {
		return err
	}
	reqURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d/reviewers/%s?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, url.PathEscape(reviewerID), adoAPIVersion)
	payload := map[string]int{"vote": vote}
	_, _, err = forgeDoJSON(ctx, a.httpClient(), http.MethodPut, reqURL, a.authHeaders(token), payload, token, "Code (Read & write)")
	return err
}

func (a *azureDevOpsProvider) postThreadNoEvict(ctx context.Context, base, token, proj, repoName string, number int, body string) error {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("comment body must not be empty")
	}
	reqURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d/threads?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, adoAPIVersion)
	payload := map[string]any{
		"comments": []map[string]any{
			{
				"parentCommentId": 0,
				"content":         trimmed,
				"commentType":     1,
			},
		},
		"status": 1,
	}
	_, _, err := forgeDoJSON(ctx, a.httpClient(), http.MethodPost, reqURL, a.authHeaders(token), payload, token, "Pull Request Threads (Read & write)")
	return err
}

func (a *azureDevOpsProvider) Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := a.apiBase(acct)
	if err != nil {
		return err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	if err := a.setVote(ctx, base, acct.ID, token, proj, repoName, number, 10); err != nil {
		return err
	}
	defer EvictAccount(acct.ID)
	if strings.TrimSpace(body) != "" {
		return a.postThreadNoEvict(ctx, base, token, proj, repoName, number, body)
	}
	return nil
}

func (a *azureDevOpsProvider) RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := a.apiBase(acct)
	if err != nil {
		return err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("request changes requires a non-empty review comment")
	}
	if err := a.setVote(ctx, base, acct.ID, token, proj, repoName, number, -5); err != nil {
		return err
	}
	defer EvictAccount(acct.ID)
	return a.postThreadNoEvict(ctx, base, token, proj, repoName, number, body)
}

func (a *azureDevOpsProvider) PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	base, err := a.apiBase(acct)
	if err != nil {
		return err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	if err := a.postThreadNoEvict(ctx, base, token, proj, repoName, number, body); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (a *azureDevOpsProvider) MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	base, err := a.apiBase(acct)
	if err != nil {
		return err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return err
	}
	var strategy string
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "", "merge", "nofastforward":
		strategy = "noFastForward"
	case "squash":
		strategy = "squash"
	case "rebase":
		strategy = "rebase"
	case "rebasemerge":
		strategy = "rebaseMerge"
	default:
		return fmt.Errorf("unsupported Azure DevOps merge strategy %q (use noFastForward, squash, rebase, or rebaseMerge)", method)
	}
	prURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, adoAPIVersion)
	headers := a.authHeaders(token)
	client := a.httpClient()
	detailRaw, err := forgeDoGETText(ctx, client, prURL, headers, forgeMaxBodyBytes, token, "Code (Read & write)")
	if err != nil {
		return err
	}
	var detail struct {
		LastMergeSourceCommit struct {
			CommitID string `json:"commitId"`
		} `json:"lastMergeSourceCommit"`
	}
	if err := json.Unmarshal([]byte(detailRaw), &detail); err != nil {
		return fmt.Errorf("parse Azure DevOps PR detail: %w", err)
	}
	if detail.LastMergeSourceCommit.CommitID == "" {
		return fmt.Errorf("azure devops PR #%d missing lastMergeSourceCommit.commitId", number)
	}
	payload := map[string]any{
		"status": "completed",
		"lastMergeSourceCommit": map[string]string{
			"commitId": detail.LastMergeSourceCommit.CommitID,
		},
		"completionOptions": map[string]string{
			"mergeStrategy": strategy,
		},
	}
	if _, _, err := forgeDoJSON(ctx, client, http.MethodPatch, prURL, headers, payload, token, "Code (Read & write)"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (a *azureDevOpsProvider) GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	base, err := a.apiBase(acct)
	if err != nil {
		return "", err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return "", err
	}
	if err := forgeValidatePRNumber(number); err != nil {
		return "", err
	}
	reqURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d/statuses?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, adoAPIVersion)
	raw, err := forgeDoGETText(ctx, a.httpClient(), reqURL, a.authHeaders(token), forgeMaxLogBytes, token, "Code (Read)")
	if err != nil {
		return "", err
	}
	var parsed struct {
		Value []struct {
			State       string `json:"state"`
			Description string `json:"description"`
			TargetURL   string `json:"targetUrl"`
			Context     struct {
				Name  string `json:"name"`
				Genre string `json:"genre"`
			} `json:"context"`
		} `json:"value"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return "", fmt.Errorf("parse Azure DevOps PR statuses: %w", err)
	}
	if len(parsed.Value) == 0 {
		return "No CI statuses or policy evaluations reported.", nil
	}
	var sb strings.Builder
	for _, s := range parsed.Value {
		ctxName := firstNonEmpty(s.Context.Name, "status")
		if s.Context.Genre != "" {
			ctxName = s.Context.Genre + "/" + ctxName
		}
		fmt.Fprintf(&sb, "[%s] %s", strings.ToUpper(s.State), ctxName)
		if s.Description != "" {
			fmt.Fprintf(&sb, ": %s", s.Description)
		}
		if s.TargetURL != "" {
			fmt.Fprintf(&sb, " — %s", s.TargetURL)
		}
		sb.WriteByte('\n')
	}
	return forgeTruncate(sb.String(), forgeMaxLogBytes), nil
}
