package httpclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	// MaxGRPCMessageBytes bounds a single gRPC request or response payload (4 MiB).
	MaxGRPCMessageBytes   = 4 << 20
	maxGRPCServices       = 128
	maxGRPCMethodsPerSvc  = 128
	maxGRPCReflectionDocs = 64
	maxGRPCWireDepth      = 16
	maxGRPCTransportPool  = 16
	defaultGRPCTimeoutSec = 15
	maxGRPCTimeoutSec     = 60
	grpcReflectionV1Path  = "/grpc.reflection.v1.ServerReflection/ServerReflectionInfo"
	grpcReflectionV1aPath = "/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo"
)

// GRPCReflectionRequest describes a pure-Go gRPC server reflection discovery request.
type GRPCReflectionRequest struct {
	RequestID  string            `json:"requestId,omitempty"`
	Target     string            `json:"target"`
	Plaintext  bool              `json:"plaintext,omitempty"`
	SkipVerify bool              `json:"skipVerify,omitempty"`
	TimeoutSec int               `json:"timeoutSec,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// GRPCMethodInfo describes one method discovered from FileDescriptorProto reflection.
type GRPCMethodInfo struct {
	Name            string `json:"name"`
	FullMethod      string `json:"fullMethod"`
	InputType       string `json:"inputType,omitempty"`
	OutputType      string `json:"outputType,omitempty"`
	ClientStreaming bool   `json:"clientStreaming,omitempty"`
	ServerStreaming bool   `json:"serverStreaming,omitempty"`
}

// GRPCServiceInfo describes one reflected gRPC service and its discovered methods.
type GRPCServiceInfo struct {
	Name    string           `json:"name"`
	Methods []GRPCMethodInfo `json:"methods,omitempty"`
}

// GRPCReflectionResult captures services discovered via gRPC v1/v1alpha ServerReflection.
type GRPCReflectionResult struct {
	Target          string            `json:"target"`
	ProtocolVersion string            `json:"protocolVersion"` // v1 | v1alpha
	Services        []GRPCServiceInfo `json:"services"`
	DurationMs      int64             `json:"durationMs"`
	Warnings        []string          `json:"warnings,omitempty"`
}

// GRPCUnaryRequest describes a pure-Go HTTP/2 gRPC unary invocation.
type GRPCUnaryRequest struct {
	RequestID   string            `json:"requestId,omitempty"`
	Target      string            `json:"target"`
	Service     string            `json:"service"`
	Method      string            `json:"method"`
	Plaintext   bool              `json:"plaintext,omitempty"`
	SkipVerify  bool              `json:"skipVerify,omitempty"`
	TimeoutSec  int               `json:"timeoutSec,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	PayloadFmt  string            `json:"payloadFmt,omitempty"` // empty | base64 | hex | json
	Payload     string            `json:"payload,omitempty"`
	ProtoSchema string            `json:"protoSchema,omitempty"`
	InputType   string            `json:"inputType,omitempty"`
	OutputType  string            `json:"outputType,omitempty"`
}

// GRPCWireField is one decoded protobuf wire field for schema-less inspection.
type GRPCWireField struct {
	FieldNumber uint64          `json:"fieldNumber"`
	WireType    string          `json:"wireType"` // varint | fixed64 | bytes | fixed32
	Uint64      *uint64         `json:"uint64,omitempty"`
	Float64     *float64        `json:"float64,omitempty"`
	Float32     *float32        `json:"float32,omitempty"`
	String      string          `json:"string,omitempty"`
	Base64      string          `json:"base64,omitempty"`
	Nested      []GRPCWireField `json:"nested,omitempty"`
}

// GRPCUnaryResponse captures gRPC status, redacted headers/trailers, raw bytes, and decoded wire fields.
type GRPCUnaryResponse struct {
	Target        string            `json:"target"`
	FullMethod    string            `json:"fullMethod"`
	HTTPStatus    int               `json:"httpStatus"`
	GRPCStatus    int               `json:"grpcStatus"`
	GRPCStatusStr string            `json:"grpcStatusStr"`
	GRPCMessage   string            `json:"grpcMessage,omitempty"`
	Headers       map[string]string `json:"headers"`
	Trailers      map[string]string `json:"trailers"`
	PayloadBase64 string            `json:"payloadBase64,omitempty"`
	PayloadBytes  int               `json:"payloadBytes"`
	DecodedFields []GRPCWireField   `json:"decodedFields,omitempty"`
	DecodedJSON   map[string]any    `json:"decodedJson,omitempty"`
	DurationMs    int64             `json:"durationMs"`
	Truncated     bool              `json:"truncated,omitempty"`
	Warnings      []string          `json:"warnings,omitempty"`
}

