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
	maxCheckRunsInspected   = 8
	maxCheckAnnotations     = 100
	maxAnnotationMessageLen = 512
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

// ForgeV2 extends Provider with cursor-based inbox pagination and file+line CI check annotations.
type ForgeV2 interface {
	Provider
	ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error)
	ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error)
}

var (
	_ ForgeV2 = (*githubProvider)(nil)
	_ ForgeV2 = (*gitlabProvider)(nil)
)

func normalizeCursorLimit(limit int) int {
	if limit <= 0 {
		return defaultCursorLimit
	}
	if limit > maxCursorLimit {
		return maxCursorLimit
	}
	return limit
}

func parsePageCursor(cursor string) int {
	c := strings.TrimSpace(cursor)
	if c == "" {
		return 1
	}
	c = strings.TrimPrefix(c, "page:")
	n, err := strconv.Atoi(c)
	if err != nil || n < 1 {
		return 1
	}
	return n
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
	rawPage := strings.TrimSpace(u.Query().Get("page"))
	if rawPage == "" {
		return 0, false
	}
	n, err := strconv.Atoi(rawPage)
	if err != nil || n < 2 {
		return 0, false
	}
	return n, true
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
	return CursorPage{
		Items:      items,
		NextCursor: next,
		HasMore:    hasMore,
	}, nil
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

// ListPullRequestsCursor implements ForgeV2 cursor pagination on GitHub using RFC 5988 Link headers.
func (g *githubProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	base, err := g.apiBase(acct)
	if err != nil {
		return CursorPage{}, err
	}
	normScope := normalizeScope(scope)
	var q string
	switch normScope {
	case "authored":
		q = "is:pr is:open author:@me"
	case "review":
		q = "is:pr is:open review-requested:@me"
	default:
		q = "is:pr is:open involves:@me"
	}
	u := fmt.Sprintf("%s/search/issues?q=%s&per_page=%d&page=%d", base, url.QueryEscape(q), limit, page)
	headers := map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/vnd.github+json",
		"User-Agent":    "dev0",
	}
	body, respHdr, err := doGETWithHeaders(ctx, g.client, u, headers)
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
			ID:        fmt.Sprintf("%s#%d", repo, it.Number),
			Number:    it.Number,
			Title:     it.Title,
			Repo:      repo,
			Author:    it.User.Login,
			State:     it.State,
			Draft:     it.Draft,
			CIStatus:  "unknown",
			WebURL:    it.HTMLURL,
			UpdatedAt: it.UpdatedAt,
			AccountID: acct.ID,
			Provider:  "github",
			Scope:     normScope,
		})
	}
	nextCursor := ""
	hasMore := false
	if nextPage, ok := parseNextPageFromLinkHeader(respHdr.Get("Link")); ok {
		nextCursor = formatPageCursor(nextPage)
		hasMore = true
	} else if parsed.TotalCount > page*limit && len(out) > 0 {
		nextCursor = formatPageCursor(page + 1)
		hasMore = true
	}
	return CursorPage{
		Items:      out,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// ListCheckAnnotations implements ForgeV2 on GitHub by inspecting PR head commit check-runs and their annotations.
func (g *githubProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	if !githubRepoRe.MatchString(repo) {
		return nil, fmt.Errorf("invalid GitHub repository %q", repo)
	}
	headers := map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/vnd.github+json",
		"User-Agent":    "dev0",
	}

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prBody, err := doCachedGET(ctx, g.client, acct.ID, prURL, headers)
	if err != nil {
		return nil, err
	}
	var prDetail struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(prBody, &prDetail); err != nil {
		return nil, err
	}
	sha := strings.TrimSpace(prDetail.Head.SHA)
	if sha == "" {
		return []CheckAnnotation{}, nil
	}

	runsURL := fmt.Sprintf("%s/repos/%s/commits/%s/check-runs?per_page=%d", base, repo, url.PathEscape(sha), maxCheckRunsInspected)
	runsBody, err := doCachedGET(ctx, g.client, acct.ID, runsURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusNotFound) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var runsResp struct {
		CheckRuns []struct {
			ID     int64  `json:"id"`
			Name   string `json:"name"`
			Output struct {
				AnnotationsCount int `json:"annotations_count"`
			} `json:"output"`
		} `json:"check_runs"`
	}
	if err := json.Unmarshal(runsBody, &runsResp); err != nil {
		return nil, err
	}

	out := make([]CheckAnnotation, 0)
	inspected := 0
	for _, run := range runsResp.CheckRuns {
		if run.ID <= 0 || run.Output.AnnotationsCount <= 0 {
			continue
		}
		if inspected >= maxCheckRunsInspected || len(out) >= maxCheckAnnotations {
			break
		}
		inspected++
		annURL := fmt.Sprintf("%s/repos/%s/check-runs/%d/annotations?per_page=50", base, repo, run.ID)
		annBody, aerr := doCachedGET(ctx, g.client, acct.ID, annURL, headers)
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
			if len(out) >= maxCheckAnnotations {
				break
			}
			p := strings.TrimPrefix(strings.TrimSpace(a.Path), "./")
			if p == "" || a.StartLine <= 0 {
				continue
			}
			endLine := a.EndLine
			if endLine < a.StartLine {
				endLine = a.StartLine
			}
			out = append(out, CheckAnnotation{
				Path:      p,
				StartLine: a.StartLine,
				EndLine:   endLine,
				Level:     normalizeAnnotationLevel(a.AnnotationLevel),
				Title:     clampAnnotationMessage(a.Title),
				Message:   clampAnnotationMessage(a.Message),
				CheckName: strings.TrimSpace(run.Name),
			})
		}
	}
	return out, nil
}

