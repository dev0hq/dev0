package share

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

var allowedTunnelEnvKeys = map[string]struct{}{
	"PATH":         {},
	"PATHEXT":      {},
	"COMSPEC":      {},
	"SYSTEMROOT":   {},
	"WINDIR":       {},
	"OS":           {},
	"USERPROFILE":  {},
	"HOMEDRIVE":    {},
	"HOMEPATH":     {},
	"HOME":         {},
	"APPDATA":      {},
	"LOCALAPPDATA": {},
	"PROGRAMDATA":  {},
	"TEMP":         {},
	"TMP":          {},
	"HTTP_PROXY":   {},
	"HTTPS_PROXY":  {},
	"NO_PROXY":     {},
}

func filteredTunnelEnv(base []string) []string {
	out := make([]string, 0, len(allowedTunnelEnvKeys))
	for _, kv := range base {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		if _, ok := allowedTunnelEnvKeys[strings.ToUpper(kv[:eq])]; ok {
			out = append(out, kv)
		}
	}
	return out
}

var subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidateSubdomain validates an optional tunnel subdomain label (rejecting leading '-', dots, and spaces).
func ValidateSubdomain(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	if strings.HasPrefix(clean, "-") || !subdomainRe.MatchString(clean) {
		return "", fmt.Errorf("invalid tunnel subdomain %q (use lowercase letters, digits, hyphens; no leading/trailing hyphen)", raw)
	}
	return clean, nil
}

// ValidateDomain validates an optional custom/reserved tunnel FQDN.
func ValidateDomain(raw string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == "" {
		return "", nil
	}
	if len(clean) > 253 || strings.HasPrefix(clean, "-") || strings.HasSuffix(clean, ".") {
		return "", fmt.Errorf("invalid tunnel domain %q", raw)
	}
	if strings.ContainsAny(clean, " \t\r\n\x00/:@\\") {
		return "", fmt.Errorf("invalid tunnel domain %q", raw)
	}
	labels := strings.Split(clean, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("invalid tunnel domain %q (must include a dot)", raw)
	}
	for _, lbl := range labels {
		if !subdomainRe.MatchString(lbl) {
			return "", fmt.Errorf("invalid tunnel domain label %q in %q", lbl, raw)
		}
	}
	return clean, nil
}

// ValidateAuthToken validates an optional provider auth token for safe env-var injection.
func ValidateAuthToken(raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\r\n") {
		return "", fmt.Errorf("tunnel auth token contains invalid control characters")
	}
	return strings.TrimSpace(raw), nil
}

// ValidateLocalURL ensures tunnel target URLs use http/https, carry no userinfo or leading '-',
// and target strictly loopback hosts or an allowed local TLD (defaults to "test").
func ValidateLocalURL(localURL string, allowedTLDs ...string) error {
	raw := strings.TrimSpace(localURL)
	if raw == "" {
		return fmt.Errorf("local URL cannot be empty")
	}
	if strings.HasPrefix(raw, "-") {
		return fmt.Errorf("local URL must not start with '-'")
	}
	if strings.ContainsAny(raw, " \t\r\n\x00") {
		return fmt.Errorf("local URL contains invalid whitespace or control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid local URL %q: %w", localURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("local URL must use http or https: %q", localURL)
	}
	if u.User != nil {
		return fmt.Errorf("local URL must not contain userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("local URL is missing hostname: %q", localURL)
	}
	if strings.HasPrefix(host, "-") {
		return fmt.Errorf("local URL hostname must not start with '-'")
	}
	if host == "127.0.0.1" || host == "::1" || host == "localhost" {
		return nil
	}
	tlds := make([]string, 0, len(allowedTLDs))
	for _, t := range allowedTLDs {
		clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(t)), ".")
		if clean != "" {
			tlds = append(tlds, clean)
		}
	}
	if len(tlds) == 0 {
		tlds = []string{"test"}
	}
	for _, tld := range tlds {
		suffix := "." + tld
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return nil
		}
	}
	return fmt.Errorf("local URL host %q must be loopback or end with .%s", host, strings.Join(tlds, "/."))
}

func resolveURLRegex(base *regexp.Regexp, domain string) *regexp.Regexp {
	if domain == "" {
		return base
	}
	custom := `https://` + regexp.QuoteMeta(domain)
	if base == nil {
		return regexp.MustCompile(custom)
	}
	return regexp.MustCompile(`(?:` + custom + `|` + base.String() + `)`)
}

type resolvedProviderCmd struct {
	binName     string
	installHint string
	args        []string
	env         []string
	urlRe       *regexp.Regexp
	readyRe     *regexp.Regexp
	cleanSub    string
	cleanDomain string
	cleanToken  string
}

