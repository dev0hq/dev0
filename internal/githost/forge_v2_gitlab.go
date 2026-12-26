package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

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
	return CursorPage{Items: items, NextCursor: nextCursor, HasMore: hasMore}, nil
}

// ListCheckAnnotations implements ForgeV2 on GitLab by delegating to ListCheckRuns.
func (g *gitlabProvider) ListCheckAnnotations(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]CheckAnnotation, error) {
	sum, err := g.ListCheckRuns(ctx, acct, token, repo, number)
	if err != nil {
		return nil, err
	}
	return sum.Annotations, nil
}

// ListCheckRuns implements CheckRunsProvider on GitLab using MR pipeline jobs and codequality reports.
func (g *gitlabProvider) ListCheckRuns(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PRChecksSummary, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return PRChecksSummary{}, err
	}
	cleanRepo := strings.Trim(strings.TrimSpace(repo), "/")
	if cleanRepo == "" {
		return PRChecksSummary{}, fmt.Errorf("invalid GitLab repository %q", repo)
	}
	encRepo := url.PathEscape(cleanRepo)
	headers := map[string]string{"PRIVATE-TOKEN": token, "User-Agent": "dev0"}
	var runs []CheckRun
	headSHA := ""
	if mrBody, merr := doCachedGET(ctx, g.httpClient(), acct.ID, fmt.Sprintf("%s/projects/%s/merge_requests/%d", base, encRepo, number), headers); merr == nil {
		var mr struct {
			SHA          string `json:"sha"`
			HeadPipeline struct {
				ID int64 `json:"id"`
			} `json:"head_pipeline"`
		}
		if json.Unmarshal(mrBody, &mr) == nil {
			headSHA = strings.TrimSpace(mr.SHA)
			if mr.HeadPipeline.ID > 0 {
				if jBody, jerr := doCachedGET(ctx, g.httpClient(), acct.ID, fmt.Sprintf("%s/projects/%s/pipelines/%d/jobs?per_page=%d", base, encRepo, mr.HeadPipeline.ID, maxCheckRunsInspected), headers); jerr == nil {
					var jobs []struct {
						ID         int64  `json:"id"`
						Name       string `json:"name"`
						Status     string `json:"status"`
						StartedAt  string `json:"started_at"`
						FinishedAt string `json:"finished_at"`
						WebURL     string `json:"web_url"`
					}
					if json.Unmarshal(jBody, &jobs) == nil {
						for _, j := range jobs {
							st, con := "completed", strings.ToLower(j.Status)
							if con == "running" || con == "pending" || con == "created" {
								st, con = "in_progress", ""
							}
							runs = append(runs, CheckRun{
								ID: strconv.FormatInt(j.ID, 10), Name: strings.TrimSpace(j.Name),
								Status: st, Conclusion: con, StartedAt: j.StartedAt, CompletedAt: j.FinishedAt, HTMLURL: j.WebURL,
							})
						}
					}
				}
			}
		}
	}
	var anns []CheckAnnotation
	if body, aerr := doCachedGET(ctx, g.httpClient(), acct.ID, fmt.Sprintf("%s/projects/%s/merge_requests/%d/codequality_reports", base, encRepo, number), headers); aerr == nil {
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
		if json.Unmarshal(body, &report) == nil {
			for _, item := range report.NewErrors {
				if len(anns) >= maxCheckAnnotations {
					break
				}
				p := strings.TrimPrefix(strings.TrimSpace(item.Location.Path), "./")
				if p == "" || item.Location.Lines.Begin <= 0 {
					continue
				}
				name := strings.TrimSpace(item.EngineName)
				if name == "" {
					name = "GitLab Code Quality"
				}
				anns = append(anns, CheckAnnotation{
					Path: p, StartLine: item.Location.Lines.Begin, EndLine: max(item.Location.Lines.End, item.Location.Lines.Begin),
					Level: normalizeAnnotationLevel(item.Severity), Message: clampAnnotationMessage(item.Description), CheckName: name,
				})
			}
		}
	} else if !isHTTPStatus(aerr, http.StatusNotFound) && !isHTTPStatus(aerr, http.StatusForbidden) && !isHTTPStatus(aerr, http.StatusMethodNotAllowed) {
		return PRChecksSummary{}, aerr
	}
	return summarizeCheckRuns(headSHA, runs, anns), nil
}

// SetThreadResolved resolves or unresolves a GitLab MR discussion thread.
func (g *gitlabProvider) SetThreadResolved(ctx context.Context, acct store.GitAccount, token, repo string, number int, threadID string, resolved bool) error {
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/discussions/%s", base, url.PathEscape(repo), number, url.PathEscape(threadID))
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPut, u, map[string]any{"resolved": resolved}, "resolve_thread"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

// SubmitDraftReview posts queued inline comments plus summary/approval on a GitLab MR.
func (g *gitlabProvider) SubmitDraftReview(ctx context.Context, acct store.GitAccount, token, repo string, number int, req DraftReviewRequest) error {
	for _, c := range req.Comments {
		if err := g.PostInlineComment(ctx, acct, token, repo, number, c.Path, c.Line, c.Side, c.Body); err != nil {
			return err
		}
	}
	switch req.Event {
	case "APPROVE":
		return g.Approve(ctx, acct, token, repo, number, req.Body)
	case "REQUEST_CHANGES":
		body := req.Body
		if body == "" {
			body = "See inline review comments."
		}
		return g.RequestChanges(ctx, acct, token, repo, number, body)
	default:
		if req.Body != "" {
			return g.PostComment(ctx, acct, token, repo, number, req.Body)
		}
		return nil
	}
}
