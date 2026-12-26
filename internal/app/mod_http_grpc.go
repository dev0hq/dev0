package app

import (
	"context"
	"fmt"

	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/store"
)

// ReflectGRPCServices discovers gRPC services and methods over HTTP/2 using ServerReflection
// (v1 with v1alpha fallback), enforcing netguard SSRF rules, TLS 1.2+, and metadata redaction.
func (api *HTTPAPI) ReflectGRPCServices(req httpclient.GRPCReflectionRequest) (httpclient.GRPCReflectionResult, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GRPCReflectionResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	res, err := httpclient.ReflectGRPCServices(parentCtx, req, store.Redact)
	if err != nil {
		return httpclient.GRPCReflectionResult{}, err
	}
	if deps.Log != nil {
		deps.Log("grpc", "ok", fmt.Sprintf("reflected %s (%s): %d service(s) in %d ms", res.Target, res.ProtocolVersion, len(res.Services), res.DurationMs))
	}
	return res, nil
}

// InvokeGRPCUnary sends a pure-Go HTTP/2 gRPC unary RPC with netguard SSRF protection,
// bounded payload/response caps (4 MiB), TLS 1.2+, and metadata secret redaction.
func (api *HTTPAPI) InvokeGRPCUnary(req httpclient.GRPCUnaryRequest) (httpclient.GRPCUnaryResponse, error) {
	_, deps, err := api.m.server()
	if err != nil {
		return httpclient.GRPCUnaryResponse{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	res, err := httpclient.InvokeGRPCUnary(parentCtx, req, store.Redact)
	if err != nil {
		return httpclient.GRPCUnaryResponse{}, err
	}
	if deps.Log != nil {
		deps.Log("grpc", "ok", fmt.Sprintf("%s %s -> %s (%d ms)", res.Target, res.FullMethod, res.GRPCStatusStr, res.DurationMs))
	}
	return res, nil
}
