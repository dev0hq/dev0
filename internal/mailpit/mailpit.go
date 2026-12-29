package mailpit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxMailpitBodyBytes  = 4 << 20  // 4 MiB JSON response cap
	maxMailpitDrainBytes = 64 << 10 // 64 KiB drain before close
)

var (
	mailpitClient = &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	mailpitUnreadClient = &http.Client{
		Timeout: 350 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
)

// Address represents a sender or recipient returned by Mailpit's API.
type Address struct {
	Name    string `json:"Name"`
	Address string `json:"Address"`
}

// Attachment describes an email attachment returned by Mailpit's API.
type Attachment struct {
	PartID      string `json:"partId"`
	FileName    string `json:"fileName"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
}

// MessageSummary is one row inside the embedded Mailpit inbox viewer.
type MessageSummary struct {
	ID          string    `json:"id"`
	From        string    `json:"from"`
	To          string    `json:"to"`
	Cc          string    `json:"cc,omitempty"`
	Bcc         string    `json:"bcc,omitempty"`
	ReplyTo     string    `json:"replyTo,omitempty"`
	Subject     string    `json:"subject"`
	Snippet     string    `json:"snippet"`
	Tags        []string  `json:"tags,omitempty"`
	Attachments int       `json:"attachments,omitempty"`
	Read        bool      `json:"read"`
	Created     string    `json:"created"`
	Size        int       `json:"size"`
	RawTo       []Address `json:"-"`
}

// MessagePage holds paginated Mailpit message results and inbox counters.
type MessagePage struct {
	Total    int              `json:"total"`
	Unread   int              `json:"unread"`
	Start    int              `json:"start"`
	Messages []MessageSummary `json:"messages"`
}

// MessageDetail contains full email body preview, headers, tags, and attachment metadata.
type MessageDetail struct {
	ID          string       `json:"id"`
	From        string       `json:"from"`
	To          string       `json:"to"`
	Cc          string       `json:"cc,omitempty"`
	Bcc         string       `json:"bcc,omitempty"`
	ReplyTo     string       `json:"replyTo,omitempty"`
	Subject     string       `json:"subject"`
	Created     string       `json:"created"`
	Tags        []string     `json:"tags,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Text        string       `json:"text"`
	HTML        string       `json:"html"`
}

// validateBaseURL enforces http/https schemes, a non-empty host, and no embedded userinfo.
// Loopback guard policy:
//   - dev0's ServicesModule.mailpitBaseURL() resolves exclusively to config.BindAddress (default 127.0.0.1).
//   - Custom/remote URLs remain allowed for configured or test instances, but destructive bulk operations
//     such as DeleteBySearch MUST check IsLoopbackBaseURL and require explicit confirmRemote confirmation.
func validateBaseURL(baseURL string) (string, error) {
	b := strings.TrimSpace(baseURL)
	if b == "" {
		return "http://127.0.0.1:8025", nil
	}
	u, err := url.Parse(b)
	if err != nil {
		return "", fmt.Errorf("invalid mailpit URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("mailpit URL must use http:// or https:// with a valid host")
	}
	if u.User != nil {
		return "", fmt.Errorf("mailpit URL must not contain userinfo credentials")
	}
	return strings.TrimRight(b, "/"), nil
}

// IsLoopbackBaseURL reports whether baseURL resolves syntactically to a loopback host
// (localhost, 127.0.0.0/8, or ::1). Non-loopback URLs are treated as remote.
func IsLoopbackBaseURL(baseURL string) bool {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return false
	}
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func joinAddrs(addrs []Address) string {
	out := make([]string, 0, len(addrs))
	for _, a := range addrs {
		if a.Address != "" {
			out = append(out, a.Address)
		}
	}
	return strings.Join(out, ", ")
}

// SearchMessages fetches a paginated list of messages with optional Mailpit search query.
func SearchMessages(baseURL, query string, start, limit int) (MessagePage, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return MessagePage{}, err
	}
	if start < 0 {
		start = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	endpoint := fmt.Sprintf("%s/api/v1/messages?start=%d&limit=%d", base, start, limit)
	if q := strings.TrimSpace(query); q != "" {
		endpoint = fmt.Sprintf("%s/api/v1/search?query=%s&start=%d&limit=%d", base, url.QueryEscape(q), start, limit)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, endpoint, nil)
	if err != nil {
		return MessagePage{}, err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return MessagePage{}, fmt.Errorf("mailpit unreachable: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return MessagePage{}, fmt.Errorf("mailpit HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Total    int `json:"total"`
		Unread   int `json:"unread"`
		Start    int `json:"start"`
		Messages []struct {
			ID          string    `json:"ID"`
			From        Address   `json:"From"`
			To          []Address `json:"To"`
			Cc          []Address `json:"Cc"`
			Bcc         []Address `json:"Bcc"`
			ReplyTo     []Address `json:"ReplyTo"`
			Subject     string    `json:"Subject"`
			Snippet     string    `json:"Snippet"`
			Tags        []string  `json:"Tags"`
			Attachments int       `json:"Attachments"`
			Read        bool      `json:"Read"`
			Created     string    `json:"Created"`
			Size        int       `json:"Size"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&payload); err != nil {
		return MessagePage{}, err
	}
	out := make([]MessageSummary, 0, len(payload.Messages))
	for _, m := range payload.Messages {
		out = append(out, MessageSummary{
			ID:          m.ID,
			From:        formatAddr(m.From),
			To:          joinAddrs(m.To),
			Cc:          joinAddrs(m.Cc),
			Bcc:         joinAddrs(m.Bcc),
			ReplyTo:     joinAddrs(m.ReplyTo),
			Subject:     m.Subject,
			Snippet:     m.Snippet,
			Tags:        m.Tags,
			Attachments: m.Attachments,
			Read:        m.Read,
			Created:     m.Created,
			Size:        m.Size,
		})
	}
	return MessagePage{
		Total:    payload.Total,
		Unread:   payload.Unread,
		Start:    payload.Start,
		Messages: out,
	}, nil
}

// ListMessages fetches recent messages from a local Mailpit instance (default port 8025).
func ListMessages(baseURL string, limit int) ([]MessageSummary, error) {
	page, err := SearchMessages(baseURL, "", 0, limit)
	if err != nil {
		return nil, err
	}
	return page.Messages, nil
}

// GetMessage loads the full text/HTML body and metadata of a single Mailpit message.
func GetMessage(baseURL, id string) (MessageDetail, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return MessageDetail{}, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return MessageDetail{}, fmt.Errorf("message id required")
	}
	if strings.ContainsAny(trimmedID, `/\?#`) || strings.Contains(trimmedID, "..") {
		return MessageDetail{}, fmt.Errorf("invalid message id %q", id)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("%s/api/v1/message/%s", base, url.PathEscape(trimmedID)), nil)
	if err != nil {
		return MessageDetail{}, err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return MessageDetail{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return MessageDetail{}, fmt.Errorf("mailpit HTTP %d", resp.StatusCode)
	}
	var raw struct {
		ID          string    `json:"ID"`
		From        Address   `json:"From"`
		To          []Address `json:"To"`
		Cc          []Address `json:"Cc"`
		Bcc         []Address `json:"Bcc"`
		ReplyTo     []Address `json:"ReplyTo"`
		Subject     string    `json:"Subject"`
		Created     string    `json:"Date"`
		Tags        []string  `json:"Tags"`
		Attachments []struct {
			PartID      string `json:"PartID"`
			FileName    string `json:"FileName"`
			ContentType string `json:"ContentType"`
			Size        int64  `json:"Size"`
		} `json:"Attachments"`
		Text string `json:"Text"`
		HTML string `json:"HTML"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&raw); err != nil {
		return MessageDetail{}, err
	}
	atts := make([]Attachment, 0, len(raw.Attachments))
	for _, a := range raw.Attachments {
		atts = append(atts, Attachment{PartID: a.PartID, FileName: a.FileName, ContentType: a.ContentType, Size: a.Size})
	}
	return MessageDetail{
		ID:          raw.ID,
		From:        formatAddr(raw.From),
		To:          joinAddrs(raw.To),
		Cc:          joinAddrs(raw.Cc),
		Bcc:         joinAddrs(raw.Bcc),
		ReplyTo:     joinAddrs(raw.ReplyTo),
		Subject:     raw.Subject,
		Created:     raw.Created,
		Tags:        raw.Tags,
		Attachments: atts,
		Text:        raw.Text,
		HTML:        raw.HTML,
	}, nil
}

// GetRawMessage retrieves the raw RFC 5322 (.eml) source and headers of a Mailpit message.
func GetRawMessage(baseURL, id string) (string, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" || strings.ContainsAny(trimmedID, `/\?#`) || strings.Contains(trimmedID, "..") {
		return "", fmt.Errorf("invalid message id %q", id)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("%s/api/v1/message/%s/raw", base, url.PathEscape(trimmedID)), nil)
	if err != nil {
		return "", err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mailpit HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxMailpitBodyBytes))
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// MarkMessageRead toggles the read status of a single Mailpit message.
func MarkMessageRead(baseURL, id string, read bool) error {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" || strings.ContainsAny(trimmedID, `/\?#`) || strings.Contains(trimmedID, "..") {
		return fmt.Errorf("invalid message id %q", id)
	}
	payload, _ := json.Marshal(map[string]any{"read": read, "ids": []string{trimmedID}})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, base+"/api/v1/messages", strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mailpit mark-read HTTP %d", resp.StatusCode)
	}
	return nil
}

// MarkAllRead marks every message in the local Mailpit inbox as read.
func MarkAllRead(baseURL string) error {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, base+"/api/v1/messages", strings.NewReader(`{"read":true}`))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mailpit mark-all-read HTTP %d", resp.StatusCode)
	}
	return nil
}

// DeleteMessage deletes a single message from the local Mailpit inbox.
func DeleteMessage(baseURL, id string) error {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return fmt.Errorf("message id required")
	}
	if strings.ContainsAny(trimmedID, `/\?#`) || strings.Contains(trimmedID, "..") {
		return fmt.Errorf("invalid message id %q", id)
	}
	body := strings.NewReader(fmt.Sprintf(`{"ids":[%q]}`, trimmedID))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/v1/messages", body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mailpit delete HTTP %d", resp.StatusCode)
	}
	return nil
}

