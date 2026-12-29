package app

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// ShareTunnelRequest configures an optional named/reserved share tunnel start.
// Auth tokens are loaded server-side from SecretStore and never accepted or returned here.
type ShareTunnelRequest struct {
	Site      string `json:"site"`
	Provider  string `json:"provider"`
	LocalURL  string `json:"localUrl"`
	Subdomain string `json:"subdomain,omitempty"`
	Domain    string `json:"domain,omitempty"`
}

func tunnelSecretKey(provider string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(provider))
	if clean == "" {
		return "", fmt.Errorf("tunnel provider cannot be empty")
	}
	for _, registered := range share.ListProviders() {
		if strings.EqualFold(registered, clean) {
			return "tunnel_token_" + clean, nil
		}
	}
	return "", fmt.Errorf("unknown share provider %q", provider)
}

// GitStageFiles stages repo-relative paths inside a configured site root.
func (api *SitesAPI) GitStageFiles(repoPath string, paths []string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	if err := gitlocal.StageFiles(context.Background(), clean, paths); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	return nil
}

// GitUnstageFiles unstages repo-relative paths inside a configured site root.
func (api *SitesAPI) GitUnstageFiles(repoPath string, paths []string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	if err := gitlocal.UnstageFiles(context.Background(), clean, paths); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	return nil
}

// GitCommit commits staged changes with message and returns the new HEAD commit hash.
func (api *SitesAPI) GitCommit(repoPath, message string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	hash, err := gitlocal.Commit(context.Background(), clean, message)
	if err != nil {
		return "", err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("git", "ok", fmt.Sprintf("committed %s", shortHash(hash)))
	return hash, nil
}

// GitPush pushes commits to remote (defaults to origin) with optional branch and upstream tracking.
func (api *SitesAPI) GitPush(repoPath, remote, branch string, setUpstream bool) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	if err := gitlocal.Push(context.Background(), clean, remote, branch, setUpstream); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("git", "ok", "pushed commits")
	return nil
}

// GitFetch fetches updates from remote (defaults to origin).
func (api *SitesAPI) GitFetch(repoPath, remote string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	if err := gitlocal.Fetch(context.Background(), clean, remote); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	return nil
}

// GitDeleteBranch deletes a local branch (refusing HEAD, checked-out, or invalid refs).
func (api *SitesAPI) GitDeleteBranch(repoPath, branch string, force bool) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return err
	}
	if err := gitlocal.DeleteBranch(context.Background(), clean, branch, force); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("git", "info", fmt.Sprintf("deleted branch %s", strings.TrimSpace(branch)))
	return nil
}

// GitListWorktrees lists all worktrees registered for repoPath.
func (api *SitesAPI) GitListWorktrees(repoPath string) ([]gitlocal.WorktreeInfo, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	clean, err := validateDirInRoots(repoPath, deps.Config().WWWRoots)
	if err != nil {
		return nil, err
	}
	return gitlocal.ListWorktrees(context.Background(), clean)
}

// GitRemoveWorktree removes a linked worktree after verifying both paths sit inside configured site roots.
func (api *SitesAPI) GitRemoveWorktree(repoPath, wtPath string, force bool) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	roots := deps.Config().WWWRoots
	cleanRepo, err := validateDirInRoots(repoPath, roots)
	if err != nil {
		return err
	}
	cleanWT, err := validateDirInRoots(wtPath, roots)
	if err != nil {
		return err
	}
	if err := gitlocal.RemoveWorktree(context.Background(), cleanRepo, cleanWT, force); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("git", "info", fmt.Sprintf("removed worktree %s", cleanWT))
	return nil
}

// SetTunnelToken saves a tunnel provider auth token strictly in SecretStore (Windows Credential Manager).
func (api *SitesAPI) SetTunnelToken(provider, token string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.Secrets == nil {
		return fmt.Errorf("secret store unavailable")
	}
	key, err := tunnelSecretKey(provider)
	if err != nil {
		return err
	}
	cleanToken, err := share.ValidateAuthToken(token)
	if err != nil {
		return err
	}
	if cleanToken == "" {
		return fmt.Errorf("tunnel auth token cannot be empty")
	}
	if err := deps.Secrets.Set(key, cleanToken); err != nil {
		return fmt.Errorf("save tunnel token: %w", err)
	}
	deps.Log("share", "ok", fmt.Sprintf("saved auth token for %s", strings.ToLower(strings.TrimSpace(provider))))
	return nil
}

