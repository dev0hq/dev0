package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

type daemonRedisMonitor struct {
	ep       string
	streamID string
	cancel   context.CancelFunc
	conn     *daemon.MuxConn
	stream   *daemon.MuxStream
}

func (m *RedisModule) daemonDataPlaneEndpoint(deps Deps) (string, bool) {
	if deps.InProcess || deps.Config == nil || !DaemonOwnDataPlane(deps.Config().Daemon) {
		return "", false
	}
	m.mu.RLock()
	ep := strings.TrimSpace(m.daemonEndpoint)
	m.mu.RUnlock()
	return ep, true
}

func (m *RedisModule) evictRedisPool(deps Deps, connID string) {
	id := strings.TrimSpace(connID)
	redisx.EvictPool(id)
	if id == "" {
		return
	}
	if ep, ok := m.daemonDataPlaneEndpoint(deps); ok {
		go func(endpoint, poolID string) {
			ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
			defer cancel()
			_, _ = EvictDaemonDataPlanePool(ctx, endpoint, poolID, true)
		}(ep, id)
	}
}

func (m *RedisModule) execRedisCommand(
	deps Deps,
	client *redisx.Client,
	connID string,
	conn store.DBConnection,
	password string,
	commandLine string,
	safeMode bool,
) (string, error) {
	if ep, ok := m.daemonDataPlaneEndpoint(deps); ok {
		parentCtx := nonNilContext(deps.StopCtx)
		ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
		defer cancel()
		sm := safeMode
		res, err := ExecDaemonRedisCommand(ctx, ep, daemon.DataPlaneRedisExecRequest{
			ConnID:     connID,
			Command:    commandLine,
			SafeMode:   &sm,
			ConsumerID: "gui",
		})
		if err == nil {
			return res.Output, nil
		}
		if !shouldFallbackDataPlaneErr(err) {
			return "", err
		}
	}
	return client.Exec(conn, password, commandLine, safeMode)
}

func (m *RedisModule) startDaemonMonitor(
	parentCtx context.Context,
	deps Deps,
	connID string,
	confirmProd bool,
) (bool, error) {
	ep, ok := m.daemonDataPlaneEndpoint(deps)
	if !ok {
		return false, nil
	}
	streamID := fmt.Sprintf("gui-mon-%s-%d", connID, time.Now().UnixNano())
	monCtx, cancel := context.WithCancel(parentCtx)
	mc, ms, err := StreamDaemonRedisMonitor(monCtx, ep, daemon.DataPlaneRedisMonitorRequest{
		ConnID:      connID,
		ConsumerID:  "gui",
		StreamID:    streamID,
		ConfirmProd: confirmProd,
	}, daemon.DefaultStreamInitialCredits)
	if err != nil {
		cancel()
		if shouldFallbackDataPlaneErr(err) {
			return false, nil
		}
		return true, err
	}

	m.stopDaemonMonitor(connID)
	handle := &daemonRedisMonitor{
		ep:       ep,
		streamID: streamID,
		cancel:   cancel,
		conn:     mc,
		stream:   ms,
	}
	m.mu.Lock()
	if m.daemonMonitors == nil {
		m.daemonMonitors = make(map[string]*daemonRedisMonitor)
	}
	m.daemonMonitors[connID] = handle
	m.mu.Unlock()

	m.monitorWG.Add(1)
	go func() {
		defer m.monitorWG.Done()
		defer func() {
			cancel()
			ms.Close()
			_ = mc.Close()
			m.mu.Lock()
			if m.daemonMonitors[connID] == handle {
				delete(m.daemonMonitors, connID)
			}
			m.mu.Unlock()
		}()
		const refillBatch = daemon.DefaultStreamInitialCredits / 2
		pending := 0
		for {
			select {
			case <-monCtx.Done():
				return
			case fr, ok := <-ms.Chunks():
				if !ok {
					return
				}
				if !fr.EOF && len(fr.Params) > 0 {
					var ev daemon.DataPlaneStreamEvent
					if json.Unmarshal(fr.Params, &ev) == nil && ev.Kind == daemon.DataPlaneStreamMonitor && ev.Line != "" {
						out := RedisMonitorEvent{
							ConnID:    connID,
							Line:      ev.Line,
							Timestamp: ev.Timestamp,
						}
						if out.Timestamp == "" {
							out.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
						}
						Publish(deps.Bus, "redis:monitor-line", out)
						if deps.EventsEmit != nil {
							deps.EventsEmit("redis:monitor-line", out)
						}
					}
				}
				if !fr.EOF {
					pending++
					if pending >= refillBatch {
						gCtx, gCancel := context.WithTimeout(monCtx, daemon.DefaultDialTimeout)
						_, gErr := ms.GrantCredits(gCtx, pending)
						gCancel()
						if gErr == nil {
							pending = 0
						}
					}
				}
			}
		}
	}()
	return true, nil
}