func parseListServicesResponse(payload []byte) []string {
	fields, err := DecodeProtoWireFields(payload, 0)
	if err != nil {
		return nil
	}
	var names []string
	for _, f := range fields {
		if f.FieldNumber != 6 {
			continue
		}
		for _, sf := range decodeSubMessage(f) {
			if sf.FieldNumber != 1 {
				continue
			}
			for _, nf := range decodeSubMessage(sf) {
				if nf.FieldNumber == 1 && nf.WireType == "bytes" && nf.String != "" {
					names = append(names, nf.String)
				}
			}
		}
	}
	sort.Strings(names)
	if len(names) > maxGRPCServices {
		return names[:maxGRPCServices]
	}
	return names
}

func parseFileDescriptorServices(fdBytes []byte) []GRPCServiceInfo {
	fields, err := DecodeProtoWireFields(fdBytes, 0)
	if err != nil {
		return nil
	}
	pkg := ""
	var out []GRPCServiceInfo
	for _, f := range fields {
		if f.FieldNumber == 2 && f.WireType == "bytes" {
			pkg = f.String
		}
	}
	for _, f := range fields {
		if f.FieldNumber != 6 {
			continue
		}
		sfields := decodeSubMessage(f)
		svcName := ""
		for _, sf := range sfields {
			if sf.FieldNumber == 1 && sf.WireType == "bytes" {
				svcName = sf.String
			}
		}
		fullSvc := svcName
		if pkg != "" && svcName != "" && !strings.Contains(svcName, ".") {
			fullSvc = pkg + "." + svcName
		}
		var methods []GRPCMethodInfo
		for _, sf := range sfields {
			if sf.FieldNumber != 2 || len(methods) >= maxGRPCMethodsPerSvc {
				continue
			}
			mi := GRPCMethodInfo{}
			for _, mf := range decodeSubMessage(sf) {
				switch mf.FieldNumber {
				case 1:
					mi.Name = mf.String
				case 2:
					mi.InputType = mf.String
				case 3:
					mi.OutputType = mf.String
				case 5:
					mi.ClientStreaming = mf.Uint64 != nil && *mf.Uint64 != 0
				case 6:
					mi.ServerStreaming = mf.Uint64 != nil && *mf.Uint64 != 0
				}
			}
			if mi.Name != "" {
				mi.FullMethod = "/" + fullSvc + "/" + mi.Name
				methods = append(methods, mi)
			}
		}
		if fullSvc != "" {
			out = append(out, GRPCServiceInfo{Name: fullSvc, Methods: methods})
		}
	}
	return out
}

