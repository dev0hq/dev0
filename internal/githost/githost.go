package githost

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type cachedResp struct {
	key       string
	accountID string
	etag      string
	body      []byte
	expiresAt time.Time
}

type boundedETagCache struct {
	mu         sync.Mutex
	maxEntries int
	maxBytes   int
	ttl        time.Duration
	totalBytes int
	entries    map[string]*list.Element
	order      *list.List // front = most recently used, back = least recently used
	now        func() time.Time
}

func newBoundedETagCache(maxEntries, maxBytes int, ttl time.Duration) *boundedETagCache {
	return &boundedETagCache{
		maxEntries: maxEntries,
		maxBytes:   maxBytes,
		ttl:        ttl,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
		now:        time.Now,
	}
}

func etagCacheKey(accountID, reqURL string) string {
	return accountID + "\x00" + reqURL
}

func (c *boundedETagCache) removeElementLocked(el *list.Element) {
	entry := el.Value.(*cachedResp)
	delete(c.entries, entry.key)
	c.order.Remove(el)
	c.totalBytes -= len(entry.body)
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
}

func (c *boundedETagCache) pruneExpiredLocked(now time.Time) {
	for el := c.order.Back(); el != nil; {
		prev := el.Prev()
		entry := el.Value.(*cachedResp)
		if !now.Before(entry.expiresAt) {
			c.removeElementLocked(el)
		}
		el = prev
	}
}

func (c *boundedETagCache) get(accountID, reqURL string) (cachedResp, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := etagCacheKey(accountID, reqURL)
	el, ok := c.entries[key]
	if !ok {
		return cachedResp{}, false
	}
	entry := el.Value.(*cachedResp)
	if entry.accountID != accountID || !c.now().Before(entry.expiresAt) {
		c.removeElementLocked(el)
		return cachedResp{}, false
	}
	c.order.MoveToFront(el)
	return cachedResp{
		key:       entry.key,
		accountID: entry.accountID,
		etag:      entry.etag,
		body:      append([]byte(nil), entry.body...),
		expiresAt: entry.expiresAt,
	}, true
}

func (c *boundedETagCache) touch(accountID, reqURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := etagCacheKey(accountID, reqURL)
	el, ok := c.entries[key]
	if !ok {
		return
	}
	entry := el.Value.(*cachedResp)
	if entry.accountID != accountID {
		return
	}
	entry.expiresAt = c.now().Add(c.ttl)
	c.order.MoveToFront(el)
}

func (c *boundedETagCache) set(accountID, reqURL, etag string, body []byte) {
	if etag == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneExpiredLocked(now)
	key := etagCacheKey(accountID, reqURL)
	if el, ok := c.entries[key]; ok {
		c.removeElementLocked(el)
	}
	if len(body) > c.maxBytes || c.maxEntries <= 0 {
		return
	}
	entry := &cachedResp{
		key:       key,
		accountID: accountID,
		etag:      etag,
		body:      append([]byte(nil), body...),
		expiresAt: now.Add(c.ttl),
	}
	el := c.order.PushFront(entry)
	c.entries[key] = el
	c.totalBytes += len(entry.body)
	for c.order.Len() > c.maxEntries || c.totalBytes > c.maxBytes {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.removeElementLocked(oldest)
	}
}

func (c *boundedETagCache) evictAccount(accountID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for el := c.order.Front(); el != nil; {
		next := el.Next()
		entry := el.Value.(*cachedResp)
		if entry.accountID == accountID {
			c.removeElementLocked(el)
		}
		el = next
	}
}

// EvictAccount purges all cached HTTP ETag responses and GitLab auth/user entries belonging to accountID.
func EvictAccount(accountID string) {
	etagCache.evictAccount(accountID)
	glAuthCache.evictAccount(accountID)
}

type httpStatusError struct {
	StatusCode int
	Host       string
	Body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d from %s: %s", e.StatusCode, e.Host, e.Body)
}

func isHTTPStatus(err error, status int) bool {
	if err == nil {
		return false
	}
	var se *httpStatusError
	if errors.As(err, &se) {
		return se.StatusCode == status
	}
	return strings.HasPrefix(err.Error(), fmt.Sprintf("HTTP %d ", status))
}

func tokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:8])
}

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

func doCachedGET(ctx context.Context, client *http.Client, accountID, reqURL string, headers map[string]string) ([]byte, error) {
	cached, hasCache := etagCache.get(accountID, reqURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if hasCache && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		if hasCache && cached.accountID == accountID && etagCache.now().Before(cached.expiresAt) {
			return cached.body, nil
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotModified && hasCache && cached.accountID == accountID {
		etagCache.touch(accountID, reqURL)
		return cached.body, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &httpStatusError{
			StatusCode: resp.StatusCode,
			Host:       req.Host,
			Body:       store.Redact(string(body)),
		}
	}
	if etag := resp.Header.Get("ETag"); etag != "" {
		etagCache.set(accountID, reqURL, etag, body)
	}
	return body, nil
}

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
	if len(out) > 0 {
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
					raw, derr := doCachedGET(ctx, g.client, acct.ID, detailURL, headers)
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
						if sraw, serr := doCachedGET(ctx, g.client, acct.ID, statusURL, headers); serr == nil {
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
	return out, nil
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
