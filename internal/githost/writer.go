package githost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	_ ReviewWriter = (*bitbucketProvider)(nil)
	_ ReviewWriter = (*giteaProvider)(nil)
	_ ReviewWriter = (*azureDevOpsProvider)(nil)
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
	_, canResolve := p.(ThreadResolveProvider)
	caps := ReviewCapabilities{
		CanApprove:        true,
		CanRequestChanges: true,
		CanComment:        true,
		CanMerge:          true,
		CanViewCILogs:     true,
		CanResolveThreads: canResolve,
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
	case "bitbucket":
		if action == "ci_logs" {
			return "Pipelines: Read"
		}
		return "Pull requests: Write"
	case "gitea", "forgejo":
		if action == "ci_logs" {
			return "read:repository"
		}
		return "write:repository"
	case "azuredevops":
		if action == "ci_logs" {
			return "Build (Read)"
		}
		return "Code (Read & Write)"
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
