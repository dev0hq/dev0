package mailpit

import (
	"bufio"
	"strings"
	"testing"
)

func FuzzSMTPFallback(f *testing.F) {
	f.Add("text/plain; charset=utf-8", "quoted-printable", "Hello=20World!\r\nLine 2", "dev@example.test", "ops@example.test")
	f.Add("multipart/mixed; boundary=bnd", "7bit", "--bnd\r\nContent-Type: text/plain\r\n\r\nHi\r\n--bnd\r\nContent-Type: application/octet-stream; name=\"a.bin\"\r\nContent-Disposition: attachment; filename=\"a.bin\"\r\nContent-Transfer-Encoding: base64\r\n\r\nAQIDBA==\r\n--bnd--", "a@test", "b@test")
	f.Add("text/html", "base64", "PHA+SGVsbG88L3A+", "sender@test", "rcpt@test")
	f.Add("", "", "EHLO localhost\r\nMAIL FROM:<a@b>\r\n", "", "")

	f.Fuzz(func(t *testing.T, ct, cte, raw, envFrom, envTo string) {
		if len(ct) > 2048 || len(cte) > 256 || len(raw) > 32768 || len(envFrom) > 512 || len(envTo) > 512 {
			return
		}
		// 1. Exercise bounded SMTP line reader (no unbounded allocation / panic).
		br := bufio.NewReader(strings.NewReader(raw))
		for i := 0; i < 16; i++ {
			line, err := readBoundedSMTPLine(br, maxSMTPCmdLineBytes)
			if len(line) > maxSMTPCmdLineBytes+2 {
				t.Fatalf("readBoundedSMTPLine exceeded cap: len=%d", len(line))
			}
			if err != nil {
				break
			}
		}

		// 2. Exercise recursive MIME body parser with attachment extraction.
		var textOut, htmlOut string
		var atts []Attachment
		attData := make(map[string][]byte)
		attTypes := make(map[string]string)
		parseMIMEBody(ct, cte, []byte(raw), &textOut, &htmlOut, &atts, &attData, &attTypes, 0)

		// 3. Exercise storeMessage + offline diagnostics/search CRUD on an in-memory server.
		srv := NewSMTPFallbackServer()
		var rcpts []string
		if envTo != "" {
			rcpts = []string{envTo}
		}
		msg := "From: " + envFrom + "\r\nTo: " + envTo + "\r\nContent-Type: " + ct + "\r\nContent-Transfer-Encoding: " + cte + "\r\n\r\n" + raw
		srv.storeMessage(envFrom, rcpts, msg)
		st := srv.Status()
		if st.MessageCount > maxSMTPMessages {
			t.Fatalf("retained message count %d exceeded cap %d", st.MessageCount, maxSMTPMessages)
		}
		_ = srv.SearchMessages(envFrom, 0, 10)
	})
}
