package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

func (g *giteaProvider) GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return PullRequestThread{}, fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return PullRequestThread{}, err
	}
	headers := g.authHeaders(token)
	client := g.httpClient()

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prRaw, err := forgeDoGETText(ctx, client, prURL, headers, forgeMaxBodyBytes, token, "read:repository")
	if err != nil {
		return PullRequestThread{}, err
	}
	var prMeta struct {
		Title     string `json:"title"`
		Body      string `json:"body"`
		State     string `json:"state"`
		CreatedAt string `json:"created_at"`
		User      struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(prRaw), &prMeta); err != nil {
		return PullRequestThread{}, fmt.Errorf("parse %s PR details: %w", g.name, err)
	}

	thread := PullRequestThread{
		Title:       prMeta.Title,
		Description: prMeta.Body,
		Author:      prMeta.User.Login,
		State:       prMeta.State,
		CreatedAt:   prMeta.CreatedAt,
		Comments:    make([]ReviewComment, 0),
	}

	// 1. General issue/PR conversation comments.
	issueCommentsURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments", base, repo, number)
	if raw, gerr := forgeDoGETText(ctx, client, issueCommentsURL, headers, forgeMaxBodyBytes, token, "read:issue"); gerr == nil {
		var items []struct {
			ID        int64  `json:"id"`
			Body      string `json:"body"`
			CreatedAt string `json:"created_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal([]byte(raw), &items) == nil {
			for _, it := range items {
				thread.Comments = append(thread.Comments, ReviewComment{
					ID:        "gt-issue-" + strconv.FormatInt(it.ID, 10),
					Author:    it.User.Login,
					Body:      it.Body,
					CreatedAt: it.CreatedAt,
					Kind:      "comment",
				})
			}
		}
	}

	// 2. Reviews and inline review comments (bounded to 20 reviews).
	reviewsURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if raw, rerr := forgeDoGETText(ctx, client, reviewsURL, headers, forgeMaxBodyBytes, token, "read:repository"); rerr == nil {
		var reviews []struct {
			ID          int64  `json:"id"`
			Body        string `json:"body"`
			State       string `json:"state"`
			SubmittedAt string `json:"submitted_at"`
			User        struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal([]byte(raw), &reviews) == nil {
			limit := min(len(reviews), 20)
			for _, rev := range reviews[:limit] {
				if strings.TrimSpace(rev.Body) != "" || !strings.EqualFold(rev.State, "COMMENT") {
					thread.Comments = append(thread.Comments, ReviewComment{
						ID:        "gt-review-" + strconv.FormatInt(rev.ID, 10),
						Author:    rev.User.Login,
						Body:      rev.Body,
						CreatedAt: rev.SubmittedAt,
						Kind:      "review",
						State:     strings.ToLower(rev.State),
					})
				}
				rcURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews/%d/comments", base, repo, number, rev.ID)
				if rcRaw, cerr := forgeDoGETText(ctx, client, rcURL, headers, forgeMaxBodyBytes, token, "read:repository"); cerr == nil {
					var inlineItems []struct {
						ID         int64  `json:"id"`
						Body       string `json:"body"`
						Path       string `json:"path"`
						Position   int    `json:"position"`
						OldLineNum int    `json:"old_line_num"`
						NewLineNum int    `json:"new_line_num"`
						CreatedAt  string `json:"created_at"`
						User       struct {
							Login string `json:"login"`
						} `json:"user"`
					}
					if json.Unmarshal([]byte(rcRaw), &inlineItems) == nil {
						for _, ic := range inlineItems {
							ln := ic.NewLineNum
							side := "RIGHT"
							if ln <= 0 && ic.OldLineNum > 0 {
								ln = ic.OldLineNum
								side = "LEFT"
							}
							if ln <= 0 {
								ln = ic.Position
							}
							thread.Comments = append(thread.Comments, ReviewComment{
								ID:        "gt-inline-" + strconv.FormatInt(ic.ID, 10),
								Author:    ic.User.Login,
								Body:      ic.Body,
								CreatedAt: ic.CreatedAt,
								Path:      ic.Path,
								Line:      ln,
								Side:      side,
								Kind:      "inline",
							})
						}
					}
				}
			}
		}
	}

	sort.SliceStable(thread.Comments, func(i, j int) bool {
		return thread.Comments[i].CreatedAt < thread.Comments[j].CreatedAt
	})
	return thread, nil
}

func (g *giteaProvider) PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid %s repository %q: %w", g.name, repo, err)
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	headers := g.authHeaders(token)
	client := g.httpClient()

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prRaw, err := forgeDoGETText(ctx, client, prURL, headers, forgeMaxBodyBytes, token, "read:repository")
	if err != nil {
		return err
	}
	var prHead struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal([]byte(prRaw), &prHead); err != nil {
		return fmt.Errorf("parse %s PR head SHA: %w", g.name, err)
	}
	headSHA := strings.TrimSpace(prHead.Head.SHA)
	if headSHA == "" {
		return fmt.Errorf("%s PR #%d is missing head commit SHA", g.name, number)
	}

	commentItem := map[string]any{
		"path": path,
		"body": body,
	}
	if normalizeInlineSide(side) == "LEFT" {
		commentItem["old_position"] = line
	} else {
		commentItem["new_position"] = line
	}
	payload := map[string]any{
		"commit_id": headSHA,
		"event":     "COMMENT",
		"body":      "",
		"comments":  []map[string]any{commentItem},
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, client, http.MethodPost, u, headers, payload, token, "write:repository"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (b *bitbucketProvider) GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return PullRequestThread{}, fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	base, err := b.apiBase(acct)
	if err != nil {
		return PullRequestThread{}, err
	}
	headers := b.authHeaders(token)
	client := b.httpClient()

	prURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d", base, repo, number)
	prRaw, err := forgeDoGETText(ctx, client, prURL, headers, forgeMaxBodyBytes, token, "pullrequest:read")
	if err != nil {
		return PullRequestThread{}, err
	}
	var prMeta struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		State       string `json:"state"`
		CreatedOn   string `json:"created_on"`
		Author      struct {
			Nickname    string `json:"nickname"`
			Username    string `json:"username"`
			DisplayName string `json:"display_name"`
		} `json:"author"`
	}
	if err := json.Unmarshal([]byte(prRaw), &prMeta); err != nil {
		return PullRequestThread{}, fmt.Errorf("parse Bitbucket PR details: %w", err)
	}

	thread := PullRequestThread{
		Title:       prMeta.Title,
		Description: prMeta.Description,
		Author:      firstNonEmpty(prMeta.Author.Nickname, prMeta.Author.Username, prMeta.Author.DisplayName),
		State:       strings.ToLower(prMeta.State),
		CreatedAt:   prMeta.CreatedOn,
		Comments:    make([]ReviewComment, 0),
	}

	commentsURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/comments?pagelen=100", base, repo, number)
	if raw, cerr := forgeDoGETText(ctx, client, commentsURL, headers, forgeMaxBodyBytes, token, "pullrequest:read"); cerr == nil {
		var parsed struct {
			Values []struct {
				ID        int64  `json:"id"`
				Deleted   bool   `json:"deleted"`
				CreatedOn string `json:"created_on"`
				Content   struct {
					Raw string `json:"raw"`
				} `json:"content"`
				User struct {
					Nickname    string `json:"nickname"`
					Username    string `json:"username"`
					DisplayName string `json:"display_name"`
				} `json:"user"`
				Inline *struct {
					Path string `json:"path"`
					From int    `json:"from"`
					To   int    `json:"to"`
				} `json:"inline"`
			} `json:"values"`
		}
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			for _, it := range parsed.Values {
				if it.Deleted {
					continue
				}
				rc := ReviewComment{
					ID:        "bb-" + strconv.FormatInt(it.ID, 10),
					Author:    firstNonEmpty(it.User.Nickname, it.User.Username, it.User.DisplayName),
					Body:      it.Content.Raw,
					CreatedAt: it.CreatedOn,
					Kind:      "comment",
				}
				if it.Inline != nil && strings.TrimSpace(it.Inline.Path) != "" {
					rc.Kind = "inline"
					rc.Path = it.Inline.Path
					if it.Inline.To > 0 {
						rc.Line = it.Inline.To
						rc.Side = "RIGHT"
					} else if it.Inline.From > 0 {
						rc.Line = it.Inline.From
						rc.Side = "LEFT"
					}
				}
				thread.Comments = append(thread.Comments, rc)
			}
		}
	}

	sort.SliceStable(thread.Comments, func(i, j int) bool {
		return thread.Comments[i].CreatedAt < thread.Comments[j].CreatedAt
	})
	return thread, nil
}

func (b *bitbucketProvider) PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	if _, _, err := forgeValidateRepo(repo); err != nil {
		return fmt.Errorf("invalid Bitbucket repository %q: %w", repo, err)
	}
	base, err := b.apiBase(acct)
	if err != nil {
		return err
	}
	inlineObj := map[string]any{"path": path}
	if normalizeInlineSide(side) == "LEFT" {
		inlineObj["from"] = line
	} else {
		inlineObj["to"] = line
	}
	payload := map[string]any{
		"content": map[string]string{"raw": body},
		"inline":  inlineObj,
	}
	reqURL := fmt.Sprintf("%s/repositories/%s/pullrequests/%d/comments", base, repo, number)
	if _, _, err := forgeDoJSON(ctx, b.httpClient(), http.MethodPost, reqURL, b.authHeaders(token), payload, token, "pullrequest:write"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (a *azureDevOpsProvider) GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	base, err := a.apiBase(acct)
	if err != nil {
		return PullRequestThread{}, err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return PullRequestThread{}, err
	}
	headers := a.authHeaders(token)
	client := a.httpClient()
	prBase := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d", base, url.PathEscape(proj), url.PathEscape(repoName), number)

	prRaw, err := forgeDoGETText(ctx, client, prBase+"?"+adoAPIVersion, headers, forgeMaxBodyBytes, token, "Code (Read)")
	if err != nil {
		return PullRequestThread{}, err
	}
	var prMeta struct {
		Title        string `json:"title"`
		Description  string `json:"description"`
		Status       string `json:"status"`
		CreationDate string `json:"creationDate"`
		CreatedBy    struct {
			DisplayName string `json:"displayName"`
			UniqueName  string `json:"uniqueName"`
		} `json:"createdBy"`
	}
	if err := json.Unmarshal([]byte(prRaw), &prMeta); err != nil {
		return PullRequestThread{}, fmt.Errorf("parse Azure DevOps PR details: %w", err)
	}

	thread := PullRequestThread{
		Title:       prMeta.Title,
		Description: prMeta.Description,
		Author:      firstNonEmpty(prMeta.CreatedBy.DisplayName, prMeta.CreatedBy.UniqueName),
		State:       strings.ToLower(prMeta.Status),
		CreatedAt:   prMeta.CreationDate,
		Comments:    make([]ReviewComment, 0),
	}

	threadsURL := prBase + "/threads?" + adoAPIVersion
	if raw, terr := forgeDoGETText(ctx, client, threadsURL, headers, forgeMaxBodyBytes, token, "Pull Request Threads (Read)"); terr == nil {
		var parsed struct {
			Value []struct {
				ID            int  `json:"id"`
				IsDeleted     bool `json:"isDeleted"`
				ThreadContext *struct {
					FilePath       string `json:"filePath"`
					RightFileStart *struct {
						Line int `json:"line"`
					} `json:"rightFileStart"`
					LeftFileStart *struct {
						Line int `json:"line"`
					} `json:"leftFileStart"`
				} `json:"threadContext"`
				Comments []struct {
					ID            int    `json:"id"`
					Content       string `json:"content"`
					CommentType   any    `json:"commentType"`
					IsDeleted     bool   `json:"isDeleted"`
					PublishedDate string `json:"publishedDate"`
					Author        struct {
						DisplayName string `json:"displayName"`
						UniqueName  string `json:"uniqueName"`
					} `json:"author"`
				} `json:"comments"`
			} `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			for _, tItem := range parsed.Value {
				if tItem.IsDeleted {
					continue
				}
				for _, c := range tItem.Comments {
					if c.IsDeleted || isADOSystemComment(c.CommentType) || strings.TrimSpace(c.Content) == "" {
						continue
					}
					rc := ReviewComment{
						ID:        fmt.Sprintf("ado-%d-%d", tItem.ID, c.ID),
						Author:    firstNonEmpty(c.Author.DisplayName, c.Author.UniqueName),
						Body:      c.Content,
						CreatedAt: c.PublishedDate,
						Kind:      "comment",
					}
					if tItem.ThreadContext != nil && strings.TrimSpace(tItem.ThreadContext.FilePath) != "" {
						rc.Kind = "inline"
						rc.Path = strings.TrimPrefix(strings.TrimSpace(tItem.ThreadContext.FilePath), "/")
						if tItem.ThreadContext.RightFileStart != nil && tItem.ThreadContext.RightFileStart.Line > 0 {
							rc.Line = tItem.ThreadContext.RightFileStart.Line
							rc.Side = "RIGHT"
						} else if tItem.ThreadContext.LeftFileStart != nil && tItem.ThreadContext.LeftFileStart.Line > 0 {
							rc.Line = tItem.ThreadContext.LeftFileStart.Line
							rc.Side = "LEFT"
						}
					}
					thread.Comments = append(thread.Comments, rc)
				}
			}
		}
	}

	sort.SliceStable(thread.Comments, func(i, j int) bool {
		return thread.Comments[i].CreatedAt < thread.Comments[j].CreatedAt
	})
	return thread, nil
}

