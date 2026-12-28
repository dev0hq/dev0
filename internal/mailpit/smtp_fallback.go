package mailpit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	maxSMTPMessageBytes = 4 << 20 // 4 MiB per message
	maxSMTPMessages     = 200
	maxSMTPRetainedMem  = 64 << 20 // 64 MiB total retained raw+body memory cap
	maxSMTPCmdLineBytes = 4096     // 4 KiB per SMTP command line
	maxSMTPDataLineLen  = 64 << 10 // 64 KiB per DATA line
	maxSMTPConns        = 16
	maxLoopbackLinks    = 10
)

// SMTPFallbackStatus reports the runtime status of the built-in pure-Go loopback SMTP capture engine.
type SMTPFallbackStatus struct {
	Running      bool   `json:"running"`
	Addr         string `json:"addr"`
	Port         int    `json:"port"`
	MessageCount int    `json:"messageCount"`
	UnreadCount  int    `json:"unreadCount"`
}

// MessageDiagnostics summarizes offline MIME, SPF, and DKIM header checks for a captured email.
type MessageDiagnostics struct {
	MessageID    string   `json:"messageId"`
	MIMEValid    bool     `json:"mimeValid"`
	ContentType  string   `json:"contentType"`
	HasMessageID bool     `json:"hasMessageId"`
	HasDate      bool     `json:"hasDate"`
	SPFStatus    string   `json:"spfStatus"`  // present | none | warn
	DKIMStatus   string   `json:"dkimStatus"` // present | invalid | none
	Warnings     []string `json:"warnings,omitempty"`
}

// LoopbackLinkCheck reports the result of safely probing one loopback-only URL extracted from an email.
type LoopbackLinkCheck struct {
	URL        string `json:"url"`
	Loopback   bool   `json:"loopback"`
	StatusCode int    `json:"statusCode,omitempty"`
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
}

type capturedSMTPMessage struct {
	summary MessageSummary
	detail  MessageDetail
	headers map[string][]string
	raw     string
}

// SMTPFallbackServer is an optional, zero-binary, pure-Go loopback-only SMTP/MIME capture engine.
type SMTPFallbackServer struct {
	mu          sync.Mutex
	ln          net.Listener
	addr        string
	port        int
	seq         uint64
	messages    []capturedSMTPMessage
	retainedMem int
	activeConns map[net.Conn]struct{}
	sem         chan struct{}
	stopCh      chan struct{}
	wg          sync.WaitGroup
}

// NewSMTPFallbackServer constructs a stopped pure-Go loopback SMTP capture engine.
func NewSMTPFallbackServer() *SMTPFallbackServer {
	return &SMTPFallbackServer{
		sem:         make(chan struct{}, maxSMTPConns),
		activeConns: make(map[net.Conn]struct{}),
	}
}

// Start binds strictly to a loopback host (127.0.0.1 or ::1) and begins accepting SMTP messages.
func (s *SMTPFallbackServer) Start(host string, port int) (SMTPFallbackStatus, error) {
	h := strings.TrimSpace(host)
	switch h {
	case "", "localhost":
		h = "127.0.0.1"
	}
	ip := net.ParseIP(h)
	if ip == nil || !ip.IsLoopback() {
		return SMTPFallbackStatus{}, fmt.Errorf("SMTP fallback strictly requires a loopback bind address (got %q)", host)
	}
	if port < 0 || port > 65535 {
		return SMTPFallbackStatus{}, fmt.Errorf("invalid SMTP fallback port %d", port)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		return s.statusLocked(), nil
	}
	addr := net.JoinHostPort(ip.String(), fmt.Sprintf("%d", port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return SMTPFallbackStatus{}, err
	}
	s.ln = ln
	s.addr = ln.Addr().String()
	if ta, ok := ln.Addr().(*net.TCPAddr); ok {
		s.port = ta.Port
	}
	s.stopCh = make(chan struct{})
	s.wg.Add(1)
	go s.acceptLoop(ln, s.stopCh)
	return s.statusLocked(), nil
}

// Stop closes the listener and active client connections, then waits for handlers to exit.
func (s *SMTPFallbackServer) Stop() error {
	s.mu.Lock()
	ln := s.ln
	stopCh := s.stopCh
	s.ln = nil
	s.addr = ""
	s.port = 0
	s.stopCh = nil
	conns := make([]net.Conn, 0, len(s.activeConns))
	for c := range s.activeConns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	var err error
	if ln != nil {
		err = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
	return err
}

func (s *SMTPFallbackServer) statusLocked() SMTPFallbackStatus {
	unread := 0
	for _, m := range s.messages {
		if !m.summary.Read {
			unread++
		}
	}
	return SMTPFallbackStatus{
		Running:      s.ln != nil,
		Addr:         s.addr,
		Port:         s.port,
		MessageCount: len(s.messages),
		UnreadCount:  unread,
	}
}

// Status reports current listener state and captured message counters.
func (s *SMTPFallbackServer) Status() SMTPFallbackStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *SMTPFallbackServer) acceptLoop(ln net.Listener, stopCh <-chan struct{}) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-stopCh:
				return
			default:
				return
			}
		}
		select {
		case s.sem <- struct{}{}:
			s.wg.Add(1)
			go func(c net.Conn) {
				defer s.wg.Done()
				defer func() { <-s.sem }()
				s.handleConn(c)
			}(conn)
		default:
			_, _ = conn.Write([]byte("421 Too many concurrent connections\r\n"))
			_ = conn.Close()
		}
	}
}

