import type * as whttp from '../../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';
import { httpApi } from '../../modules/http/api';

export interface GRPCReflectionRequest {
  requestId?: string;
  target: string;
  plaintext?: boolean;
  skipVerify?: boolean;
  timeoutSec?: number;
  metadata?: Record<string, string>;
}

export interface GRPCMethodInfo {
  name: string;
  fullMethod: string;
  inputType?: string;
  outputType?: string;
  clientStreaming?: boolean;
  serverStreaming?: boolean;
}

export interface GRPCServiceInfo {
  name: string;
  methods?: GRPCMethodInfo[];
}

export interface GRPCReflectionResult {
  target: string;
  protocolVersion: string;
  services: GRPCServiceInfo[];
  durationMs: number;
  warnings?: string[];
}

export interface GRPCUnaryRequest {
  requestId?: string;
  target: string;
  service: string;
  method: string;
  plaintext?: boolean;
  skipVerify?: boolean;
  timeoutSec?: number;
  metadata?: Record<string, string>;
  payloadFmt?: 'json' | 'base64' | 'hex' | '';
  payload?: string;
  protoSchema?: string;
  inputType?: string;
  outputType?: string;
}

export interface GRPCWireField {
  fieldNumber: number;
  wireType: string;
  uint64?: number;
  float64?: number;
  float32?: number;
  string?: string;
  base64?: string;
  nested?: GRPCWireField[];
}

export interface GRPCUnaryResponse {
  target: string;
  fullMethod: string;
  httpStatus: number;
  grpcStatus: number;
  grpcStatusStr: string;
  grpcMessage?: string;
  headers: Record<string, string>;
  trailers: Record<string, string>;
  payloadBase64?: string;
  payloadBytes: number;
  decodedFields?: GRPCWireField[];
  decodedJson?: Record<string, unknown>;
  durationMs: number;
  truncated?: boolean;
  warnings?: string[];
}

export interface GRPCProtoFieldDef {
  name: string;
  type: string;
  number: number;
  repeated?: boolean;
  oneof?: string;
  mapKey?: string;
  mapValue?: string;
}

export interface GRPCProtoSchemaSummary {
  package?: string;
  messages: Array<{ name: string; fields: GRPCProtoFieldDef[] }>;
  services: GRPCServiceInfo[];
}

export interface GRPCStreamFrame {
  index: number;
  payloadBase64?: string;
  payloadBytes: number;
  decodedFields?: GRPCWireField[];
  decodedJson?: Record<string, unknown>;
  receivedMs: number;
}

export interface GRPCStreamRequest {
  requestId?: string;
  target: string;
  service: string;
  method: string;
  plaintext?: boolean;
  skipVerify?: boolean;
  timeoutSec?: number;
  maxMessages?: number;
  metadata?: Record<string, string>;
  payloadFmt?: 'json' | 'base64' | 'hex' | '';
  payload?: string;
  protoSchema?: string;
  inputType?: string;
  outputType?: string;
}

export interface GRPCStreamResult {
  target: string;
  fullMethod: string;
  httpStatus: number;
  grpcStatus: number;
  grpcStatusStr: string;
  grpcMessage?: string;
  headers: Record<string, string>;
  trailers: Record<string, string>;
  frames: GRPCStreamFrame[];
  frameCount: number;
  totalBytes: number;
  truncated?: boolean;
  durationMs: number;
  warnings?: string[];
}

export const httpGrpcApi = {
  reflectServices(req: GRPCReflectionRequest): Promise<GRPCReflectionResult> {
    return httpApi.reflectGRPCServices(
      req as unknown as whttp.GRPCReflectionRequest,
    ) as unknown as Promise<GRPCReflectionResult>;
  },
  invokeUnary(req: GRPCUnaryRequest): Promise<GRPCUnaryResponse> {
    return httpApi.invokeGRPCUnary(req as unknown as whttp.GRPCUnaryRequest) as unknown as Promise<GRPCUnaryResponse>;
  },
  parseProtoSchema(protoText: string): Promise<GRPCProtoSchemaSummary> {
    return httpApi.parseGRPCProtoSchema(protoText) as unknown as Promise<GRPCProtoSchemaSummary>;
  },
  invokeServerStream(req: GRPCStreamRequest): Promise<GRPCStreamResult> {
    return httpApi.invokeGRPCServerStream(
      req as unknown as whttp.GRPCStreamRequest,
    ) as unknown as Promise<GRPCStreamResult>;
  },
  cancelRequest(requestId: string): Promise<void> {
    return httpApi.cancelGRPCRequest(requestId);
  },
};

