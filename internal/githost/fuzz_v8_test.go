package githost

import (
	"testing"
)

func FuzzParseForgeWebhookOrURL(f *testing.F) {
	seeds := []struct {
		rawURL string
		link   string
		repo   string
	}{
		{"https://api.github.com", `<https://api.github.com/search/issues?page=2>; rel="next"`, "owner/repo"},
		{"https://gitlab.example.com/api/v4", `<https://gitlab.example.com/api/v4/merge_requests?page=3>; rel="next", <https://gitlab.example.com/api/v4/merge_requests?page=1>; rel="prev"`, "group/sub/repo"},
		{"http://127.0.0.1:8080/api", `page:4`, "org/project"},
		{"http://169.254.169.254/latest/meta-data", "", "../evil"},
		{"javascript:alert(1)", `<invalid>; rel="next"`, ""},
		{"https://user:pass@github.com/api/v3", `<https://x.test?page=-1>; rel="next"`, "a/b/c"},
		{"", "", ""},
	}
	for _, s := range seeds {
		f.Add(s.rawURL, s.link, s.repo)
	}

	f.Fuzz(func(t *testing.T, rawURL, link, repo string) {
		if len(rawURL)+len(link)+len(repo) > 8<<10 {
			return
		}
		_, _ = ValidateBaseURL(rawURL)
		_, _ = ValidateBaseURLForProvider("github", rawURL)
		_, _ = ValidateBaseURLForProvider("gitlab", rawURL)
		if n, ok := parseNextPageFromLinkHeader(link); ok && n < 2 {
			t.Fatalf("parseNextPageFromLinkHeader(%q) returned invalid next page %d", link, n)
		}
		if p := parsePageCursor(link); p < 1 {
			t.Fatalf("parsePageCursor(%q) returned invalid page %d", link, p)
		}
		_, _, _ = forgeValidateRepo(repo)
		_, _, _ = adoValidateRepo(repo)
		_ = forgeParseUnifiedDiff(link)
		_, _ = forgeParseDiffGitHeader(repo)
	})
}
