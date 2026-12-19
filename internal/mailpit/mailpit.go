package mailpit

import (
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

// MessageSummary is one row inside the embedded Mailpit inbox viewer.
type MessageSummary struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Subject string    `json:"subject"`
	Snippet string    `json:"snippet"`
	Read    bool      `json:"read"`
	Created string    `json:"created"`
	Size    int       `json:"size"`
	RawTo   []Address `json:"-"`
}

// MessageDetail contains full email body preview.
type MessageDetail struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Created string `json:"created"`
	Text    string `json:"text"`
	HTML    string `json:"html"`
}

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
	return strings.TrimRight(b, "/"), nil
}

// ListMessages fetches recent messages from a local Mailpit instance (default port 8025).
func ListMessages(baseURL string, limit int) ([]MessageSummary, error) {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	resp, err := mailpitClient.Get(fmt.Sprintf("%s/api/v1/messages?limit=%d", base, limit))
	if err != nil {
		return nil, fmt.Errorf("mailpit unreachable: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMailpitDrainBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mailpit HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Messages []struct {
			ID      string    `json:"ID"`
			From    Address   `json:"From"`
			To      []Address `json:"To"`
			Subject string    `json:"Subject"`
			Snippet string    `json:"Snippet"`
			Read    bool      `json:"Read"`
			Created string    `json:"Created"`
			Size    int       `json:"Size"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]MessageSummary, 0, len(payload.Messages))
	for _, m := range payload.Messages {
		tos := make([]string, 0, len(m.To))
		for _, t := range m.To {
			tos = append(tos, t.Address)
		}
		out = append(out, MessageSummary{
			ID:      m.ID,
			From:    formatAddr(m.From),
			To:      strings.Join(tos, ", "),
			Subject: m.Subject,
			Snippet: m.Snippet,
			Read:    m.Read,
			Created: m.Created,
			Size:    m.Size,
		})
	}
	return out, nil
}

// GetMessage loads the full text/HTML body of a single Mailpit message.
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
	resp, err := mailpitClient.Get(fmt.Sprintf("%s/api/v1/message/%s", base, url.PathEscape(trimmedID)))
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
		ID      string    `json:"ID"`
		From    Address   `json:"From"`
		To      []Address `json:"To"`
		Subject string    `json:"Subject"`
		Created string    `json:"Date"`
		Text    string    `json:"Text"`
		HTML    string    `json:"HTML"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMailpitBodyBytes)).Decode(&raw); err != nil {
		return MessageDetail{}, err
	}
	tos := make([]string, 0, len(raw.To))
	for _, t := range raw.To {
		tos = append(tos, t.Address)
	}
	return MessageDetail{
		ID:      raw.ID,
		From:    formatAddr(raw.From),
		To:      strings.Join(tos, ", "),
		Subject: raw.Subject,
		Created: raw.Created,
		Text:    raw.Text,
		HTML:    raw.HTML,
	}, nil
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
	req, err := http.NewRequest(http.MethodDelete, base+"/api/v1/messages", body)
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
	req, err := http.NewRequest(http.MethodDelete, base+"/api/v1/messages", nil)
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
	if host == "" {
		host = "127.0.0.1"
	}
	if port <= 0 {
		port = 8025
	}
	if port > 65535 {
		return 0
	}
	resp, err := mailpitUnreadClient.Get(fmt.Sprintf("http://%s/api/v1/messages?limit=1", net.JoinHostPort(host, strconv.Itoa(port))))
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

func formatAddr(a Address) string {
	if a.Name != "" {
		return fmt.Sprintf("%s <%s>", a.Name, a.Address)
	}
	return a.Address
}