func doGRPCExchange(
	ctx context.Context,
	client *http.Client,
	fullURL string,
	metadata map[string]string,
	reqPayload []byte,
) (respPayload []byte, respHeaders, respTrailers http.Header, httpStatus int, truncated bool, frameErr error, err error) {
	frame, err := EncodeGRPCFrame(false, reqPayload)
	if err != nil {
		return nil, nil, nil, 0, false, nil, err
	}
	hdrs, err := validateGRPCMetadata(metadata)
	if err != nil {
		return nil, nil, nil, 0, false, nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, bytes.NewReader(frame))
	if err != nil {
		return nil, nil, nil, 0, false, nil, err
	}
	hreq.Header = hdrs
	hreq.ContentLength = int64(len(frame))

	resp, err := client.Do(hreq)
	if err != nil {
		return nil, nil, nil, 0, false, nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	capBytes := int64(MaxGRPCMessageBytes + 6)
	raw, rerr := io.ReadAll(io.LimitReader(resp.Body, capBytes))
	if rerr != nil {
		return nil, resp.Header, resp.Trailer, resp.StatusCode, false, nil, rerr
	}
	if int64(len(raw)) >= capBytes {
		truncated = true
		raw = raw[:MaxGRPCMessageBytes+5]
	}
	if len(raw) >= 5 {
		_, payload, _, ferr := DecodeGRPCFrame(raw)
		if ferr != nil {
			frameErr = ferr
		} else {
			respPayload = payload
		}
	} else if len(raw) > 0 {
		frameErr = fmt.Errorf("incomplete gRPC frame header (%d bytes)", len(raw))
	}
	return respPayload, resp.Header, resp.Trailer, resp.StatusCode, truncated, frameErr, nil
}

// InvokeGRPCUnary sends a single pure-Go HTTP/2 gRPC unary RPC with netguard SSRF enforcement.
func InvokeGRPCUnary(parentCtx context.Context, req GRPCUnaryRequest, redact func(string) string) (GRPCUnaryResponse, error) {
	u, local, err := NormalizeGRPCTarget(req.Target, req.Plaintext)
	if err != nil {
		return GRPCUnaryResponse{}, err
	}
	svc := strings.Trim(strings.TrimSpace(req.Service), "/")
	method := strings.Trim(strings.TrimSpace(req.Method), "/")
	if svc == "" || method == "" || strings.ContainsAny(svc+method, " \t\r\n?#") {
		return GRPCUnaryResponse{}, fmt.Errorf("valid gRPC service and method are required")
	}
	var schema *GRPCProtoSchema
	if strings.TrimSpace(req.ProtoSchema) != "" {
		schema, err = ParseProtoSchema(req.ProtoSchema)
		if err != nil {
			return GRPCUnaryResponse{}, fmt.Errorf("invalid .proto schema: %w", err)
		}
	}
	var payload []byte
	if schema != nil && strings.TrimSpace(req.InputType) != "" && strings.EqualFold(strings.TrimSpace(req.PayloadFmt), "json") && strings.TrimSpace(req.Payload) != "" {
		payload, err = EncodeProtoJSONWithSchema(schema, req.InputType, req.Payload)
	} else {
		payload, err = encodeGRPCPayload(req.PayloadFmt, req.Payload)
	}
	if err != nil {
		return GRPCUnaryResponse{}, err
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	timeout := grpcTimeoutDuration(req.TimeoutSec)
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	client, err := newGRPCClient(ctx, u, local, req.SkipVerify, timeout)
	if err != nil {
		return GRPCUnaryResponse{}, err
	}
	fullMethod := "/" + svc + "/" + method
	start := time.Now()
	respBytes, hdrs, trailers, statusCode, truncated, frameErr, err := doGRPCExchange(ctx, client, u.String()+fullMethod, req.Metadata, payload)
	if err != nil {
		msg := err.Error()
		if redact != nil {
			msg = redact(msg)
		}
		return GRPCUnaryResponse{}, fmt.Errorf("gRPC call failed: %s", msg)
	}
	gStatus, gMsg := grpcStatusFromResponse(hdrs, trailers)
	if redact != nil {
		gMsg = redact(gMsg)
	}
	var warnings []string
	if frameErr != nil {
		msg := frameErr.Error()
		if redact != nil {
			msg = redact(msg)
		}
		warnings = append(warnings, "frame decode: "+msg)
	}
	decoded, wireErr := DecodeProtoWireFields(respBytes, 0)
	if wireErr != nil && len(respBytes) > 0 {
		msg := wireErr.Error()
		if redact != nil {
			msg = redact(msg)
		}
		warnings = append(warnings, "wire decode: "+msg)
	}
	var decodedJSON map[string]any
	if schema != nil && strings.TrimSpace(req.OutputType) != "" {
		if obj, derr := DecodeProtoWireWithSchema(schema, req.OutputType, respBytes); derr == nil {
			decodedJSON = obj
		} else {
			msg := derr.Error()
			if redact != nil {
				msg = redact(msg)
			}
			warnings = append(warnings, "schema decode: "+msg)
		}
	}
	return GRPCUnaryResponse{
		Target:        u.String(),
		FullMethod:    fullMethod,
		HTTPStatus:    statusCode,
		GRPCStatus:    gStatus,
		GRPCStatusStr: grpcStatusName(gStatus),
		GRPCMessage:   gMsg,
		Headers:       headerToMap(hdrs, redact),
		Trailers:      headerToMap(trailers, redact),
		PayloadBase64: base64.StdEncoding.EncodeToString(respBytes),
		PayloadBytes:  len(respBytes),
		DecodedFields: decoded,
		DecodedJSON:   decodedJSON,
		DurationMs:    time.Since(start).Milliseconds(),
		Truncated:     truncated,
		Warnings:      warnings,
	}, nil
}

// ReflectGRPCServices queries ServerReflection (v1, falling back to v1alpha) over HTTP/2.
func ReflectGRPCServices(parentCtx context.Context, req GRPCReflectionRequest, redact func(string) string) (GRPCReflectionResult, error) {
	u, local, err := NormalizeGRPCTarget(req.Target, req.Plaintext)
	if err != nil {
		return GRPCReflectionResult{}, err
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	timeout := grpcTimeoutDuration(req.TimeoutSec)
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	client, err := newGRPCClient(ctx, u, local, req.SkipVerify, timeout)
	if err != nil {
		return GRPCReflectionResult{}, err
	}
	listReq := encodeProtoBytesField(7, []byte("*"))
	start := time.Now()
	var (
		protoVer string
		refPath  string
		warnings []string
		respBody []byte
	)
	for _, cand := range []struct{ ver, path string }{
		{"v1", grpcReflectionV1Path},
		{"v1alpha", grpcReflectionV1aPath},
	} {
		payload, hdrs, trailers, _, _, frameErr, derr := doGRPCExchange(ctx, client, u.String()+cand.path, req.Metadata, listReq)
		if derr != nil {
			msg := derr.Error()
			if redact != nil {
				msg = redact(msg)
			}
			warnings = append(warnings, fmt.Sprintf("reflection %s failed: %s", cand.ver, msg))
			continue
		}
		gCode, gMsg := grpcStatusFromResponse(hdrs, trailers)
		if gCode == 12 { // UNIMPLEMENTED
			warnings = append(warnings, fmt.Sprintf("reflection %s unimplemented", cand.ver))
			continue
		}
		if gCode != 0 {
			if redact != nil {
				gMsg = redact(gMsg)
			}
			warnings = append(warnings, fmt.Sprintf("reflection %s status %s: %s", cand.ver, grpcStatusName(gCode), gMsg))
			continue
		}
		if frameErr != nil {
			warnings = append(warnings, fmt.Sprintf("reflection %s frame decode: %s", cand.ver, frameErr.Error()))
			continue
		}
		protoVer, refPath, respBody = cand.ver, cand.path, payload
		break
	}
	if refPath == "" {
		return GRPCReflectionResult{}, fmt.Errorf("gRPC server reflection unavailable on %s (%s)", u.String(), strings.Join(warnings, "; "))
	}

	svcNames := parseListServicesResponse(respBody)
	methodMap := make(map[string][]GRPCMethodInfo)
	for i, name := range svcNames {
		if i >= maxGRPCReflectionDocs {
			warnings = append(warnings, fmt.Sprintf("descriptor lookup capped at %d services", maxGRPCReflectionDocs))
			break
		}
		fdReq := encodeProtoBytesField(4, []byte(name))
		fdResp, _, _, _, _, frameErr, derr := doGRPCExchange(ctx, client, u.String()+refPath, req.Metadata, fdReq)
		if derr != nil {
			warnings = append(warnings, fmt.Sprintf("descriptor %s failed: %s", name, derr.Error()))
			continue
		}
		if frameErr != nil {
			warnings = append(warnings, fmt.Sprintf("descriptor %s frame decode: %s", name, frameErr.Error()))
			continue
		}
		rfields, rerr := DecodeProtoWireFields(fdResp, 0)
		if rerr != nil {
			continue
		}
		for _, rf := range rfields {
			if rf.FieldNumber != 4 {
				continue
			}
			for _, fdp := range decodeSubMessage(rf) {
				if fdp.FieldNumber != 1 || fdp.WireType != "bytes" {
					continue
				}
				fdpBytes, ferr := base64.StdEncoding.DecodeString(fdp.Base64)
				if ferr != nil {
					continue
				}
				for _, svc := range parseFileDescriptorServices(fdpBytes) {
					methodMap[svc.Name] = svc.Methods
				}
			}
		}
	}
	services := make([]GRPCServiceInfo, 0, len(svcNames))
	for _, n := range svcNames {
		services = append(services, GRPCServiceInfo{Name: n, Methods: methodMap[n]})
	}
	return GRPCReflectionResult{
		Target:          u.String(),
		ProtocolVersion: protoVer,
		Services:        services,
		DurationMs:      time.Since(start).Milliseconds(),
		Warnings:        warnings,
	}, nil
}
