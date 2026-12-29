package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func decodeDP[T any](p json.RawMessage, method string) (T, error) {
	var v T
	if len(p) == 0 || json.Unmarshal(p, &v) != nil {
		return v, fmt.Errorf("invalid %s params", method)
	}
	return v, nil
}

func registerDPUnary[Req any](s *Server, method string, fn func(context.Context, Req) (any, error)) error {
	return s.Register(method, func(ctx context.Context, p json.RawMessage) (any, error) {
		req, err := decodeDP[Req](p, method)
		if err != nil {
			return nil, err
		}
		return fn(ctx, req)
	})
}

// RegisterDBPoolBrokerV3Handlers registers DBPoolBroker v3 shared data-plane RPC and stream handlers on s.
func RegisterDBPoolBrokerV3Handlers(s *Server, dp *DataPlaneBroker) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if dp == nil {
		return nil
	}
	return errors.Join(
		s.Register("dataplane.status", func(_ context.Context, _ json.RawMessage) (any, error) { return dp.Status(), nil }),
		s.Register("dataplane.pool.list", func(_ context.Context, _ json.RawMessage) (any, error) { return dp.ListPools(), nil }),
		registerDPUnary(s, "dataplane.pool.attach", func(_ context.Context, r struct{ PoolID, ConsumerID string }) (any, error) {
			v, err := dp.AttachConsumer(r.PoolID, r.ConsumerID)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.attached", map[string]any{"poolId": v.ID, "consumerId": strings.TrimSpace(r.ConsumerID), "consumers": v.Consumers})
			}
			return v, err
		}),
		registerDPUnary(s, "dataplane.pool.detach", func(_ context.Context, r struct{ PoolID, ConsumerID string }) (any, error) {
			cs, err := dp.DetachConsumer(r.PoolID, r.ConsumerID)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.detached", map[string]any{"poolId": strings.TrimSpace(r.PoolID), "consumerId": strings.TrimSpace(r.ConsumerID), "consumers": cs})
			}
			return map[string]any{"poolId": strings.TrimSpace(r.PoolID), "consumers": cs}, err
		}),
		registerDPUnary(s, "dataplane.pool.evict", func(_ context.Context, r struct {
			PoolID string `json:"poolId"`
			Force  bool   `json:"force,omitempty"`
		}) (any, error) {
			if strings.TrimSpace(r.PoolID) == "" {
				return nil, errors.New("poolId is required")
			}
			ev, err := dp.EvictPool(r.PoolID, r.Force)
			return map[string]any{"poolId": strings.TrimSpace(r.PoolID), "evicted": ev, "forced": r.Force}, err
		}),
		registerDPUnary(s, "dataplane.stream.register", func(_ context.Context, e DataPlaneStreamEntry) (any, error) {
			saved, err := dp.RegisterStream(e)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.stream_started", saved)
			}
			return saved, err
		}),
		registerDPUnary(s, "dataplane.stream.heartbeat", func(_ context.Context, r struct {
			StreamID    string `json:"streamId"`
			DeltaEvents uint64 `json:"deltaEvents,omitempty"`
			DeltaBytes  int64  `json:"deltaBytes,omitempty"`
		}) (any, error) {
			if strings.TrimSpace(r.StreamID) == "" {
				return nil, errors.New("streamId is required")
			}
			return dp.HeartbeatStream(r.StreamID, r.DeltaEvents, r.DeltaBytes)
		}),
		s.Register("dataplane.stream.unregister", func(_ context.Context, p json.RawMessage) (any, error) { return unregisterStreamRPC(s, dp, p) }),
		s.Register("dataplane.stream.cancel", func(_ context.Context, p json.RawMessage) (any, error) { return unregisterStreamRPC(s, dp, p) }),
		s.Register("dataplane.stream.list", func(_ context.Context, p json.RawMessage) (any, error) {
			var req struct{ Kind string }
			if len(p) > 0 && json.Unmarshal(p, &req) != nil {
				return nil, errors.New("invalid dataplane.stream.list params")
			}
			return dp.ListStreams(req.Kind), nil
		}),
		registerDPUnary(s, "dataplane.sql.query", func(ctx context.Context, r DataPlaneSQLQueryRequest) (any, error) {
			exec, err := dp.requireExecutor()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(r.ConnID) == "" || strings.TrimSpace(r.SQL) == "" {
				return nil, errors.New("connId and sql are required")
			}
			res, meta, err := exec.ExecSQL(ctx, r)
			dp.recordPoolActivity(meta, 1)
			return res, err
		}),
		registerDPUnary(s, "dataplane.redis.exec", func(ctx context.Context, r DataPlaneRedisExecRequest) (any, error) {
			exec, err := dp.requireExecutor()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(r.ConnID) == "" || strings.TrimSpace(r.Command) == "" {
				return nil, errors.New("connId and command are required")
			}
			res, meta, err := exec.ExecRedis(ctx, r)
			dp.recordPoolActivity(meta, 1)
			return res, err
		}),
		registerDPStream(s, dp, "dataplane.sql.stream", DataPlaneStreamSQL,
			func(r *DataPlaneSQLQueryRequest) (string, string, string, error) {
				if strings.TrimSpace(r.SQL) == "" {
					return "", "", "", errors.New("connId and sql are required")
				}
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneSQLQueryRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamSQL(ctx, id, r, func(ch DataPlaneSQLStreamChunk) error { return send(ch, false) })
			}),
		registerDPStream(s, dp, "dataplane.redis.monitor", DataPlaneStreamMonitor,
			func(r *DataPlaneRedisMonitorRequest) (string, string, string, error) {
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneRedisMonitorRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamRedisMonitor(ctx, id, r, func(ev DataPlaneStreamEvent) error { return send(ev, false) })
			}),
		registerDPStream(s, dp, "dataplane.redis.pubsub", DataPlaneStreamPubSub,
			func(r *DataPlaneRedisPubSubRequest) (string, string, string, error) {
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneRedisPubSubRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamRedisPubSub(ctx, id, r, func(ev DataPlaneStreamEvent) error { return send(ev, false) })
			}),
	)
}

