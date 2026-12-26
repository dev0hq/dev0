package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultCursorLimit      = 30
	maxCursorLimit          = 100
	maxCheckRunsInspected   = 12
	maxCheckAnnotations     = 100
	maxAnnotationMessageLen = 512
	maxDraftReviewComments  = 50
)

// CursorPage holds one cursor-paginated slice of pull/merge requests from a ForgeV2 provider.
type CursorPage struct {
	Items      []PullRequest `json:"items"`
	NextCursor string        `json:"nextCursor,omitempty"`
	HasMore    bool          `json:"hasMore"`
}

// CheckAnnotation represents a file+line CI check-run or pipeline diagnostic annotation
// overlaid directly onto diff lines in ReviewsDiffPane.
type CheckAnnotation struct {
	Path      string `json:"path"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Level     string `json:"level"` // notice | warning | failure
	Title     string `json:"title,omitempty"`
	Message   string `json:"message"`
	CheckName string `json:"checkName,omitempty"`
}

// CheckRun represents one structured CI check-run or pipeline job entry.
type CheckRun struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Status           string `json:"status"`               // queued | in_progress | completed
	Conclusion       string `json:"conclusion,omitempty"` // success | failure | neutral | cancelled | skipped | timed_out | action_required
	StartedAt        string `json:"startedAt,omitempty"`
	CompletedAt      string `json:"completedAt,omitempty"`
	HTMLURL          string `json:"htmlUrl,omitempty"`
	Summary          string `json:"summary,omitempty"`
	AnnotationsCount int    `json:"annotationsCount"`
}

// PRChecksSummary aggregates structured CI check-runs and file+line annotations for a PR/MR head.
type PRChecksSummary struct {
	HeadSHA      string            `json:"headSha,omitempty"`
	Status       string            `json:"status"` // pending | success | failure | unknown
	TotalCount   int               `json:"totalCount"`
	PassedCount  int               `json:"passedCount"`
	FailedCount  int               `json:"failedCount"`
	PendingCount int               `json:"pendingCount"`
	Runs         []CheckRun        `json:"runs"`
	Annotations  []CheckAnnotation `json:"annotations"`
}

// DraftReviewComment represents one queued inline comment in a batch/draft review submission.
type DraftReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side,omitempty"` // RIGHT | LEFT
	Body string `json:"body"`
}

// DraftReviewRequest submits a single batched PR/MR review with optional inline comments.
type DraftReviewRequest struct {
	Event    string               `json:"event"` // APPROVE | REQUEST_CHANGES | COMMENT
	Body     string               `json:"body,omitempty"`
	Comments []DraftReviewComment `json:"comments,omitempty"`
}

// ForgeV2 extends Provider with cursor-based inbox pagination and file+line CI check annotations.
type ForgeV2 interface {
	Provider
	ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error)
	ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error)
}

// CheckRunsProvider is optionally implemented by forges returning structured CI check-run lists.
type CheckRunsProvider interface {
	ListCheckRuns(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PRChecksSummary, error)
}

// ThreadResolveProvider is optionally implemented by forges supporting inline review thread resolution.
type ThreadResolveProvider interface {
	SetThreadResolved(ctx context.Context, acct store.GitAccount, token, repo string, number int, threadID string, resolved bool) error
}

// BatchReviewProvider is optionally implemented by forges supporting batched/draft review submissions.
type BatchReviewProvider interface {
	SubmitDraftReview(ctx context.Context, acct store.GitAccount, token, repo string, number int, req DraftReviewRequest) error
}

var (
	_ ForgeV2               = (*githubProvider)(nil)
	_ ForgeV2               = (*gitlabProvider)(nil)
	_ CheckRunsProvider     = (*githubProvider)(nil)
	_ CheckRunsProvider     = (*gitlabProvider)(nil)
	_ ThreadResolveProvider = (*githubProvider)(nil)
	_ ThreadResolveProvider = (*gitlabProvider)(nil)
	_ BatchReviewProvider   = (*githubProvider)(nil)
	_ BatchReviewProvider   = (*gitlabProvider)(nil)
)

func normalizeCursorLimit(limit int) int {
	if limit <= 0 {
		return defaultCursorLimit
	}
	return min(limit, maxCursorLimit)
}