// DeleteTunnelToken removes a stored tunnel provider auth token from SecretStore.
func (api *SitesAPI) DeleteTunnelToken(provider string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.Secrets == nil {
		return fmt.Errorf("secret store unavailable")
	}
	key, err := tunnelSecretKey(provider)
	if err != nil {
		return err
	}
	if err := deps.Secrets.Delete(key); err != nil && !store.IsSecretNotFound(err) {
		return fmt.Errorf("delete tunnel token: %w", err)
	}
	deps.Log("share", "info", fmt.Sprintf("removed auth token for %s", strings.ToLower(strings.TrimSpace(provider))))
	return nil
}

// HasTunnelToken reports whether a non-empty auth token is saved for provider without returning the secret.
func (api *SitesAPI) HasTunnelToken(provider string) (bool, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return false, err
	}
	if deps.Secrets == nil {
		return false, fmt.Errorf("secret store unavailable")
	}
	key, err := tunnelSecretKey(provider)
	if err != nil {
		return false, err
	}
	val, err := deps.Secrets.Get(key)
	if err != nil {
		if store.IsSecretNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(val) != "", nil
}

// resolveShareDialTarget maps local .test URLs onto the configured loopback proxy address/port
// for providers that accept an explicit Host header (cloudflared, ngrok), avoiding hosts-file and
// non-default port failures while preserving host-header routing.
func resolveShareDialTarget(cfg config.Config, provider, localURL string) (dialURL, hostHeader string) {
	raw := strings.TrimSpace(localURL)
	u, err := url.Parse(raw)
	if err != nil {
		return raw, ""
	}
	host := strings.ToLower(u.Hostname())
	scheme := strings.ToLower(u.Scheme)
	if host == "" || host == "127.0.0.1" || host == "::1" || host == "localhost" {
		return raw, ""
	}
	hostHeader = host
	explicitPort := u.Port()
	port := 0
	if explicitPort != "" {
		if p, perr := strconv.Atoi(explicitPort); perr == nil && p > 0 && p <= 65535 {
			port = p
		}
	}
	if port == 0 {
		if scheme == "https" {
			port = cfg.Proxy.HTTPSPort
			if port <= 0 {
				port = 443
			}
		} else {
			port = cfg.Proxy.HTTPPort
			if port <= 0 {
				port = 80
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "cloudflared", "ngrok":
		bindAddr := strings.TrimSpace(cfg.BindAddress)
		if bindAddr == "" {
			bindAddr = "127.0.0.1"
		}
		return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(bindAddr, strconv.Itoa(port))), hostHeader
	default:
		defaultPort := 80
		if scheme == "https" {
			defaultPort = 443
		}
		if explicitPort == "" && port != defaultPort {
			u.Host = net.JoinHostPort(host, strconv.Itoa(port))
			return u.String(), hostHeader
		}
		return raw, hostHeader
	}
}

// StartShareWithOptions starts a share tunnel with optional subdomain/domain, pulling any saved
// auth token from SecretStore and passing it strictly via process environment variables.
func (api *SitesAPI) StartShareWithOptions(req ShareTunnelRequest) (share.TunnelInfo, error) {
	sm, deps, err := api.m.state()
	if err != nil {
		return share.TunnelInfo{}, err
	}
	cleanProvider := strings.ToLower(strings.TrimSpace(req.Provider))
	key, err := tunnelSecretKey(cleanProvider)
	if err != nil {
		return share.TunnelInfo{}, err
	}
	cfg := deps.Config()
	tld := cfg.TLD
	if err := share.ValidateLocalURL(req.LocalURL, tld); err != nil {
		return share.TunnelInfo{}, err
	}
	token := ""
	if deps.Secrets != nil {
		val, gerr := deps.Secrets.Get(key)
		if gerr != nil && !store.IsSecretNotFound(gerr) {
			return share.TunnelInfo{}, fmt.Errorf("read tunnel token: %w", gerr)
		}
		token = val
	}
	dialURL, hostHeader := resolveShareDialTarget(cfg, cleanProvider, req.LocalURL)
	info, err := sm.StartWithOptions(
		req.Site,
		cleanProvider,
		dialURL,
		share.StartOptions{
			Subdomain:  req.Subdomain,
			Domain:     req.Domain,
			HostHeader: hostHeader,
			AuthToken:  token,
		},
		tld,
	)
	if err == nil {
		deps.Log("share", "info", fmt.Sprintf("starting %s tunnel for %s (%s)", info.Provider, req.Site, dialURL))
	}
	return info, err
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}
