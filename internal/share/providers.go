package share

import (
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxDiagnosticRunes = 240

// ProviderStatus reports whether a registered share tunnel CLI binary is installed on PATH.
type ProviderStatus struct {
	Name        string `json:"name"`
	BinaryName  string `json:"binaryName"`
	Installed   bool   `json:"installed"`
	BinaryPath  string `json:"binaryPath,omitempty"`
	InstallHint string `json:"installHint,omitempty"`
}

var diagKeywordRe = regexp.MustCompile(`(?i)(ERR_NGROK_|err=|error|failed|unauthorized|invalid|cannot|unable)`)

func init() {
	_ = providers.Register("cloudflared", ProviderSpec{
		Name:        "cloudflared",
		BinaryName:  "cloudflared",
		InstallHint: "scoop install cloudflared  (or: winget install Cloudflare.cloudflared)",
		BuildArgs: func(localURL string) []string {
			args, err := buildCloudflaredArgs(localURL, StartOptions{})
			if err != nil {
				return []string{"tunnel", "--url", localURL}
			}
			return args
		},
		BuildArgsWithOpts: buildCloudflaredArgs,
		BuildEnv: func(authToken string) []string {
			if authToken == "" {
				return nil
			}
			// TUNNEL_TOKEN is injected via environment variable; never pass --token in argv.
			return []string{"TUNNEL_TOKEN=" + authToken}
		},
		URLRegex:   regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`),
		ReadyRegex: regexp.MustCompile(`(?i)registered tunnel connection`),
	})
	_ = providers.Register("ngrok", ProviderSpec{
		Name:        "ngrok",
		BinaryName:  "ngrok",
		InstallHint: "scoop install ngrok  (or: winget install Ngrok.Ngrok)",
		BuildArgs: func(localURL string) []string {
			args, err := buildNgrokArgs(localURL, StartOptions{})
			if err != nil {
				return []string{"http", localURL, "--log=stdout", "--log-format=logfmt"}
			}
			return args
		},
		BuildArgsWithOpts: buildNgrokArgs,
		BuildEnv: func(authToken string) []string {
			if authToken == "" {
				return nil
			}
			// NGROK_AUTHTOKEN is injected via environment variable; never pass --authtoken in argv.
			return []string{"NGROK_AUTHTOKEN=" + authToken}
		},
		URLRegex: regexp.MustCompile(`https://[a-z0-9.-]+\.ngrok(?:-free)?\.(?:app|dev|io)`),
	})
}

func effectiveHostHeader(localURL string, opts StartOptions) (scheme, hostHeader string) {
	u, err := url.Parse(strings.TrimSpace(localURL))
	if err != nil {
		return "", strings.ToLower(strings.TrimSpace(opts.HostHeader))
	}
	scheme = strings.ToLower(u.Scheme)
	hostHeader = strings.ToLower(strings.TrimSpace(opts.HostHeader))
	if hostHeader == "" {
		host := strings.ToLower(u.Hostname())
		if host != "" && host != "127.0.0.1" && host != "::1" && host != "localhost" {
			hostHeader = host
		}
	}
	return scheme, hostHeader
}

func buildCloudflaredArgs(localURL string, opts StartOptions) ([]string, error) {
	args := []string{"tunnel"}
	if opts.AuthToken != "" {
		args = append(args, "run")
	}
	args = append(args, "--url", localURL)
	scheme, hostHeader := effectiveHostHeader(localURL, opts)
	if hostHeader != "" {
		args = append(args, "--http-host-header", hostHeader)
	}
	if scheme == "https" {
		if hostHeader != "" {
			args = append(args, "--origin-server-name", hostHeader)
		}
		args = append(args, "--no-tls-verify")
	}
	return args, nil
}

func buildNgrokArgs(localURL string, opts StartOptions) ([]string, error) {
	args := []string{"http", localURL, "--log=stdout", "--log-format=logfmt"}
	_, hostHeader := effectiveHostHeader(localURL, opts)
	if hostHeader != "" {
		args = append(args, "--host-header="+hostHeader)
	}
	if opts.Domain != "" {
		args = append(args, "--domain="+opts.Domain)
	}
	return args, nil
}

// ValidateHostHeader validates an optional HTTP Host header override for local proxy routing.
func ValidateHostHeader(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	if len(clean) > 253 || strings.HasPrefix(clean, "-") || strings.HasSuffix(clean, ".") {
		return "", fmt.Errorf("invalid tunnel host header %q", raw)
	}
	if strings.ContainsAny(clean, " \t\r\n\x00/:@\\") {
		return "", fmt.Errorf("invalid tunnel host header %q", raw)
	}
	for _, lbl := range strings.Split(clean, ".") {
		if !subdomainRe.MatchString(lbl) {
			return "", fmt.Errorf("invalid tunnel host header label %q in %q", lbl, raw)
		}
	}
	return clean, nil
}

// ListProviderStatuses returns installation availability and hints for all registered share providers.
func ListProviderStatuses() []ProviderStatus {
	keys := ListProviders()
	sort.Strings(keys)
	out := make([]ProviderStatus, 0, len(keys))
	for _, k := range keys {
		spec, ok := providers.Get(k)
		if !ok {
			continue
		}
		st := ProviderStatus{
			Name:        spec.Name,
			BinaryName:  spec.BinaryName,
			InstallHint: spec.InstallHint,
		}
		if p, err := exec.LookPath(spec.BinaryName); err == nil {
			st.Installed = true
			st.BinaryPath = p
		}
		out = append(out, st)
	}
	return out
}

func redactSecret(line, secret string) string {
	if secret != "" && strings.Contains(line, secret) {
		return strings.ReplaceAll(line, secret, "[REDACTED]")
	}
	return line
}

func extractDiagnosticError(lines []string, fallback, secret string) string {
	pick := ""
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if ln == "" {
			continue
		}
		if diagKeywordRe.MatchString(ln) {
			pick = ln
			break
		}
	}
	if pick == "" {
		for i := len(lines) - 1; i >= 0; i-- {
			ln := strings.TrimSpace(lines[i])
			if ln != "" {
				pick = ln
				break
			}
		}
	}
	if pick == "" {
		pick = strings.TrimSpace(fallback)
	}
	pick = redactSecret(pick, secret)
	if utf8.RuneCountInString(pick) > maxDiagnosticRunes {
		r := []rune(pick)
		pick = string(r[:maxDiagnosticRunes]) + "…"
	}
	return pick
}