func parsePageCursor(cursor string) int {
	c := strings.TrimPrefix(strings.TrimSpace(cursor), "page:")
	if n, err := strconv.Atoi(c); err == nil && n >= 1 {
		return n
	}
	return 1
}

func formatPageCursor(page int) string {
	if page <= 1 {
		return ""
	}
	return fmt.Sprintf("page:%d", page)
}

var linkNextRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func parseNextPageFromLinkHeader(linkHeader string) (int, bool) {
	m := linkNextRe.FindStringSubmatch(linkHeader)
	if len(m) < 2 {
		return 0, false
	}
	u, err := url.Parse(strings.TrimSpace(m[1]))
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(u.Query().Get("page")))
	return n, err == nil && n >= 2
}

func normalizeAnnotationLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "failure", "error", "critical", "blocker":
		return "failure"
	case "warning", "warn", "major", "minor":
		return "warning"
	default:
		return "notice"
	}
}

func clampAnnotationMessage(msg string) string {
	clean := store.Redact(strings.TrimSpace(msg))
	if len(clean) > maxAnnotationMessageLen {
		return clean[:maxAnnotationMessageLen] + "…"
	}
	return clean
}

// SupportsForgeV2 reports whether acct's registered provider implements ForgeV2.
func SupportsForgeV2(acct store.GitAccount) bool {
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return false
	}
	_, ok = p.(ForgeV2)
	return ok
}

// ListPullRequestsCursor fetches a cursor-paginated slice of open PRs/MRs via ForgeV2
// (falling back cleanly to page-based pagination for providers not yet implementing ForgeV2).
func ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return CursorPage{}, fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	if f2, ok := p.(ForgeV2); ok {
		return f2.ListPullRequestsCursor(ctx, acct, token, scope, cursor, limit)
	}
	page := parsePageCursor(cursor)
	items, err := ListPullRequestsPage(ctx, acct, token, scope, page)
	if err != nil {
		return CursorPage{}, err
	}
	if items == nil {
		items = []PullRequest{}
	}
	hasMore := len(items) >= limit
	next := ""
	if hasMore {
		next = formatPageCursor(page + 1)
	}
	return CursorPage{Items: items, NextCursor: next, HasMore: hasMore}, nil
}

// ListCheckAnnotations fetches file+line CI check-run annotations via ForgeV2 (empty slice if unsupported).
func ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return nil, fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	if f2, ok := p.(ForgeV2); ok {
		out, err := f2.ListCheckAnnotations(ctx, acct, token, repo, number)
		if err != nil {
			return nil, err
		}
		if out == nil {
			return []CheckAnnotation{}, nil
		}
		return out, nil
	}
	return []CheckAnnotation{}, nil
}

// ListPRCheckRuns fetches structured CI check-runs and annotations for a PR/MR head commit.
func ListPRCheckRuns(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PRChecksSummary, error) {
	if err := validatePRNumber(number); err != nil {
		return PRChecksSummary{}, err
	}
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return PRChecksSummary{}, fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	if cp, ok := p.(CheckRunsProvider); ok {
		sum, err := cp.ListCheckRuns(ctx, acct, token, repo, number)
		if err != nil {
			return PRChecksSummary{}, err
		}
		if sum.Runs == nil {
			sum.Runs = []CheckRun{}
		}
		if sum.Annotations == nil {
			sum.Annotations = []CheckAnnotation{}
		}
		return sum, nil
	}
	anns, _ := ListCheckAnnotations(ctx, acct, token, repo, number)
	if anns == nil {
		anns = []CheckAnnotation{}
	}
	return PRChecksSummary{Status: "unknown", Runs: []CheckRun{}, Annotations: anns}, nil
}

// SetReviewThreadResolved resolves or unresolves an inline review thread on providers supporting it.
func SetReviewThreadResolved(ctx context.Context, acct store.GitAccount, token, repo string, number int, threadID string, resolved bool) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("thread ID is required")
	}
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	tp, ok := p.(ThreadResolveProvider)
	if !ok {
		return fmt.Errorf("git provider %q does not support resolving review threads", acct.Provider)
	}
	return tp.SetThreadResolved(ctx, acct, token, repo, number, strings.TrimSpace(threadID), resolved)
}

