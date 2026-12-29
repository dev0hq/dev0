package mailpit

import (
	"context"
	"encoding/json"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const maxAttachmentBytes = 25 << 20 // 25 MiB

var mailpitAttachmentClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

var (
	safeSegmentRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	otpKeywordRe   = regexp.MustCompile(`(?i)\b(?:otp|code|pin|passcode|token|verification|verify|confirm)\b[^\d\n]{0,32}\b(\d{4,8})\b`)
	otpLeadingRe   = regexp.MustCompile(`(?i)\b(\d{4,8})\b[^\w\n]{0,24}\b(?:is your (?:verification |login |one[- ]time )?(?:code|otp|pin|passcode))\b`)
	actionURLRe    = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	htmlTagStripRe = regexp.MustCompile(`<[^>]+>`)
	actionPathRe   = regexp.MustCompile(`(?i)(verify|confirm|reset|activate|magic|auth|login|invite|token|unsubscribe=false)`)
)

// ExtractedAction represents a detected OTP code or verification/reset URL inside an email.
type ExtractedAction struct {
	Kind  string `json:"kind"` // otp | link
	Label string `json:"label"`
	Value string `json:"value"`
}

func validateSafeSegment(val, label string) (string, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || len(trimmed) > 128 || strings.Contains(trimmed, "..") || !safeSegmentRe.MatchString(trimmed) {
		return "", fmt.Errorf("invalid %s %q", label, val)
	}
	return trimmed, nil
}

// GetHeaders retrieves raw email headers from Mailpit's local API.
func GetHeaders(baseURL, id string) (map[string][]string, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	msgID, err := validateSafeSegment(id, "message id")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+"/api/v1/message/"+url.PathEscape(msgID)+"/headers", nil)
	if err != nil {
		return nil, err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mailpit headers HTTP %d", resp.StatusCode)
	}
	var headers map[string][]string
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&headers); err != nil {
		return nil, err
	}
	if headers == nil {
		headers = map[string][]string{}
	}
	return headers, nil
}

// DownloadAttachment fetches an attachment part binary from Mailpit capped at 25 MiB.
func DownloadAttachment(baseURL, msgID, partID string) ([]byte, string, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return nil, "", err
	}
	cleanMsg, err := validateSafeSegment(msgID, "message id")
	if err != nil {
		return nil, "", err
	}
	cleanPart, err := validateSafeSegment(partID, "part id")
	if err != nil {
		return nil, "", err
	}
	endpoint := base + "/api/v1/message/" + url.PathEscape(cleanMsg) + "/part/" + url.PathEscape(cleanPart)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := mailpitAttachmentClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("mailpit attachment HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAttachmentBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxAttachmentBytes {
		return nil, "", fmt.Errorf("attachment exceeds %d MiB limit", maxAttachmentBytes>>20)
	}
	return data, resp.Header.Get("Content-Type"), nil
}

// ExtractQuickActions scans email text/HTML for likely OTP codes and verification/reset URLs.
func ExtractQuickActions(text, html string) []ExtractedAction {
	plain := text
	if strings.TrimSpace(plain) == "" && strings.TrimSpace(html) != "" {
		plain = htmlTagStripRe.ReplaceAllString(html, " ")
	}
	combined := plain
	if html != "" && html != plain {
		combined = plain + "\n" + html
	}

	seen := make(map[string]bool)
	out := make([]ExtractedAction, 0, 6)
	add := func(kind, label, value string) {
		v := strings.TrimSpace(value)
		v = strings.TrimRight(v, ".,;:")
		if v == "" || len(v) > 2048 {
			return
		}
		key := kind + "|" + v
		if seen[key] || len(out) >= 6 {
			return
		}
		seen[key] = true
		out = append(out, ExtractedAction{Kind: kind, Label: label, Value: v})
	}

	for _, m := range otpKeywordRe.FindAllStringSubmatch(plain, 3) {
		if len(m) >= 2 {
			add("otp", "OTP "+m[1], m[1])
		}
	}
	for _, m := range otpLeadingRe.FindAllStringSubmatch(plain, 3) {
		if len(m) >= 2 {
			add("otp", "OTP "+m[1], m[1])
		}
	}
	for _, rawURL := range actionURLRe.FindAllString(combined, 12) {
		u := strings.TrimRight(stdhtml.UnescapeString(rawURL), `.,;:)'"`)
		if !actionPathRe.MatchString(u) {
			continue
		}
		label := "Action link"
		low := strings.ToLower(u)
		switch {
		case strings.Contains(low, "reset"):
			label = "Reset link"
		case strings.Contains(low, "verify") || strings.Contains(low, "confirm"):
			label = "Verify link"
		case strings.Contains(low, "magic") || strings.Contains(low, "login"):
			label = "Sign-in link"
		case strings.Contains(low, "invite"):
			label = "Invite link"
		}
		add("link", label, u)
	}
	return out
}

