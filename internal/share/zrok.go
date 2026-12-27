package share

import (
	"regexp"
	"strings"
)

func init() {
	_ = RegisterProvider(ProviderSpec{
		Name:        "zrok",
		BinaryName:  "zrok",
		InstallHint: "Install zrok CLI from https://zrok.io and run 'zrok enable <token>'",
		BuildArgs: func(localURL string) []string {
			return buildZrokArgs(localURL, StartOptions{})
		},
		BuildArgsWithOpts: func(localURL string, opts StartOptions) ([]string, error) {
			return buildZrokArgs(localURL, opts), nil
		},
		BuildEnv: func(authToken string) []string {
			if authToken == "" {
				return nil
			}
			return []string{"ZROK_ENABLE_TOKEN=" + authToken}
		},
		URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.share\.zrok\.io`),
	})
}

func buildZrokArgs(localURL string, opts StartOptions) []string {
	if opts.Subdomain != "" {
		// Reserved unique share name is a public slug; auth token stays strictly in ZROK_ENABLE_TOKEN.
		return []string{"share", "reserved", "--headless", opts.Subdomain}
	}
	trimmed := strings.TrimSpace(localURL)
	args := []string{"share", "public", "--headless"}
	if strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		args = append(args, "--insecure")
	}
	return append(args, trimmed)
}
