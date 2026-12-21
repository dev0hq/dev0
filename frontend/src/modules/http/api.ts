import { Call as $Call } from '@wailsio/runtime';
import * as wailsHTTP from '../../../bindings/github.com/dev0hq/dev0/internal/app/httpapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as whttp from '../../../bindings/github.com/dev0hq/dev0/internal/httpclient/models';
import { invoke } from '../../lib/invoke';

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
import type {
  AssertionRule,
  ExtractorRule,
  GraphQLRequestSpec,
  GraphQLTypeSummary,
  HTTPCollection,
  HTTPEnvironment,
  HTTPHistoryItem,
  HTTPRequestSpec,
  HTTPResponseSpec,
  HTTPRuleEvalResult,
  HTTPSavedRequest,
  WebhookEvent,
  WebhookForwardRule,
  WebhookMock,
  WebhookSnapshot,
} from '../../lib/types';

export const httpApi = {
  sendHTTPRequest: (req: HTTPRequestSpec) =>
    invoke<HTTPResponseSpec>('HTTPAPI', 'SendHTTPRequest', () =>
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
    invoke<HTTPResponseSpec>('HTTPAPI', 'ReplayWebhook', () => wailsHTTP.ReplayWebhook(eventId, targetUrl)),
  sendHTTPRequestTracked: (requestId: string, req: HTTPRequestSpec) =>
    invoke<HTTPResponseSpec>('HTTPAPI', 'SendHTTPRequestTracked', () =>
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
    invoke<HTTPResponseSpec>('HTTPAPI', 'SendGraphQL', () =>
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
    invoke<TrafficProxyStatus>('HTTPAPI', 'StartTrafficProxy', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.StartTrafficProxy', targetUrl),
    ),
  stopTrafficProxy: () =>
    invoke<void>(
      'HTTPAPI',
      'StopTrafficProxy',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.StopTrafficProxy'),
      () => undefined,
    ),
  trafficProxyStatus: () =>
    invoke<TrafficProxyStatus>(
      'HTTPAPI',
      'TrafficProxyStatus',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.TrafficProxyStatus'),
      () => ({ running: false, listenAddr: '', targetUrl: '', count: 0 }),
    ),
  listCapturedTraffic: (limit = 200) =>
    invoke<CapturedExchange[]>(
      'HTTPAPI',
      'ListCapturedTraffic',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.ListCapturedTraffic', limit),
      () => [],
    ),
  clearCapturedTraffic: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearCapturedTraffic',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.ClearCapturedTraffic'),
      () => undefined,
    ),
  setActiveHTTPEnvironment: (envId: string) =>
    invoke<void>(
      'HTTPAPI',
      'SetActiveHTTPEnvironment',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.SetActiveHTTPEnvironment', envId),
      () => undefined,
    ),
  getActiveHTTPEnvironment: () =>
    invoke<string>(
      'HTTPAPI',
      'GetActiveHTTPEnvironment',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.GetActiveHTTPEnvironment'),
      () => '',
    ),
  getSessionVars: () =>
    invoke<SessionVarView[]>(
      'HTTPAPI',
      'GetSessionVars',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.GetSessionVars'),
      () => [],
    ),
  setSessionVar: (key: string, value: string) =>
    invoke<void>(
      'HTTPAPI',
      'SetSessionVar',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.SetSessionVar', key, value),
      () => undefined,
    ),
  deleteSessionVar: (key: string) =>
    invoke<void>(
      'HTTPAPI',
      'DeleteSessionVar',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.DeleteSessionVar', key),
      () => undefined,
    ),
  clearSessionVars: () =>
    invoke<void>(
      'HTTPAPI',
      'ClearSessionVars',
      () => $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.ClearSessionVars'),
      () => undefined,
    ),
  sendHTTPRequestWithEnv: (requestId: string, envId: string, req: HTTPRequestSpec) =>
    invoke<HTTPResponseSpec>('HTTPAPI', 'SendHTTPRequestWithEnv', () =>
      $Call.ByName('github.com/dev0hq/dev0/internal/app.HTTPAPI.SendHTTPRequestWithEnv', requestId, envId, req),
    ),
};
