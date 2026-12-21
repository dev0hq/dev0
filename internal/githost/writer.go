package githost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxCILogBytes     = 1 << 20 // 1 MiB
	maxWriteRespBytes = 1 << 20 // 1 MiB
	maxErrMsgLen      = 320
	maxCILogJobs      = 5
	ciTruncateSuffix  = "\n... (truncated at 1 MiB)"
)

var (
	_ ReviewWriter = (*githubProvider)(nil)
	_ ReviewWriter = (*gitlabProvider)(nil)
)

// GetReviewCapabilities reports which interactive review actions a Git account's provider supports.
func GetReviewCapabilities(acct store.GitAccount) ReviewCapabilities {
	provider := strings.ToLower(strings.TrimSpace(acct.Provider))
	p, ok := providers.Get(provider)
	if !ok {
		return ReviewCapabilities{
			Notes: fmt.Sprintf("Unsupported git provider %q.", acct.Provider),
		}
	}
	if _, ok := p.(ReviewWriter); !ok {
		return ReviewCapabilities{
			Notes: fmt.Sprintf("Provider %q is read-only.", acct.Provider),
		}
	}
	caps := ReviewCapabilities{
		CanApprove:        true,
		CanRequestChanges: true,
		CanComment:        true,
		CanMerge:          true,
		CanViewCILogs:     true,
	}
	if provider == "gitlab" {
		caps.Notes = "GitLab CE lacks a formal request-changes state; Request Changes posts a prefixed MR note."
	}
	return caps
}

func lookupWriter(providerName string) (ReviewWriter, error) {
	key := strings.ToLower(strings.TrimSpace(providerName))
	p, ok := providers.Get(key)
	if !ok {
		return nil, fmt.Errorf("unsupported git provider %q", providerName)
	}
	w, ok := p.(ReviewWriter)
	if !ok {
		return nil, fmt.Errorf("git provider %q does not support interactive review actions", providerName)
	}
	return w, nil
}

// ApprovePR submits an approval for a PR/MR and evicts the account's ETag cache on success.
func ApprovePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	w, err := lookupWriter(acct.Provider)
	if err != nil {
		return err
	}
	return w.Approve(ctx, acct, token, repo, number, body)
}

// RequestChangesPR requests changes on a PR/MR and evicts the account's ETag cache on success.
func RequestChangesPR(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("a comment is required to request changes")
	}
	w, err := lookupWriter(acct.Provider)
	if err != nil {
		return err
	}
	return w.RequestChanges(ctx, acct, token, repo, number, body)
}

// PostPRComment posts a general comment on a PR/MR and evicts the account's ETag cache on success.
func PostPRComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	w, err := lookupWriter(acct.Provider)
	if err != nil {
		return err
	}
	return w.PostComment(ctx, acct, token, repo, number, body)
}

// MergePR merges a PR/MR using the specified method ("", "merge", "squash", "rebase")
// and evicts the account's ETag cache on success.
func MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if _, err := validateMergeMethod(method); err != nil {
		return err
	}
	w, err := lookupWriter(acct.Provider)
	if err != nil {
		return err
	}
	return w.MergePR(ctx, acct, token, repo, number, method)
}

// GetPRChecksLogs fetches bounded (<= 1 MiB) CI check/job logs for a PR/MR.
func GetPRChecksLogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	if err := validatePRNumber(number); err != nil {
		return "", err
	}
	w, err := lookupWriter(acct.Provider)
	if err != nil {
		return "", err
	}
	return w.GetCILogs(ctx, acct, token, repo, number)
}

func validatePRNumber(number int) error {
	if number <= 0 {
		return fmt.Errorf("PR/MR number must be positive (got %d)", number)
	}
	return nil
}

func validateMergeMethod(method string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	switch m {
	case "", "merge", "squash", "rebase":
		return m, nil
	default:
		return "", fmt.Errorf("unsupported merge method %q (allowed: merge, squash, rebase)", method)
	}
}

func validateGitHubRepo(repo string) error {
	if !githubRepoRe.MatchString(repo) {
		return fmt.Errorf("invalid GitHub repository %q", repo)
	}
	parts := strings.Split(repo, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return fmt.Errorf("invalid GitHub repository %q", repo)
	}
	return nil
}

