import { httpApi, type CapturedExchange, type SessionVarView } from '../../modules/http/api';
import type {
  HTTPCollection,
  HTTPEnvironment,
  HTTPHistoryItem,
  HTTPRequestSpec,
  HTTPResponseSpec,
  HTTPSavedRequest,
} from '../../lib/types';
import {
  ALLOWED_METHODS,
  headersToText,
  parseHeaders,
  sanitizeLogURL,
  sanitizeURLsInText,
  type HttpAuthType,
  type ParsedCurl,
} from './httpHelpers';

export type LogFn = (source: string, level: string, message: string) => void;

export interface HttpPrefillPayload {
  seq: number;
  method?: string;
  url?: string;
  headers?: Record<string, string> | string;
  body?: string;
}

export class HttpClientState {
  collections = $state.raw<HTTPCollection[]>([]);
  savedRequests = $state.raw<HTTPSavedRequest[]>([]);
  history = $state.raw<HTTPHistoryItem[]>([]);
  environments = $state.raw<HTTPEnvironment[]>([]);
  activeEnvId = $state('');
  sessionVars = $state.raw<SessionVarView[]>([]);

  selectedRequestId = $state('');
  selectedRequestName = $state('');
  selectedCollectionId = $state('');

  reqTab = $state<'body' | 'headers' | 'auth'>('headers');
  method = $state('GET');
  url = $state('http://127.0.0.1:8025/api/v1/messages');
  headersText = $state('Accept: application/json');
  reqBody = $state('');
  resp = $state.raw<HTTPResponseSpec | null>(null);
  respTab = $state<'body' | 'headers'>('body');
  respShowFull = $state(false);
  respFormatted = $state('');
  sending = $state(false);
  activeReqId = $state('');
  timeoutSec = $state(30);
  authType = $state<HttpAuthType>('none');
  authUser = $state('');
  authToken = $state('');
  authHeader = $state('X-Api-Key');
  errMsg = $state('');
  jsonHintErr = $state('');

  private readonly onLog: LogFn;

  constructor(onLog: LogFn) {
    this.onLog = onLog;
  }

  setMethod(next: string) {
    this.method = next;
    if ((next === 'GET' || next === 'HEAD') && this.reqTab === 'body') {
      this.reqTab = 'headers';
    }
  }

  buildRequestSpec(): HTTPRequestSpec {
    return {
      method: this.method,
      url: this.url,
      headers: parseHeaders(this.headersText),
      body: this.method === 'GET' || this.method === 'HEAD' ? '' : this.reqBody,
      timeoutSec: Number(this.timeoutSec) || 30,
      authType: this.authType === 'none' ? '' : this.authType,
      authUser: this.authType === 'basic' ? this.authUser : undefined,
      authToken: this.authType !== 'none' ? this.authToken : undefined,
      authHeader: this.authType === 'api-key' ? this.authHeader : undefined,
    };
  }

  loadRequestSpec(req: HTTPRequestSpec) {
    const nextMethod = (req.method || 'GET').toUpperCase();
    this.method = ALLOWED_METHODS.has(nextMethod) ? nextMethod : 'GET';
    this.url = req.url ?? '';
    this.headersText = headersToText(req.headers);
    this.reqBody = req.body ?? '';
    this.timeoutSec = req.timeoutSec || 30;
    const at = (req.authType || 'none') as HttpAuthType;
    this.authType = at === 'bearer' || at === 'basic' || at === 'api-key' ? at : 'none';
    this.authUser = req.authUser ?? '';
    this.authToken = req.authToken ?? '';
    this.authHeader = req.authHeader || 'X-Api-Key';
    this.reqTab = this.reqBody && this.method !== 'GET' && this.method !== 'HEAD' ? 'body' : 'headers';
    this.errMsg = '';
  }

  selectSavedRequest(saved: HTTPSavedRequest) {
    this.selectedRequestId = saved.id;
    this.selectedRequestName = saved.name;
    this.selectedCollectionId = saved.collectionId;
    this.loadRequestSpec(saved.request);
  }

  selectHistoryItem(req: HTTPRequestSpec) {
    this.selectedRequestId = '';
    this.selectedRequestName = '';
    this.loadRequestSpec(req);
  }

