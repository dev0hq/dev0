import * as wailsHTTP from '../../../bindings/github.com/dev0hq/dev0/internal/app/httpapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as whttp from '../../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';

export type HTTPRealtimeTemplate = wstore.HTTPRealtimeTemplate;
export type RequestTraceStatus = wapp.RequestTraceStatus;
export type RequestTraceSummary = wapp.RequestTraceSummary;
export type RequestTraceDetail = wapp.RequestTraceDetail;
export type TraceSQLActivity = wapp.TraceSQLActivity;
export type TraceLogEntry = wapp.TraceLogEntry;
export type TraceMailSummary = wapp.TraceMailSummary;

export interface MultipartFileSpec {
  field: string;
  filename: string;
  contentType?: string;
  contentBase64: string;
}

export interface CookieItemSpec {
  name: string;
  value: string;
  domain: string;
  path: string;
  secure?: boolean;
  httpOnly?: boolean;
  sameSite?: string;
  expiresAt?: string;
}

export interface HTTPCookieRecord {
  id: string;
  scope: string;
  domain: string;
  path: string;
  name: string;
  value: string;
  secretRef?: string;
  isSensitive: boolean;
  secure?: boolean;
  httpOnly?: boolean;
  sameSite?: string;
  expiresAt?: string;
  updatedAt: string;
}

export interface HTTPRunRecord {
  id: string;
  collectionId: string;
  collectionName: string;
  environmentId?: string;
  totalSteps: number;
  executedSteps: number;
  passedSteps: number;
  failedSteps: number;
  totalAssertions: number;
  passedAssertions: number;
  failedAssertions: number;
  durationMs: number;
  aborted?: boolean;
  executedAt: string;
  stepsJson: string;
}

export interface HTTPRunStepDiff {
  key: string;
  name: string;
  method: string;
  leftStatus: number;
  rightStatus: number;
  leftDurationMs: number;
  rightDurationMs: number;
  durationDeltaMs: number;
  leftPassed: boolean;
  rightPassed: boolean;
  change: string;
}

export interface HTTPRunDiffResult {
  leftId: string;
  rightId: string;
  collectionName: string;
  durationDeltaMs: number;
  passedDelta: number;
  failedDelta: number;
  steps: HTTPRunStepDiff[];
}

export interface CapturedExchange {
  id: string;
  method: string;
  url: string;
  host: string;
  statusCode: number;
  durationMs: number;
  reqHeaders: Record<string, string>;
  reqBody: string;
  respHeaders: Record<string, string>;
  respBody: string;
  capturedAt: string;
  truncated: boolean;
}

export interface TrafficProxyStatus {
  running: boolean;
  listenAddr: string;
  targetUrl: string;
  count: number;
}

export interface SessionVarView {
  key: string;
  value: string;
  isSecret: boolean;
}

export interface HTTPTimingBreakdown {
  dnsMs: number;
  tcpMs: number;
  tlsMs: number;
  ttfbMs: number;
  transferMs: number;
  reused?: boolean;
}

export type HTTPResponseWithTimings = HTTPResponseSpec & {
  timings?: HTTPTimingBreakdown;
};

export interface CollectionStepResult {
  index: number;
  requestId: string;
  name: string;
  method: string;
  url: string;
  status: number;
  durationMs: number;
  passed: boolean;
  error?: string;
  assertions?: import('../../lib/types').AssertionResult[];
  publicExtracted?: Record<string, string>;
}

export interface CollectionRunResult {
  collectionId: string;
  collectionName: string;
  environmentId?: string;
  totalSteps: number;
  executedSteps: number;
  passedSteps: number;
  failedSteps: number;
  totalAssertions: number;
  passedAssertions: number;
  failedAssertions: number;
  durationMs: number;
  aborted?: boolean;
  steps: CollectionStepResult[];
}

export type HTTPRequestSpecV4 = HTTPRequestSpec & {
  secretRef?: string;
  hasAuthSecret?: boolean;
  secretHeaderKeys?: string[];
};