export function parseGRPCMetadata(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split('\n')) {
    const idx = line.indexOf(':');
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return out;
}

export function streamResultToResponse(sres: GRPCStreamResult): GRPCUnaryResponse {
  const last = sres.frames.length > 0 ? sres.frames[sres.frames.length - 1] : undefined;
  return {
    target: sres.target,
    fullMethod: sres.fullMethod,
    httpStatus: sres.httpStatus,
    grpcStatus: sres.grpcStatus,
    grpcStatusStr: sres.grpcStatusStr,
    grpcMessage: sres.grpcMessage || `${sres.frameCount} stream frame(s)`,
    headers: sres.headers,
    trailers: sres.trailers,
    payloadBase64: last?.payloadBase64,
    payloadBytes: sres.totalBytes,
    decodedFields: last?.decodedFields,
    decodedJson: last?.decodedJson,
    durationMs: sres.durationMs,
    truncated: sres.truncated,
    warnings: sres.warnings,
  };
}

export function findReflectedMethod(
  services: GRPCServiceInfo[],
  serviceName: string,
  methodName: string,
): GRPCMethodInfo | undefined {
  const svc = services.find((s) => s.name === serviceName);
  return svc?.methods?.find((m) => m.name === methodName);
}

function defaultScalarValue(typeName: string): unknown {
  switch (typeName) {
    case 'string':
      return '';
    case 'bytes':
      return '';
    case 'bool':
      return false;
    case 'float':
    case 'double':
      return 0.0;
    case 'int32':
    case 'int64':
    case 'uint32':
    case 'uint64':
    case 'sint32':
    case 'sint64':
    case 'fixed32':
    case 'fixed64':
    case 'sfixed32':
    case 'sfixed64':
      return 0;
    default:
      return null;
  }
}

export function buildProtoSampleJSON(summary: GRPCProtoSchemaSummary, messageType: string): string {
  const clean = messageType.replace(/^\./, '').trim();
  const findMsg = (name: string) =>
    summary.messages.find((m) => m.name === name) ??
    summary.messages.find((m) => summary.package && m.name === `${summary.package}.${name}`) ??
    summary.messages.find((m) => m.name.endsWith(`.${name}`));

  const buildObj = (name: string, depth: number, visited: Set<string>): Record<string, unknown> => {
    const msg = findMsg(name);
    if (!msg || depth > 4 || visited.has(msg.name)) return {};
    const nextVisited = new Set(visited);
    nextVisited.add(msg.name);
    const out: Record<string, unknown> = {};
    const pickedOneof = new Set<string>();
    for (const f of msg.fields ?? []) {
      if (f.oneof) {
        if (pickedOneof.has(f.oneof)) continue;
        pickedOneof.add(f.oneof);
      }
      if (f.mapKey && f.mapValue) {
        const keySample = f.mapKey === 'bool' ? 'true' : f.mapKey === 'string' ? 'key' : '1';
        const valMsg = findMsg(f.mapValue);
        out[f.name] = {
          [keySample]: valMsg ? buildObj(valMsg.name, depth + 1, nextVisited) : (defaultScalarValue(f.mapValue) ?? ''),
        };
        continue;
      }
      const nested = findMsg(f.type);
      const val = nested ? buildObj(nested.name, depth + 1, nextVisited) : (defaultScalarValue(f.type) ?? '');
      out[f.name] = f.repeated ? [val] : val;
    }
    return out;
  };

  return JSON.stringify(buildObj(clean, 0, new Set()), null, 2);
}
