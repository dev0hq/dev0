package app

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

// DBCDCLiveEvent is the frontend/bus event payload emitted on topic "db:cdc-event"
// when a daemon-owned CDC stream emits a change event.
type DBCDCLiveEvent struct {
	SessionID    string         `json:"sessionId,omitempty"`
	Mode         string         `json:"mode,omitempty"`
	ID           string         `json:"id"`
	Seq          uint64         `json:"seq"`
	Engine       string         `json:"engine"`
	Table        string         `json:"table"`
	Op           string         `json:"op"`
	PK           string         `json:"pk,omitempty"`
	Row          map[string]any `json:"row,omitempty"`
	Before       map[string]any `json:"before,omitempty"`
	CapturedAtMs int64          `json:"capturedAtMs"`
	Source       string         `json:"source"`
}

type daemonCDCHandle struct {
	ep         string
	sessionID  string
	cancel     context.CancelFunc
	conn       *daemon.MuxConn
	stream     *daemon.MuxStream
	done       chan struct{}
	stopOnce   sync.Once
	mu         sync.Mutex
	lastStatus db.CDCStatus
}

func (h *daemonCDCHandle) status() db.CDCStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastStatus
}

func (h *daemonCDCHandle) setStatus(st db.CDCStatus) {
	h.mu.Lock()
	h.lastStatus = st
	h.mu.Unlock()
}

func hybridStatusToCDCStatus(h db.CDCHybridStatus) db.CDCStatus {
	st := h.CDCStatus
	st.ViaDaemon = true
	if h.Mode != "" {
		st.Mode = string(h.Mode)
	}
	if h.FallbackReason != "" {
		st.FallbackReason = h.FallbackReason
	}
	return st
}

func daemonEventToDBEvent(ev daemon.CDCStreamEvent) db.CDCEvent {
	return db.CDCEvent{
		ID:           ev.ID,
		Seq:          ev.Seq,
		Engine:       ev.Engine,
		Table:        ev.Table,
		Op:           ev.Op,
		PK:           ev.PK,
		Row:          ev.Row,
		Before:       ev.Before,
		CapturedAtMs: ev.CapturedAtMs,
		Source:       ev.Source,
	}
}

func toLiveCDCEvent(ev daemon.CDCStreamEvent) DBCDCLiveEvent {
	return DBCDCLiveEvent{
		SessionID:    ev.SessionID,
		Mode:         ev.Mode,
		ID:           ev.ID,
		Seq:          ev.Seq,
		Engine:       ev.Engine,
		Table:        ev.Table,
		Op:           ev.Op,
		PK:           ev.PK,
		Row:          ev.Row,
		Before:       ev.Before,
		CapturedAtMs: ev.CapturedAtMs,
		Source:       ev.Source,
	}
}

func startDaemonCDCSession(
	deps Deps,
	reg *cdcSessionRegistry,
	ep string,
	sid string,
	conn store.DBConnection,
	req DBCDCStartRequest,
	redact bool,
) (db.CDCStatus, bool, error) {
	reg.mu.Lock()
	_, replacing := reg.sessions[sid]
	atCap := !replacing && len(reg.sessions) >= maxActiveCDCSessions
	reg.mu.Unlock()
	if atCap {
		return db.CDCStatus{}, false, nil
	}

	parentCtx := nonNilContext(deps.StopCtx)
	startCtx, startCancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer startCancel()

	redactCopy := redact
	hybridSt, err := StartDaemonCDCSession(startCtx, ep, DaemonCDCStartRequest{
		SessionID:         sid,
		ConnID:            conn.ID,
		Engine:            conn.Engine,
		Table:             req.Table,
		PKColumn:          req.PKColumn,
		CursorColumn:      req.CursorColumn,
		PollIntervalMs:    req.PollIntervalMs,
		MaxBatch:          req.MaxBatch,
		RedactSecrets:     &redactCopy,
		SlotName:          req.SlotName,
		PublicationName:   req.PublicationName,
		AllowPollFallback: req.AllowPollFallback,
	})
	if err != nil {
		if shouldFallbackDataPlaneErr(err) {
			return db.CDCStatus{}, false, nil
		}
		return db.CDCStatus{}, true, err
	}

	streamCtx, streamCancel := context.WithCancel(parentCtx)
	mc, ms, sErr := StreamDaemonCDCEvents(streamCtx, ep, daemon.CDCStreamOpenParams{
		SessionID: sid,
		Table:     req.Table,
		Replay:    true,
	}, daemon.DefaultStreamInitialCredits)
	if sErr != nil {
		streamCancel()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = StopDaemonCDCSession(stopCtx, ep, sid)
		stopCancel()
		if shouldFallbackDataPlaneErr(sErr) {
			return db.CDCStatus{}, false, nil
		}
		return db.CDCStatus{}, true, sErr
	}

	st := hybridStatusToCDCStatus(hybridSt)
	handle := &daemonCDCHandle{
		ep:         ep,
		sessionID:  sid,
		cancel:     streamCancel,
		conn:       mc,
		stream:     ms,
		done:       make(chan struct{}),
		lastStatus: st,
	}

	reg.mu.Lock()
	old, replacing := reg.sessions[sid]
	if !replacing && len(reg.sessions) >= maxActiveCDCSessions {
		reg.mu.Unlock()
		stopDaemonCDCEntry(handle)
		return db.CDCStatus{}, false, nil
	}
	reg.sessions[sid] = &cdcSessionEntry{daemon: handle}
	reg.mu.Unlock()

	if old != nil {
		stopCDCEntry(old)
	}

	go pumpDaemonCDCEvents(streamCtx, deps, handle)
	return st, true, nil
}

