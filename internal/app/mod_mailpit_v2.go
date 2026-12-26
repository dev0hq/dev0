package app

import (
	"context"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/mailpit"
)

var (
	mailpitLiveMu     sync.Mutex
	mailpitLiveCancel context.CancelFunc
	mailpitLiveSeq    uint64
)

// MailpitListTags returns all Mailpit tags configured on the inbox.
func (api *ServicesAPI) MailpitListTags() ([]string, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return nil, err
	}
	return mailpit.ListTags(base)
}

// MailpitSearchMessagesByTag filters Mailpit messages by optional free-text query and tag name.
func (api *ServicesAPI) MailpitSearchMessagesByTag(query, tag string, start, limit int) (mailpit.MessagePage, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.MessagePage{}, err
	}
	return mailpit.SearchMessagesByTag(base, query, tag, start, limit)
}

// MailpitDeleteBySearch removes all messages matching query. Non-loopback/remote targets
// require confirmRemote=true before executing the bulk delete.
func (api *ServicesAPI) MailpitDeleteBySearch(query string, confirmRemote bool) (int, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return 0, err
	}
	deleted, err := mailpit.DeleteBySearch(base, query, confirmRemote)
	if err != nil {
		return 0, err
	}
	deps.Log("mailpit", "info", "deleted matching Mailpit messages")
	return deleted, nil
}

// MailpitIsLoopback reports whether the configured Mailpit endpoint is loopback-local.
func (api *ServicesAPI) MailpitIsLoopback() bool {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return false
	}
	return mailpit.IsLoopbackBaseURL(base)
}

// MailpitAuditMessageHTML runs pure-Go link sanity and accessibility checks on a message's HTML body.
func (api *ServicesAPI) MailpitAuditMessageHTML(id string) (mailpit.HTMLAuditReport, error) {
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return mailpit.HTMLAuditReport{}, err
	}
	msg, err := mailpit.GetMessage(base, id)
	if err != nil {
		return mailpit.HTMLAuditReport{}, err
	}
	return mailpit.AuditHTML(msg.HTML), nil
}

// MailpitStartLiveRefresh subscribes to Mailpit WebSocket/SSE updates (with 4s polling fallback)
// and emits "mailpit:live-event" notifications on the EventBus and Wails runtime.
func (api *ServicesAPI) MailpitStartLiveRefresh() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	base, err := api.m.mailpitBaseURL()
	if err != nil {
		return err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	mailpitLiveMu.Lock()
	if mailpitLiveCancel != nil {
		mailpitLiveCancel()
	}
	mailpitLiveSeq++
	seq := mailpitLiveSeq
	ctx, cancel := context.WithCancel(parentCtx)
	mailpitLiveCancel = cancel
	mailpitLiveMu.Unlock()

	go func() {
		defer func() {
			mailpitLiveMu.Lock()
			if mailpitLiveSeq == seq {
				mailpitLiveCancel = nil
			}
			mailpitLiveMu.Unlock()
		}()
		_ = mailpit.StreamEvents(ctx, base, 4*time.Second, func(ev mailpit.LiveEvent) {
			Publish(deps.Bus, "mailpit:live-event", ev)
			if deps.EventsEmit != nil {
				deps.EventsEmit("mailpit:live-event", ev)
			}
		})
	}()
	return nil
}

// MailpitStopLiveRefresh cancels any active Mailpit live refresh subscription.
func (api *ServicesAPI) MailpitStopLiveRefresh() {
	mailpitLiveMu.Lock()
	cancel := mailpitLiveCancel
	mailpitLiveCancel = nil
	mailpitLiveMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