func validateGitLabRepo(repo string) error {
	trimmed := strings.TrimSpace(repo)
	if trimmed == "" {
		return fmt.Errorf("invalid GitLab repository %q", repo)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." || seg == "." {
			return fmt.Errorf("invalid GitLab repository %q", repo)
		}
	}
	return nil
}

func requiredScopeFor(provider, action string) string {
	switch strings.ToLower(provider) {
	case "github":
		switch action {
		case "merge":
			return "repo (classic) or fine-grained Pull requests: Read & write + Contents: Read & write"
		case "ci_logs":
			return "repo (classic) or fine-grained Actions: Read + Checks: Read"
		default:
			return "repo (classic) or fine-grained Pull requests: Read & write"
		}
	case "gitlab":
		if action == "ci_logs" {
			return "read_api (or api)"
		}
		return "api"
	default:
		return ""
	}
}

func sanitizeErrorText(token, raw string) string {
	s := strings.TrimSpace(raw)
	if token != "" && strings.Contains(s, token) {
		s = strings.ReplaceAll(s, token, "[REDACTED]")
	}
	s = store.Redact(s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxErrMsgLen {
		s = s[:maxErrMsgLen] + "..."
	}
	return s
}

func extractAPIError(raw []byte, token string) string {
	var parsed struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &parsed) == nil {
		if strings.TrimSpace(parsed.Message) != "" {
			return sanitizeErrorText(token, parsed.Message)
		}
		if s, ok := parsed.Error.(string); ok && strings.TrimSpace(s) != "" {
			return sanitizeErrorText(token, s)
		}
	}
	return sanitizeErrorText(token, string(raw))
}

func formatHTTPError(provider, action string, status int, raw []byte, token string) error {
	msg := extractAPIError(raw, token)
	if status == http.StatusForbidden {
		return NewScopeError(provider, action, status, requiredScopeFor(provider, action), msg)
	}
	if msg != "" {
		return fmt.Errorf("HTTP %d %s failed for %s: %s", status, action, provider, msg)
	}
	return fmt.Errorf("HTTP %d %s failed for %s", status, action, provider)
}

func doJSONRequest(
	ctx context.Context,
	client *http.Client,
	method, reqURL string,
	headers map[string]string,
	payload any,
	provider, action, token string,
) ([]byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		buf, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal %s payload: %w", action, err)
		}
		bodyReader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, sanitizeNetErr(token, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxWriteRespBytes))
	if err != nil {
		return nil, sanitizeNetErr(token, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, formatHTTPError(provider, action, resp.StatusCode, raw, token)
	}
	return raw, nil
}

func sanitizeNetErr(token string, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if token != "" && strings.Contains(msg, token) {
		return errors.New(strings.ReplaceAll(msg, token, "[REDACTED]"))
	}
	return errors.New(store.Redact(msg))
}

func doBoundedGET(
	ctx context.Context,
	client *http.Client,
	reqURL string,
	headers map[string]string,
	maxBytes int64,
	provider, action, token string,
) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, false, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, sanitizeNetErr(token, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, false, sanitizeNetErr(token, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, formatHTTPError(provider, action, resp.StatusCode, raw, token)
	}
	if int64(len(raw)) > maxBytes {
		return raw[:maxBytes], true, nil
	}
	return raw, false, nil
}