func (m *RedisModule) stopDaemonMonitor(connID string) {
	id := strings.TrimSpace(connID)
	m.mu.Lock()
	h := m.daemonMonitors[id]
	delete(m.daemonMonitors, id)
	m.mu.Unlock()
	if h == nil {
		return
	}
	h.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
	_, _ = CancelDaemonDataPlaneStream(ctx, h.ep, h.streamID)
	cancel()
	h.stream.Close()
	_ = h.conn.Close()
}

func (m *RedisModule) stopAllDaemonMonitors() {
	m.mu.Lock()
	handles := make([]*daemonRedisMonitor, 0, len(m.daemonMonitors))
	for _, h := range m.daemonMonitors {
		handles = append(handles, h)
	}
	clear(m.daemonMonitors)
	m.mu.Unlock()
	for _, h := range handles {
		h.cancel()
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = CancelDaemonDataPlaneStream(ctx, h.ep, h.streamID)
		cancel()
		h.stream.Close()
		_ = h.conn.Close()
	}
	m.monitorWG.Wait()
}

// runDaemonRedisPubSub streams Redis Pub/Sub via dev0d's DataPlaneBroker when enabled and reachable.
// It returns handled=false when the caller should fall back cleanly to in-process client.Subscribe.
func (m *RedisModule) runDaemonRedisPubSub(
	subCtx context.Context,
	deps Deps,
	connID string,
	channels, patterns []string,
	onReady func(ch, pat []string),
	onMsg func(redisx.PubSubMessage),
) (handled bool, err error) {
	ep, ok := m.daemonDataPlaneEndpoint(deps)
	if !ok {
		return false, nil
	}
	streamID := fmt.Sprintf("gui-ps-%s-%d", connID, time.Now().UnixNano())
	mc, ms, dialErr := StreamDaemonRedisPubSub(subCtx, ep, daemon.DataPlaneRedisPubSubRequest{
		ConnID:     connID,
		Channels:   channels,
		Patterns:   patterns,
		ConsumerID: "gui",
		StreamID:   streamID,
	}, daemon.DefaultStreamInitialCredits)
	if dialErr != nil {
		if shouldFallbackDataPlaneErr(dialErr) {
			return false, nil
		}
		return true, dialErr
	}
	defer func() {
		cCtx, cCancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = CancelDaemonDataPlaneStream(cCtx, ep, streamID)
		cCancel()
		ms.Close()
		_ = mc.Close()
	}()

	const refillBatch = daemon.DefaultStreamInitialCredits / 2
	pending := 0
	ready := false
	for {
		select {
		case <-subCtx.Done():
			return true, nil
		case fr, ok := <-ms.Chunks():
			if !ok {
				return true, nil
			}
			if fr.EOF {
				if len(fr.Params) > 0 {
					var ePayload struct {
						Error string `json:"error"`
					}
					if json.Unmarshal(fr.Params, &ePayload) == nil && ePayload.Error != "" {
						if !ready && shouldFallbackDataPlaneErr(fmt.Errorf("%s", ePayload.Error)) {
							return false, nil
						}
						return true, fmt.Errorf("%s", ePayload.Error)
					}
				}
				return true, nil
			}
			if len(fr.Params) > 0 {
				var ev daemon.DataPlaneStreamEvent
				if json.Unmarshal(fr.Params, &ev) == nil {
					switch ev.Kind {
					case "ready":
						ready = true
						if onReady != nil {
							onReady(channels, patterns)
						}
					case "message", "pmessage":
						if onMsg != nil {
							onMsg(redisx.PubSubMessage{
								Channel:   ev.Channel,
								Pattern:   ev.Pattern,
								Payload:   ev.Payload,
								Timestamp: ev.Timestamp,
							})
						}
					}
				}
			}
			pending++
			if pending >= refillBatch {
				gCtx, gCancel := context.WithTimeout(subCtx, daemon.DefaultDialTimeout)
				_, gErr := ms.GrantCredits(gCtx, pending)
				gCancel()
				if gErr == nil {
					pending = 0
				}
			}
		}
	}
}
