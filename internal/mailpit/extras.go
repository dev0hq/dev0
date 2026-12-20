package mailpit

import (
	"encoding/json"
	"fmt"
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
	resp, err := mailpitClient.Get(base + "/api/v1/message/" + url.PathEscape(msgID) + "/headers")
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
	resp, err := mailpitAttachmentClient.Get(endpoint)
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
	for _, u := range actionURLRe.FindAllString(combined, 12) {
		u = strings.TrimRight(u, `.,;:)'"`)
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
