package app

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/mailpit"
)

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
	if host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(port))), nil
}

func (api *ServicesAPI) MailpitUnread() int {
	_, deps, err := api.m.state()
	if err != nil {
		return 0
	}
	running, port := api.m.mailpitStatus()
	if !running {
		return 0
	}
	return mailpit.UnreadCountForAddr(deps.Config().BindAddress, port)
}

func (api *ServicesAPI) MailpitListMessages() ([]mailpit.MessageSummary, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.ListMessages(base, 50)
}

func (api *ServicesAPI) MailpitSearchMessages(query string, start, limit int) (mailpit.MessagePage, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessagePage{}, err
	}
	return mailpit.SearchMessages(base, query, start, limit)
}

func (api *ServicesAPI) MailpitGetRawMessage(id string) (string, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return "", err
	}
	return mailpit.GetRawMessage(base, id)
}

func (api *ServicesAPI) MailpitMarkRead(id string, read bool) error {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkMessageRead(base, id, read)
}

func (api *ServicesAPI) MailpitMarkAllRead() error {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	return mailpit.MarkAllRead(base)
}

func (api *ServicesAPI) MailpitGetMessage(id string) (mailpit.MessageDetail, error) {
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
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.GetHeaders(base, id)
}

// MailpitExtractQuickActions detects OTP codes and verification/reset links in a message.
func (api *ServicesAPI) MailpitExtractQuickActions(id string) ([]mailpit.ExtractedAction, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	msg, err := mailpit.GetMessage(base, id)
	if err != nil {
		return nil, err
	}
	return mailpit.ExtractQuickActions(msg.Text, msg.HTML), nil
}

// MailpitSaveAttachment downloads an email attachment into %AppData%\dev0\downloads\mailpit safely.
func (api *ServicesAPI) MailpitSaveAttachment(msgID, partID, fileName string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return "", err
	}
	data, _, err := mailpit.DownloadAttachment(base, msgID, partID)
	if err != nil {
		return "", err
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == ".." {
		cleanName = "attachment-" + partID + ".bin"
	}
	cleanName = strings.NewReplacer(":", "_", "/", "_", "\\", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_").Replace(cleanName)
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
