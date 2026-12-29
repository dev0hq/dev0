package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
	"github.com/dev0hq/dev0/internal/registry"
	"github.com/dev0hq/dev0/internal/store"
)

// PullRequest is the normalized PR/MR model returned by GitHub, GitLab, and future providers.
type PullRequest struct {
	ID         string `json:"id"`
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Repo       string `json:"repo"`
	Author     string `json:"author"`
	State      string `json:"state"`
	Draft      bool   `json:"draft"`
	HeadBranch string `json:"headBranch"`
	BaseBranch string `json:"baseBranch"`
	CIStatus   string `json:"ciStatus"` // success, failed, pending, unknown
	WebURL     string `json:"webUrl"`
	UpdatedAt  string `json:"updatedAt"`
	AccountID  string `json:"accountId"`
	Provider   string `json:"provider"`
	Scope      string `json:"scope"` // all, authored, review
}

// AccountTestResult summarizes a live connectivity and scope check against a Git host account.
type AccountTestResult struct {
	OK        bool   `json:"ok"`
	Username  string `json:"username,omitempty"`
	OpenCount int    `json:"openCount"`
	Error     string `json:"error,omitempty"`
}

// DiffFile describes one changed file inside a PR/MR.
type DiffFile struct {
	Path  string `json:"path"`
	Patch string `json:"patch"`
}

// Provider fetches read-only PR/MR metadata using a PAT stored in Windows Credential Manager.
type Provider interface {
	ListPRs(ctx context.Context, acct store.GitAccount, token string, scope string) ([]PullRequest, error)
	GetDiff(ctx context.Context, acct store.GitAccount, token string, repo string, number int) ([]DiffFile, error)
}

// PaginatedProvider is optionally implemented by providers supporting paged PR/MR listing.
type PaginatedProvider interface {
	ListPRsPage(ctx context.Context, acct store.GitAccount, token string, scope string, page int) ([]PullRequest, error)
}

// ReviewWriter is optionally implemented by providers supporting interactive PR/MR write actions and CI logs.
type ReviewWriter interface {
	Approve(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	RequestChanges(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	PostComment(ctx context.Context, acct store.GitAccount, token, repo string, number int, body string) error
	MergePR(ctx context.Context, acct store.GitAccount, token, repo string, number int, method string) error
	GetCILogs(ctx context.Context, acct store.GitAccount, token, repo string, number int) (string, error)
}

// ReviewCapabilities describes interactive review actions supported by a Git account's provider.
type ReviewCapabilities struct {
	CanApprove        bool   `json:"canApprove"`
	CanRequestChanges bool   `json:"canRequestChanges"`
	CanComment        bool   `json:"canComment"`
	CanMerge          bool   `json:"canMerge"`
	CanViewCILogs     bool   `json:"canViewCILogs"`
	CanResolveThreads bool   `json:"canResolveThreads"`
	Notes             string `json:"notes,omitempty"`
}

// ScopeError indicates a provider rejected a request due to HTTP 403 or insufficient token scopes.
type ScopeError struct {
	Provider      string
	Action        string
	StatusCode    int
	RequiredScope string
	Message       string
}

func (e *ScopeError) Error() string {
	scope := strings.TrimSpace(e.RequiredScope)
	msg := strings.TrimSpace(e.Message)
	if msg != "" {
		msg = " (" + msg + ")"
	}
	if scope != "" {
		return fmt.Sprintf("HTTP %d %s denied for %s: token is missing required scope (%s)%s", e.StatusCode, e.Action, e.Provider, scope, msg)
	}
	return fmt.Sprintf("HTTP %d %s denied for %s: insufficient token permissions%s", e.StatusCode, e.Action, e.Provider, msg)
}

// NewScopeError constructs a sanitized ScopeError with secrets redacted from message.
func NewScopeError(provider, action string, statusCode int, requiredScope, message string) *ScopeError {
	return &ScopeError{
		Provider:      strings.TrimSpace(provider),
		Action:        strings.TrimSpace(action),
		StatusCode:    statusCode,
		RequiredScope: strings.TrimSpace(requiredScope),
		Message:       store.Redact(strings.TrimSpace(message)),
	}
}

const (
	etagCacheMaxEntries = 64
	etagCacheMaxBytes   = 32 << 20 // 32 MiB
	etagCacheTTL        = 10 * time.Minute
)

var (
	providers      = registry.New[Provider]()
	etagCache      = newBoundedETagCache(etagCacheMaxEntries, etagCacheMaxBytes, etagCacheTTL)
	glAuthCache    = newGitLabAuthCache(etagCacheTTL)
	testAccountSeq uint64
	testAccountMu  sync.Mutex
)

var githubRepoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

// isDisallowedPrivateAllowedIP blocks cloud metadata/link-local (169.254.0.0/16, fe80::/10),
// 0.0.0.0/8, CGNAT (100.64.0.0/10), multicast, unspecified, and loopback unless allowLoopback is true,
// while permitting RFC1918/RFC4193 private LAN/VPN IPs for configured HTTPS self-hosted GitLab servers.
func isDisallowedPrivateAllowedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		if ip4[0] == 0 {
			return true
		}
		// CGNAT 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	if ip.IsLoopback() {
		return !allowLoopback
	}
	return ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func newPrivateAllowedDialContext(timeout, keepAlive time.Duration) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: keepAlive,
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		allowLoop := netguard.IsLoopbackHost(host)
		if ip := net.ParseIP(host); ip != nil {
			if isDisallowedPrivateAllowedIP(ip, allowLoop) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s", ip)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %s", host)
		}
		for _, ipAddr := range ips {
			if isDisallowedPrivateAllowedIP(ipAddr.IP, allowLoop) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s for host %s", ipAddr.IP, host)
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("dial failed")
	}
}