// DeleteAll clears the local Mailpit inbox.
func DeleteAll(baseURL string) error {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/v1/messages", nil)
	if err != nil {
		return err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("mailpit delete HTTP %d", resp.StatusCode)
	}
	return nil
}

// UnreadCount queries Mailpit's local API on 127.0.0.1 for unread messages; returns 0 if offline.
func UnreadCount(port int) int {
	return UnreadCountForAddr("127.0.0.1", port)
}

// UnreadCountForAddr queries Mailpit's local API on bindAddr:port (supporting ::1) for unread messages.
func UnreadCountForAddr(bindAddr string, port int) int {
	host := strings.TrimSpace(bindAddr)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	if port <= 0 {
		port = 8025
	}
	if port > 65535 {
		return 0
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, fmt.Sprintf("http://%s/api/v1/messages?limit=1", net.JoinHostPort(host, strconv.Itoa(port))), nil)
	if err != nil {
		return 0
	}
	resp, err := mailpitUnreadClient.Do(req)
	if err != nil {
		return 0
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	var payload struct {
		Unread int `json:"unread"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return 0
	}
	return payload.Unread
}

// ListTags fetches all available message tags from Mailpit's /api/v1/tags endpoint.
func ListTags(baseURL string) ([]string, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+"/api/v1/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mailpit unreachable: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mailpit tags HTTP %d", resp.StatusCode)
	}
	var tags []string
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&tags); err != nil {
		return nil, err
	}
	if tags == nil {
		tags = []string{}
	}
	return tags, nil
}

// BuildTagSearchQuery combines an optional free-text Mailpit search query with a tag filter.
func BuildTagSearchQuery(query, tag string) string {
	q := strings.TrimSpace(query)
	t := strings.TrimSpace(tag)
	if t == "" {
		return q
	}
	escaped := strings.ReplaceAll(t, `"`, `\"`)
	tagClause := fmt.Sprintf(`tag:"%s"`, escaped)
	if q == "" {
		return tagClause
	}
	return tagClause + " " + q
}

// SearchMessagesByTag searches Mailpit messages filtered by an optional tag and query string.
func SearchMessagesByTag(baseURL, query, tag string, start, limit int) (MessagePage, error) {
	return SearchMessages(baseURL, BuildTagSearchQuery(query, tag), start, limit)
}

// DeleteBySearch deletes all messages matching query. Remote (non-loopback) targets
// require confirmRemote to be true before executing the bulk delete.
func DeleteBySearch(baseURL, query string, confirmRemote bool) (int, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return 0, err
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return 0, fmt.Errorf("search query is required for bulk delete")
	}
	if !IsLoopbackBaseURL(base) && !confirmRemote {
		return 0, fmt.Errorf("bulk delete on remote Mailpit %q requires explicit confirmation", base)
	}
	page, err := SearchMessages(base, q, 0, 200)
	if err != nil {
		return 0, err
	}
	if page.Total == 0 || len(page.Messages) == 0 {
		return 0, nil
	}
	// Prefer Mailpit's native DELETE /api/v1/search; fall back to bounded DELETE /api/v1/messages with IDs.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/v1/search?query="+url.QueryEscape(q), nil)
	if err != nil {
		return 0, err
	}
	resp, err := mailpitClient.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return page.Total, nil
	}
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed {
		return 0, fmt.Errorf("mailpit delete-by-search HTTP %d", resp.StatusCode)
	}
	ids := make([]string, 0, len(page.Messages))
	for _, m := range page.Messages {
		if m.ID != "" {
			ids = append(ids, m.ID)
		}
	}
	payload, _ := json.Marshal(map[string]any{"ids": ids})
	fallbackReq, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/v1/messages", strings.NewReader(string(payload)))
	if err != nil {
		return 0, err
	}
	fallbackReq.Header.Set("Content-Type", "application/json")
	fResp, err := mailpitClient.Do(fallbackReq)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(fResp.Body, maxMailpitDrainBytes))
	_ = fResp.Body.Close()
	if fResp.StatusCode >= 300 {
		return 0, fmt.Errorf("mailpit delete-by-ids HTTP %d", fResp.StatusCode)
	}
	return len(ids), nil
}

func formatAddr(a Address) string {
	if a.Name != "" {
		return fmt.Sprintf("%s <%s>", a.Name, a.Address)
	}
	return a.Address
}