// doGitHubJobLogGET fetches a GitHub Actions job log while preserving netguard SSRF protection
// and stripping auth headers before following any cross-origin redirect to signed blob storage.
func doGitHubJobLogGET(ctx context.Context, client *http.Client, reqURL string, headers map[string]string, maxBytes int64, token string) ([]byte, bool, error) {
	noRedirectClient := *client
	noRedirectClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, false, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return nil, false, sanitizeNetErr(token, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return nil, false, fmt.Errorf("HTTP %d ci_logs redirect missing Location header", resp.StatusCode)
		}
		targetURL, perr := req.URL.Parse(loc)
		if perr != nil {
			return nil, false, fmt.Errorf("invalid ci_logs redirect URL")
		}
		if strings.EqualFold(req.URL.Scheme, "https") && !strings.EqualFold(targetURL.Scheme, "https") {
			return nil, false, fmt.Errorf("refusing HTTPS to %s redirect for ci_logs", targetURL.Scheme)
		}
		if !strings.EqualFold(targetURL.Scheme, "https") && !strings.EqualFold(targetURL.Scheme, "http") {
			return nil, false, fmt.Errorf("refusing %s redirect for ci_logs", targetURL.Scheme)
		}
		if strings.EqualFold(targetURL.Scheme, "http") && !isLoopbackHost(targetURL.Hostname()) {
			return nil, false, fmt.Errorf("refusing non-loopback HTTP redirect for ci_logs")
		}
		// Fetch redirected signed log URL without forwarding Authorization or PRIVATE-TOKEN.
		targetHeaders := map[string]string{"User-Agent": "dev0"}
		if strings.EqualFold(targetURL.Scheme, req.URL.Scheme) && strings.EqualFold(targetURL.Host, req.URL.Host) {
			targetHeaders = headers
		}
		return doBoundedGET(ctx, &noRedirectClient, targetURL.String(), targetHeaders, maxBytes, "github", "ci_logs", token)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, false, sanitizeNetErr(token, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, formatHTTPError("github", "ci_logs", resp.StatusCode, raw, token)
	}
	if int64(len(raw)) > maxBytes {
		return raw[:maxBytes], true, nil
	}
	return raw, false, nil
}

func appendBounded(sb *strings.Builder, text string, truncated *bool) {
	if *truncated || text == "" {
		return
	}
	limit := maxCILogBytes - len(ciTruncateSuffix)
	remaining := limit - sb.Len()
	if remaining <= 0 {
		*truncated = true
		return
	}
	if len(text) > remaining {
		sb.WriteString(text[:remaining])
		*truncated = true
		return
	}
	sb.WriteString(text)
}

func finalizeCILogs(sb *strings.Builder, truncated bool) string {
	out := sb.String()
	if truncated {
		limit := maxCILogBytes - len(ciTruncateSuffix)
		if len(out) > limit {
			out = out[:limit]
		}
		out += ciTruncateSuffix
	}
	if strings.TrimSpace(out) == "" {
		return "No CI check runs or pipeline logs found for this PR/MR."
	}
	return out
}

func githubHeaders(token string) map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/vnd.github+json",
		"User-Agent":    "dev0",
	}
}

