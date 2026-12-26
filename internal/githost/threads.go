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

// ReviewComment represents a single conversation, review summary, or inline diff comment.
type ReviewComment struct {
	ID        string `json:"id"`
	ThreadID  string `json:"threadId,omitempty"`
	Resolved  bool   `json:"resolved,omitempty"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
	Path      string `json:"path,omitempty"`
	Line      int    `json:"line,omitempty"`
	Side      string `json:"side,omitempty"` // RIGHT | LEFT | ""
	Kind      string `json:"kind"`           // comment | inline | review
	State     string `json:"state,omitempty"`
}

// PullRequestThread holds a PR/MR description and its chronological conversation & inline comments.
type PullRequestThread struct {
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Author      string          `json:"author"`
	State       string          `json:"state"`
	CreatedAt   string          `json:"createdAt"`
	Comments    []ReviewComment `json:"comments"`
}

// ThreadProvider is optionally implemented by forges supporting PR/MR threads and inline diff comments.
type ThreadProvider interface {
	GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error)
	PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error
}

var (
	_ ThreadProvider = (*githubProvider)(nil)
	_ ThreadProvider = (*gitlabProvider)(nil)
	_ ThreadProvider = (*giteaProvider)(nil)
	_ ThreadProvider = (*bitbucketProvider)(nil)
	_ ThreadProvider = (*azureDevOpsProvider)(nil)
)

func lookupThreadProvider(providerName string) (ThreadProvider, error) {
	key := strings.ToLower(strings.TrimSpace(providerName))
	p, ok := providers.Get(key)
	if !ok {
		return nil, fmt.Errorf("unsupported git provider %q", providerName)
	}
	tp, ok := p.(ThreadProvider)
	if !ok {
		return nil, fmt.Errorf("git provider %q does not support PR/MR conversation threads yet", providerName)
	}
	return tp, nil
}

func normalizeInlineSide(side string) string {
	if strings.EqualFold(strings.TrimSpace(side), "LEFT") {
		return "LEFT"
	}
	return "RIGHT"
}

// GetPullRequestThread fetches the PR/MR description, conversation timeline, and inline diff comments.
func GetPullRequestThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	if err := validatePRNumber(number); err != nil {
		return PullRequestThread{}, err
	}
	tp, err := lookupThreadProvider(acct.Provider)
	if err != nil {
		return PullRequestThread{}, err
	}
	return tp.GetThread(ctx, acct, token, repo, number)
}

// PostInlineReviewComment posts a line-anchored inline diff comment on a PR/MR.
func PostInlineReviewComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	if err := validatePRNumber(number); err != nil {
		return err
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return fmt.Errorf("file path is required for inline review comments")
	}
	if line <= 0 {
		return fmt.Errorf("line number must be positive (got %d)", line)
	}
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	tp, err := lookupThreadProvider(acct.Provider)
	if err != nil {
		return err
	}
	return tp.PostInlineComment(ctx, acct, token, repo, number, cleanPath, line, normalizeInlineSide(side), strings.TrimSpace(body))
}

func (g *githubProvider) GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	if err := validateGitHubRepo(repo); err != nil {
		return PullRequestThread{}, err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return PullRequestThread{}, err
	}
	headers := githubHeaders(token)

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prRaw, _, err := doBoundedGET(ctx, g.client, prURL, headers, maxWriteRespBytes, "github", "thread", token)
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
	if err := json.Unmarshal(prRaw, &prMeta); err != nil {
		return PullRequestThread{}, fmt.Errorf("parse GitHub PR details: %w", err)
	}

	thread := PullRequestThread{
		Title:       prMeta.Title,
		Description: prMeta.Body,
		Author:      prMeta.User.Login,
		State:       prMeta.State,
		CreatedAt:   prMeta.CreatedAt,
		Comments:    make([]ReviewComment, 0),
	}

	// 1. Issue (general conversation) comments.
	issueCommentsURL := fmt.Sprintf("%s/repos/%s/issues/%d/comments?per_page=100", base, repo, number)
	if raw, _, gerr := doBoundedGET(ctx, g.client, issueCommentsURL, headers, maxWriteRespBytes, "github", "thread", token); gerr == nil {
		var items []struct {
			ID        int64  `json:"id"`
			Body      string `json:"body"`
			CreatedAt string `json:"created_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal(raw, &items) == nil {
			for _, it := range items {
				thread.Comments = append(thread.Comments, ReviewComment{
					ID:        "issue-" + strconv.FormatInt(it.ID, 10),
					Author:    it.User.Login,
					Body:      it.Body,
					CreatedAt: it.CreatedAt,
					Kind:      "comment",
				})
			}
		}
	}

	// 2. Inline pull request review comments.
	inlineURL := fmt.Sprintf("%s/repos/%s/pulls/%d/comments?per_page=100", base, repo, number)
	if raw, _, gerr := doBoundedGET(ctx, g.client, inlineURL, headers, maxWriteRespBytes, "github", "thread", token); gerr == nil {
		var items []struct {
			ID           int64  `json:"id"`
			Body         string `json:"body"`
			Path         string `json:"path"`
			Line         int    `json:"line"`
			OriginalLine int    `json:"original_line"`
			Side         string `json:"side"`
			CreatedAt    string `json:"created_at"`
			User         struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal(raw, &items) == nil {
			threadMeta := g.fetchGitHubReviewThreadMeta(ctx, base, headers, repo, number, token)
			for _, it := range items {
				ln := it.Line
				if ln <= 0 {
					ln = it.OriginalLine
				}
				tm := threadMeta[it.ID]
				thread.Comments = append(thread.Comments, ReviewComment{
					ID:        "inline-" + strconv.FormatInt(it.ID, 10),
					ThreadID:  tm.threadID,
					Resolved:  tm.resolved,
					Author:    it.User.Login,
					Body:      it.Body,
					CreatedAt: it.CreatedAt,
					Path:      it.Path,
					Line:      ln,
					Side:      normalizeInlineSide(it.Side),
					Kind:      "inline",
				})
			}
		}
	}

	// 3. Review submissions (approvals / change requests / summary comments).
	reviewsURL := fmt.Sprintf("%s/repos/%s/pulls/%d/reviews?per_page=100", base, repo, number)
	if raw, _, gerr := doBoundedGET(ctx, g.client, reviewsURL, headers, maxWriteRespBytes, "github", "thread", token); gerr == nil {
		var items []struct {
			ID          int64  `json:"id"`
			Body        string `json:"body"`
			State       string `json:"state"`
			SubmittedAt string `json:"submitted_at"`
			User        struct {
				Login string `json:"login"`
			} `json:"user"`
		}
		if json.Unmarshal(raw, &items) == nil {
			for _, it := range items {
				if strings.TrimSpace(it.Body) == "" && strings.EqualFold(it.State, "COMMENTED") {
					continue
				}
				thread.Comments = append(thread.Comments, ReviewComment{
					ID:        "review-" + strconv.FormatInt(it.ID, 10),
					Author:    it.User.Login,
					Body:      it.Body,
					CreatedAt: it.SubmittedAt,
					Kind:      "review",
					State:     strings.ToLower(it.State),
				})
			}
		}
	}

	sort.SliceStable(thread.Comments, func(i, j int) bool {
		return thread.Comments[i].CreatedAt < thread.Comments[j].CreatedAt
	})
	return thread, nil
}