// SubmitBatchReview submits a batched PR/MR review with optional summary and queued inline comments.
func SubmitBatchReview(ctx context.Context, acct store.GitAccount, token, repo string, number int, req DraftReviewRequest) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	if len(req.Comments) > maxDraftReviewComments {
		return fmt.Errorf("too many inline comments in draft review (max %d)", maxDraftReviewComments)
	}
	ev := strings.ToUpper(strings.TrimSpace(req.Event))
	if ev == "" {
		ev = "COMMENT"
	}
	switch ev {
	case "APPROVE", "REQUEST_CHANGES", "COMMENT":
	default:
		return fmt.Errorf("unsupported review event %q", req.Event)
	}
	req.Event = ev
	req.Body = strings.TrimSpace(req.Body)
	cleaned := make([]DraftReviewComment, 0, len(req.Comments))
	for _, c := range req.Comments {
		body := strings.TrimSpace(c.Body)
		if body == "" || strings.TrimSpace(c.Path) == "" || c.Line <= 0 {
			return fmt.Errorf("each draft comment requires non-empty path, positive line, and body")
		}
		cleaned = append(cleaned, DraftReviewComment{
			Path: strings.TrimPrefix(strings.TrimSpace(c.Path), "./"),
			Line: c.Line,
			Side: normalizeInlineSide(c.Side),
			Body: body,
		})
	}
	req.Comments = cleaned
	if ev == "REQUEST_CHANGES" && req.Body == "" && len(req.Comments) == 0 {
		return fmt.Errorf("a comment is required to request changes")
	}
	if ev == "COMMENT" && req.Body == "" && len(req.Comments) == 0 {
		return fmt.Errorf("draft review body or at least one inline comment is required")
	}
	p, ok := providers.Get(strings.ToLower(strings.TrimSpace(acct.Provider)))
	if !ok {
		return fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	bp, ok := p.(BatchReviewProvider)
	if !ok {
		return fmt.Errorf("git provider %q does not support batch review submission", acct.Provider)
	}
	return bp.SubmitDraftReview(ctx, acct, token, repo, number, req)
}

func summarizeCheckRuns(headSHA string, runs []CheckRun, anns []CheckAnnotation) PRChecksSummary {
	if runs == nil {
		runs = []CheckRun{}
	}
	if anns == nil {
		anns = []CheckAnnotation{}
	}
	sum := PRChecksSummary{HeadSHA: headSHA, TotalCount: len(runs), Runs: runs, Annotations: anns}
	for _, r := range runs {
		st := strings.ToLower(r.Status)
		con := strings.ToLower(r.Conclusion)
		switch {
		case st != "completed" && st != "":
			sum.PendingCount++
		case con == "failure" || con == "timed_out" || con == "action_required" || con == "failed":
			sum.FailedCount++
		case con == "success" || con == "neutral" || con == "skipped" || con == "passed":
			sum.PassedCount++
		default:
			sum.PendingCount++
		}
	}
	switch {
	case sum.FailedCount > 0:
		sum.Status = "failure"
	case sum.PendingCount > 0:
		sum.Status = "pending"
	case sum.PassedCount > 0:
		sum.Status = "success"
	default:
		sum.Status = "unknown"
	}
	return sum
}

func doGETWithHeaders(ctx context.Context, client *http.Client, reqURL string, headers map[string]string) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.Header, &httpStatusError{
			StatusCode: resp.StatusCode,
			Host:       req.Host,
			Body:       store.Redact(string(body)),
		}
	}
	return body, resp.Header, nil
}

func (g *githubProvider) fetchHeadSHA(ctx context.Context, acctID, base, repo string, number int, headers map[string]string) (string, error) {
	prBody, err := doCachedGET(ctx, g.client, acctID, fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number), headers)
	if err != nil {
		return "", err
	}
	var pr struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(prBody, &pr); err != nil {
		return "", err
	}
	return strings.TrimSpace(pr.Head.SHA), nil
}

