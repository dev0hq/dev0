package mailpit

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
)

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

func decodeAttachmentBytes(raw []byte, cte string) []byte {
	// mime/multipart already decodes quoted-printable; only base64 needs explicit decoding.
	if strings.EqualFold(strings.TrimSpace(cte), "base64") {
		cleaned := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r", ""), "\n", "")
		if dec, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
			return dec
		}
	}
	return raw
}

func parseMIMEBody(ct, cte string, body []byte, textOut, htmlOut *string, atts *[]Attachment, attData *map[string][]byte, attTypes *map[string]string, depth int) {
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
				partID := fmt.Sprintf("%d-%d", depth, i)
				decoded := decodeAttachmentBytes(pdata, p.Header.Get("Content-Transfer-Encoding"))
				*atts = append(*atts, Attachment{PartID: partID, FileName: fn, ContentType: pCT, Size: int64(len(decoded))})
				if attData != nil && len(decoded) <= maxSMTPMessageBytes {
					if *attData == nil {
						*attData = make(map[string][]byte)
					}
					(*attData)[partID] = append([]byte(nil), decoded...)
				}
				if attTypes != nil {
					if *attTypes == nil {
						*attTypes = make(map[string]string)
					}
					(*attTypes)[partID] = pCT
				}
				continue
			}
			parseMIMEBody(pCT, p.Header.Get("Content-Transfer-Encoding"), pdata, textOut, htmlOut, atts, attData, attTypes, depth+1)
		}
		return
	}
	decoded := string(decodePartBody(body, cte))
	if strings.EqualFold(mediaType, "text/html") {
		if *htmlOut == "" {
			*htmlOut = decoded
		}
	} else if *textOut == "" {
		*textOut = decoded
	}
}

func (s *SMTPFallbackServer) storeMessage(envFrom string, envTo []string, raw string) {
	msg, err := mail.ReadMessage(strings.NewReader(raw))
	headers := make(map[string][]string)
	from, to := envFrom, strings.Join(envTo, ", ")
	cc, subject, textBody, htmlBody := "", "", "", ""
	var (
		atts     []Attachment
		attData  map[string][]byte
		attTypes map[string]string
	)
	if err == nil {
		for k, v := range msg.Header {
			headers[k] = append([]string(nil), v...)
		}
		if v := msg.Header.Get("From"); v != "" {
			from = v
		}
		if v := msg.Header.Get("To"); v != "" {
			to = v
		}
		cc, subject = msg.Header.Get("Cc"), msg.Header.Get("Subject")
		bodyBytes, _ := io.ReadAll(io.LimitReader(msg.Body, maxSMTPMessageBytes))
		ct := msg.Header.Get("Content-Type")
		if ct == "" {
			ct = "text/plain; charset=utf-8"
		}
		parseMIMEBody(ct, msg.Header.Get("Content-Transfer-Encoding"), bodyBytes, &textBody, &htmlBody, &atts, &attData, &attTypes, 0)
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
			ID: id, From: from, To: to, Cc: cc, Subject: subject,
			Snippet: snippetSrc, Attachments: len(atts), Read: false, Created: now, Size: len(raw),
		},
		detail: MessageDetail{
			ID: id, From: from, To: to, Cc: cc, Subject: subject,
			Created: now, Attachments: atts, Text: textBody, HTML: htmlBody,
		},
		headers:     headers,
		raw:         raw,
		attachments: attData,
		attTypes:    attTypes,
	}
	s.messages = append(s.messages, rec)
	s.retainedMem += msgMemSize(rec)
	for len(s.messages) > maxSMTPMessages || (len(s.messages) > 1 && s.retainedMem > maxSMTPRetainedMem) {
		s.removeAtLocked(0)
	}
	cb := s.onChange
	s.mu.Unlock()
	s.emitChange(cb)
}
