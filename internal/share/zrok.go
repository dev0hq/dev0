package share

import (
	"regexp"
)

func init() {
	_ = RegisterProvider(ProviderSpec{
		Name:       "zrok",
		BinaryName: "zrok",
		BuildArgs: func(localURL string) []string {
			return []string{"share", "public", "--headless", localURL}
		},
		BuildArgsWithOpts: func(localURL string, opts StartOptions) ([]string, error) {
			if opts.Subdomain != "" {
				// Reserved unique share name is a public slug; auth token stays strictly in ZROK_ENABLE_TOKEN.
				return []string{"share", "reserved", "--headless", opts.Subdomain}, nil
			}
			return []string{"share", "public", "--headless", localURL}, nil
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