func validateBaseURLWithPolicy(baseURL string, allowPrivateHTTPS bool) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Host == "" {
		return "", fmt.Errorf("base URL must include a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("base URL must not embed credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimSpace(u.Hostname())
	isLoop := isLoopbackHost(host)
	if !isLoop {
		if ip := net.ParseIP(host); ip != nil {
			disallowed := netguard.IsDisallowedIP(ip, false)
			if allowPrivateHTTPS && scheme == "https" {
				disallowed = isDisallowedPrivateAllowedIP(ip, false)
			}
			if disallowed {
				return "", fmt.Errorf("base URL IP %q is not allowed", host)
			}
		}
	}
	switch scheme {
	case "https":
		return trimmed, nil
	case "http":
		if isLoop {
			return trimmed, nil
		}
		return "", fmt.Errorf("base URL must use https:// for non-loopback host %q", host)
	default:
		return "", fmt.Errorf("base URL must use https:// (got scheme %q)", u.Scheme)
	}
}

// ValidateBaseURL requires https:// (allowing http:// only for loopback addresses).
func ValidateBaseURL(baseURL string) (string, error) {
	return validateBaseURLWithPolicy(baseURL, false)
}

// ValidateBaseURLForProvider validates baseURL using provider-specific policies.
// For self-hosted HTTPS GitLab instances, RFC1918/RFC4193 LAN/VPN IPs are allowed
// while cloud metadata, link-local, 0.0.0.0/8, CGNAT, and multicast ranges stay blocked.
func ValidateBaseURLForProvider(provider, baseURL string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(provider), "gitlab") {
		return validateBaseURLWithPolicy(baseURL, true)
	}
	return ValidateBaseURL(baseURL)
}

func newProviderClient() *http.Client {
	return newProviderClientWithPolicy(false)
}

func newGitLabClient() *http.Client {
	return newProviderClientWithPolicy(true)
}

func newProviderClientWithPolicy(allowPrivateHTTPS bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if allowPrivateHTTPS {
		transport.DialContext = newPrivateAllowedDialContext(10*time.Second, 30*time.Second)
	} else {
		transport.DialContext = netguard.NewDialContext(10*time.Second, 30*time.Second, true)
	}
	return &http.Client{
		Timeout:   12 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			orig := via[0].URL
			if strings.EqualFold(orig.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing HTTPS to %s redirect", req.URL.Scheme)
			}
			if !strings.EqualFold(req.URL.Scheme, orig.Scheme) || !strings.EqualFold(req.URL.Host, orig.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("PRIVATE-TOKEN")
				return fmt.Errorf("refusing cross-origin redirect to %s", req.URL.Host)
			}
			return nil
		},
	}
}

func init() {
	_ = providers.Register("github", &githubProvider{client: newProviderClient()})
	_ = providers.Register("gitlab", &gitlabProvider{client: newGitLabClient()})
}

// RegisterProvider enables adding Gitea, Forgejo, or Bitbucket later without touching core views.
func RegisterProvider(name string, p Provider) error {
	return providers.Register(strings.ToLower(name), p)
}

// RegisteredProviders returns available Git host provider names.
func RegisteredProviders() []string { return providers.Keys() }

// ListPullRequests queries a connected account's provider (page 1).
func ListPullRequests(ctx context.Context, acct store.GitAccount, token, scope string) ([]PullRequest, error) {
	return ListPullRequestsPage(ctx, acct, token, scope, 1)
}

// ListPullRequestsPage queries page (1-based) of open PRs/MRs from a connected provider.
func ListPullRequestsPage(ctx context.Context, acct store.GitAccount, token, scope string, page int) ([]PullRequest, error) {
	if page < 1 {
		page = 1
	}
	p, ok := providers.Get(strings.ToLower(acct.Provider))
	if !ok {
		return nil, fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	if pp, ok := p.(PaginatedProvider); ok {
		return pp.ListPRsPage(ctx, acct, token, scope, page)
	}
	return p.ListPRs(ctx, acct, token, scope)
}

// GetPullRequestDiff fetches changed files and unified patches for one PR/MR.
func GetPullRequestDiff(ctx context.Context, acct store.GitAccount, token, repo string, number int) ([]DiffFile, error) {
	p, ok := providers.Get(strings.ToLower(acct.Provider))
	if !ok {
		return nil, fmt.Errorf("unsupported git provider %q", acct.Provider)
	}
	return p.GetDiff(ctx, acct, token, repo, number)
}

func normalizeScope(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "authored":
		return "authored"
	case "review":
		return "review"
	case "all", "":
		return "all"
	default:
		return strings.ToLower(strings.TrimSpace(scope))
	}
}