export type HTTPEnvironmentV4 = HTTPEnvironment & {
  secretRef?: string;
  secretKeys?: string[];
};
import type {
  AssertionRule,
  ExtractorRule,
  GraphQLRequestSpec,
  GraphQLSchemaSummary,
  GraphQLTypeSummary,
  HTTPCollection,
  HTTPEnvironment,
  HTTPHistoryItem,
  HTTPRequestSpec,
  HTTPResponseSpec,
  HTTPRuleEvalResult,
  HTTPSavedRequest,
  ImportedCollection,
  ResponseDiffResult,
  ResponseExtractorRule,
  ResponseSnapshot,
  WebhookEvent,
  WebhookForwardRule,
  WebhookMock,
  WebhookSnapshot,
} from '../../lib/types';

export const httpApi = {
  sendHTTPRequest: (req: HTTPRequestSpec) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'SendHTTPRequest', () =>
      wailsHTTP.SendHTTPRequest(req as unknown as whttp.Request),
    ),
  startWebhookCatcher: (port = 4040) =>
    invoke<void>('HTTPAPI', 'StartWebhookCatcher', () => wailsHTTP.StartWebhookCatcher(port)),
  stopWebhookCatcher: () =>
    invoke<void>(
      'HTTPAPI',
      'StopWebhookCatcher',
      () => wailsHTTP.StopWebhookCatcher(),
      () => undefined,
    ),
  webhookStatus: () =>
    invoke<WebhookSnapshot>(
      'HTTPAPI',
      'WebhookStatus',
      () => wailsHTTP.WebhookStatus(),
      () => ({ running: false, port: 4040, events: [] }),
    ),
  webhookSummaries: () =>
    invoke<WebhookSnapshot>(
      'HTTPAPI',
      'WebhookSummaries',
      () => wailsHTTP.WebhookSummaries(),
      () => ({ running: false, port: 4040, events: [] }),
    ),
  getWebhookEvent: (id: string) =>
    invoke<WebhookEvent>(
      'HTTPAPI',
      'GetWebhookEvent',
      () => wailsHTTP.GetWebhookEvent(id),
      () => {
        throw new Error('Not available in preview');
      },
    ),
  clearWebhooks: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearWebhooks',
      () => wailsHTTP.ClearWebhooks(),
      () => undefined,
    ),
  replayWebhook: (eventId: string, targetUrl: string) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'ReplayWebhook', () => wailsHTTP.ReplayWebhook(eventId, targetUrl)),
  sendHTTPRequestTracked: (requestId: string, req: HTTPRequestSpec) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'SendHTTPRequestTracked', () =>
      wailsHTTP.SendHTTPRequestTracked(requestId, req as unknown as whttp.Request),
    ),
  cancelHTTPRequest: (requestId: string) =>
    invoke<void>('HTTPAPI', 'CancelHTTPRequest', () => wailsHTTP.CancelHTTPRequest(requestId)),
  exportRequestAsCurl: (req: HTTPRequestSpec) =>
    invoke<string>('HTTPAPI', 'ExportRequestAsCurl', () =>
      wailsHTTP.ExportRequestAsCurl(req as unknown as whttp.Request),
    ),
  listHTTPCollections: () =>
    invoke<HTTPCollection[]>(
      'HTTPAPI',
      'ListHTTPCollections',
      () => wailsHTTP.ListHTTPCollections(),
      () => [],
    ),
  saveHTTPCollection: (collection: HTTPCollection) =>
    invoke<HTTPCollection>('HTTPAPI', 'SaveHTTPCollection', () =>
      wailsHTTP.SaveHTTPCollection(collection as unknown as wapp.HTTPCollection),
    ),
  deleteHTTPCollection: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPCollection', () => wailsHTTP.DeleteHTTPCollection(id)),
  listHTTPRequests: (collectionId: string) =>
    invoke<HTTPSavedRequest[]>(
      'HTTPAPI',
      'ListHTTPRequests',
      () => wailsHTTP.ListHTTPRequests(collectionId),
      () => [],
    ),
  saveHTTPRequest: (saved: HTTPSavedRequest) =>
    invoke<HTTPSavedRequest>('HTTPAPI', 'SaveHTTPRequest', () =>
      wailsHTTP.SaveHTTPRequest(saved as unknown as wapp.HTTPSavedRequest),
    ),
  deleteHTTPRequest: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPRequest', () => wailsHTTP.DeleteHTTPRequest(id)),
  listHTTPHistory: (limit = 100) =>
    invoke<HTTPHistoryItem[]>(
      'HTTPAPI',
      'ListHTTPHistory',
      () => wailsHTTP.ListHTTPHistory(limit),
      () => [],
    ),
  clearHTTPHistory: () => invoke<void>('HTTPAPI', 'ClearHTTPHistory', () => wailsHTTP.ClearHTTPHistory()),
  listHTTPEnvironments: () =>
    invoke<HTTPEnvironment[]>(
      'HTTPAPI',
      'ListHTTPEnvironments',
      () => wailsHTTP.ListHTTPEnvironments(),
      () => [],
    ),
  saveHTTPEnvironment: (env: HTTPEnvironment) =>
    invoke<HTTPEnvironment>('HTTPAPI', 'SaveHTTPEnvironment', () =>
      wailsHTTP.SaveHTTPEnvironment(env as unknown as wapp.HTTPEnvironment),
    ),
  deleteHTTPEnvironment: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPEnvironment', () => wailsHTTP.DeleteHTTPEnvironment(id)),
  setWebhookMock: (mock: WebhookMock) =>
    invoke<void>('HTTPAPI', 'SetWebhookMock', () => wailsHTTP.SetWebhookMock(mock as unknown as whttp.WebhookMock)),
  getWebhookMock: () =>
    invoke<WebhookMock>(
      'HTTPAPI',
      'GetWebhookMock',
      () => wailsHTTP.GetWebhookMock(),
      () => ({ status: 200 }),
    ),
  deleteWebhookEvent: (eventId: string) =>
    invoke<void>('HTTPAPI', 'DeleteWebhookEvent', () => wailsHTTP.DeleteWebhookEvent(eventId)),
  sendGraphQL: (req: GraphQLRequestSpec) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'SendGraphQL', () =>
      wailsHTTP.SendGraphQL(req as unknown as Parameters<typeof wailsHTTP.SendGraphQL>[0]),
    ),
  introspectGraphQL: (url: string, headers: Record<string, string>) =>
    invoke<GraphQLTypeSummary[]>(
      'HTTPAPI',
      'IntrospectGraphQL',
      () => wailsHTTP.IntrospectGraphQL(url, headers),
      () => [],
    ),
  importHTTPCollection: (collectionName: string, raw: string, format: string) =>
    invoke<number>('HTTPAPI', 'ImportHTTPCollection', () =>
      wailsHTTP.ImportHTTPCollection(collectionName, raw, format),
    ),
  listHTTPExtractors: (requestId = '') =>
    invoke<ExtractorRule[]>(
      'HTTPAPI',
      'ListHTTPExtractors',
      () => wailsHTTP.ListHTTPExtractors(requestId),
      () => [],
    ),
  saveHTTPExtractor: (rule: ExtractorRule) =>
    invoke<ExtractorRule>('HTTPAPI', 'SaveHTTPExtractor', () =>
      wailsHTTP.SaveHTTPExtractor(rule as unknown as Parameters<typeof wailsHTTP.SaveHTTPExtractor>[0]),
    ),
  deleteHTTPExtractor: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPExtractor', () => wailsHTTP.DeleteHTTPExtractor(id)),
  listHTTPAssertions: (requestId = '') =>
    invoke<AssertionRule[]>(
      'HTTPAPI',
      'ListHTTPAssertions',
      () => wailsHTTP.ListHTTPAssertions(requestId),
      () => [],
    ),
  saveHTTPAssertion: (rule: AssertionRule) =>
    invoke<AssertionRule>('HTTPAPI', 'SaveHTTPAssertion', () =>
      wailsHTTP.SaveHTTPAssertion(rule as unknown as Parameters<typeof wailsHTTP.SaveHTTPAssertion>[0]),
    ),
  deleteHTTPAssertion: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPAssertion', () => wailsHTTP.DeleteHTTPAssertion(id)),
  evaluateHTTPRules: (resp: HTTPResponseSpec, requestId = '') =>
    invoke<HTTPRuleEvalResult>('HTTPAPI', 'EvaluateHTTPRules', () =>
      wailsHTTP.EvaluateHTTPRules(resp as unknown as whttp.Response, requestId),
    ),
  listWebhookForwardRules: () =>
    invoke<WebhookForwardRule[]>(
      'HTTPAPI',
      'ListWebhookForwardRules',
      () => wailsHTTP.ListWebhookForwardRules(),
      () => [],
    ),
  saveWebhookForwardRule: (rule: WebhookForwardRule) =>
    invoke<WebhookForwardRule>('HTTPAPI', 'SaveWebhookForwardRule', () =>
      wailsHTTP.SaveWebhookForwardRule(rule as unknown as Parameters<typeof wailsHTTP.SaveWebhookForwardRule>[0]),
    ),
  deleteWebhookForwardRule: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteWebhookForwardRule', () => wailsHTTP.DeleteWebhookForwardRule(id)),
  startTrafficProxy: (targetUrl: string) =>
    invoke<TrafficProxyStatus>('HTTPAPI', 'StartTrafficProxy', () => wailsHTTP.StartTrafficProxy(targetUrl)),
  stopTrafficProxy: () =>
    invoke<void>(
      'HTTPAPI',
      'StopTrafficProxy',
      () => wailsHTTP.StopTrafficProxy(),
      () => undefined,
    ),
  trafficProxyStatus: () =>
    invoke<TrafficProxyStatus>(
      'HTTPAPI',
      'TrafficProxyStatus',
      () => wailsHTTP.TrafficProxyStatus(),
      () => ({ running: false, listenAddr: '', targetUrl: '', count: 0 }),
    ),
  listCapturedTraffic: (limit = 200) =>
    invoke<CapturedExchange[]>(
      'HTTPAPI',
      'ListCapturedTraffic',
      () => wailsHTTP.ListCapturedTraffic(limit),
      () => [],
    ),
  clearCapturedTraffic: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearCapturedTraffic',
      () => wailsHTTP.ClearCapturedTraffic(),
      () => undefined,
    ),
  setActiveHTTPEnvironment: (envId: string) =>
    invoke<void>(
      'HTTPAPI',
      'SetActiveHTTPEnvironment',
      () => wailsHTTP.SetActiveHTTPEnvironment(envId),
      () => undefined,
    ),
  getActiveHTTPEnvironment: () =>
    invoke<string>(
      'HTTPAPI',
      'GetActiveHTTPEnvironment',
      () => wailsHTTP.GetActiveHTTPEnvironment(),
      () => '',
    ),
  getSessionVars: () =>
    invoke<SessionVarView[]>(
      'HTTPAPI',
      'GetSessionVars',
      () => wailsHTTP.GetSessionVars(),
      () => [],
    ),
  setSessionVar: (key: string, value: string) =>
    invoke<void>(
      'HTTPAPI',
      'SetSessionVar',
      () => wailsHTTP.SetSessionVar(key, value),
      () => undefined,
    ),
  deleteSessionVar: (key: string) =>
    invoke<void>(
      'HTTPAPI',
      'DeleteSessionVar',
      () => wailsHTTP.DeleteSessionVar(key),
      () => undefined,
    ),
  clearSessionVars: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearSessionVars',
      () => wailsHTTP.ClearSessionVars(),
      () => undefined,
    ),
  sendHTTPRequestWithEnv: (requestId: string, envId: string, req: HTTPRequestSpecV4) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'SendHTTPRequestWithEnv', () =>
      wailsHTTP.SendHTTPRequestWithEnv(requestId, envId, req as unknown as whttp.Request),
    ),
  runHTTPCollection: (collectionId: string, envId = '', stopOnError = false) =>
    invoke<CollectionRunResult>('HTTPAPI', 'RunHTTPCollection', () =>
      wailsHTTP.RunHTTPCollection(collectionId, envId, stopOnError),
    ),
  importHTTPCollectionSpec: (rawJSON: string) =>
    invoke<ImportedCollection>('HTTPAPI', 'ImportHTTPCollectionSpec', () =>
      wailsHTTP.ImportHTTPCollectionSpec(rawJSON),
    ),
  exportHTTPCollectionOpenAPI: (collectionId: string) =>
    invoke<string>('HTTPAPI', 'ExportHTTPCollectionOpenAPI', () => wailsHTTP.ExportHTTPCollectionOpenAPI(collectionId)),
  extractHTTPResponseVars: (
    status: number,
    headers: Record<string, string>,
    body: string,
    rules: ResponseExtractorRule[],
  ) =>
    invoke<Record<string, string>>(
      'HTTPAPI',
      'ExtractHTTPResponseVars',
      () => wailsHTTP.ExtractHTTPResponseVars(status, headers, body, rules as unknown as whttp.ResponseExtractorRule[]),
      () => ({}),
    ),
  introspectGraphQLSchema: (rawURL: string, headers: Record<string, string>) =>
    invoke<GraphQLSchemaSummary>('HTTPAPI', 'IntrospectGraphQLSchema', () =>
      wailsHTTP.IntrospectGraphQLSchema(rawURL, headers),
    ),
  diffHTTPResponses: (left: ResponseSnapshot, right: ResponseSnapshot) =>
    invoke<ResponseDiffResult>('HTTPAPI', 'DiffHTTPResponses', () =>
      wailsHTTP.DiffHTTPResponses(
        left as unknown as whttp.ResponseSnapshot,
        right as unknown as whttp.ResponseSnapshot,
      ),
    ),
  importInsomniaCollection: (rawJSON: string) =>
    invoke<ImportedCollection>('HTTPAPI', 'ImportInsomniaCollection', () =>
      wailsHTTP.ImportInsomniaCollection(rawJSON),
    ),
  exportInsomniaCollection: (collectionId: string) =>
    invoke<string>('HTTPAPI', 'ExportInsomniaCollection', () => wailsHTTP.ExportInsomniaCollection(collectionId)),
  listHTTPRealtimeTemplates: (protocol = '') =>
    invoke<HTTPRealtimeTemplate[]>(
      'HTTPAPI',
      'ListHTTPRealtimeTemplates',
      () => wailsHTTP.ListHTTPRealtimeTemplates(protocol),
      () => [],
    ),
  saveHTTPRealtimeTemplate: (tpl: HTTPRealtimeTemplate) =>
    invoke<HTTPRealtimeTemplate>('HTTPAPI', 'SaveHTTPRealtimeTemplate', () => wailsHTTP.SaveHTTPRealtimeTemplate(tpl)),
  deleteHTTPRealtimeTemplate: (id: string) =>
    invoke<void>('HTTPAPI', 'DeleteHTTPRealtimeTemplate', () => wailsHTTP.DeleteHTTPRealtimeTemplate(id)),
  replayCapturedHTTPRequest: (exchangeId: string, overrideUrl = '') =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'ReplayCapturedHTTPRequest', () =>
      wailsHTTP.ReplayCapturedHTTPRequest(exchangeId, overrideUrl),
    ),
  forwardWebhookToLocalSite: (eventId: string, targetUrl: string) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'ForwardWebhookToLocalSite', () =>
      wailsHTTP.ForwardWebhookToLocalSite(eventId, targetUrl),
    ),
  getRequestTraceStatus: () =>
    invoke<RequestTraceStatus>(
      'HTTPAPI',
      'GetRequestTraceStatus',
      () => wailsHTTP.GetRequestTraceStatus(),
      () => ({ enabled: false, count: 0, sqlCount: 0, redisCount: 0 }),
    ),
  setRequestTraceEnabled: (enabled: boolean) =>
    invoke<boolean>(
      'HTTPAPI',
      'SetRequestTraceEnabled',
      () => wailsHTTP.SetRequestTraceEnabled(enabled),
      () => enabled,
    ),
  listRequestTraces: (limit = 50) =>
    invoke<RequestTraceSummary[]>(
      'HTTPAPI',
      'ListRequestTraces',
      () => wailsHTTP.ListRequestTraces(limit),
      () => [],
    ),
  getRequestTraceDetail: (traceId: string) =>
    invoke<RequestTraceDetail>('HTTPAPI', 'GetRequestTraceDetail', () => wailsHTTP.GetRequestTraceDetail(traceId)),
  clearRequestTraces: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearRequestTraces',
      () => wailsHTTP.ClearRequestTraces(),
      () => undefined,
    ),
  importHARCollection: (rawJSON: string) =>
    invoke<ImportedCollection>('HTTPAPI', 'ImportHARCollection', () => wailsHTTP.ImportHARCollection(rawJSON)),
  exportHARCollection: (collectionId: string) =>
    invoke<string>('HTTPAPI', 'ExportHARCollection', () => wailsHTTP.ExportHARCollection(collectionId)),
  listHTTPCookies: (scope = 'default') =>
    invoke<HTTPCookieRecord[]>(
      'HTTPAPI',
      'ListHTTPCookies',
      () => wailsHTTP.ListHTTPCookies(scope),
      () => [],
    ),
  saveHTTPCookie: (scope: string, cookie: CookieItemSpec) =>
    invoke<HTTPCookieRecord>('HTTPAPI', 'SaveHTTPCookie', () =>
      wailsHTTP.SaveHTTPCookie(scope, cookie as unknown as whttp.CookieItem),
    ),
  deleteHTTPCookie: (id: string) => invoke<void>('HTTPAPI', 'DeleteHTTPCookie', () => wailsHTTP.DeleteHTTPCookie(id)),
  clearHTTPCookies: (scope = 'default') =>
    invoke<void>('HTTPAPI', 'ClearHTTPCookies', () => wailsHTTP.ClearHTTPCookies(scope)),
  sendHTTPMultipartRequest: (
    requestId: string,
    envId: string,
    cookieScope: string,
    req: HTTPRequestSpecV4,
    files: MultipartFileSpec[],
  ) =>
    invoke<HTTPResponseWithTimings>('HTTPAPI', 'SendHTTPMultipartRequest', () =>
      wailsHTTP.SendHTTPMultipartRequest(
        requestId,
        envId,
        cookieScope,
        req as unknown as whttp.Request,
        files as unknown as whttp.MultipartFile[],
      ),
    ),
  startGraphQLWSSubscription: (
    subId: string,
    rawURL: string,
    headers: Record<string, string>,
    initPayloadJSON: string,
    query: string,
    variablesJSON: string,
    operationName: string,
    maxEvents = 100,
    timeoutSec = 60,
  ) =>
    invoke<void>('HTTPAPI', 'StartGraphQLWSSubscription', () =>
      wailsHTTP.StartGraphQLWSSubscription(
        subId,
        rawURL,
        headers,
        initPayloadJSON,
        query,
        variablesJSON,
        operationName,
        maxEvents,
        timeoutSec,
      ),
    ),
  cancelGraphQLWSSubscription: (subId: string) =>
    invoke<void>('HTTPAPI', 'CancelGraphQLWSSubscription', () => wailsHTTP.CancelGraphQLWSSubscription(subId)),
  subscribeGraphQLWS: (
    rawURL: string,
    headers: Record<string, string>,
    initPayloadJSON: string,
    query: string,
    variablesJSON: string,
    operationName: string,
    maxEvents = 20,
    timeoutSec = 10,
  ) =>
    invoke<import('../../lib/types').StreamFrame[]>('HTTPAPI', 'SubscribeGraphQLWS', () =>
      wailsHTTP.SubscribeGraphQLWS(
        rawURL,
        headers,
        initPayloadJSON,
        query,
        variablesJSON,
        operationName,
        maxEvents,
        timeoutSec,
      ),
    ),
  listHTTPRunHistory: (collectionId = '', limit = 30) =>
    invoke<HTTPRunRecord[]>(
      'HTTPAPI',
      'ListHTTPRunHistory',
      () => wailsHTTP.ListHTTPRunHistory(collectionId, limit),
      () => [],
    ),
  getHTTPRun: (runId: string) => invoke<HTTPRunRecord>('HTTPAPI', 'GetHTTPRun', () => wailsHTTP.GetHTTPRun(runId)),
  clearHTTPRunHistory: (collectionId = '') =>
    invoke<void>('HTTPAPI', 'ClearHTTPRunHistory', () => wailsHTTP.ClearHTTPRunHistory(collectionId)),
  diffHTTPRuns: (leftId: string, rightId: string) =>
    invoke<HTTPRunDiffResult>('HTTPAPI', 'DiffHTTPRuns', () => wailsHTTP.DiffHTTPRuns(leftId, rightId)),
  exportRequestTraceBundle: (traceId: string) =>
    invoke<string>('HTTPAPI', 'ExportRequestTraceBundle', () => wailsHTTP.ExportRequestTraceBundle(traceId)),
  exportRequestTraceOTLP: (traceId: string) =>
    invoke<string>('HTTPAPI', 'ExportRequestTraceOTLP', () => wailsHTTP.ExportRequestTraceOTLP(traceId)),
  exportRequestTraceChrome: (traceId: string) =>
    invoke<string>('HTTPAPI', 'ExportRequestTraceChrome', () => wailsHTTP.ExportRequestTraceChrome(traceId)),
  pinRequestTrace: (traceId: string) =>
    invoke<unknown>('HTTPAPI', 'PinRequestTrace', () => wailsHTTP.PinRequestTrace(traceId)),
  unpinRequestTrace: (traceId: string) =>
    invoke<void>('HTTPAPI', 'UnpinRequestTrace', () => wailsHTTP.UnpinRequestTrace(traceId)),
  listPinnedRequestTraces: (limit = 50) =>
    invoke<RequestTraceSummary[]>(
      'HTTPAPI',
      'ListPinnedRequestTraces',
      () => wailsHTTP.ListPinnedRequestTraces(limit),
      () => [],
    ),
  reflectGRPCServices: (req: whttp.GRPCReflectionRequest) =>
    invoke<whttp.GRPCReflectionResult>('HTTPAPI', 'ReflectGRPCServices', () => wailsHTTP.ReflectGRPCServices(req)),
  invokeGRPCUnary: (req: whttp.GRPCUnaryRequest) =>
    invoke<whttp.GRPCUnaryResponse>('HTTPAPI', 'InvokeGRPCUnary', () => wailsHTTP.InvokeGRPCUnary(req)),
  cancelGRPCRequest: (requestId: string) =>
    invoke<void>('HTTPAPI', 'CancelGRPCRequest', () => wailsHTTP.CancelGRPCRequest(requestId)),
  getRequestTraceTimeline: (traceId: string) =>
    invoke<wapp.RequestTraceTimeline>('HTTPAPI', 'GetRequestTraceTimeline', () =>
      wailsHTTP.GetRequestTraceTimeline(traceId),
    ),
  parseGRPCProtoSchema: (protoText: string) =>
    invoke<whttp.GRPCProtoSchemaSummary>('HTTPAPI', 'ParseGRPCProtoSchema', () =>
      wailsHTTP.ParseGRPCProtoSchema(protoText),
    ),
  invokeGRPCServerStream: (req: whttp.GRPCStreamRequest) =>
    invoke<whttp.GRPCStreamResult>('HTTPAPI', 'InvokeGRPCServerStream', () => wailsHTTP.InvokeGRPCServerStream(req)),
};
