package share

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func init() {
	_ = RegisterProvider(ProviderSpec{
		Name:        "localtunnel",
		BinaryName:  "lt",
		InstallHint: "npm install -g localtunnel",
		BuildArgs: func(localURL string) []string {
			args, err := buildLocaltunnelArgs(localURL, StartOptions{})
			if err != nil {
				return []string{"--port", "80"}
			}
			return args
		},
		BuildArgsWithOpts: buildLocaltunnelArgs,
		BuildEnv: func(authToken string) []string {
			if authToken == "" {
				return nil
			}
			return []string{"LOCALTUNNEL_AUTH_TOKEN=" + authToken}
		},
		URLRegex: regexp.MustCompile(`https://[a-z0-9-]+\.loca\.lt`),
	})
}

func buildLocaltunnelArgs(localURL string, opts StartOptions) ([]string, error) {
	u, err := url.Parse(strings.TrimSpace(localURL))
	if err != nil {
		return nil, fmt.Errorf("invalid localtunnel target URL %q: %w", localURL, err)
	}
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	pNum, err := strconv.Atoi(port)
	if err != nil || pNum < 1 || pNum > 65535 {
		return nil, fmt.Errorf("invalid port %q in local URL %q", port, localURL)
	}
	args := []string{"--port", strconv.Itoa(pNum)}
	host := strings.ToLower(u.Hostname())
	if host != "" && host != "127.0.0.1" && host != "::1" && host != "localhost" {
		if strings.HasPrefix(host, "-") {
			return nil, fmt.Errorf("localtunnel host must not start with '-'")
		}
		args = append(args, "--local-host", host)
	}
	if strings.EqualFold(u.Scheme, "https") {
		args = append(args, "--local-https", "--allow-invalid-cert")
	}
	if opts.Subdomain != "" {
		args = append(args, "--subdomain", opts.Subdomain)
	}
	return args, nil
}