// TestAccount performs a live connectivity check, resolves the authenticated username,
// and counts open PRs/MRs visible under scope="all" without polluting the account's cache.
func TestAccount(ctx context.Context, acct store.GitAccount, token string) AccountTestResult {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return AccountTestResult{OK: false, Error: "Personal access token is required."}
	}
	providerName := strings.ToLower(strings.TrimSpace(acct.Provider))
	p, ok := providers.Get(providerName)
	if !ok {
		return AccountTestResult{OK: false, Error: fmt.Sprintf("unsupported git provider %q", acct.Provider)}
	}
	testAccountMu.Lock()
	testAccountSeq++
	ephemeralID := fmt.Sprintf("__test__:%s:%d", providerName, testAccountSeq)
	testAccountMu.Unlock()
	testAcct := acct
	testAcct.ID = ephemeralID
	testAcct.Provider = providerName
	defer EvictAccount(ephemeralID)

	redactErr := func(err error) string {
		if err == nil {
			return ""
		}
		msg := err.Error()
		if tok != "" {
			msg = strings.ReplaceAll(msg, tok, "[REDACTED]")
		}
		return store.Redact(strings.TrimSpace(msg))
	}

	var username string
	var userErr error
	switch prov := p.(type) {
	case *gitlabProvider:
		base, err := prov.apiBase(testAcct)
		if err != nil {
			return AccountTestResult{OK: false, Error: redactErr(err)}
		}
		_, username, userErr = prov.currentUser(ctx, testAcct, tok, base)
	case *githubProvider:
		base, err := prov.apiBase(testAcct)
		if err != nil {
			return AccountTestResult{OK: false, Error: redactErr(err)}
		}
		raw, err := doCachedGET(ctx, prov.client, ephemeralID, base+"/user", map[string]string{
			"Authorization": "Bearer " + tok,
			"Accept":        "application/vnd.github+json",
			"User-Agent":    "dev0",
		})
		if err != nil {
			userErr = err
		} else {
			var u struct {
				Login string `json:"login"`
			}
			if json.Unmarshal(raw, &u) == nil {
				username = u.Login
			}
		}
	case *bitbucketProvider:
		base, err := prov.apiBase(testAcct)
		if err != nil {
			return AccountTestResult{OK: false, Error: redactErr(err)}
		}
		raw, err := doCachedGET(ctx, prov.httpClient(), ephemeralID, base+"/user", prov.authHeaders(tok))
		if err != nil {
			userErr = err
		} else {
			var u struct {
				Username    string `json:"username"`
				Nickname    string `json:"nickname"`
				DisplayName string `json:"display_name"`
			}
			if json.Unmarshal(raw, &u) == nil {
				username = firstNonEmpty(u.Username, u.Nickname, u.DisplayName)
			}
		}
	case *giteaProvider:
		base, err := prov.apiBase(testAcct)
		if err != nil {
			return AccountTestResult{OK: false, Error: redactErr(err)}
		}
		raw, err := doCachedGET(ctx, prov.httpClient(), ephemeralID, base+"/user", prov.authHeaders(tok))
		if err != nil {
			userErr = err
		} else {
			var u struct {
				Login string `json:"login"`
			}
			if json.Unmarshal(raw, &u) == nil {
				username = u.Login
			}
		}
	case *azureDevOpsProvider:
		base, err := prov.apiBase(testAcct)
		if err != nil {
			return AccountTestResult{OK: false, Error: redactErr(err)}
		}
		raw, err := doCachedGET(ctx, prov.httpClient(), ephemeralID, base+"/_apis/connectionData?api-version=7.1-preview", prov.authHeaders(tok))
		if err != nil {
			userErr = err
		} else {
			var cd struct {
				AuthenticatedUser struct {
					ProviderDisplayName string `json:"providerDisplayName"`
					CustomDisplayName   string `json:"customDisplayName"`
					ID                  string `json:"id"`
				} `json:"authenticatedUser"`
			}
			if json.Unmarshal(raw, &cd) == nil {
				username = firstNonEmpty(cd.AuthenticatedUser.CustomDisplayName, cd.AuthenticatedUser.ProviderDisplayName, cd.AuthenticatedUser.ID)
			}
		}
	}
	if userErr != nil {
		return AccountTestResult{OK: false, Error: redactErr(userErr)}
	}

	prs, err := ListPullRequestsPage(ctx, testAcct, tok, "all", 1)
	if err != nil {
		return AccountTestResult{OK: false, Username: username, Error: redactErr(err)}
	}
	return AccountTestResult{OK: true, Username: username, OpenCount: len(prs)}
}