func unregisterStreamRPC(s *Server, dp *DataPlaneBroker, p json.RawMessage) (any, error) {
	req, err := decodeDP[struct {
		StreamID string `json:"streamId"`
	}](p, "dataplane.stream.unregister")
	if err != nil || strings.TrimSpace(req.StreamID) == "" {
		return nil, errors.New("streamId is required")
	}
	id := strings.TrimSpace(req.StreamID)
	removed := dp.UnregisterStream(id)
	if removed {
		_ = s.Publish("db.pool.dataplane.stream_stopped", map[string]string{"streamId": id})
	}
	return map[string]any{"streamId": id, "removed": removed}, nil
}

func registerDPStream[Req any](s *Server, dp *DataPlaneBroker, method, kind string,
	metaOf func(*Req) (string, string, string, error),
	run func(context.Context, DataPlaneExecutor, string, Req, func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error),
) error {
	return s.RegisterStream(method, func(ctx context.Context, p json.RawMessage, send func(any, bool) error) error {
		exec, err := dp.requireExecutor()
		if err != nil {
			return err
		}
		req, err := decodeDP[Req](p, method)
		if err != nil {
			return err
		}
		streamID, connID, consumerID, err := metaOf(&req)
		if err != nil {
			return err
		}
		cid := strings.TrimSpace(connID)
		if cid == "" || hasControlChars(cid) {
			return errors.New("invalid connId")
		}
		id := strings.TrimSpace(streamID)
		if id == "" {
			id = fmt.Sprintf("dp-%s-%d", kind, s.streamSeq.Add(1))
		}
		if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: id, PoolID: cid, ConnID: cid, Kind: kind, ConsumerID: consumerID}); err != nil {
			return err
		}
		sCtx, cancel := context.WithCancel(ctx)
		dp.bindStreamCancel(id, cancel)
		defer func() {
			cancel()
			dp.clearStreamCancel(id)
			if dp.UnregisterStream(id) {
				_ = s.Publish("db.pool.dataplane.stream_stopped", map[string]string{"streamId": id})
			}
		}()
		_ = s.Publish("db.pool.dataplane.stream_started", DataPlaneStreamEntry{ID: id, PoolID: cid, ConnID: cid, Kind: kind, ConsumerID: consumerID, Active: true})
		meta, events, nbytes, err := run(sCtx, exec, id, req, send)
		if meta.ID != "" {
			dp.recordPoolActivity(meta, 1)
		}
		if events > 0 || nbytes > 0 {
			_, _ = dp.HeartbeatStream(id, events, nbytes)
		}
		return err
	})
}