  applyPrefill(prefill: HttpPrefillPayload) {
    if (prefill.method && ALLOWED_METHODS.has(prefill.method.toUpperCase())) {
      this.method = prefill.method.toUpperCase();
    }
    if (prefill.url) this.url = prefill.url;
    if (typeof prefill.headers === 'string') {
      this.headersText = prefill.headers;
    } else if (prefill.headers && typeof prefill.headers === 'object') {
      this.headersText = headersToText(prefill.headers);
    }
    if (typeof prefill.body === 'string') {
      this.reqBody = prefill.body;
      if (prefill.body && this.method !== 'GET' && this.method !== 'HEAD') this.reqTab = 'body';
    }
    if ((this.method === 'GET' || this.method === 'HEAD') && this.reqTab === 'body') {
      this.reqTab = 'headers';
    }
    this.errMsg = '';
  }

  applyPasteCurl(parsed: ParsedCurl) {
    this.method = parsed.method;
    this.url = parsed.url;
    if (parsed.headers.length > 0) this.headersText = parsed.headers.join('\n');
    this.reqBody = parsed.body;
    this.errMsg = '';
    this.onLog('http', 'ok', 'Imported cURL command');
  }

  applySiteOrigin(origin: string) {
    if (!origin) return;
    try {
      const picked = new URL(origin);
      const current = new URL(this.url);
      picked.pathname = current.pathname;
      picked.search = current.search;
      picked.hash = current.hash;
      this.url = picked.toString();
    } catch {
      this.url = `${origin}/api/health`;
    }
  }

  replayTraffic(ex: CapturedExchange) {
    if (ALLOWED_METHODS.has(ex.method.toUpperCase())) this.method = ex.method.toUpperCase();
    this.url = ex.url;
    this.headersText = headersToText(ex.reqHeaders);
    this.reqBody = ex.reqBody ?? '';
    this.reqTab = this.reqBody && this.method !== 'GET' && this.method !== 'HEAD' ? 'body' : 'headers';
    this.errMsg = '';
    this.onLog('traffic', 'ok', `Loaded ${ex.method} ${sanitizeLogURL(ex.url)} into HTTP client`);
  }

  async refreshCollections() {
    try {
      const [cols, reqs] = await Promise.all([httpApi.listHTTPCollections(), httpApi.listHTTPRequests('')]);
      this.collections = cols;
      this.savedRequests = reqs;
      if (this.selectedRequestId && !reqs.some((r) => r.id === this.selectedRequestId)) {
        this.selectedRequestId = '';
        this.selectedRequestName = '';
      }
    } catch (err) {
      this.onLog('http', 'err', String(err));
    }
  }

  async refreshHistory() {
    try {
      this.history = await httpApi.listHTTPHistory(100);
    } catch (err) {
      this.onLog('http', 'err', String(err));
    }
  }

  async refreshEnvsAndVars() {
    try {
      const [envs, curEnv, sess] = await Promise.all([
        httpApi.listHTTPEnvironments(),
        httpApi.getActiveHTTPEnvironment(),
        httpApi.getSessionVars(),
      ]);
      this.environments = envs;
      this.activeEnvId = envs.some((e) => e.id === curEnv) ? curEnv : '';
      this.sessionVars = sess;
    } catch (err) {
      this.onLog('http', 'err', String(err));
    }
  }

  async setActiveEnv(envId: string) {
    this.activeEnvId = envId;
    try {
      await httpApi.setActiveHTTPEnvironment(envId);
    } catch (err) {
      this.errMsg = String(err);
      this.onLog('http', 'err', this.errMsg);
    }
  }

  async sendReq() {
    if (this.sending) return;
    this.sending = true;
    const reqId = `http-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
    this.activeReqId = reqId;
    this.errMsg = '';
    this.jsonHintErr = '';
    this.respShowFull = false;
    this.respFormatted = '';
    try {
      this.resp = await httpApi.sendHTTPRequestTracked(reqId, this.buildRequestSpec());
      this.respTab = 'body';
      this.onLog(
        'http',
        this.resp.status >= 200 && this.resp.status < 400 ? 'ok' : 'warn',
        `${this.method} ${sanitizeLogURL(this.url)} → ${this.resp.status} (${this.resp.durationMs} ms)`,
      );
      void this.refreshHistory();
      void this.refreshEnvsAndVars();
    } catch (err) {
      this.errMsg = String(err);
      this.onLog('http', 'err', sanitizeURLsInText(this.errMsg));
    } finally {
      if (this.activeReqId === reqId) {
        this.sending = false;
        this.activeReqId = '';
      }
    }
  }

  async cancelReq() {
    if (!this.activeReqId) return;
    try {
      await httpApi.cancelHTTPRequest(this.activeReqId);
      this.onLog('http', 'info', 'Cancelled HTTP request');
    } catch (err) {
      this.errMsg = String(err);
    }
  }
}