func buildProviderCommandFull(providerName, localURL string, opts StartOptions, baseEnv []string, allowedTLDs ...string) (resolvedProviderCmd, error) {
	trimmedURL := strings.TrimSpace(localURL)
	if err := ValidateLocalURL(trimmedURL, allowedTLDs...); err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanSub, err := ValidateSubdomain(opts.Subdomain)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanDomain, err := ValidateDomain(opts.Domain)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanHostHeader, err := ValidateHostHeader(opts.HostHeader)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanToken, err := ValidateAuthToken(opts.AuthToken)
	if err != nil {
		return resolvedProviderCmd{}, err
	}
	cleanOpts := StartOptions{
		Subdomain:  cleanSub,
		Domain:     cleanDomain,
		HostHeader: cleanHostHeader,
		AuthToken:  cleanToken,
	}
	spec, ok := providers.Get(providerName)
	if !ok {
		return resolvedProviderCmd{}, fmt.Errorf("unknown share provider %q", providerName)
	}
	if spec.BuildArgs == nil || spec.URLRegex == nil {
		return resolvedProviderCmd{}, fmt.Errorf("share provider %q is misconfigured", providerName)
	}
	var args []string
	if spec.BuildArgsWithOpts != nil {
		args, err = spec.BuildArgsWithOpts(trimmedURL, cleanOpts)
		if err != nil {
			return resolvedProviderCmd{}, err
		}
	} else {
		args = spec.BuildArgs(trimmedURL)
	}
	env := filteredTunnelEnv(baseEnv)
	if cleanToken != "" && spec.BuildEnv != nil {
		env = append(env, spec.BuildEnv(cleanToken)...)
	}
	return resolvedProviderCmd{
		binName:     spec.BinaryName,
		installHint: spec.InstallHint,
		args:        args,
		env:         env,
		urlRe:       resolveURLRegex(spec.URLRegex, cleanDomain),
		readyRe:     spec.ReadyRegex,
		cleanSub:    cleanSub,
		cleanDomain: cleanDomain,
		cleanToken:  cleanToken,
	}, nil
}

// BuildProviderCommand validates localURL/opts and returns the executable name, argv, filtered env
// (with secret auth tokens placed strictly in env vars), and public URL regex for providerName.
func BuildProviderCommand(providerName, localURL string, opts StartOptions, baseEnv []string, allowedTLDs ...string) (binName string, args []string, env []string, urlRe *regexp.Regexp, err error) {
	rc, err := buildProviderCommandFull(providerName, localURL, opts, baseEnv, allowedTLDs...)
	if err != nil {
		return "", nil, nil, nil, err
	}
	return rc.binName, rc.args, rc.env, rc.urlRe, nil
}

func scanPipe(r io.Reader, re *regexp.Regexp, onMatch func(string), onLine ...func(string)) {
	if r == nil {
		return
	}
	var lineCB func(string)
	if len(onLine) > 0 {
		lineCB = onLine[0]
	}
	br := bufio.NewReaderSize(r, 64<<10)
	var lineBuf []byte
	for {
		chunk, isPrefix, err := br.ReadLine()
		if len(chunk) > 0 && (re != nil || lineCB != nil) {
			if len(lineBuf)+len(chunk) <= maxTunnelLineBytes {
				lineBuf = append(lineBuf, chunk...)
			} else {
				if re != nil {
					if m := re.Find(lineBuf); len(m) > 0 {
						onMatch(string(m))
					}
				}
				if len(lineBuf) > tunnelURLOverlapBytes {
					lineBuf = append(lineBuf[:0], lineBuf[len(lineBuf)-tunnelURLOverlapBytes:]...)
				}
				rem := chunk
				for len(rem) > 0 {
					take := maxTunnelLineBytes - len(lineBuf)
					if take > len(rem) {
						take = len(rem)
					}
					lineBuf = append(lineBuf, rem[:take]...)
					rem = rem[take:]
					if re != nil {
						if m := re.Find(lineBuf); len(m) > 0 {
							onMatch(string(m))
						}
					}
					if len(rem) > 0 && len(lineBuf) > tunnelURLOverlapBytes {
						lineBuf = append(lineBuf[:0], lineBuf[len(lineBuf)-tunnelURLOverlapBytes:]...)
					}
				}
			}
		}
		if (!isPrefix || err != nil) && len(lineBuf) > 0 {
			if re != nil {
				if m := re.Find(lineBuf); len(m) > 0 {
					onMatch(string(m))
				}
			}
			if lineCB != nil {
				lineCB(string(lineBuf))
			}
			lineBuf = lineBuf[:0]
		}
		if err != nil {
			return
		}
	}
}
