package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

var (
	_ ForgeV2 = (*bitbucketProvider)(nil)
	_ ForgeV2 = (*giteaProvider)(nil)
	_ ForgeV2 = (*azureDevOpsProvider)(nil)
)

// ListPullRequestsCursor implements ForgeV2 cursor pagination on Bitbucket Cloud 2.0.
func (b *bitbucketProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	items, nextCursor, err := b.ListPRsPageWithLimit(ctx, acct, token, scope, page, limit)
	if err != nil {
		return CursorPage{}, err
	}
	if items == nil {
		items = []PullRequest{}
	}
	return CursorPage{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    nextCursor != "",
	}, nil
}

// ListCheckAnnotations implements ForgeV2 on Bitbucket using Code Insights reports and annotations.
func (b *bitbucketProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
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
	client := b.httpClient()

	prURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d", base, repo, number)
	prBody, err := doCachedGET(ctx, client, acct.ID, prURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var pr struct {
		Source struct {
			Commit struct {
				Hash string `json:"hash"`
			} `json:"commit"`
		} `json:"source"`
	}
	if err := json.Unmarshal(prBody, &pr); err != nil {
		return nil, fmt.Errorf("parse bitbucket PR head commit: %w", err)
	}
	hash := strings.TrimSpace(pr.Source.Commit.Hash)
	if hash == "" {
		return []CheckAnnotation{}, nil
	}

	reportsURL := fmt.Sprintf("%s/repositories/%s/commit/%s/reports?pagelen=%d", base, repo, url.PathEscape(hash), maxCheckRunsInspected)
	reportsBody, err := doCachedGET(ctx, client, acct.ID, reportsURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var reports struct {
		Values []struct {
			UUID  string `json:"uuid"`
			Title string `json:"title"`
		} `json:"values"`
	}
	if err := json.Unmarshal(reportsBody, &reports); err != nil {
		return []CheckAnnotation{}, nil
	}

	anns := make([]CheckAnnotation, 0)
	for _, rep := range reports.Values {
		if strings.TrimSpace(rep.UUID) == "" || len(anns) >= maxCheckAnnotations {
			break
		}
		annURL := fmt.Sprintf("%s/repositories/%s/commit/%s/reports/%s/annotations?pagelen=50",
			base, repo, url.PathEscape(hash), url.PathEscape(rep.UUID))
		annBody, aerr := doCachedGET(ctx, client, acct.ID, annURL, headers)
		if aerr != nil {
			continue
		}
		var rawAnns struct {
			Values []struct {
				Path           string `json:"path"`
				Line           int    `json:"line"`
				Severity       string `json:"severity"`
				Summary        string `json:"summary"`
				Details        string `json:"details"`
				AnnotationType string `json:"annotation_type"`
			} `json:"values"`
		}
		if json.Unmarshal(annBody, &rawAnns) != nil {
			continue
		}
		checkName := firstNonEmpty(strings.TrimSpace(rep.Title), "Bitbucket Code Insights")
		for _, a := range rawAnns.Values {
			if len(anns) >= maxCheckAnnotations {
				break
			}
			p := strings.TrimPrefix(strings.TrimSpace(a.Path), "./")
			if p == "" || a.Line <= 0 {
				continue
			}
			level := normalizeBitbucketSeverity(a.Severity, a.AnnotationType)
			anns = append(anns, CheckAnnotation{
				Path:      p,
				StartLine: a.Line,
				EndLine:   a.Line,
				Level:     level,
				Title:     clampAnnotationMessage(a.Summary),
				Message:   clampAnnotationMessage(firstNonEmpty(a.Details, a.Summary)),
				CheckName: checkName,
			})
		}
	}
	return anns, nil
}

func normalizeBitbucketSeverity(severity, annType string) string {
	switch strings.ToUpper(strings.TrimSpace(severity)) {
	case "CRITICAL", "HIGH":
		return "failure"
	case "MEDIUM", "LOW":
		return "warning"
	}
	if strings.EqualFold(strings.TrimSpace(annType), "BUG") || strings.EqualFold(strings.TrimSpace(annType), "VULNERABILITY") {
		return "failure"
	}
	return "notice"
}

// ListPullRequestsCursor implements ForgeV2 cursor pagination on Gitea/Forgejo.
func (g *giteaProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	items, nextCursor, err := g.ListPRsPageWithLimit(ctx, acct, token, scope, page, limit)
	if err != nil {
		return CursorPage{}, err
	}
	if items == nil {
		items = []PullRequest{}
	}
	return CursorPage{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    nextCursor != "",
	}, nil
}

// ListCheckAnnotations implements ForgeV2 on Gitea/Forgejo using commit check-run annotations when available.
func (g *giteaProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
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
	client := g.httpClient()

	detailURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	detailBody, err := doCachedGET(ctx, client, acct.ID, detailURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var detail struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(detailBody, &detail); err != nil {
		return nil, fmt.Errorf("parse %s pull request detail: %w", g.name, err)
	}
	sha := strings.TrimSpace(detail.Head.SHA)
	if sha == "" {
		return []CheckAnnotation{}, nil
	}

	runsURL := fmt.Sprintf("%s/repos/%s/commits/%s/check-runs?limit=%d", base, repo, url.PathEscape(sha), maxCheckRunsInspected)
	runsBody, err := doCachedGET(ctx, client, acct.ID, runsURL, headers)
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var runsResp struct {
		CheckRuns []struct {
			Name        string `json:"name"`
			Annotations []struct {
				Path      string `json:"path"`
				StartLine int    `json:"start_line"`
				EndLine   int    `json:"end_line"`
				Level     string `json:"annotation_level"`
				Title     string `json:"title"`
				Message   string `json:"message"`
			} `json:"annotations"`
		} `json:"check_runs"`
	}
	if json.Unmarshal(runsBody, &runsResp) != nil {
		return []CheckAnnotation{}, nil
	}
	anns := make([]CheckAnnotation, 0)
	for _, run := range runsResp.CheckRuns {
		for _, a := range run.Annotations {
			if len(anns) >= maxCheckAnnotations {
				return anns, nil
			}
			p := strings.TrimPrefix(strings.TrimSpace(a.Path), "./")
			if p == "" || a.StartLine <= 0 {
				continue
			}
			anns = append(anns, CheckAnnotation{
				Path:      p,
				StartLine: a.StartLine,
				EndLine:   max(a.EndLine, a.StartLine),
				Level:     normalizeAnnotationLevel(a.Level),
				Title:     clampAnnotationMessage(a.Title),
				Message:   clampAnnotationMessage(a.Message),
				CheckName: firstNonEmpty(strings.TrimSpace(run.Name), g.name),
			})
		}
	}
	return anns, nil
}

// ListPullRequestsCursor implements ForgeV2 cursor pagination on Azure DevOps Services/Server.
func (a *azureDevOpsProvider) ListPullRequestsCursor(ctx context.Context, acct store.GitAccount, token, scope, cursor string, limit int) (CursorPage, error) {
	limit = normalizeCursorLimit(limit)
	page := parsePageCursor(cursor)
	items, nextCursor, err := a.ListPRsPageWithLimit(ctx, acct, token, scope, page, limit)
	if err != nil {
		return CursorPage{}, err
	}
	if items == nil {
		items = []PullRequest{}
	}
	return CursorPage{
		Items:      items,
		NextCursor: nextCursor,
		HasMore:    nextCursor != "",
	}, nil
}

// ListCheckAnnotations implements ForgeV2 on Azure DevOps by extracting file+line system/policy thread diagnostics.
func (a *azureDevOpsProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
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
	threadsURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d/threads?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, adoAPIVersion)
	body, err := doCachedGET(ctx, a.httpClient(), acct.ID, threadsURL, a.authHeaders(token))
	if err != nil {
		if isHTTPStatus(err, http.StatusNotFound) || isHTTPStatus(err, http.StatusForbidden) || isHTTPStatus(err, http.StatusMethodNotAllowed) {
			return []CheckAnnotation{}, nil
		}
		return nil, err
	}
	var parsed struct {
		Value []struct {
			Status        string `json:"status"`
			ThreadContext *struct {
				FilePath       string `json:"filePath"`
				RightFileStart *struct {
					Line int `json:"line"`
				} `json:"rightFileStart"`
				RightFileEnd *struct {
					Line int `json:"line"`
				} `json:"rightFileEnd"`
			} `json:"threadContext"`
			Comments []struct {
				Content     string `json:"content"`
				CommentType any    `json:"commentType"`
				Author      struct {
					DisplayName string `json:"displayName"`
				} `json:"author"`
			} `json:"comments"`
		} `json:"value"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return []CheckAnnotation{}, nil
	}
	anns := make([]CheckAnnotation, 0)
	for _, th := range parsed.Value {
		if len(anns) >= maxCheckAnnotations || th.ThreadContext == nil || th.ThreadContext.RightFileStart == nil {
			continue
		}
		p := strings.TrimPrefix(strings.TrimSpace(th.ThreadContext.FilePath), "/")
		startLine := th.ThreadContext.RightFileStart.Line
		if p == "" || startLine <= 0 {
			continue
		}
		endLine := startLine
		if th.ThreadContext.RightFileEnd != nil && th.ThreadContext.RightFileEnd.Line > endLine {
			endLine = th.ThreadContext.RightFileEnd.Line
		}
		for _, c := range th.Comments {
			if !isADOSystemComment(c.CommentType) {
				continue
			}
			msg := clampAnnotationMessage(c.Content)
			if msg == "" {
				continue
			}
			anns = append(anns, CheckAnnotation{
				Path:      p,
				StartLine: startLine,
				EndLine:   endLine,
				Level:     normalizeAnnotationLevel(th.Status),
				Message:   msg,
				CheckName: firstNonEmpty(strings.TrimSpace(c.Author.DisplayName), "Azure DevOps"),
			})
			if len(anns) >= maxCheckAnnotations {
				return anns, nil
			}
		}
	}
	return anns, nil
}