const maxHTMLAuditBytes = 512 << 10 // 512 KiB audit cap

var (
	auditAnchorRe   = regexp.MustCompile(`(?is)<a\b((?:"[^"]*"|'[^']*'|[^>])*)>(.*?)</a>`)
	auditHrefAttrRe = regexp.MustCompile(`(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	auditAriaAttrRe = regexp.MustCompile(`(?is)\baria-label\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	auditImgRe      = regexp.MustCompile(`(?is)<img\b([^>]*)>`)
	auditAltAttrRe  = regexp.MustCompile(`(?is)\balt\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	auditSrcAttrRe  = regexp.MustCompile(`(?is)\bsrc\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	auditHTMLTagRe  = regexp.MustCompile(`(?is)<html\b([^>]*)>`)
	auditLangAttrRe = regexp.MustCompile(`(?is)\blang\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	auditTitleRe    = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)
)

// HTMLAuditIssue reports one link or accessibility finding inside an email HTML body.
type HTMLAuditIssue struct {
	Severity string `json:"severity"` // err | warn | info
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Snippet  string `json:"snippet,omitempty"`
}

// HTMLAuditReport summarizes pure-Go HTML link and accessibility checks for a Mailpit message.
type HTMLAuditReport struct {
	LinkCount  int              `json:"linkCount"`
	ImageCount int              `json:"imageCount"`
	Passed     bool             `json:"passed"`
	Issues     []HTMLAuditIssue `json:"issues"`
}

func firstSubmatch(matches []string) string {
	for i := 1; i < len(matches); i++ {
		if matches[i] != "" {
			return matches[i]
		}
	}
	return ""
}

func trimAuditSnippet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}

// AuditHTML performs bounded, pure-Go link sanity and basic accessibility checks on email HTML.
func AuditHTML(rawHTML string) HTMLAuditReport {
	report := HTMLAuditReport{Passed: true, Issues: []HTMLAuditIssue{}}
	src := rawHTML
	if len(src) > maxHTMLAuditBytes {
		src = src[:maxHTMLAuditBytes]
		report.Issues = append(report.Issues, HTMLAuditIssue{
			Severity: "info",
			Rule:     "size-cap",
			Message:  fmt.Sprintf("HTML truncated to %d KiB for audit.", maxHTMLAuditBytes>>10),
		})
	}
	if strings.TrimSpace(src) == "" {
		return report
	}

	addIssue := func(severity, rule, msg, snippet string) {
		if len(report.Issues) >= 50 {
			return
		}
		if severity == "err" || severity == "warn" {
			report.Passed = false
		}
		report.Issues = append(report.Issues, HTMLAuditIssue{
			Severity: severity,
			Rule:     rule,
			Message:  msg,
			Snippet:  trimAuditSnippet(snippet),
		})
	}

	if hm := auditHTMLTagRe.FindStringSubmatch(src); len(hm) > 1 {
		if !auditLangAttrRe.MatchString(hm[1]) {
			addIssue("info", "html-lang", "Missing lang attribute on <html>.", hm[0])
		}
	}
	if tm := auditTitleRe.FindStringSubmatch(src); len(tm) > 1 {
		if strings.TrimSpace(htmlTagStripRe.ReplaceAllString(tm[1], "")) == "" {
			addIssue("info", "title-empty", "Email <title> is empty.", tm[0])
		}
	} else if strings.Contains(strings.ToLower(src), "<html") {
		addIssue("info", "title-missing", "Missing <title> in HTML email document.", "")
	}

	for _, am := range auditAnchorRe.FindAllStringSubmatch(src, 200) {
		report.LinkCount++
		attrs, inner := am[1], am[2]
		hm := auditHrefAttrRe.FindStringSubmatch(attrs)
		if len(hm) == 0 {
			addIssue("warn", "link-missing-href", "Anchor element is missing an href attribute.", am[0])
			continue
		}
		rawHref := strings.TrimSpace(stdhtml.UnescapeString(firstSubmatch(hm)))
		lowHref := strings.ToLower(rawHref)
		compactHref := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(lowHref)
		switch {
		case rawHref == "" || rawHref == "#":
			addIssue("warn", "link-empty-href", "Link href is empty or placeholder '#'.", rawHref)
		case strings.HasPrefix(compactHref, "javascript:"):
			addIssue("err", "link-javascript-scheme", "Link uses unsafe javascript: URL scheme.", rawHref)
		case strings.HasPrefix(compactHref, "vbscript:"):
			addIssue("err", "link-vbscript-scheme", "Link uses unsafe vbscript: URL scheme.", rawHref)
		case strings.HasPrefix(compactHref, "data:text/html"):
			addIssue("err", "link-data-html-scheme", "Link uses unsafe data:text/html URL scheme.", rawHref)
		case strings.HasPrefix(lowHref, "http://") || strings.HasPrefix(lowHref, "https://"):
			parsed, err := url.Parse(rawHref)
			if err != nil || parsed.Host == "" {
				addIssue("err", "link-invalid-url", "Link URL could not be parsed cleanly.", rawHref)
			} else if strings.HasPrefix(lowHref, "http://") && !IsLoopbackBaseURL(rawHref) {
				addIssue("info", "link-insecure-http", "External link uses plain http:// instead of https://.", rawHref)
			}
		}

		label := strings.TrimSpace(stdhtml.UnescapeString(htmlTagStripRe.ReplaceAllString(inner, " ")))
		hasAria := auditAriaAttrRe.MatchString(attrs)
		hasImgAlt := false
		if im := auditImgRe.FindStringSubmatch(inner); len(im) > 1 {
			if altM := auditAltAttrRe.FindStringSubmatch(im[1]); len(altM) > 0 && strings.TrimSpace(firstSubmatch(altM)) != "" {
				hasImgAlt = true
			}
		}
		if label == "" && !hasAria && !hasImgAlt {
			addIssue("warn", "link-empty-label", "Link has no visible text, aria-label, or image alt text.", am[0])
		}
	}

	for _, im := range auditImgRe.FindAllStringSubmatch(src, 200) {
		report.ImageCount++
		attrs := im[1]
		if !auditAltAttrRe.MatchString(attrs) {
			addIssue("warn", "img-missing-alt", "Image is missing an alt attribute.", im[0])
		}
		if sm := auditSrcAttrRe.FindStringSubmatch(attrs); len(sm) > 0 {
			rawSrc := strings.TrimSpace(stdhtml.UnescapeString(firstSubmatch(sm)))
			if strings.HasPrefix(strings.ToLower(rawSrc), "http://") && !IsLoopbackBaseURL(rawSrc) {
				addIssue("info", "img-insecure-http", "External image uses plain http:// (blocked in sandbox preview).", rawSrc)
			}
		}
	}

	return report
}
