package mailpit

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GetAttachment returns retained attachment bytes and Content-Type for a captured message.
func (s *SMTPFallbackServer) GetAttachment(msgID, partID string) ([]byte, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.summary.ID != msgID {
			continue
		}
		if data, ok := m.attachments[partID]; ok {
			return append([]byte(nil), data...), m.attTypes[partID], nil
		}
		return nil, "", fmt.Errorf("local SMTP attachment %q not found on message %q", partID, msgID)
	}
	return nil, "", fmt.Errorf("local SMTP message %q not found", msgID)
}

// ListTags returns unique sorted tags across locally captured messages.
func (s *SMTPFallbackServer) ListTags() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{})
	for _, m := range s.messages {
		for _, t := range m.summary.Tags {
			if t != "" {
				seen[t] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func matchesSMTPQuery(sm MessageSummary, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(sm.From+" "+sm.To+" "+sm.Subject+" "+sm.Snippet), q)
}

// SearchMessagesByTag filters locally captured messages by optional query and tag newest-first.
func (s *SMTPFallbackServer) SearchMessagesByTag(query, tag string, start, limit int) MessagePage {
	if strings.TrimSpace(tag) == "" {
		return s.SearchMessages(query, start, limit)
	}
	if start < 0 {
		start = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	want := strings.ToLower(strings.TrimSpace(tag))
	s.mu.Lock()
	defer s.mu.Unlock()
	matched, unread := make([]MessageSummary, 0, len(s.messages)), 0
	for i := len(s.messages) - 1; i >= 0; i-- {
		sm := s.messages[i].summary
		if !sm.Read {
			unread++
		}
		hasTag := false
		for _, t := range sm.Tags {
			if strings.EqualFold(t, want) {
				hasTag = true
				break
			}
		}
		if hasTag && matchesSMTPQuery(sm, q) {
			matched = append(matched, sm)
		}
	}
	if start > len(matched) {
		start = len(matched)
	}
	end := min(start+limit, len(matched))
	return MessagePage{Total: len(matched), Unread: unread, Start: start, Messages: matched[start:end]}
}

// DeleteBySearch removes all locally captured messages matching query and returns the deleted count.
// An empty or whitespace-only query is rejected (returns 0 without deleting anything).
func (s *SMTPFallbackServer) DeleteBySearch(query string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}
	s.mu.Lock()
	deleted := 0
	for i := len(s.messages) - 1; i >= 0; i-- {
		if matchesSMTPQuery(s.messages[i].summary, q) {
			s.removeAtLocked(i)
			deleted++
		}
	}
	var cb func()
	if deleted > 0 {
		cb = s.onChange
	}
	s.mu.Unlock()
	s.emitChange(cb)
	return deleted
}

// DiagnoseHeaders inspects MIME, Message-ID, Date, SPF, and DKIM headers purely offline (zero DNS).
func DiagnoseHeaders(msgID string, headers map[string][]string) MessageDiagnostics {
	get := func(name string) string {
		for k, v := range headers {
			if strings.EqualFold(k, name) && len(v) > 0 {
				return strings.TrimSpace(v[0])
			}
		}
		return ""
	}
	diag := MessageDiagnostics{
		MessageID:    msgID,
		MIMEValid:    true,
		ContentType:  get("Content-Type"),
		HasMessageID: get("Message-ID") != "",
		HasDate:      get("Date") != "",
		SPFStatus:    "none",
		DKIMStatus:   "none",
	}
	if diag.ContentType == "" {
		diag.ContentType = "text/plain"
	} else if _, _, err := mime.ParseMediaType(diag.ContentType); err != nil {
		diag.MIMEValid = false
		diag.Warnings = append(diag.Warnings, "Invalid Content-Type header: "+err.Error())
	}
	if !diag.HasMessageID {
		diag.Warnings = append(diag.Warnings, "Missing Message-ID header")
	}
	if !diag.HasDate {
		diag.Warnings = append(diag.Warnings, "Missing Date header")
	}
	if spf := get("Received-SPF"); spf != "" {
		low := strings.ToLower(spf)
		if strings.HasPrefix(low, "fail") || strings.HasPrefix(low, "softfail") {
			diag.SPFStatus = "warn"
			diag.Warnings = append(diag.Warnings, "SPF header reports "+strings.Fields(spf)[0])
		} else {
			diag.SPFStatus = "present"
		}
	} else if authRes := strings.ToLower(get("Authentication-Results")); strings.Contains(authRes, "spf=") {
		diag.SPFStatus = "present"
	}
	if dkim := get("DKIM-Signature"); dkim != "" {
		hasV := strings.Contains(dkim, "v=")
		hasD := strings.Contains(dkim, "d=")
		hasS := strings.Contains(dkim, "s=")
		hasB := strings.Contains(dkim, "b=")
		if hasV && hasD && hasS && hasB {
			diag.DKIMStatus = "present"
		} else {
			diag.DKIMStatus = "invalid"
			diag.Warnings = append(diag.Warnings, "DKIM-Signature missing required tags (v, d, s, b)")
		}
	}
	return diag
}

// CheckLoopbackLinks extracts URLs from text/HTML and probes ONLY loopback URLs safely (no redirects).
func CheckLoopbackLinks(ctx context.Context, text, html string) []LoopbackLinkCheck {
	combined := text + "\n" + html
	seen := make(map[string]bool)
	var out []LoopbackLinkCheck
	client := &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, raw := range actionURLRe.FindAllString(combined, 32) {
		if len(out) >= maxLoopbackLinks {
			break
		}
		clean := strings.TrimRight(raw, `.,;:)'"`)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		u, err := url.Parse(clean)
		if err != nil || u.Host == "" {
			continue
		}
		if !IsLoopbackBaseURL(clean) {
			out = append(out, LoopbackLinkCheck{URL: clean, Loopback: false, OK: false, Error: "skipped non-loopback host"})
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, clean, nil)
		if err != nil {
			out = append(out, LoopbackLinkCheck{URL: clean, Loopback: true, OK: false, Error: err.Error()})
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			out = append(out, LoopbackLinkCheck{URL: clean, Loopback: true, OK: false, Error: err.Error()})
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		out = append(out, LoopbackLinkCheck{
			URL:        clean,
			Loopback:   true,
			StatusCode: resp.StatusCode,
			OK:         resp.StatusCode >= 200 && resp.StatusCode < 400,
		})
	}
	return out
}
