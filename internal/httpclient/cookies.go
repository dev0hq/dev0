package httpclient

import (
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// CookieItem represents a parsed HTTP cookie scoped to a domain and path.
type CookieItem struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Domain    string `json:"domain"`
	Path      string `json:"path"`
	Secure    bool   `json:"secure,omitempty"`
	HttpOnly  bool   `json:"httpOnly,omitempty"`
	HostOnly  bool   `json:"hostOnly,omitempty"`
	SameSite  string `json:"sameSite,omitempty"`
	ExpiresAt string `json:"expiresAt,omitempty"`
}

var sensitiveCookieKeywords = []string{
	"session",
	"sess",
	"auth",
	"token",
	"jwt",
	"csrf",
	"xsrf",
	"bearer",
	"refresh",
	"access",
	"secret",
	"password",
	"passwd",
	"api_key",
	"apikey",
	"login",
	"remember",
	"id_token",
	"phpsessid",
	"jsessionid",
	"connect.sid",
	"laravel_session",
}

func hasTokenSegment(normalized, seg string) bool {
	if normalized == seg {
		return true
	}
	for _, part := range strings.FieldsFunc(normalized, func(r rune) bool {
		return r == '_' || r == '.' || r == '-'
	}) {
		if part == seg {
			return true
		}
	}
	return false
}

// IsSensitiveCookie reports whether a cookie must be stored exclusively in the OS keyring
// (store.SecretStore) via an opaque SecretRef and never written plaintext to SQLite.
func IsSensitiveCookie(name string, httpOnly bool) bool {
	if httpOnly {
		return true
	}
	low := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
	if low == "" {
		return false
	}
	if hasTokenSegment(low, "sid") {
		return true
	}
	for _, kw := range sensitiveCookieKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return IsSecretVarName(low)
}

func sameSiteString(s http.SameSite) string {
	switch s {
	case http.SameSiteLaxMode:
		return "Lax"
	case http.SameSiteStrictMode:
		return "Strict"
	case http.SameSiteNoneMode:
		return "None"
	default:
		return ""
	}
}

func defaultCookiePath(urlPath string) string {
	p := strings.TrimSpace(urlPath)
	if p == "" || !strings.HasPrefix(p, "/") {
		return "/"
	}
	if p == "/" {
		return "/"
	}
	idx := strings.LastIndex(p, "/")
	if idx <= 0 {
		return "/"
	}
	return p[:idx]
}

// ParseSetCookieHeaders extracts CookieItems from one or more raw Set-Cookie header values
// received from rawURL. Expired cookies (Max-Age<=0 or past Expires) are returned with empty
// Value and an expired ExpiresAt timestamp so callers can delete them from the jar.
func ParseSetCookieHeaders(rawURL string, setCookieLines []string) []CookieItem {
	if len(setCookieLines) == 0 {
		return nil
	}
	u, _ := url.Parse(strings.TrimSpace(rawURL))
	host := ""
	defPath := "/"
	if u != nil {
		host = strings.ToLower(strings.TrimSpace(u.Hostname()))
		defPath = defaultCookiePath(u.Path)
	}
	hdr := make(http.Header)
	for _, line := range setCookieLines {
		if strings.TrimSpace(line) != "" {
			hdr.Add("Set-Cookie", line)
		}
	}
	resp := &http.Response{Header: hdr}
	parsed := resp.Cookies()
	out := make([]CookieItem, 0, len(parsed))
	for _, c := range parsed {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		rawDomain := strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(c.Domain), "."), "."))
		hostOnly := rawDomain == ""
		domain := host
		if !hostOnly {
			if !isValidRFC6265CookieDomain(host, rawDomain) {
				continue
			}
			domain = rawDomain
		}
		path := strings.TrimSpace(c.Path)
		if path == "" || !strings.HasPrefix(path, "/") {
			path = defPath
		}
		expiresAt := ""
		if c.MaxAge < 0 {
			expiresAt = time.Unix(0, 0).UTC().Format(time.RFC3339)
		} else if c.MaxAge > 0 {
			expiresAt = time.Now().UTC().Add(time.Duration(c.MaxAge) * time.Second).Format(time.RFC3339)
		} else if !c.Expires.IsZero() {
			expiresAt = c.Expires.UTC().Format(time.RFC3339)
		}
		out = append(out, CookieItem{
			Name:      name,
			Value:     c.Value,
			Domain:    domain,
			Path:      path,
			Secure:    c.Secure,
			HttpOnly:  c.HttpOnly,
			HostOnly:  hostOnly,
			SameSite:  sameSiteString(c.SameSite),
			ExpiresAt: expiresAt,
		})
	}
	return out
}

