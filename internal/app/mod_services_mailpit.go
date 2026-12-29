package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/mailpit"
)

var smtpFallbackServers sync.Map

func (m *ServicesModule) smtpFallback() *mailpit.SMTPFallbackServer {
	if v, ok := smtpFallbackServers.Load(m); ok {
		return v.(*mailpit.SMTPFallbackServer)
	}
	srv := mailpit.NewSMTPFallbackServer()
	actual, _ := smtpFallbackServers.LoadOrStore(m, srv)
	return actual.(*mailpit.SMTPFallbackServer)
}

func (m *ServicesModule) useSMTPFallback() bool {
	running, _ := m.mailpitStatus()
	if running {
		return false
	}
	return m.smtpFallback().Status().Running
}

// StartSMTPFallback starts the optional zero-binary pure-Go loopback SMTP capture engine.
func (api *ServicesAPI) StartSMTPFallback(port int) (mailpit.SMTPFallbackStatus, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return mailpit.SMTPFallbackStatus{}, err
	}
	host := strings.TrimSpace(deps.Config().BindAddress)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	st, err := api.m.smtpFallback().Start(host, port)
	if err != nil {
		return mailpit.SMTPFallbackStatus{}, err
	}
	deps.Log("mailpit", "ok", fmt.Sprintf("pure-Go SMTP fallback listening on %s", st.Addr))
	return st, nil
}

// StopSMTPFallback stops the built-in pure-Go loopback SMTP capture engine.
func (api *ServicesAPI) StopSMTPFallback() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := api.m.smtpFallback().Stop(); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "stopped pure-Go SMTP fallback")
	return nil
}

// GetSMTPFallbackStatus returns status of the built-in pure-Go loopback SMTP fallback engine.
func (api *ServicesAPI) GetSMTPFallbackStatus() mailpit.SMTPFallbackStatus {
	if _, _, err := api.m.state(); err != nil {
		return mailpit.SMTPFallbackStatus{}
	}
	return api.m.smtpFallback().Status()
}

func (m *ServicesModule) mailpitStatus() (running bool, port int) {
	b := m.activeBackend()
	if b == nil {
		return false, 0
	}
	for _, st := range b.ListStatuses() {
		if st.ID == "mailpit" {
			p := st.ActivePort
			if p <= 0 {
				p = 8025
			}
			return st.Status == "running", p
		}
	}
	return false, 8025
}

func (m *ServicesModule) mailpitBaseURL() (string, error) {
	_, deps, err := m.state()
	if err != nil {
		return "", err
	}
	_, port := m.mailpitStatus()
	if port <= 0 {
		port = 8025
	}
	host := strings.TrimSpace(deps.Config().BindAddress)
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(port))), nil
}

// MailpitWebURL returns the normalized loopback/configured Mailpit web UI base URL.
func (api *ServicesAPI) MailpitWebURL() (string, error) {
	return api.m.mailpitBaseURL()
}

func (api *ServicesAPI) MailpitUnread() int {
	_, deps, err := api.m.state()
	if err != nil {
		return 0
	}
	running, port := api.m.mailpitStatus()
	if !running {
		if st := api.m.smtpFallback().Status(); st.Running {
			return st.UnreadCount
		}
		return 0
	}
	return mailpit.UnreadCountForAddr(deps.Config().BindAddress, port)
}

func (api *ServicesAPI) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().SearchMessages("", 0, 50).Messages, nil
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.ListMessages(base, 50)
}

func (api *ServicesAPI) MailpitSearchMessages(query string, start, limit int) (mailpit.MessagePage, error) {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().SearchMessages(query, start, limit), nil
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessagePage{}, err
	}
	return mailpit.SearchMessages(base, query, start, limit)
}

func (api *ServicesAPI) MailpitGetRawMessage(id string) (string, error) {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().GetRawMessage(id)
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return "", err
	}
	return mailpit.GetRawMessage(base, id)
}

func (api *ServicesAPI) MailpitMarkRead(id string, read bool) error {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().MarkRead(id, read)
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkMessageRead(base, id, read)
}

func (api *ServicesAPI) MailpitMarkAllRead() error {
	if api.m.useSMTPFallback() {
		api.m.smtpFallback().MarkAllRead()
		return nil
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkAllRead(base)
}

func (api *ServicesAPI) MailpitGetMessage(id string) (mailpit.MessageDetail, error) {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().GetMessage(id)
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessageDetail{}, err
	}
	return mailpit.GetMessage(base, id)
}