// ListPullRequestsCursor implements ForgeV2 cursor pagination on GitHub using RFC 5988 Link headers.
func (g *githubProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	base, err := g.apiBase(acct)
	if err != nil {
		return CursorPage{}, err
	}
	normScope := normalizeScope(scope)
	q := "is:pr is:open involves:@me"
	if normScope == "authored" {
		q = "is:pr is:open author:@me"
	} else if normScope == "review" {
		q = "is:pr is:open review-requested:@me"
	}
	u := fmt.Sprintf("%s/search/issues?q=%s&per_page=%d&page=%d", base, url.QueryEscape(q), limit, page)
	body, respHdr, err := doGETWithHeaders(ctx, g.client, u, githubHeaders(token))
	if err != nil {
		return CursorPage{}, err
	}
	var parsed struct {
		TotalCount int `json:"total_count"`
		Items      []struct {
			Number        int    `json:"number"`
			Title         string `json:"title"`
			State         string `json:"state"`
			Draft         bool   `json:"draft"`
			HTMLURL       string `json:"html_url"`
			UpdatedAt     string `json:"updated_at"`
			RepositoryURL string `json:"repository_url"`
			User          struct {
				Login string `json:"login"`
			} `json:"user"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return CursorPage{}, err
	}
	out := make([]PullRequest, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		repo := strings.TrimPrefix(it.RepositoryURL, base+"/repos/")
		out = append(out, PullRequest{
			ID: fmt.Sprintf("%s#%d", repo, it.Number), Number: it.Number, Title: it.Title,
			Repo: repo, Author: it.User.Login, State: it.State, Draft: it.Draft,
			CIStatus: "unknown", WebURL: it.HTMLURL, UpdatedAt: it.UpdatedAt, AccountID: acct.ID,
			Provider: "github", Scope: normScope,
		})
	}
	g.enrichPullRequests(ctx, acct.ID, base, githubHeaders(token), out)
	nextCursor, hasMore := "", false
	if nextPage, ok := parseNextPageFromLinkHeader(respHdr.Get("Link")); ok {
		nextCursor, hasMore = formatPageCursor(nextPage), true
	} else if parsed.TotalCount > page*limit && len(out) > 0 {
		nextCursor, hasMore = formatPageCursor(page+1), true
	}
	return CursorPage{Items: out, NextCursor: nextCursor, HasMore: hasMore}, nil
}

// ListCheckAnnotations implements ForgeV2 on GitHub by delegating to ListCheckRuns.
func (g *githubProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
	sum, err := g.ListCheckRuns(ctx, acct, token, repo, number)
	if err != nil {
		return nil, err
	}
	return sum.Annotations, nil
}

// ListCheckRuns implements CheckRunsProvider on GitHub, returning structured check-runs and annotations.
func (g *githubProvider) ListCheckRuns(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PRChecksSummary, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return PRChecksSummary{}, err
	}
	if !githubRepoRe.MatchString(repo) {
		return PRChecksSummary{}, fmt.Errorf("invalid GitHub repository %q", repo)
	}
	headers := githubHeaders(token)
	sha, err := g.fetchHeadSHA(ctx, acct.ID, base, repo, number, headers)
	if err != nil {
		return PRChecksSummary{}, err
	}
	if sha == "" {
		return summarizeCheckRuns("", nil, nil), nil
	}
	runsURL := fmt.Sprintf("%s/repos/%s/commits/%s/check-runs?per_page=%d", base, repo, url.PathEscape(sha), maxCheckRunsInspected)
	runsBody, err := doCachedGET(ctx, g.client, acct.ID, runsURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusNotFound) {
			return summarizeCheckRuns(sha, nil, nil), nil
		}
		return PRChecksSummary{}, err
	}
	var runsResp struct {
		CheckRuns []struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			Status      string `json:"status"`
			Conclusion  string `json:"conclusion"`
			StartedAt   string `json:"started_at"`
			CompletedAt string `json:"completed_at"`
			HTMLURL     string `json:"html_url"`
			Output      struct {
				Summary          string `json:"summary"`
				AnnotationsCount int    `json:"annotations_count"`
			} `json:"output"`
		} `json:"check_runs"`
	}
	if err := json.Unmarshal(runsBody, &runsResp); err != nil {
		return PRChecksSummary{}, err
	}
	runs := make([]CheckRun, 0, len(runsResp.CheckRuns))
	anns := make([]CheckAnnotation, 0)
	inspected := 0
	for _, run := range runsResp.CheckRuns {
		runs = append(runs, CheckRun{
			ID: strconv.FormatInt(run.ID, 10), Name: strings.TrimSpace(run.Name),
			Status: strings.ToLower(run.Status), Conclusion: strings.ToLower(run.Conclusion),
			StartedAt: run.StartedAt, CompletedAt: run.CompletedAt, HTMLURL: run.HTMLURL,
			Summary: clampAnnotationMessage(run.Output.Summary), AnnotationsCount: run.Output.AnnotationsCount,
		})
		if run.ID <= 0 || run.Output.AnnotationsCount <= 0 || inspected >= maxCheckRunsInspected || len(anns) >= maxCheckAnnotations {
			continue
		}
		inspected++
		annBody, aerr := doCachedGET(ctx, g.client, acct.ID, fmt.Sprintf("%s/repos/%s/check-runs/%d/annotations?per_page=50", base, repo, run.ID), headers)
		if aerr != nil {
			continue
		}
		var rawAnns []struct {
			Path            string `json:"path"`
			StartLine       int    `json:"start_line"`
			EndLine         int    `json:"end_line"`
			AnnotationLevel string `json:"annotation_level"`
			Title           string `json:"title"`
			Message         string `json:"message"`
		}
		if json.Unmarshal(annBody, &rawAnns) != nil {
			continue
		}
		for _, a := range rawAnns {
			if len(anns) >= maxCheckAnnotations {
				break
			}
			p := strings.TrimPrefix(strings.TrimSpace(a.Path), "./")
			if p == "" || a.StartLine <= 0 {
				continue
			}
			endLine := max(a.EndLine, a.StartLine)
			anns = append(anns, CheckAnnotation{
				Path: p, StartLine: a.StartLine, EndLine: endLine, Level: normalizeAnnotationLevel(a.AnnotationLevel),
				Title: clampAnnotationMessage(a.Title), Message: clampAnnotationMessage(a.Message), CheckName: strings.TrimSpace(run.Name),
			})
		}
	}
	return summarizeCheckRuns(sha, runs, anns), nil
}

func githubGraphQLURL(apiBase string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/api/v3") {
		return strings.TrimRight(trimmed[:len(trimmed)-len("/api/v3")], "/") + "/api/graphql"
	}
	return trimmed + "/graphql"
}

// SetThreadResolved resolves or unresolves a GitHub PR review thread via GraphQL.
func (g *githubProvider) SetThreadResolved(ctx context.Context, acct store.GitAccount, token, repo string, number int, threadID string, resolved bool) error {
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	mut := `mutation($id:ID!){unresolveReviewThread(input:{threadId:$id}){thread{isResolved}}}`
	if resolved {
		mut = `mutation($id:ID!){resolveReviewThread(input:{threadId:$id}){thread{isResolved}}}`
	}
	gqlURL := githubGraphQLURL(base)
	payload := map[string]any{"query": mut, "variables": map[string]any{"id": threadID}}
	raw, err := doJSONRequest(ctx, g.client, http.MethodPost, gqlURL, githubHeaders(token), payload, "github", "resolve_thread", token)
	if err != nil {
		return err
	}
	var resp struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &resp) == nil && len(resp.Errors) > 0 {
		return fmt.Errorf("github thread resolve error: %s", store.Redact(resp.Errors[0].Message))
	}
	EvictAccount(acct.ID)
	return nil
}

// SubmitDraftReview submits a batched GitHub PR review with summary and inline comments.
func (g *githubProvider) SubmitDraftReview(ctx context.Context, acct store.GitAccount, token, repo string, number int, req DraftReviewRequest) error {
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	headers := githubHeaders(token)
	payload := map[string]any{"event": req.Event}
	if req.Body != "" {
		payload["body"] = req.Body
	}
	if len(req.Comments) > 0 {
		sha, err := g.fetchHeadSHA(ctx, acct.ID, base, repo, number, headers)
		if err != nil || sha == "" {
			return fmt.Errorf("GitHub PR #%d missing head commit SHA", number)
		}
		payload["commit_id"] = sha
		comments := make([]map[string]any, 0, len(req.Comments))
		for _, c := range req.Comments {
			comments = append(comments, map[string]any{"path": c.Path, "line": c.Line, "side": c.Side, "body": c.Body})
		}
		payload["comments"] = comments
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPost, u, headers, payload, "github", "draft_review", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}
