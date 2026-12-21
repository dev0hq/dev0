package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/store"
)

var (
	_ CLIProvider    = (*ReviewsModule)(nil)
	_ ProfileSection = (*ReviewsModule)(nil)
)

// ProfileKey identifies the Reviews section inside exported/imported profiles.
func (m *ReviewsModule) ProfileKey() string { return "gitAccounts" }

// ExportProfile exports secret-free Git account metadata (provider, label, baseURL, enabled).
// Access tokens and OS keyring references are strictly stripped.
func (m *ReviewsModule) ExportProfile() (any, error) {
	deps, err := m.state()
	if err != nil {
		return nil, err
	}
	accts, err := deps.DB.ListGitAccounts()
	if err != nil {
		return nil, err
	}
	out := make([]store.GitAccount, len(accts))
	for i, a := range accts {
		a.SecretRef = ""
		out[i] = a
	}
	return out, nil
}

// ImportProfile imports secret-free Git account metadata while preserving any existing
// local OS keyring SecretRef for matching account IDs.
func (m *ReviewsModule) ImportProfile(raw json.RawMessage) error {
	deps, err := m.state()
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var accts []store.GitAccount
	if err := json.Unmarshal(raw, &accts); err != nil {
		return fmt.Errorf("decode gitAccounts: %w", err)
	}
	for _, a := range accts {
		a.Provider = strings.ToLower(strings.TrimSpace(a.Provider))
		if strings.TrimSpace(a.ID) == "" {
			ref, rerr := store.NewSecretRef("git")
			if rerr != nil {
				return rerr
			}
			a.ID = ref
		}
		validBase, berr := defaultAndValidateGitBaseURL(a.Provider, a.BaseURL)
		if berr != nil {
			return fmt.Errorf("import git account %q: %w", a.Label, berr)
		}
		a.BaseURL = validBase
		a.SecretRef = ""
		if existing, found, gerr := deps.DB.GetGitAccount(a.ID); gerr == nil && found {
			a.SecretRef = existing.SecretRef
		}
		if err := deps.DB.SaveGitAccount(a); err != nil {
			return fmt.Errorf("import git account %q: %w", a.Label, err)
		}
		githost.EvictAccount(a.ID)
	}
	return nil
}

// CLICommands registers `dev0 --cli reviews list|checks|diff`.
func (m *ReviewsModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "reviews",
			Summary: "Inspect pull/merge requests: reviews <list [scope]|checks <accountId> <repo> <number>|diff <accountId> <repo> <number>>",
			Run: func(args []string) (any, error) {
				if len(args) == 0 {
					return nil, errors.New("usage: dev0 --cli reviews <list [all|authored|review] [--page N]|checks <accountId> <repo> <number>|diff <accountId> <repo> <number>>")
				}
				sub := strings.ToLower(strings.TrimSpace(args[0]))
				switch sub {
				case "list":
					scope := "all"
					page := 1
					for i := 1; i < len(args); i++ {
						arg := strings.TrimSpace(args[i])
						if arg == "--page" && i+1 < len(args) {
							n, err := strconv.Atoi(strings.TrimSpace(args[i+1]))
							if err != nil || n < 1 {
								return nil, fmt.Errorf("invalid --page value %q", args[i+1])
							}
							page = n
							i++
							continue
						}
						if !strings.HasPrefix(arg, "-") && arg != "" {
							scope = arg
						}
					}
					return m.api.ListPullRequestsDetailed(scope, page)
				case "checks":
					if len(args) < 4 {
						return nil, errors.New("usage: dev0 --cli reviews checks <accountId> <repo> <number>")
					}
					num, err := strconv.Atoi(strings.TrimSpace(args[3]))
					if err != nil || num <= 0 {
						return nil, fmt.Errorf("invalid PR/MR number %q", args[3])
					}
					logs, err := m.api.GetPRChecksLogs(args[1], args[2], num)
					if err != nil {
						return nil, err
					}
					return map[string]any{
						"accountId": strings.TrimSpace(args[1]),
						"repo":      strings.TrimSpace(args[2]),
						"number":    num,
						"logs":      logs,
					}, nil
				case "diff":
					if len(args) < 4 {
						return nil, errors.New("usage: dev0 --cli reviews diff <accountId> <repo> <number>")
					}
					num, err := strconv.Atoi(strings.TrimSpace(args[3]))
					if err != nil || num <= 0 {
						return nil, fmt.Errorf("invalid PR/MR number %q", args[3])
					}
					return m.api.GetPullRequestDiff(args[1], args[2], num)
				default:
					return nil, fmt.Errorf("unknown reviews subcommand %q (use list, checks, or diff)", args[0])
				}
			},
		},
	}
}
