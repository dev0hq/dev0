import { Call } from '@wailsio/runtime';
import { invoke } from '../../lib/invoke';

export interface GRPCReflectionRequest {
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
}

export const httpGrpcApi = {
  reflectServices(req: GRPCReflectionRequest): Promise<GRPCReflectionResult> {
    return invoke<GRPCReflectionResult>('HTTPAPI', 'ReflectGRPCServices', () =>
      Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.ReflectGRPCServices', req),
    );
  },
  invokeUnary(req: GRPCUnaryRequest): Promise<GRPCUnaryResponse> {
    return invoke<GRPCUnaryResponse>('HTTPAPI', 'InvokeGRPCUnary', () =>
      Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.InvokeGRPCUnary', req),
    );
  },
};
