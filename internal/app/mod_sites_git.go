package app

import (
	"context"
	"fmt"
	"strings"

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

// StartShareWithOptions starts a share tunnel with optional subdomain/domain, pulling any saved
// auth token from SecretStore and passing it strictly via process environment variables.
func (api *SitesAPI) StartShareWithOptions(req ShareTunnelRequest) (share.TunnelInfo, error) {
	sm, deps, err := api.m.state()
	if err != nil {
		return share.TunnelInfo{}, err
	}
	key, err := tunnelSecretKey(req.Provider)
	if err != nil {
		return share.TunnelInfo{}, err
	}
	tld := deps.Config().TLD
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
	info, err := sm.StartWithOptions(
		req.Site,
		strings.ToLower(strings.TrimSpace(req.Provider)),
		req.LocalURL,
		share.StartOptions{
			Subdomain: req.Subdomain,
			Domain:    req.Domain,
			AuthToken: token,
		},
		tld,
	)
	if err == nil {
		deps.Log("share", "ok", fmt.Sprintf("started %s tunnel for %s", info.Provider, req.Site))
		if deps.Notify != nil {
			deps.Notify("dev0-alert", fmt.Sprintf("Share tunnel live: %s", req.Site), info.PublicURL)
		}
		if deps.OnServiceStateChanged != nil {
			deps.OnServiceStateChanged()
		}
	}
	return info, err
}

func shortHash(h string) string {
	if len(h) > 8 {
		return h[:8]
	}
	return h
}