func normalizeCookieHost(s string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(s), "."), "."))
}

// isValidRFC6265CookieDomain verifies a Set-Cookie Domain attribute per RFC 6265 §5.1.3 & §5.3:
// non-empty, no single-label/TLD cookie domain (unless exact host match), IP literals must match
// exactly, and the request host must domain-match the requested Domain attribute.
func isValidRFC6265CookieDomain(requestHost, cookieDomain string) bool {
	d := normalizeCookieHost(cookieDomain)
	if d == "" {
		return false
	}
	h := normalizeCookieHost(requestHost)
	if h == "" {
		// Without a request host, still reject bare single-label domains.
		return strings.Contains(d, ".")
	}
	if net.ParseIP(h) != nil || net.ParseIP(d) != nil {
		return h == d
	}
	if !strings.Contains(d, ".") && d != h {
		return false
	}
	return cookieDomainMatches(h, d)
}

func cookieDomainMatches(host, cookieDomain string) bool {
	h := normalizeCookieHost(host)
	d := normalizeCookieHost(cookieDomain)
	if h == "" || d == "" {
		return false
	}
	if h == d {
		return true
	}
	if net.ParseIP(h) != nil || net.ParseIP(d) != nil {
		return false
	}
	return strings.HasSuffix(h, "."+d)
}

func cookiePathMatches(reqPath, cookiePath string) bool {
	rp := strings.TrimSpace(reqPath)
	if rp == "" {
		rp = "/"
	}
	cp := strings.TrimSpace(cookiePath)
	if cp == "" || cp == "/" {
		return true
	}
	if rp == cp {
		return true
	}
	if strings.HasPrefix(rp, cp) {
		return strings.HasSuffix(cp, "/") || rp[len(cp)] == '/'
	}
	return false
}

// MatchCookiesForURL returns non-expired cookies applicable to rawURL, sorted deterministically
// by longest path first and then name.
func MatchCookiesForURL(rawURL string, cookies []CookieItem, now time.Time) []CookieItem {
	if len(cookies) == 0 {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" {
		return nil
	}
	isHTTPS := strings.EqualFold(u.Scheme, "https") || strings.EqualFold(u.Scheme, "wss")
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var matched []CookieItem
	for _, c := range cookies {
		if strings.TrimSpace(c.Name) == "" {
			continue
		}
		if c.Secure && !isHTTPS {
			continue
		}
		if c.HostOnly {
			if normalizeCookieHost(u.Hostname()) != normalizeCookieHost(c.Domain) {
				continue
			}
		} else if !cookieDomainMatches(u.Hostname(), c.Domain) {
			continue
		}
		if !cookiePathMatches(u.Path, c.Path) {
			continue
		}
		if exp := strings.TrimSpace(c.ExpiresAt); exp != "" {
			if t, perr := time.Parse(time.RFC3339, exp); perr == nil && !t.After(now) {
				continue
			}
		}
		matched = append(matched, c)
	}
	sort.Slice(matched, func(i, j int) bool {
		if len(matched[i].Path) != len(matched[j].Path) {
			return len(matched[i].Path) > len(matched[j].Path)
		}
		return matched[i].Name < matched[j].Name
	})
	return matched
}

// FormatCookieHeader encodes cookies into a standard HTTP Cookie request header value.
func FormatCookieHeader(cookies []CookieItem) string {
	if len(cookies) == 0 {
		return ""
	}
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if strings.TrimSpace(c.Name) == "" || strings.ContainsAny(c.Name+c.Value, "\r\n;") {
			continue
		}
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// ExtractSetCookieLines collects individual Set-Cookie lines from a flattened header map
// or raw http.Header.
func ExtractSetCookieLines(h http.Header) []string {
	if h == nil {
		return nil
	}
	vals := h.Values("Set-Cookie")
	if len(vals) == 0 {
		return nil
	}
	out := make([]string, len(vals))
	copy(out, vals)
	return out
}
