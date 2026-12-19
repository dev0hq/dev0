package app

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

var notifSeq atomic.Int64

// initNotifications configures Wails v3 native Toast notification categories and click actions.
func (a *App) initNotifications(svc *notifications.NotificationService) {
	if svc == nil {
		return
	}
	a.ctxMu.Lock()
	a.notifier = svc
	a.ctxMu.Unlock()

	_ = svc.RegisterNotificationCategory(notifications.NotificationCategory{
		ID: "dev0-alert",
		Actions: []notifications.NotificationAction{
			{ID: "open", Title: "Open dev0"},
			{ID: "logs", Title: "View logs"},
		},
	})
	_ = svc.RegisterNotificationCategory(notifications.NotificationCategory{
		ID: "dev0-mailpit",
		Actions: []notifications.NotificationAction{
			{ID: "mailpit", Title: "Open Mailpit"},
		},
	})

	svc.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error != nil {
			a.log("notify", "warn", fmt.Sprintf("notification callback error: %v", result.Error))
			return
		}
		a.RestoreWindow()
		switch result.Response.ActionIdentifier {
		case "logs":
			a.emitEvent("shell:navigate", "logs")
		case "mailpit":
			_ = a.OpenModuleWindow("mailpit", "")
		default:
			if target, ok := result.Response.UserInfo["view"].(string); ok && target != "" {
				a.emitEvent("shell:navigate", target)
			}
		}
	})
}

// Notify sends a native Windows Toast notification when enabled and the main window is unfocused.
func (a *App) Notify(category, title, body string) {
	if !a.getConfig().NotificationsEnabled {
		return
	}
	a.ctxMu.RLock()
	svc := a.notifier
	mainWin := a.mainWin
	a.ctxMu.RUnlock()
	if svc == nil {
		return
	}
	if mainWin != nil && mainWin.IsFocused() {
		return
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		return
	}
	id := fmt.Sprintf("dev0-%d", notifSeq.Add(1))
	opts := notifications.NotificationOptions{
		ID:         id,
		Title:      cleanTitle,
		Body:       strings.TrimSpace(body),
		CategoryID: category,
		ThreadID:   category,
	}
	if err := svc.SendNotificationWithActions(opts); err != nil {
		_ = svc.SendNotification(notifications.NotificationOptions{
			ID:       id,
			Title:    cleanTitle,
			Body:     strings.TrimSpace(body),
			ThreadID: category,
		})
	}
}

// SendTestNotification lets Settings verify native OS notifications are working.
func (a *App) SendTestNotification() error {
	a.ctxMu.RLock()
	svc := a.notifier
	a.ctxMu.RUnlock()
	if svc == nil {
		return fmt.Errorf("native notifications service unavailable")
	}
	return svc.SendNotification(notifications.NotificationOptions{
		ID:    fmt.Sprintf("dev0-test-%d", notifSeq.Add(1)),
		Title: "dev0",
		Body:  "Native Wails v3 notifications are active.",
	})
}