var errSMTPLineTooLong = fmt.Errorf("SMTP line exceeds maximum allowed length")

func readBoundedSMTPLine(br *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > maxBytes {
			return "", errSMTPLineTooLong
		}
		if err == nil {
			if len(buf) == 0 {
				return string(frag), nil
			}
			buf = append(buf, frag...)
			return string(buf), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			buf = append(buf, frag...)
			continue
		}
		buf = append(buf, frag...)
		return string(buf), err
	}
}

func (s *SMTPFallbackServer) handleConn(conn net.Conn) {
	s.mu.Lock()
	if s.ln == nil {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	if s.activeConns == nil {
		s.activeConns = make(map[net.Conn]struct{})
	}
	s.activeConns[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.activeConns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	rw := bufio.NewReadWriter(bufio.NewReaderSize(conn, 16<<10), bufio.NewWriter(conn))
	writeLine := func(line string) error {
		if _, err := rw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return rw.Flush()
	}
	if err := writeLine("220 dev0-smtp-fallback ESMTP ready"); err != nil {
		return
	}
	var (
		mailFrom string
		rcptTo   []string
	)
	for {
		line, err := readBoundedSMTPLine(rw.Reader, maxSMTPCmdLineBytes)
		if err != nil {
			if errors.Is(err, errSMTPLineTooLong) {
				_ = writeLine("500 Line too long")
			}
			return
		}
		trimmed := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(trimmed)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			_ = writeLine("250-dev0-smtp-fallback")
			_ = writeLine(fmt.Sprintf("250 SIZE %d", maxSMTPMessageBytes))
		case strings.HasPrefix(upper, "HELO"):
			_ = writeLine("250 dev0-smtp-fallback")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			mailFrom = strings.Trim(strings.TrimSpace(trimmed[10:]), "<>")
			rcptTo = nil
			_ = writeLine("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			rcpt := strings.Trim(strings.TrimSpace(trimmed[8:]), "<>")
			if rcpt != "" && len(rcptTo) < 50 {
				rcptTo = append(rcptTo, rcpt)
			}
			_ = writeLine("250 OK")
		case upper == "RSET":
			mailFrom = ""
			rcptTo = nil
			_ = writeLine("250 OK")
		case upper == "NOOP":
			_ = writeLine("250 OK")
		case upper == "QUIT":
			_ = writeLine("221 Bye")
			return
		case upper == "DATA":
			if err := writeLine("354 End data with <CR><LF>.<CR><LF>"); err != nil {
				return
			}
			var buf bytes.Buffer
			tooBig := false
			for {
				dl, derr := readBoundedSMTPLine(rw.Reader, maxSMTPDataLineLen)
				if derr != nil {
					if errors.Is(derr, errSMTPLineTooLong) {
						_ = writeLine("500 Line too long")
					}
					return
				}
				dtrim := strings.TrimRight(dl, "\r\n")
				if dtrim == "." {
					break
				}
				if strings.HasPrefix(dtrim, "..") {
					dtrim = dtrim[1:]
				}
				if buf.Len()+len(dtrim)+2 > maxSMTPMessageBytes {
					tooBig = true
					continue
				}
				buf.WriteString(dtrim)
				buf.WriteString("\r\n")
			}
			if tooBig {
				_ = writeLine("552 Message exceeds size limit")
				continue
			}
			s.storeMessage(mailFrom, rcptTo, buf.String())
			mailFrom = ""
			rcptTo = nil
			_ = writeLine("250 OK queued locally")
		default:
			_ = writeLine("502 Command not implemented")
		}
	}
}

func decodePartBody(raw []byte, cte string) []byte {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		if dec, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r", ""), "\n", "")); err == nil {
			return dec
		}
	case "quoted-printable":
		if dec, err := io.ReadAll(io.LimitReader(quotedprintable.NewReader(bytes.NewReader(raw)), maxSMTPMessageBytes)); err == nil {
			return dec
		}
	}
	return raw
}