// ListPullRequestsCursor implements ForgeV2 cursor pagination on GitLab using X-Next-Page headers.
func (g *gitlabProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	items, err := g.ListPRsPage(ctx, acct, token, scope, page)
	if err != nil {
		return CursorPage{}, err
	}
	if items == nil {
		items = []PullRequest{}
	}
	hasMore := len(items) >= limit
	nextCursor := ""
	if hasMore {
		nextCursor = formatPageCursor(page + 1)
	}
	return CursorPage{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// ListCheckAnnotations implements ForgeV2 on GitLab by reading MR codequality / failed pipeline job annotations.
func (g *gitlabProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if cleanRepo == "" {
		return nil, fmt.Errorf("invalid GitLab repository %q", repo)
	}
	encRepo := url.PathEscape(cleanRepo)
	headers := map[string]string{
		"PRIVATE-TOKEN": token,
		"User-Agent":    "dev0",
	}

	// Best-effort GitLab code quality widget endpoint (returns [] when unavailable).
	cqURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/codequality_reports", base, encRepo, number)
	body, err := doCachedGET(ctx, g.httpClient(), acct.ID, cqURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var report struct {
		NewErrors []struct {
			Description string `json:"description"`
			Severity    string `json:"severity"`
			EngineName  string `json:"engine_name"`
			Location    struct {
				Path  string `json:"path"`
				Lines struct {
					Begin int `json:"begin"`
					End   int `json:"end"`
				} `json:"lines"`
			} `json:"location"`
		} `json:"new_errors"`
	}
	if json.Unmarshal(body, &report) != nil {
		return []CheckAnnotation{}, nil
	}
	out := make([]CheckAnnotation, 0, min(len(report.NewErrors), maxCheckAnnotations))
	for _, item := range report.NewErrors {
		if len(out) >= maxCheckAnnotations {
			break
		}
		p := strings.TrimPrefix(strings.TrimSpace(item.Location.Path), "./")
		line := item.Location.Lines.Begin
		if p == "" || line <= 0 {
			continue
		}
		endLine := item.Location.Lines.End
		if endLine < line {
			endLine = line
		}
		checkName := strings.TrimSpace(item.EngineName)
		if checkName == "" {
			checkName = "GitLab Code Quality"
		}
		out = append(out, CheckAnnotation{
			Path:      p,
			StartLine: line,
			EndLine:   endLine,
			Level:     normalizeAnnotationLevel(item.Severity),
			Message:   clampAnnotationMessage(item.Description),
			CheckName: checkName,
		})
	}
	return out, nil
}
