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
  durationMs: number;
  truncated?: boolean;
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
  cancelRequest(requestId: string): Promise<void> {
    return httpApi.cancelGRPCRequest(requestId);
  },
};