func parseMIMEBody(ct string, cte string, body []byte, textOut, htmlOut *string, atts *[]Attachment, depth int) {
	if depth > 6 {
		return
	}
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		if *textOut == "" {
			*textOut = string(decodePartBody(body, cte))
		}
		return
	}
	if strings.HasPrefix(strings.ToLower(mediaType), "multipart/") && params["boundary"] != "" {
		mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		for i := 1; i <= 32; i++ {
			p, perr := mr.NextPart()
			if perr != nil {
				break
			}
			pdata, rerr := io.ReadAll(io.LimitReader(p, maxSMTPMessageBytes))
			_ = p.Close()
			if rerr != nil {
				continue
			}
			pCT := p.Header.Get("Content-Type")
			if pCT == "" {
				pCT = "text/plain"
			}
			if fn := p.FileName(); fn != "" {
				*atts = append(*atts, Attachment{
					PartID:      fmt.Sprintf("%d-%d", depth, i),
					FileName:    fn,
					ContentType: pCT,
					Size:        int64(len(pdata)),
				})
				continue
			}
			parseMIMEBody(pCT, p.Header.Get("Content-Transfer-Encoding"), pdata, textOut, htmlOut, atts, depth+1)
		}
		return
	}
	decoded := string(decodePartBody(body, cte))
	switch strings.ToLower(mediaType) {
	case "text/html":
		if *htmlOut == "" {
			*htmlOut = decoded
		}
	default:
		if *textOut == "" {
			*textOut = decoded
		}
	}
}

func (s *SMTPFallbackServer) storeMessage(envFrom string, envTo []string, raw string) {
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	headers := make(map[string][]string)
	from := envFrom
	to := strings.Join(envTo, ", ")
	cc, subject, textBody, htmlBody := "", "", "", ""
	var atts []Attachment
	if err == nil {
		for k, v := range msg.Header {
			cp := make([]string, len(v))
			copy(cp, v)
			headers[k] = cp
		}
		if v := msg.Header.Get("From"); v != "" {
			from = v
		}
		if v := msg.Header.Get("To"); v != "" {
			to = v
		}
		cc = msg.Header.Get("Cc")
		subject = msg.Header.Get("Subject")
		bodyBytes, _ := io.ReadAll(io.LimitReader(msg.Body, maxSMTPMessageBytes))
		ct := msg.Header.Get("Content-Type")
		if ct == "" {
			ct = "text/plain; charset=utf-8"
		}
		parseMIMEBody(ct, msg.Header.Get("Content-Transfer-Encoding"), bodyBytes, &textBody, &htmlBody, &atts, 0)
	} else {
		textBody = raw
	}
	snippetSrc := strings.TrimSpace(textBody)
	if snippetSrc == "" {
		snippetSrc = strings.TrimSpace(htmlTagStripRe.ReplaceAllString(htmlBody, " "))
	}
	snippetSrc = strings.Join(strings.Fields(snippetSrc), " ")
	if len(snippetSrc) > 140 {
		snippetSrc = snippetSrc[:140] + "…"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)

	s.mu.Lock()
	s.seq++
	id := fmt.Sprintf("local-%d", s.seq)
	rec := capturedSMTPMessage{
		summary: MessageSummary{
			ID:          id,
			From:        from,
			To:          to,
			Cc:          cc,
			Subject:     subject,
			Snippet:     snippetSrc,
			Attachments: len(atts),
			Read:        false,
			Created:     now,
			Size:        len(raw),
		},
		detail: MessageDetail{
			ID:          id,
			From:        from,
			To:          to,
			Cc:          cc,
			Subject:     subject,
			Created:     now,
			Attachments: atts,
			Text:        textBody,
			HTML:        htmlBody,
		},
		headers: headers,
		raw:     raw,
	}
	msgMem := len(rec.raw) + len(rec.detail.Text) + len(rec.detail.HTML)
	s.messages = append(s.messages, rec)
	s.retainedMem += msgMem
	for len(s.messages) > maxSMTPMessages || (len(s.messages) > 1 && s.retainedMem > maxSMTPRetainedMem) {
		ev := s.messages[0]
		s.retainedMem -= len(ev.raw) + len(ev.detail.Text) + len(ev.detail.HTML)
		if s.retainedMem < 0 {
			s.retainedMem = 0
		}
		copy(s.messages, s.messages[1:])
		s.messages[len(s.messages)-1] = capturedSMTPMessage{}
		s.messages = s.messages[:len(s.messages)-1]
	}
	s.mu.Unlock()
}

