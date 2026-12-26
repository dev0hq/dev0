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

type githubProvider struct{ client *http.Client }

func (g *githubProvider) apiBase(acct store.GitAccount) (string, error) {
	b := strings.TrimRight(strings.TrimSpace(acct.BaseURL), "/")
	if b == "" || strings.EqualFold(b, "https://github.com") {
		return "https://api.github.com", nil
	}
	validated, err := ValidateBaseURL(b)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(validated)
	if err == nil && strings.EqualFold(u.Hostname(), "api.github.com") {
		return "https://api.github.com", nil
	}
	hadV3 := false
	for strings.HasSuffix(strings.ToLower(validated), "/api/v3") {
		hadV3 = true
		validated = strings.TrimRight(validated[:len(validated)-len("/api/v3")], "/")
	}
	if hadV3 {
		return validated + "/api/v3", nil
	}
	return validated, nil
}

func (g *githubProvider) ListPRs(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return g.ListPRsPage(ctx, acct, token, scope, 1)
}

func (g *githubProvider) ListPRsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	if page < 1 {
		page = 1
	}
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	normScope := normalizeScope(scope)
	var q string
	switch normScope {
	case "authored":
		q = "is:pr is:open author:@me"
	case "review":
		q = "is:pr is:open review-requested:@me"
	default: // "all"
		q = "is:pr is:open involves:@me"
	}
	u := fmt.Sprintf("%s/search/issues?q=%s&per_page=30&page=%d", base, url.QueryEscape(q), page)
	headers := map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/vnd.github+json",
		"User-Agent":    "dev0",
	}
	body, err := doCachedGET(ctx, g.client, acct.ID, u, headers)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Items []struct {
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
		return nil, err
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
	// Enrich head/base branches and combined commit CI status in a bounded worker pool.
	g.enrichPullRequests(ctx, acct.ID, base, headers, out)
	return out, nil
}

func (g *githubProvider) enrichPullRequests(ctx context.Context, acctID, base string, headers map[string]string, out []PullRequest) {
	if len(out) == 0 {
		return
	}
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
				if !githubRepoRe.MatchString(pr.Repo) {
					continue
				}
				detailURL := fmt.Sprintf("%s/repos/%s/pulls/%d", base, pr.Repo, pr.Number)
				raw, derr := doCachedGET(ctx, g.client, acctID, detailURL, headers)
				if derr != nil {
					continue
				}
				var detail struct {
					Head struct {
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
				pr.HeadBranch = detail.Head.Ref
				pr.BaseBranch = detail.Base.Ref
				if detail.Head.SHA != "" {
					statusURL := fmt.Sprintf("%s/repos/%s/commits/%s/status", base, pr.Repo, url.PathEscape(detail.Head.SHA))
					if sraw, serr := doCachedGET(ctx, g.client, acctID, statusURL, headers); serr == nil {
						var status struct {
							State string `json:"state"`
						}
						if json.Unmarshal(sraw, &status) == nil {
							switch status.State {
							case "success":
								pr.CIStatus = "success"
							case "failure", "error":
								pr.CIStatus = "failed"
							case "pending":
								pr.CIStatus = "pending"
							}
						}
					}
				}
			}
		}()
	}
	wg.Wait()
}

func (g *githubProvider) GetDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	base, err := g.apiBase(acct)
	if err != nil {
		return nil, err
	}
	if !githubRepoRe.MatchString(repo) {
		return nil, fmt.Errorf("invalid GitHub repository %q", repo)
	}
	parts := strings.Split(repo, "/")
	if parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return nil, fmt.Errorf("invalid GitHub repository %q", repo)
	}
	u := fmt.Sprintf("%s/repos/%s/pulls/%d/files", base, repo, number)
	body, err := doCachedGET(ctx, g.client, acct.ID, u, map[string]string{
		"Authorization": "Bearer " + token,
		"Accept":        "application/vnd.github+json",
		"User-Agent":    "dev0",
	})
	if err != nil {
		return nil, err
	}
	var files []struct {
		Filename string `json:"filename"`
		Patch    string `json:"patch"`
	}
	if err := json.Unmarshal(body, &files); err != nil {
		return nil, err
	}
	out := make([]DiffFile, 0, len(files))
	for _, f := range files {
		out = append(out, DiffFile{Path: f.Filename, Patch: f.Patch})
	}
	return out, nil
}