func pumpDaemonCDCEvents(ctx context.Context, deps Deps, h *daemonCDCHandle) {
	defer close(h.done)
	defer func() {
		h.cancel()
		h.stream.Close()
		_ = h.conn.Close()
	}()
	const refillBatch = daemon.DefaultStreamInitialCredits / 2
	pending := 0
	for {
		select {
		case <-ctx.Done():
			return
		case fr, ok := <-h.stream.Chunks():
			if !ok {
				return
			}
			if !fr.EOF && len(fr.Params) > 0 {
				var chunk daemon.CDCStreamChunk
				if json.Unmarshal(fr.Params, &chunk) == nil && chunk.Event.ID != "" {
					liveEv := toLiveCDCEvent(chunk.Event)
					h.mu.Lock()
					if chunk.Event.Seq > 0 {
						h.lastStatus.EventCount++
					}
					if chunk.Event.Mode != "" {
						h.lastStatus.Mode = chunk.Event.Mode
					}
					if chunk.Event.CapturedAtMs > h.lastStatus.LastPollAtMs {
						h.lastStatus.LastPollAtMs = chunk.Event.CapturedAtMs
					}
					h.mu.Unlock()
					Publish(deps.Bus, daemon.CDCEventTopic, liveEv)
					if deps.EventsEmit != nil {
						deps.EventsEmit(daemon.CDCEventTopic, liveEv)
					}
				}
			}
			if !fr.EOF {
				pending++
				if pending >= refillBatch {
					gCtx, gCancel := context.WithTimeout(ctx, daemon.DefaultDialTimeout)
					_, gErr := h.stream.GrantCredits(gCtx, pending)
					gCancel()
					if gErr == nil {
						pending = 0
					}
				}
			}
		}
	}
}

func stopDaemonCDCEntry(h *daemonCDCHandle) {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		h.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = StopDaemonCDCSession(ctx, h.ep, h.sessionID)
		cancel()
		h.stream.Close()
		_ = h.conn.Close()
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
		}
	})
}

func pollDaemonCDCSession(parentCtx context.Context, h *daemonCDCHandle) (DBCDCPollResult, error) {
	ctx, cancel := context.WithTimeout(nonNilContext(parentCtx), 10*time.Second)
	defer cancel()
	resp, err := PollDaemonCDCSession(ctx, h.ep, h.sessionID)
	if err != nil {
		return DBCDCPollResult{Status: h.status()}, err
	}
	evs := make([]db.CDCEvent, 0, len(resp.Events))
	for _, ev := range resp.Events {
		evs = append(evs, daemonEventToDBEvent(ev))
	}
	st := hybridStatusToCDCStatus(resp.Status)
	h.setStatus(st)
	return DBCDCPollResult{Events: evs, Status: st}, nil
}

func listDaemonCDCEvents(parentCtx context.Context, h *daemonCDCHandle, sinceSeq uint64, limit int) ([]db.CDCEvent, error) {
	ctx, cancel := context.WithTimeout(nonNilContext(parentCtx), 10*time.Second)
	defer cancel()
	raw, err := ListDaemonCDCEvents(ctx, h.ep, h.sessionID, "", sinceSeq, limit)
	if err != nil {
		return nil, err
	}
	out := make([]db.CDCEvent, 0, len(raw))
	for _, ev := range raw {
		out = append(out, daemonEventToDBEvent(ev))
	}
	return out, nil
}

func mergeDaemonCDCSessions(parentCtx context.Context, entries []*cdcSessionEntry) []db.CDCStatus {
	out := make([]db.CDCStatus, 0, len(entries))
	byID := make(map[string]db.CDCStatus)
	queriedEp := make(map[string]bool)
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if entry.daemon != nil {
			ep := entry.daemon.ep
			if !queriedEp[ep] {
				queriedEp[ep] = true
				ctx, cancel := context.WithTimeout(nonNilContext(parentCtx), daemonListTimeout)
				remote, err := ListDaemonCDCSessions(ctx, ep)
				cancel()
				if err == nil {
					for _, rs := range remote {
						st := hybridStatusToCDCStatus(rs)
						byID[st.SessionID] = st
					}
				}
			}
			if st, ok := byID[entry.daemon.sessionID]; ok {
				entry.daemon.setStatus(st)
				out = append(out, st)
			} else {
				out = append(out, entry.daemon.status())
			}
			continue
		}
		if entry.feed != nil {
			out = append(out, entry.feed.Status())
		}
	}
	return out
}
