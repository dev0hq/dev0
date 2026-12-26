package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

func interpolateGRPCMetadata(md map[string]string, merged map[string]string) map[string]string {
	if len(md) == 0 || len(merged) == 0 {
		return md
	}
	out := make(map[string]string, len(md))
	for k, v := range md {
		nv, _, _ := httpclient.InterpolateString(v, merged)
		out[k] = nv
	}
	return out
}

func (api *HTTPAPI) trackGRPCContext(deps Deps, requestID string) (context.Context, func()) {
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	id := strings.TrimSpace(requestID)
	if id == "" {
		return parentCtx, func() {}
	}
	ctx, cancel := context.WithCancel(parentCtx)
	key := "grpc:" + id
	entry := &inFlightHTTP{cancel: cancel}
	api.m.mu.Lock()
	if prev, ok := api.m.inFlight[key]; ok {
		prev.cancel()
	}
	api.m.inFlight[key] = entry
	api.m.mu.Unlock()
	return ctx, func() {
		cancel()
		api.m.mu.Lock()
		if cur, ok := api.m.inFlight[key]; ok && cur == entry {
			delete(api.m.inFlight, key)
		}
		api.m.mu.Unlock()
	}
}

// CancelGRPCRequest cancels an in-flight gRPC reflection or unary request by requestID.
func (api *HTTPAPI) CancelGRPCRequest(requestID string) {
	id := strings.TrimSpace(requestID)
	if id == "" {
		return
	}
	key := "grpc:" + id
	api.m.mu.Lock()
	if entry, ok := api.m.inFlight[key]; ok {
		entry.cancel()
		delete(api.m.inFlight, key)
	}
	api.m.mu.Unlock()
}

// ReflectGRPCServices discovers gRPC services and methods over HTTP/2 using ServerReflection
// (v1 with v1alpha fallback), enforcing netguard SSRF rules, TLS 1.2+, {{var}} interpolation,
// and metadata redaction.
func (api *HTTPAPI) ReflectGRPCServices(req httpclient.GRPCReflectionRequest) (httpclient.GRPCReflectionResult, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GRPCReflectionResult{}, err
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		req.Target, _, _ = httpclient.InterpolateString(req.Target, merged)
		req.Metadata = interpolateGRPCMetadata(req.Metadata, merged)
	}
	ctx, done := api.trackGRPCContext(deps, req.RequestID)
	defer done()
	res, err := httpclient.ReflectGRPCServices(ctx, req, store.Redact)
	if err != nil {
		return httpclient.GRPCReflectionResult{}, err
	}
	if deps.Log != nil {
		deps.Log("grpc", "ok", fmt.Sprintf("reflected %s (%s): %d service(s) in %d ms", res.Target, res.ProtocolVersion, len(res.Services), res.DurationMs))
	}
	return res, nil
}

// InvokeGRPCUnary sends a pure-Go HTTP/2 gRPC unary RPC with netguard SSRF protection,
// bounded payload/response caps (4 MiB), TLS 1.2+, {{var}} interpolation, and metadata secret redaction.
func (api *HTTPAPI) InvokeGRPCUnary(req httpclient.GRPCUnaryRequest) (httpclient.GRPCUnaryResponse, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GRPCUnaryResponse{}, err
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		req.Target, _, _ = httpclient.InterpolateString(req.Target, merged)
		req.Service, _, _ = httpclient.InterpolateString(req.Service, merged)
		req.Method, _, _ = httpclient.InterpolateString(req.Method, merged)
		req.Payload, _, _ = httpclient.InterpolateString(req.Payload, merged)
		req.Metadata = interpolateGRPCMetadata(req.Metadata, merged)
	}
	ctx, done := api.trackGRPCContext(deps, req.RequestID)
	defer done()
	res, err := httpclient.InvokeGRPCUnary(ctx, req, store.Redact)
	if err != nil {
		return httpclient.GRPCUnaryResponse{}, err
	}
	if deps.Log != nil {
		deps.Log("grpc", "ok", fmt.Sprintf("%s %s -> %s (%d ms)", res.Target, res.FullMethod, res.GRPCStatusStr, res.DurationMs))
	}
	return res, nil
}

// ParseGRPCProtoSchema parses a bounded .proto file into message/enum/service metadata for schema-aware gRPC v2 calls.
func (api *HTTPAPI) ParseGRPCProtoSchema(protoText string) (httpclient.GRPCProtoSchemaSummary, error) {
	if _, _, err := api.m.server(); err != nil {
		return httpclient.GRPCProtoSchemaSummary{}, err
	}
	schema, err := httpclient.ParseProtoSchema(protoText)
	if err != nil {
		return httpclient.GRPCProtoSchemaSummary{}, err
	}
	return schema.Summary(), nil
}

// InvokeGRPCServerStream runs a bounded server-streaming gRPC RPC over pooled HTTP/2 with netguard SSRF rules,
// optional .proto schema JSON mapping, {{var}} interpolation, and live "grpc:stream-frame" event emission.
func (api *HTTPAPI) InvokeGRPCServerStream(req httpclient.GRPCStreamRequest) (httpclient.GRPCStreamResult, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GRPCStreamResult{}, err
	}
	if merged := api.activeMergedVars(deps); len(merged) > 0 {
		req.Target, _, _ = httpclient.InterpolateString(req.Target, merged)
		req.Service, _, _ = httpclient.InterpolateString(req.Service, merged)
		req.Method, _, _ = httpclient.InterpolateString(req.Method, merged)
		req.Payload, _, _ = httpclient.InterpolateString(req.Payload, merged)
		req.Metadata = interpolateGRPCMetadata(req.Metadata, merged)
	}
	ctx, done := api.trackGRPCContext(deps, req.RequestID)
	defer done()
	res, err := httpclient.InvokeGRPCServerStream(ctx, req, func(frame httpclient.GRPCStreamFrame) {
		payload := map[string]any{"requestId": req.RequestID, "frame": frame}
		Publish(deps.Bus, "grpc:stream-frame", payload)
		if deps.EventsEmit != nil {
			deps.EventsEmit("grpc:stream-frame", payload)
		}
	}, store.Redact)
	if err != nil {
		return httpclient.GRPCStreamResult{}, err
	}
	if deps.Log != nil {
		deps.Log("grpc", "ok", fmt.Sprintf("stream %s %s -> %d frame(s), %s (%d ms)", res.Target, res.FullMethod, res.FrameCount, res.GRPCStatusStr, res.DurationMs))
	}
	return res, nil
}
