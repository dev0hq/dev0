package httpclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultMaxStreamFrames = 50
	maxStreamFrames        = 200
	maxStreamTotalBytes    = 16 << 20 // 16 MiB cumulative server-stream cap
)

// GRPCStreamRequest describes a bounded pure-Go HTTP/2 gRPC server-streaming RPC call.
type GRPCStreamRequest struct {
	RequestID   string            `json:"requestId,omitempty"`
	Target      string            `json:"target"`
	Service     string            `json:"service"`
	Method      string            `json:"method"`
	Plaintext   bool              `json:"plaintext,omitempty"`
	SkipVerify  bool              `json:"skipVerify,omitempty"`
	TimeoutSec  int               `json:"timeoutSec,omitempty"`
	MaxMessages int               `json:"maxMessages,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
	PayloadFmt  string            `json:"payloadFmt,omitempty"` // empty | base64 | hex | json
	Payload     string            `json:"payload,omitempty"`
	ProtoSchema string            `json:"protoSchema,omitempty"`
	InputType   string            `json:"inputType,omitempty"`
	OutputType  string            `json:"outputType,omitempty"`
}

// GRPCStreamFrame holds one decoded message received on a server-streaming gRPC response.
type GRPCStreamFrame struct {
	Index         int             `json:"index"`
	PayloadBase64 string          `json:"payloadBase64,omitempty"`
	PayloadBytes  int             `json:"payloadBytes"`
	DecodedFields []GRPCWireField `json:"decodedFields,omitempty"`
	DecodedJSON   map[string]any  `json:"decodedJson,omitempty"`
	ReceivedMs    int64           `json:"receivedMs"`
}

// GRPCStreamResult summarizes a completed, bounded, or cancelled gRPC server-streaming RPC.
type GRPCStreamResult struct {
	Target        string            `json:"target"`
	FullMethod    string            `json:"fullMethod"`
	HTTPStatus    int               `json:"httpStatus"`
	GRPCStatus    int               `json:"grpcStatus"`
	GRPCStatusStr string            `json:"grpcStatusStr"`
	GRPCMessage   string            `json:"grpcMessage,omitempty"`
	Headers       map[string]string `json:"headers"`
	Trailers      map[string]string `json:"trailers"`
	Frames        []GRPCStreamFrame `json:"frames"`
	FrameCount    int               `json:"frameCount"`
	TotalBytes    int64             `json:"totalBytes"`
	Truncated     bool              `json:"truncated,omitempty"`
	DurationMs    int64             `json:"durationMs"`
	Warnings      []string          `json:"warnings,omitempty"`
}

// InvokeGRPCServerStream invokes a server-streaming gRPC RPC over pooled HTTP/2 with strict netguard
// SSRF validation, bounded frame count/size/timeout, and optional .proto schema JSON mapping.
func InvokeGRPCServerStream(parentCtx context.Context, req GRPCStreamRequest, onFrame func(GRPCStreamFrame), redact func(string) string) (GRPCStreamResult, error) {
	u, local, err := NormalizeGRPCTarget(req.Target, req.Plaintext)
	if err != nil {
		return GRPCStreamResult{}, err
	}
	svc := strings.Trim(strings.TrimSpace(req.Service), "/")
	method := strings.Trim(strings.TrimSpace(req.Method), "/")
	if svc == "" || method == "" || strings.ContainsAny(svc+method, " \t\r\n?#") {
		return GRPCStreamResult{}, fmt.Errorf("valid gRPC service and method are required")
	}
	var schema *GRPCProtoSchema
	if strings.TrimSpace(req.ProtoSchema) != "" {
		schema, err = ParseProtoSchema(req.ProtoSchema)
		if err != nil {
			return GRPCStreamResult{}, fmt.Errorf("invalid .proto schema: %w", err)
		}
	}
	var payload []byte
	if schema != nil && strings.TrimSpace(req.InputType) != "" && strings.EqualFold(strings.TrimSpace(req.PayloadFmt), "json") && strings.TrimSpace(req.Payload) != "" {
		payload, err = EncodeProtoJSONWithSchema(schema, req.InputType, req.Payload)
		if err != nil {
			return GRPCStreamResult{}, err
		}
	} else {
		payload, err = encodeGRPCPayload(req.PayloadFmt, req.Payload)
		if err != nil {
			return GRPCStreamResult{}, err
		}
	}
	frame, err := EncodeGRPCFrame(false, payload)
	if err != nil {
		return GRPCStreamResult{}, err
	}
	hdrs, err := validateGRPCMetadata(req.Metadata)
	if err != nil {
		return GRPCStreamResult{}, err
	}
	maxMsgs := req.MaxMessages
	if maxMsgs <= 0 {
		maxMsgs = defaultMaxStreamFrames
	}
	if maxMsgs > maxStreamFrames {
		maxMsgs = maxStreamFrames
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	timeout := grpcTimeoutDuration(req.TimeoutSec)
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	client, err := newGRPCClient(ctx, u, local, req.SkipVerify, timeout)
	if err != nil {
		return GRPCStreamResult{}, err
	}
	fullMethod := "/" + svc + "/" + method
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String()+fullMethod, bytes.NewReader(frame))
	if err != nil {
		return GRPCStreamResult{}, err
	}
	hreq.Header = hdrs
	hreq.ContentLength = int64(len(frame))

	start := time.Now()
	resp, err := client.Do(hreq)
	if err != nil {
		msg := err.Error()
		if redact != nil {
			msg = redact(msg)
		}
		return GRPCStreamResult{}, fmt.Errorf("gRPC stream failed: %s", msg)
	}
	defer func() { _ = resp.Body.Close() }()

	var (
		frames     []GRPCStreamFrame
		totalBytes int64
		truncated  bool
		warnings   []string
		hdrBuf     [5]byte
	)
	for len(frames) < maxMsgs {
		_, rerr := io.ReadFull(resp.Body, hdrBuf[:])
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			msg := rerr.Error()
			if redact != nil {
				msg = redact(msg)
			}
			warnings = append(warnings, "stream frame header: "+msg)
			break
		}
		compressed := hdrBuf[0] != 0
		n := int64(binary.BigEndian.Uint32(hdrBuf[1:5]))
		if n > MaxGRPCMessageBytes {
			warnings = append(warnings, fmt.Sprintf("frame length %d exceeds cap %d", n, MaxGRPCMessageBytes))
			truncated = true
			break
		}
		if compressed {
			warnings = append(warnings, "compressed gRPC stream frame not supported in identity mode")
			truncated = true
			break
		}
		if totalBytes+n > maxStreamTotalBytes {
			warnings = append(warnings, fmt.Sprintf("stream exceeded %d MiB total cap", maxStreamTotalBytes>>20))
			truncated = true
			break
		}
		body := make([]byte, n)
		if n > 0 {
			if _, berr := io.ReadFull(resp.Body, body); berr != nil {
				msg := berr.Error()
				if redact != nil {
					msg = redact(msg)
				}
				warnings = append(warnings, "stream frame body: "+msg)
				break
			}
		}
		totalBytes += n
		decoded, _ := DecodeProtoWireFields(body, 0)
		sf := GRPCStreamFrame{
			Index:         len(frames),
			PayloadBase64: base64.StdEncoding.EncodeToString(body),
			PayloadBytes:  len(body),
			DecodedFields: decoded,
			ReceivedMs:    time.Since(start).Milliseconds(),
		}
		if schema != nil && strings.TrimSpace(req.OutputType) != "" {
			if obj, derr := DecodeProtoWireWithSchema(schema, req.OutputType, body); derr == nil {
				sf.DecodedJSON = obj
			}
		}
		frames = append(frames, sf)
		if onFrame != nil {
			onFrame(sf)
		}
	}
	if !truncated && len(frames) >= maxMsgs {
		// Only mark truncated when more stream data remains after hitting maxMsgs.
		var probe [1]byte
		pn, perr := resp.Body.Read(probe[:])
		if pn > 0 || (perr != nil && perr != io.EOF) {
			truncated = true
		}
	}

	gStatus, gMsg := grpcStatusFromResponse(resp.Header, resp.Trailer)
	if redact != nil {
		gMsg = redact(gMsg)
	}
	return GRPCStreamResult{
		Target:        u.String(),
		FullMethod:    fullMethod,
		HTTPStatus:    resp.StatusCode,
		GRPCStatus:    gStatus,
		GRPCStatusStr: grpcStatusName(gStatus),
		GRPCMessage:   gMsg,
		Headers:       headerToMap(resp.Header, redact),
		Trailers:      headerToMap(resp.Trailer, redact),
		Frames:        frames,
		FrameCount:    len(frames),
		TotalBytes:    totalBytes,
		Truncated:     truncated,
		DurationMs:    time.Since(start).Milliseconds(),
		Warnings:      warnings,
	}, nil
}