func isADOSystemComment(raw any) bool {
	switch v := raw.(type) {
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "system")
	case float64:
		return int(v) == 3
	default:
		return false
	}
}

func (a *azureDevOpsProvider) PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	base, err := a.apiBase(acct)
	if err != nil {
		return err
	}
	proj, repoName, err := adoValidateRepo(repo)
	if err != nil {
		return err
	}
	filePath := "/" + strings.TrimPrefix(strings.TrimSpace(path), "/")
	threadCtx := map[string]any{"filePath": filePath}
	pos := map[string]int{"line": line, "offset": 1}
	if normalizeInlineSide(side) == "LEFT" {
		threadCtx["leftFileStart"] = pos
		threadCtx["leftFileEnd"] = pos
	} else {
		threadCtx["rightFileStart"] = pos
		threadCtx["rightFileEnd"] = pos
	}
	payload := map[string]any{
		"comments": []map[string]any{
			{
				"parentCommentId": 0,
				"content":         body,
				"commentType":     1,
			},
		},
		"status":        1,
		"threadContext": threadCtx,
	}
	reqURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullrequests/%d/threads?%s",
		base, url.PathEscape(proj), url.PathEscape(repoName), number, adoAPIVersion)
	if _, _, err := forgeDoJSON(ctx, a.httpClient(), http.MethodPost, reqURL, a.authHeaders(token), payload, token, "Pull Request Threads (Read & write)"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}