func (g *githubProvider) Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	payload := map[string]string{"event": "APPROVE"}
	if trimmed := strings.TrimSpace(body); trimmed != "" {
		payload["body"] = trimmed
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPost, u, githubHeaders(token), payload, "github", "approve", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *githubProvider) RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("a comment is required to request changes")
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	payload := map[string]string{
		"event": "REQUEST_CHANGES",
		"body":  trimmed,
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPost, u, githubHeaders(token), payload, "github", "request_changes", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *githubProvider) PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	payload := map[string]string{"body": trimmed}
	u := fmt.Sprintf("%s/repos/%s/issues/%d/comments", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPost, u, githubHeaders(token), payload, "github", "comment", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *githubProvider) MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	m, err := validateMergeMethod(method)
	if err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	payload := map[string]string{}
	if m != "" {
		payload["merge_method"] = m
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/merge", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPut, u, githubHeaders(token), payload, "github", "merge", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *githubProvider) GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	if err := validatePRNumber(number); err != nil {
		return "", err
	}
	if err := validateGitHubRepo(repo); err != nil {
		return "", err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return "", err
	}
	headers := githubHeaders(token)

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prRaw, _, err := doBoundedGET(ctx, g.client, prURL, headers, maxWriteRespBytes, "github", "ci_logs", token)
	if err != nil {
		return "", err
	}
	var prDetail struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(prRaw, &prDetail); err != nil {
		return "", fmt.Errorf("parse GitHub PR detail: %w", err)
	}
	sha := strings.TrimSpace(prDetail.Head.SHA)
	if sha == "" {
		return "No head commit SHA found for this pull request.", nil
	}

	var sb strings.Builder
	truncated := false
	var firstScopeErr *ScopeError

	// 1. Check runs summary.
	checksURL := fmt.Sprintf("%s/repos/%s/commits/%s/check-runs?per_page=30", base, repo, url.PathEscape(sha))
	checksRaw, _, checksErr := doBoundedGET(ctx, g.client, checksURL, headers, maxWriteRespBytes, "github", "ci_logs", token)
	if checksErr != nil {
		var se *ScopeError
		if errors.As(checksErr, &se) {
			firstScopeErr = se
		}
	} else {
		var checksResp struct {
			CheckRuns []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
				Output     struct {
					Title   string `json:"title"`
					Summary string `json:"summary"`
					Text    string `json:"text"`
				} `json:"output"`
			} `json:"check_runs"`
		}
		if json.Unmarshal(checksRaw, &checksResp) == nil && len(checksResp.CheckRuns) > 0 {
			appendBounded(&sb, fmt.Sprintf("=== Check Runs (%d) for %s ===\n", len(checksResp.CheckRuns), sha), &truncated)
			for _, cr := range checksResp.CheckRuns {
				state := cr.Conclusion
				if state == "" {
					state = cr.Status
				}
				appendBounded(&sb, fmt.Sprintf("- %s: %s\n", cr.Name, state), &truncated)
				if cr.Output.Title != "" {
					appendBounded(&sb, fmt.Sprintf("  %s\n", strings.TrimSpace(cr.Output.Title)), &truncated)
				}
				if cr.Output.Summary != "" {
					appendBounded(&sb, fmt.Sprintf("  %s\n", strings.TrimSpace(cr.Output.Summary)), &truncated)
				}
				if cr.Output.Text != "" {
					appendBounded(&sb, fmt.Sprintf("%s\n", strings.TrimSpace(cr.Output.Text)), &truncated)
				}
			}
			appendBounded(&sb, "\n", &truncated)
		}
	}

	// 2. GitHub Actions workflow runs and job logs.
	runsURL := fmt.Sprintf("%s/repos/%s/actions/runs?head_sha=%s&per_page=5", base, repo, url.QueryEscape(sha))
	runsRaw, _, runsErr := doBoundedGET(ctx, g.client, runsURL, headers, maxWriteRespBytes, "github", "ci_logs", token)
	if runsErr != nil {
		var se *ScopeError
		if errors.As(runsErr, &se) {
			if firstScopeErr == nil {
				firstScopeErr = se
			}
		} else if sb.Len() == 0 && firstScopeErr == nil {
			return "", runsErr
		}
	} else {
		var runsResp struct {
			WorkflowRuns []struct {
				ID         int64  `json:"id"`
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"workflow_runs"`
		}
		if json.Unmarshal(runsRaw, &runsResp) == nil && len(runsResp.WorkflowRuns) > 0 {
			run := runsResp.WorkflowRuns[0]
			jobsURL := fmt.Sprintf("%s/repos/%s/actions/runs/%d/jobs?per_page=20", base, repo, run.ID)
			jobsRaw, _, jobsErr := doBoundedGET(ctx, g.client, jobsURL, headers, maxWriteRespBytes, "github", "ci_logs", token)
			if jobsErr != nil {
				var se *ScopeError
				if errors.As(jobsErr, &se) && firstScopeErr == nil {
					firstScopeErr = se
				}
			} else {
				var jobsResp struct {
					Jobs []struct {
						ID         int64  `json:"id"`
						Name       string `json:"name"`
						Status     string `json:"status"`
						Conclusion string `json:"conclusion"`
					} `json:"jobs"`
				}
				if json.Unmarshal(jobsRaw, &jobsResp) == nil && len(jobsResp.Jobs) > 0 {
					// Prioritize failed jobs first.
					ordered := make([]struct {
						ID         int64  `json:"id"`
						Name       string `json:"name"`
						Status     string `json:"status"`
						Conclusion string `json:"conclusion"`
					}, 0, len(jobsResp.Jobs))
					for _, j := range jobsResp.Jobs {
						if j.Conclusion == "failure" || j.Conclusion == "cancelled" || j.Conclusion == "timed_out" {
							ordered = append(ordered, j)
						}
					}
					for _, j := range jobsResp.Jobs {
						if j.Conclusion != "failure" && j.Conclusion != "cancelled" && j.Conclusion != "timed_out" {
							ordered = append(ordered, j)
						}
					}
					if len(ordered) > maxCILogJobs {
						ordered = ordered[:maxCILogJobs]
					}
					for _, j := range ordered {
						if truncated {
							break
						}
						state := j.Conclusion
						if state == "" {
							state = j.Status
						}
						appendBounded(&sb, fmt.Sprintf("=== Actions Job: %s (%s) ===\n", j.Name, state), &truncated)
						remaining := int64(maxCILogBytes - len(ciTruncateSuffix) - sb.Len())
						if remaining <= 0 {
							truncated = true
							break
						}
						logURL := fmt.Sprintf("%s/repos/%s/actions/jobs/%d/logs", base, repo, j.ID)
						logRaw, logTrunc, lerr := doGitHubJobLogGET(ctx, g.client, logURL, headers, remaining, token)
						if lerr != nil {
							var se *ScopeError
							if errors.As(lerr, &se) {
								return "", se
							}
							appendBounded(&sb, fmt.Sprintf("(log unavailable: %s)\n\n", sanitizeErrorText(token, lerr.Error())), &truncated)
							continue
						}
						sb.Write(logRaw)
						if logTrunc {
							truncated = true
							break
						}
						if len(logRaw) > 0 && logRaw[len(logRaw)-1] != '\n' {
							appendBounded(&sb, "\n", &truncated)
						}
						appendBounded(&sb, "\n", &truncated)
					}
				}
			}
		}
	}

	if sb.Len() == 0 && firstScopeErr != nil {
		return "", firstScopeErr
	}
	return finalizeCILogs(&sb, truncated), nil
}

func (g *gitlabProvider) doJSONWithAuth(ctx context.Context, acct store.GitAccount, token, method, reqURL string, payload any, action string) ([]byte, error) {
	mode := g.preferredAuthMode(acct.ID, token)
	raw, err := doJSONRequest(ctx, g.httpClient(), method, reqURL, gitlabHeadersForMode(token, mode), payload, "gitlab", action, token)
	if err == nil {
		return raw, nil
	}
	if mode == gitlabAuthPrivateToken && isHTTPStatus(err, http.StatusUnauthorized) {
		bearerRaw, bearerErr := doJSONRequest(ctx, g.httpClient(), method, reqURL, gitlabHeadersForMode(token, gitlabAuthBearer), payload, "gitlab", action, token)
		if bearerErr == nil {
			glAuthCache.setMode(acct.ID, token, gitlabAuthBearer)
			return bearerRaw, nil
		}
		return nil, bearerErr
	}
	return nil, err
}

func (g *gitlabProvider) doBoundedGETWithAuth(ctx context.Context, acct store.GitAccount, token, reqURL string, maxBytes int64, action string) ([]byte, bool, error) {
	mode := g.preferredAuthMode(acct.ID, token)
	raw, trunc, err := doBoundedGET(ctx, g.httpClient(), reqURL, gitlabHeadersForMode(token, mode), maxBytes, "gitlab", action, token)
	if err == nil {
		return raw, trunc, nil
	}
	if mode == gitlabAuthPrivateToken && isHTTPStatus(err, http.StatusUnauthorized) {
		bearerRaw, bearerTrunc, bearerErr := doBoundedGET(ctx, g.httpClient(), reqURL, gitlabHeadersForMode(token, gitlabAuthBearer), maxBytes, "gitlab", action, token)
		if bearerErr == nil {
			glAuthCache.setMode(acct.ID, token, gitlabAuthBearer)
			return bearerRaw, bearerTrunc, nil
		}
		return nil, bearerTrunc, bearerErr
	}
	return nil, trunc, err
}

func (g *gitlabProvider) Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/approve", base, url.PathEscape(repo), number)
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPost, u, map[string]any{}, "approve"); err != nil {
		return err
	}
	defer EvictAccount(acct.ID)
	if trimmed := strings.TrimSpace(body); trimmed != "" {
		noteURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", base, url.PathEscape(repo), number)
		if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPost, noteURL, map[string]string{"body": trimmed}, "comment"); err != nil {
			return fmt.Errorf("MR approved, but posting comment failed: %w", err)
		}
	}
	return nil
}

// RequestChanges posts a clearly prefixed MR note because GitLab CE lacks a formal
// "request changes" review state in its universal v4 merge_requests API.
func (g *gitlabProvider) RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("a comment is required to request changes")
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	noteBody := "**[Changes requested]** (GitLab CE note — no formal request-changes state)\n\n" + trimmed
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", base, url.PathEscape(repo), number)
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPost, u, map[string]string{"body": noteBody}, "request_changes"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *gitlabProvider) PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/notes", base, url.PathEscape(repo), number)
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPost, u, map[string]string{"body": trimmed}, "comment"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *gitlabProvider) MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	m, err := validateMergeMethod(method)
	if err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	payload := map[string]any{}
	switch m {
	case "squash":
		payload["squash"] = true
	case "rebase":
		// GitLab CE configures rebase/fast-forward merge strategy at the project level;
		// send merge_method hint while calling the canonical PUT /merge endpoint.
		payload["merge_method"] = "rebase"
	}
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/merge", base, url.PathEscape(repo), number)
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPut, u, payload, "merge"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *gitlabProvider) GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error) {
	if err := validatePRNumber(number); err != nil {
		return "", err
	}
	if err := validateGitLabRepo(repo); err != nil {
		return "", err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return "", err
	}
	enc := url.PathEscape(repo)

	pipelinesURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/pipelines?per_page=5", base, enc, number)
	pRaw, _, err := g.doBoundedGETWithAuth(ctx, acct, token, pipelinesURL, maxWriteRespBytes, "ci_logs")
	if err != nil {
		return "", err
	}
	var pipelines []struct {
		ID     int64  `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(pRaw, &pipelines); err != nil {
		return "", fmt.Errorf("parse GitLab pipelines: %w", err)
	}
	if len(pipelines) == 0 {
		return "No CI pipelines found for this merge request.", nil
	}
	latest := pipelines[0]

	jobsURL := fmt.Sprintf("%s/projects/%s/pipelines/%d/jobs?per_page=20", base, enc, latest.ID)
	jRaw, _, err := g.doBoundedGETWithAuth(ctx, acct, token, jobsURL, maxWriteRespBytes, "ci_logs")
	if err != nil {
		return "", err
	}
	var jobs []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(jRaw, &jobs); err != nil {
		return "", fmt.Errorf("parse GitLab pipeline jobs: %w", err)
	}
	if len(jobs) == 0 {
		return fmt.Sprintf("Pipeline #%d (%s) has no jobs.", latest.ID, latest.Status), nil
	}

	// Prioritize failed jobs first.
	ordered := make([]struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}, 0, len(jobs))
	for _, j := range jobs {
		if j.Status == "failed" || j.Status == "canceled" {
			ordered = append(ordered, j)
		}
	}
	for _, j := range jobs {
		if j.Status != "failed" && j.Status != "canceled" {
			ordered = append(ordered, j)
		}
	}
	if len(ordered) > maxCILogJobs {
		ordered = ordered[:maxCILogJobs]
	}

	var sb strings.Builder
	truncated := false
	appendBounded(&sb, fmt.Sprintf("=== Pipeline #%d (%s) ===\n\n", latest.ID, latest.Status), &truncated)

	for _, j := range ordered {
		if truncated {
			break
		}
		appendBounded(&sb, fmt.Sprintf("=== Job: %s (%s) ===\n", j.Name, j.Status), &truncated)
		remaining := int64(maxCILogBytes - len(ciTruncateSuffix) - sb.Len())
		if remaining <= 0 {
			truncated = true
			break
		}
		traceURL := fmt.Sprintf("%s/projects/%s/jobs/%d/trace", base, enc, j.ID)
		traceRaw, traceTrunc, terr := g.doBoundedGETWithAuth(ctx, acct, token, traceURL, remaining, "ci_logs")
		if terr != nil {
			var se *ScopeError
			if errors.As(terr, &se) {
				return "", se
			}
			appendBounded(&sb, fmt.Sprintf("(trace unavailable: %s)\n\n", sanitizeErrorText(token, terr.Error())), &truncated)
			continue
		}
		sb.Write(traceRaw)
		if traceTrunc {
			truncated = true
			break
		}
		if len(traceRaw) > 0 && traceRaw[len(traceRaw)-1] != '\n' {
			appendBounded(&sb, "\n", &truncated)
		}
		appendBounded(&sb, "\n", &truncated)
	}
	return finalizeCILogs(&sb, truncated), nil
}
