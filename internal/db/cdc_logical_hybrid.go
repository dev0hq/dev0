package db

import (
	"context"
	"database/sql"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/store"
)

// CDCHybridConfig configures a CDC feed that prefers native logical/trigger capture
// and gracefully falls back to polling CDC when privileges are unavailable.
type CDCHybridConfig struct {
	CDCSourceSpec
	SlotName          string `json:"slotName,omitempty"`
	PublicationName   string `json:"publicationName,omitempty"`
	AllowPollFallback *bool  `json:"allowPollFallback,omitempty"` // nil defaults to true
}

// CDCHybridStatus reports live mode and fallback metadata alongside CDCStatus.
type CDCHybridStatus struct {
	CDCStatus
	Mode           CDCMode `json:"mode"`
	FallbackReason string  `json:"fallbackReason,omitempty"`
}

// CDCHybridFeed wraps logical/trigger capture with automatic fallback to CDCFeed polling.
type CDCHybridFeed struct {
	mu             sync.Mutex
	cfg            CDCHybridConfig
	handle         *sql.DB
	hook           CDCRedisHook
	mode           CDCMode
	fallbackReason string
	pollFeed       *CDCFeed
	triggerID      int64
}

// NewCDCHybridFeed creates a hybrid CDC controller choosing trigger/logical capture with polling fallback.
func NewCDCHybridFeed(cfg CDCHybridConfig, handle *sql.DB, hook CDCRedisHook) (*CDCHybridFeed, error) {
	pollFeed, err := NewCDCFeed(cfg.CDCSourceSpec, handle, hook)
	if err != nil {
		return nil, err
	}
	return &CDCHybridFeed{
		cfg:      cfg,
		handle:   handle,
		hook:     hook,
		mode:     CDCModePoll,
		pollFeed: pollFeed,
	}, nil
}

func (h *CDCHybridFeed) allowFallback() bool {
	return h.cfg.AllowPollFallback == nil || *h.cfg.AllowPollFallback
}

// Activate attempts native trigger/logical setup, falling back to polling CDC on privilege errors.
func (h *CDCHybridFeed) Activate(ctx context.Context, logicalAttempt func(context.Context) error) (CDCMode, error) {
	eng := strings.ToLower(strings.TrimSpace(h.cfg.Engine))
	if eng == "sqlite" {
		if err := EnsureSQLiteCDCTriggers(ctx, h.handle, h.cfg.Table, h.cfg.PKColumn); err != nil {
			if h.allowFallback() && IsCDCPrivilegeError(err) {
				h.mu.Lock()
				h.mode = CDCModePollFallback
				h.fallbackReason = store.Redact(err.Error())
				h.mu.Unlock()
				return CDCModePollFallback, nil
			}
			return "", err
		}
		h.mu.Lock()
		h.mode = CDCModeTrigger
		h.fallbackReason = ""
		h.mu.Unlock()
		return CDCModeTrigger, nil
	}
	if logicalAttempt != nil {
		if err := logicalAttempt(ctx); err != nil {
			if h.allowFallback() && IsCDCPrivilegeError(err) {
				h.mu.Lock()
				h.mode = CDCModePollFallback
				h.fallbackReason = store.Redact(err.Error())
				h.mu.Unlock()
				return CDCModePollFallback, nil
			}
			return "", err
		}
		h.mu.Lock()
		h.mode = CDCModeLogical
		h.fallbackReason = ""
		h.mu.Unlock()
		return CDCModeLogical, nil
	}
	h.mu.Lock()
	h.mode = CDCModePoll
	h.mu.Unlock()
	return CDCModePoll, nil
}

// PollOnce collects events using the active mode (SQLite triggers or polling CDCFeed fallback).
func (h *CDCHybridFeed) PollOnce(ctx context.Context) ([]CDCEvent, error) {
	h.mu.Lock()
	mode := h.mode
	afterID := h.triggerID
	h.mu.Unlock()
	if mode == CDCModeTrigger {
		redact := h.cfg.RedactSecrets == nil || *h.cfg.RedactSecrets
		evs, nextID, err := PollSQLiteCDCTriggers(ctx, h.handle, h.cfg.Table, h.cfg.PKColumn, afterID, h.cfg.MaxBatch, redact)
		if err != nil {
			if h.allowFallback() && IsCDCPrivilegeError(err) {
				h.mu.Lock()
				h.mode = CDCModePollFallback
				h.fallbackReason = store.Redact(err.Error())
				h.mu.Unlock()
				return h.pollFeed.PollOnce(ctx)
			}
			return nil, err
		}
		h.mu.Lock()
		if nextID > h.triggerID {
			h.triggerID = nextID
		}
		h.mu.Unlock()
		return evs, nil
	}
	return h.pollFeed.PollOnce(ctx)
}

// Status returns combined CDC status, active mode, and any fallback reason.
func (h *CDCHybridFeed) Status() CDCHybridStatus {
	st := h.pollFeed.Status()
	h.mu.Lock()
	mode := h.mode
	reason := h.fallbackReason
	h.mu.Unlock()
	st.Mode = string(mode)
	st.FallbackReason = reason
	return CDCHybridStatus{
		CDCStatus:      st,
		Mode:           mode,
		FallbackReason: reason,
	}
}