func (api *ServicesAPI) MailpitDeleteMessage(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if api.m.useSMTPFallback() {
		if err := api.m.smtpFallback().Delete(id); err != nil {
			return err
		}
		deps.Log("mailpit", "info", "deleted local SMTP fallback message")
		return nil
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	if err := mailpit.DeleteMessage(base, id); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "deleted Mailpit message")
	return nil
}

func (api *ServicesAPI) MailpitDeleteAll() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.Config != nil && db.IsProdEnv(deps.Config().ActiveOverlay) {
		return errors.New("blocked: refusing to clear Mailpit inbox while production overlay is active")
	}
	if api.m.useSMTPFallback() {
		api.m.smtpFallback().DeleteAll()
		deps.Log("mailpit", "info", "cleared local SMTP fallback inbox")
		return nil
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	if !mailpit.IsLoopbackBaseURL(base) {
		return errors.New("blocked: refusing to clear non-loopback Mailpit inbox without explicit confirmation")
	}
	if err := mailpit.DeleteAll(base); err != nil {
		return err
	}
	deps.Log("mailpit", "info", "cleared Mailpit inbox")
	return nil
}

// MailpitGetHeaders retrieves raw email headers for a Mailpit message.
func (api *ServicesAPI) MailpitGetHeaders(id string) (map[string][]string, error) {
	if api.m.useSMTPFallback() {
		return api.m.smtpFallback().GetHeaders(id)
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.GetHeaders(base, id)
}

// MailpitDiagnoseMessage runs offline MIME, SPF, and DKIM header diagnostics for message id (zero DNS).
func (api *ServicesAPI) MailpitDiagnoseMessage(id string) (mailpit.MessageDiagnostics, error) {
	headers, err := api.MailpitGetHeaders(id)
	if err != nil {
		return mailpit.MessageDiagnostics{}, err
	}
	return mailpit.DiagnoseHeaders(id, headers), nil
}

// MailpitCheckLoopbackLinks safely checks ONLY loopback URLs inside message id (non-loopback links skipped).
func (api *ServicesAPI) MailpitCheckLoopbackLinks(id string) ([]mailpit.LoopbackLinkCheck, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	msg, err := api.MailpitGetMessage(id)
	if err != nil {
		return nil, err
	}
	ctx := deps.StopCtx
	if ctx == nil {
		ctx = context.Background()
	}
	return mailpit.CheckLoopbackLinks(ctx, msg.Text, msg.HTML), nil
}

// MailpitExtractQuickActions detects OTP codes and verification/reset links in a message.
func (api *ServicesAPI) MailpitExtractQuickActions(id string) ([]mailpit.ExtractedAction, error) {
	msg, err := api.MailpitGetMessage(id)
	if err != nil {
		return nil, err
	}
	return mailpit.ExtractQuickActions(msg.Text, msg.HTML), nil
}

func sanitizeMailpitAttachmentName(fileName, partID string) string {
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	cleanName = strings.NewReplacer(":", "_", "/", "_", "\\", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_").Replace(cleanName)
	cleanName = strings.TrimRight(cleanName, ". ")
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		return "attachment-" + partID + ".bin"
	}
	stem := cleanName
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	switch strings.ToUpper(strings.TrimSpace(stem)) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		cleanName = "_" + cleanName
	}
	return cleanName
}

// MailpitSaveAttachment downloads an email attachment into %AppData%\dev0\downloads\mailpit safely.
func (api *ServicesAPI) MailpitSaveAttachment(msgID, partID, fileName string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	var data []byte
	if api.m.useSMTPFallback() {
		data, _, err = api.m.smtpFallback().GetAttachment(msgID, partID)
	} else {
		base, berr := api.m.mailpitBaseURL()
		if berr != nil {
			return "", berr
		}
		data, _, err = mailpit.DownloadAttachment(base, msgID, partID)
	}
	if err != nil {
		return "", err
	}
	cleanName := sanitizeMailpitAttachmentName(fileName, partID)
	dlDir := filepath.Join(deps.Paths.BaseDir, "downloads", "mailpit")
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return "", err
	}
	target := filepath.Join(dlDir, cleanName)
	if _, err := canonicalPath(target); err != nil {
		return "", fmt.Errorf("invalid attachment destination: %w", err)
	}
	if err := fsutil.WriteAtomicTemp(dlDir, "mailpit-dl-*.tmp", target, data, 0o600); err != nil {
		return "", err
	}
	deps.Log("mailpit", "ok", fmt.Sprintf("saved attachment %s (%d bytes)", cleanName, len(data)))
	return target, nil
}