type githubThreadMeta struct {
	threadID string
	resolved bool
}

func (g *githubProvider) fetchGitHubReviewThreadMeta(ctx context.Context, base string, headers map[string]string, repo string, number int, token string) map[int64]githubThreadMeta {
	parts := strings.SplitN(repo, "/", 2)
	if len(parts) != 2 {
		return nil
	}
	query := `query($owner:String!,$name:String!,$num:Int!){repository(owner:$owner,name:$name){pullRequest(number:$num){reviewThreads(first:100){nodes{id isResolved comments(first:100){nodes{databaseId}}}}}}}`
	payload := map[string]any{
		"query": query,
		"variables": map[string]any{
			"owner": parts[0],
			"name":  parts[1],
			"num":   number,
		},
	}
	raw, err := doJSONRequest(ctx, g.client, http.MethodPost, githubGraphQLURL(base), headers, payload, "github", "thread_meta", token)
	if err != nil {
		return nil
	}
	var resp struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					ReviewThreads struct {
						Nodes []struct {
							ID         string `json:"id"`
							IsResolved bool   `json:"isResolved"`
							Comments   struct {
								Nodes []struct {
									DatabaseID int64 `json:"databaseId"`
								} `json:"nodes"`
							} `json:"comments"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}
	out := make(map[int64]githubThreadMeta)
	for _, th := range resp.Data.Repository.PullRequest.ReviewThreads.Nodes {
		if strings.TrimSpace(th.ID) == "" {
			continue
		}
		for _, c := range th.Comments.Nodes {
			if c.DatabaseID > 0 {
				out[c.DatabaseID] = githubThreadMeta{threadID: th.ID, resolved: th.IsResolved}
			}
		}
	}
	return out
}

func (g *githubProvider) PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	if err := validateGitHubRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	headers := githubHeaders(token)

	prURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, repo, number)
	prRaw, _, err := doBoundedGET(ctx, g.client, prURL, headers, maxWriteRespBytes, "github", "inline_comment", token)
	if err != nil {
		return err
	}
	var prHead struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(prRaw, &prHead); err != nil {
		return fmt.Errorf("parse GitHub PR head SHA: %w", err)
	}
	headSHA := strings.TrimSpace(prHead.Head.SHA)
	if headSHA == "" {
		return fmt.Errorf("GitHub PR #%d is missing head commit SHA", number)
	}

	payload := map[string]any{
		"body":      body,
		"commit_id": headSHA,
		"path":      path,
		"line":      line,
		"side":      normalizeInlineSide(side),
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/comments", base, repo, number)
	if _, err := doJSONRequest(ctx, g.client, http.MethodPost, u, headers, payload, "github", "inline_comment", token); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}

func (g *gitlabProvider) GetThread(ctx context.Context, acct store.GitAccount, token, repo string, number int) (PullRequestThread, error) {
	if err := validateGitLabRepo(repo); err != nil {
		return PullRequestThread{}, err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return PullRequestThread{}, err
	}
	enc := url.PathEscape(repo)

	mrURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d", base, enc, number)
	mrRaw, _, err := g.doBoundedGETWithAuth(ctx, acct, token, mrURL, maxWriteRespBytes, "thread")
	if err != nil {
		return PullRequestThread{}, err
	}
	var mrMeta struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		State       string `json:"state"`
		CreatedAt   string `json:"created_at"`
		Author      struct {
			Username string `json:"username"`
		} `json:"author"`
	}
	if err := json.Unmarshal(mrRaw, &mrMeta); err != nil {
		return PullRequestThread{}, fmt.Errorf("parse GitLab MR details: %w", err)
	}

	thread := PullRequestThread{
		Title:       mrMeta.Title,
		Description: mrMeta.Description,
		Author:      mrMeta.Author.Username,
		State:       mrMeta.State,
		CreatedAt:   mrMeta.CreatedAt,
		Comments:    make([]ReviewComment, 0),
	}

	discURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d/discussions?per_page=100", base, enc, number)
	if raw, _, derr := g.doBoundedGETWithAuth(ctx, acct, token, discURL, maxWriteRespBytes, "thread"); derr == nil {
		var discussions []struct {
			ID    string `json:"id"`
			Notes []struct {
				ID         int64  `json:"id"`
				Body       string `json:"body"`
				System     bool   `json:"system"`
				Resolvable bool   `json:"resolvable"`
				Resolved   bool   `json:"resolved"`
				CreatedAt  string `json:"created_at"`
				Author     struct {
					Username string `json:"username"`
				} `json:"author"`
				Position *struct {
					NewPath string `json:"new_path"`
					OldPath string `json:"old_path"`
					NewLine int    `json:"new_line"`
					OldLine int    `json:"old_line"`
				} `json:"position"`
			} `json:"notes"`
		}
		if json.Unmarshal(raw, &discussions) == nil {
			for _, d := range discussions {
				discID := strings.TrimSpace(d.ID)
				for _, n := range d.Notes {
					if n.System {
						continue
					}
					rc := ReviewComment{
						ID:        "gl-" + strconv.FormatInt(n.ID, 10),
						Author:    n.Author.Username,
						Body:      n.Body,
						CreatedAt: n.CreatedAt,
						Kind:      "comment",
					}
					if n.Resolvable && discID != "" {
						rc.ThreadID = discID
						rc.Resolved = n.Resolved
					}
					if n.Position != nil && (n.Position.NewPath != "" || n.Position.OldPath != "") {
						rc.Kind = "inline"
						if n.Position.NewPath != "" {
							rc.Path = n.Position.NewPath
						} else {
							rc.Path = n.Position.OldPath
						}
						if n.Position.NewLine > 0 {
							rc.Line = n.Position.NewLine
							rc.Side = "RIGHT"
						} else if n.Position.OldLine > 0 {
							rc.Line = n.Position.OldLine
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

func (g *gitlabProvider) PostInlineComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, path string, line int, side, body string) error {
	if err := validateGitLabRepo(repo); err != nil {
		return err
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return err
	}
	enc := url.PathEscape(repo)

	mrURL := fmt.Sprintf("%s/projects/%s/merge_requests/%d", base, enc, number)
	mrRaw, _, err := g.doBoundedGETWithAuth(ctx, acct, token, mrURL, maxWriteRespBytes, "inline_comment")
	if err != nil {
		return err
	}
	var mrRefs struct {
		DiffRefs struct {
			BaseSHA  string `json:"base_sha"`
			StartSHA string `json:"start_sha"`
			HeadSHA  string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	if err := json.Unmarshal(mrRaw, &mrRefs); err != nil {
		return fmt.Errorf("parse GitLab MR diff_refs: %w", err)
	}
	if mrRefs.DiffRefs.HeadSHA == "" || mrRefs.DiffRefs.BaseSHA == "" {
		return fmt.Errorf("GitLab MR !%d is missing diff_refs SHAs", number)
	}
	startSHA := mrRefs.DiffRefs.StartSHA
	if startSHA == "" {
		startSHA = mrRefs.DiffRefs.BaseSHA
	}

	pos := map[string]any{
		"position_type": "text",
		"base_sha":      mrRefs.DiffRefs.BaseSHA,
		"start_sha":     startSHA,
		"head_sha":      mrRefs.DiffRefs.HeadSHA,
		"new_path":      path,
		"old_path":      path,
	}
	if normalizeInlineSide(side) == "LEFT" {
		pos["old_line"] = line
	} else {
		pos["new_line"] = line
	}

	payload := map[string]any{
		"body":     body,
		"position": pos,
	}
	u := fmt.Sprintf("%s/projects/%s/merge_requests/%d/discussions", base, enc, number)
	if _, err := g.doJSONWithAuth(ctx, acct, token, http.MethodPost, u, payload, "inline_comment"); err != nil {
		return err
	}
	EvictAccount(acct.ID)
	return nil
}
