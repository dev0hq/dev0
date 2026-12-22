package redisx

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// MaxPubSubPatterns caps the combined number of channels and patterns per subscription.
	MaxPubSubPatterns = 32
	// PubSubQueueCap bounds buffered messages so slow consumers cannot exhaust memory.
	PubSubQueueCap = 256
)

// PubSubMessage represents one message received from Redis SUBSCRIBE or PSUBSCRIBE.
type PubSubMessage struct {
	Kind      string `json:"kind"` // "message" | "pmessage"
	Channel   string `json:"channel"`
	Pattern   string `json:"pattern,omitempty"`
	Payload   string `json:"payload"`
	Timestamp string `json:"timestamp"`
}

// NormalizePubSubTargets trims, deduplicates, and validates channels and patterns.
func NormalizePubSubTargets(channels, patterns []string) ([]string, []string, error) {
	cleanCh := normalizeAddrList(channels)
	cleanPat := normalizeAddrList(patterns)
	total := len(cleanCh) + len(cleanPat)
	if total == 0 {
		return nil, nil, fmt.Errorf("at least one channel or pattern is required")
	}
	if total > MaxPubSubPatterns {
		return nil, nil, fmt.Errorf("too many channels and patterns (%d; max %d)", total, MaxPubSubPatterns)
	}
	return cleanCh, cleanPat, nil
}

// PubSubRing is a bounded drop-oldest message queue for backpressure-safe streaming.
type PubSubRing struct {
	mu      sync.Mutex
	cap     int
	buf     []PubSubMessage
	head    int
	count   int
	dropped int64
}

// NewPubSubRing creates a bounded ring buffer retaining the most recent cap messages.
func NewPubSubRing(cap int) *PubSubRing {
	if cap <= 0 {
		cap = PubSubQueueCap
	}
	return &PubSubRing{
		cap: cap,
		buf: make([]PubSubMessage, cap),
	}
}

// Push appends msg, overwriting the oldest entry when full. Returns true if an older message was dropped.
func (r *PubSubRing) Push(msg PubSubMessage) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == r.cap {
		r.buf[r.head] = msg
		r.head = (r.head + 1) % r.cap
		r.dropped++
		return true
	}
	idx := (r.head + r.count) % r.cap
	r.buf[idx] = msg
	r.count++
	return false
}

// Drain removes and returns up to max entries (oldest first) plus dropped count since last drain.
func (r *PubSubRing) Drain(max int) ([]PubSubMessage, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	dropped := r.dropped
	r.dropped = 0
	if r.count == 0 {
		return nil, dropped
	}
	n := r.count
	if max > 0 && max < n {
		n = max
	}
	out := make([]PubSubMessage, n)
	for i := 0; i < n; i++ {
		out[i] = r.buf[(r.head+i)%r.cap]
	}
	r.head = (r.head + n) % r.cap
	r.count -= n
	return out, dropped
}

// Subscribe opens a dedicated Redis connection for SUBSCRIBE/PSUBSCRIBE until ctx is canceled.
func (c *Client) Subscribe(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	channels, patterns []string,
	onReady func([]string, []string),
	onMsg func(PubSubMessage),
) error {
	cleanCh, cleanPat, err := NormalizePubSubTargets(channels, patterns)
	if err != nil {
		return err
	}
	// Use a dedicated unpooled client so long-lived Pub/Sub never starves the 2-conn command pool.
	rc, err := c.open(conn, password)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	var ps *redis.PubSub
	if len(cleanCh) > 0 {
		ps = rc.Subscribe(ctx, cleanCh...)
	} else {
		ps = rc.PSubscribe(ctx, cleanPat...)
	}
	defer func() {
		unsubCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if len(cleanCh) > 0 {
			_ = ps.Unsubscribe(unsubCtx, cleanCh...)
		}
		if len(cleanPat) > 0 {
			_ = ps.PUnsubscribe(unsubCtx, cleanPat...)
		}
		_ = ps.Close()
	}()

	// Wait for all subscription confirmations so connection/auth/target errors surface before ready.
	var earlyMsgs []PubSubMessage
	initialExpected := len(cleanPat)
	if len(cleanCh) > 0 {
		initialExpected = len(cleanCh)
	}
	if err := awaitSubAcks(ctx, ps, initialExpected, &earlyMsgs); err != nil {
		return fmt.Errorf("subscribe failed: %w", err)
	}
	if len(cleanCh) > 0 && len(cleanPat) > 0 {
		if err := ps.PSubscribe(ctx, cleanPat...); err != nil {
			return fmt.Errorf("psubscribe failed: %w", err)
		}
		if err := awaitSubAcks(ctx, ps, len(cleanPat), &earlyMsgs); err != nil {
			return fmt.Errorf("psubscribe confirmation failed: %w", err)
		}
	}

	if onReady != nil {
		onReady(cleanCh, cleanPat)
	}
	if onMsg != nil {
		for _, m := range earlyMsgs {
			onMsg(m)
		}
	}

	msgCh := ps.Channel(redis.WithChannelSize(PubSubQueueCap))
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-msgCh:
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("redis pub/sub stream closed")
			}
			kind := "message"
			if strings.TrimSpace(msg.Pattern) != "" {
				kind = "pmessage"
			}
			if onMsg != nil {
				onMsg(PubSubMessage{
					Kind:      kind,
					Channel:   msg.Channel,
					Pattern:   msg.Pattern,
					Payload:   truncateRedisText(msg.Payload, maxRedisStringBytes),
					Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
				})
			}
		}
	}
}

func awaitSubAcks(ctx context.Context, ps *redis.PubSub, expected int, early *[]PubSubMessage) error {
	for acked := 0; acked < expected; {
		raw, err := ps.Receive(ctx)
		if err != nil {
			return err
		}
		switch msg := raw.(type) {
		case *redis.Subscription:
			acked++
		case *redis.Message:
			if len(*early) < PubSubQueueCap {
				kind := "message"
				if strings.TrimSpace(msg.Pattern) != "" {
					kind = "pmessage"
				}
				*early = append(*early, PubSubMessage{
					Kind:      kind,
					Channel:   msg.Channel,
					Pattern:   msg.Pattern,
					Payload:   truncateRedisText(msg.Payload, maxRedisStringBytes),
					Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
				})
			}
		}
	}
	return nil
}

// Publish sends a message to a Redis Pub/Sub channel and returns the number of receiving clients.
func (c *Client) Publish(conn store.DBConnection, password, channel, payload string, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	channel = strings.TrimSpace(channel)
	if channel == "" {
		return 0, fmt.Errorf("channel name is required")
	}
	if err := ValidateCommand("PUBLISH", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}
	if len(payload) > maxRedisStringBytes {
		return 0, fmt.Errorf("payload exceeds maximum length (%d bytes)", maxRedisStringBytes)
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.Publish(ctx, channel, payload).Result()
}