// SearchMessages filters locally captured messages newest-first.
func (s *SMTPFallbackServer) SearchMessages(query string, start, limit int) MessagePage {
	if start < 0 {
		start = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	s.mu.Lock()
	defer s.mu.Unlock()
	matched := make([]MessageSummary, 0, len(s.messages))
	unread := 0
	for i := len(s.messages) - 1; i >= 0; i-- {
		sm := s.messages[i].summary
		if !sm.Read {
			unread++
		}
		if q != "" {
			hay := strings.ToLower(sm.From + " " + sm.To + " " + sm.Subject + " " + sm.Snippet)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		matched = append(matched, sm)
	}
	end := start + limit
	if start > len(matched) {
		start = len(matched)
	}
	if end > len(matched) {
		end = len(matched)
	}
	return MessagePage{Total: len(matched), Unread: unread, Start: start, Messages: matched[start:end]}
}

// GetMessage returns the parsed detail for a locally captured SMTP message.
func (s *SMTPFallbackServer) GetMessage(id string) (MessageDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.summary.ID == id {
			return m.detail, nil
		}
	}
	return MessageDetail{}, fmt.Errorf("local SMTP message %q not found", id)
}

// GetRawMessage returns the raw RFC 5322 message string.
func (s *SMTPFallbackServer) GetRawMessage(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.summary.ID == id {
			return m.raw, nil
		}
	}
	return "", fmt.Errorf("local SMTP message %q not found", id)
}

// GetHeaders returns parsed headers for a locally captured SMTP message.
func (s *SMTPFallbackServer) GetHeaders(id string) (map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.messages {
		if m.summary.ID == id {
			out := make(map[string][]string, len(m.headers))
			for k, v := range m.headers {
				cp := make([]string, len(v))
				copy(cp, v)
				out[k] = cp
			}
			return out, nil
		}
	}
	return nil, fmt.Errorf("local SMTP message %q not found", id)
}

// MarkRead sets read status on one captured message.
func (s *SMTPFallbackServer) MarkRead(id string, read bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].summary.ID == id {
			s.messages[i].summary.Read = read
			return nil
		}
	}
	return fmt.Errorf("local SMTP message %q not found", id)
}

// MarkAllRead marks all captured messages as read.
func (s *SMTPFallbackServer) MarkAllRead() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		s.messages[i].summary.Read = true
	}
}

// Delete removes one captured message by ID.
func (s *SMTPFallbackServer) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.messages {
		if s.messages[i].summary.ID == id {
			s.messages = append(s.messages[:i], s.messages[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("local SMTP message %q not found", id)
}

// DeleteAll clears all locally captured SMTP messages.
func (s *SMTPFallbackServer) DeleteAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = nil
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
