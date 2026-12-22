import {
  httpApi,
  type CapturedExchange,
  type HTTPResponseWithTimings,
  type SessionVarView,
} from '../../modules/http/api';
import type {
  AssertionRule,
  ExtractorRule,
  HTTPCollection,
  HTTPEnvironment,
  HTTPHistoryItem,
  HTTPRequestSpec,
  HTTPRuleEvalResult,
  HTTPSavedRequest,
} from '../../lib/types';
import {
  ALLOWED_METHODS,
  applyQueryParamsToUrl,
  headersToText,
  kvRowsToHeadersText,
  kvRowsToRecord,
  parseHeaders,
  parseHeadersToKvRows,
  parseQueryParamsFromUrl,
  recordToKvRows,
  sanitizeLogURL,
  sanitizeURLsInText,
  type HttpAuthType,
  type HttpBodyMode,
  type KvRow,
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

export type HttpReqTab = 'params' | 'headers' | 'body' | 'auth' | 'rules';
export type HttpRespTab = 'body' | 'headers' | 'tests';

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

  reqTab = $state<HttpReqTab>('headers');
  method = $state('GET');
  url = $state('http://127.0.0.1:8025/api/v1/messages');
  paramRows = $state.raw<KvRow[]>([]);
  headerRows = $state.raw<KvRow[]>(parseHeadersToKvRows('Accept: application/json'));
  headersText = $state('Accept: application/json');
  headersRawMode = $state(false);
  bodyMode = $state<HttpBodyMode>('raw');
  reqBody = $state('');
  multipartRows = $state.raw<KvRow[]>([]);

  extractors = $state.raw<ExtractorRule[]>([]);
  assertions = $state.raw<AssertionRule[]>([]);
  evalResult = $state.raw<HTTPRuleEvalResult | null>(null);

  resp = $state.raw<HTTPResponseWithTimings | null>(null);
  respTab = $state<HttpRespTab>('body');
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

  setUrl(nextUrl: string) {
    this.url = nextUrl;
    this.paramRows = parseQueryParamsFromUrl(nextUrl);
  }

  setParamRows(next: KvRow[]) {
    this.paramRows = next;
    this.url = applyQueryParamsToUrl(this.url, next);
  }

  setHeaderRows(next: KvRow[]) {
    this.headerRows = next;
    this.headersText = kvRowsToHeadersText(next);
  }

  setHeadersText(raw: string) {
    this.headersText = raw;
    this.headerRows = parseHeadersToKvRows(raw);
  }

  setMultipartRows(next: KvRow[]) {
    this.multipartRows = next;
  }

  setMethod(next: string) {
    this.method = next;
    if ((next === 'GET' || next === 'HEAD') && this.reqTab === 'body') {
      this.reqTab = 'headers';
    }
  }

  buildRequestSpec(): HTTPRequestSpec {
    const noBody = this.method === 'GET' || this.method === 'HEAD';
    const mp = !noBody && this.bodyMode === 'multipart' ? kvRowsToRecord(this.multipartRows) : undefined;
    const hasMp = Boolean(mp && Object.keys(mp).length > 0);
    return {
      method: this.method,
      url: this.url,
      headers: this.headersRawMode ? parseHeaders(this.headersText) : kvRowsToRecord(this.headerRows),
      body: noBody || this.bodyMode !== 'raw' ? '' : this.reqBody,
      multipart: hasMp ? mp : undefined,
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
    this.setUrl(req.url ?? '');
    this.setHeadersText(headersToText(req.headers));
    this.reqBody = req.body ?? '';
    this.multipartRows = recordToKvRows(req.multipart);
    if (this.multipartRows.length > 0) {
      this.bodyMode = 'multipart';
    } else if (this.reqBody) {
      this.bodyMode = 'raw';
    } else {
      this.bodyMode = 'none';
    }
    this.timeoutSec = req.timeoutSec || 30;
    const at = (req.authType || 'none') as HttpAuthType;
    this.authType = at === 'bearer' || at === 'basic' || at === 'api-key' ? at : 'none';
    this.authUser = req.authUser ?? '';
    this.authToken = req.authToken ?? '';
    this.authHeader = req.authHeader || 'X-Api-Key';
    const hasPayload = this.reqBody !== '' || this.multipartRows.length > 0;
    this.reqTab = hasPayload && this.method !== 'GET' && this.method !== 'HEAD' ? 'body' : 'headers';
    this.errMsg = '';
  }

  selectSavedRequest(saved: HTTPSavedRequest) {
    this.selectedRequestId = saved.id;
    this.selectedRequestName = saved.name;
    this.selectedCollectionId = saved.collectionId;
    this.loadRequestSpec(saved.request);
    void this.refreshRules();
  }

  selectHistoryItem(req: HTTPRequestSpec) {
    this.selectedRequestId = '';
    this.selectedRequestName = '';
    this.loadRequestSpec(req);
    void this.refreshRules();
  }

  applyPrefill(prefill: HttpPrefillPayload) {
    if (prefill.method && ALLOWED_METHODS.has(prefill.method.toUpperCase())) {
      this.method = prefill.method.toUpperCase();
    }
    if (prefill.url) this.setUrl(prefill.url);
    if (typeof prefill.headers === 'string') {
      this.setHeadersText(prefill.headers);
    } else if (prefill.headers && typeof prefill.headers === 'object') {
      this.setHeadersText(headersToText(prefill.headers));
    }
    if (typeof prefill.body === 'string') {
      this.reqBody = prefill.body;
      this.bodyMode = prefill.body ? 'raw' : 'none';
      if (prefill.body && this.method !== 'GET' && this.method !== 'HEAD') this.reqTab = 'body';
    }
    if ((this.method === 'GET' || this.method === 'HEAD') && this.reqTab === 'body') {
      this.reqTab = 'headers';
    }
    this.errMsg = '';
  }

  applyPasteCurl(parsed: ParsedCurl) {
    this.method = parsed.method;
    this.setUrl(parsed.url);
    if (parsed.headers.length > 0) this.setHeadersText(parsed.headers.join('\n'));
    this.reqBody = parsed.body;
    this.bodyMode = parsed.body ? 'raw' : 'none';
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
      this.setUrl(picked.toString());
    } catch {
      this.setUrl(`${origin}/api/health`);
    }
  }

  replayTraffic(ex: CapturedExchange) {
    if (ALLOWED_METHODS.has(ex.method.toUpperCase())) this.method = ex.method.toUpperCase();
    this.setUrl(ex.url);
    this.setHeadersText(headersToText(ex.reqHeaders));
    this.reqBody = ex.reqBody ?? '';
    this.bodyMode = this.reqBody ? 'raw' : 'none';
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

  async refreshRules() {
    try {
      const [exts, asrts] = await Promise.all([
        httpApi.listHTTPExtractors(this.selectedRequestId),
        httpApi.listHTTPAssertions(this.selectedRequestId),
      ]);
      this.extractors = exts;
      this.assertions = asrts;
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

  async evaluateCurrentResponse() {
    if (!this.resp) return;
    try {
      const res = await httpApi.evaluateHTTPRules(this.resp, this.selectedRequestId);
      this.evalResult = res;
      if (Object.keys(res.extracted ?? {}).length > 0) {
        void this.refreshEnvsAndVars();
      }
    } catch (err) {
      this.onLog('http', 'warn', `Rule evaluation failed: ${String(err)}`);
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
    this.evalResult = null;
    try {
      this.resp = await httpApi.sendHTTPRequestTracked(reqId, this.buildRequestSpec());
      this.respTab = 'body';
      this.onLog(
        'http',
        this.resp.status >= 200 && this.resp.status < 400 ? 'ok' : 'warn',
        `${this.method} ${sanitizeLogURL(this.url)} → ${this.resp.status} (${this.resp.durationMs} ms)`,
      );
      await this.evaluateCurrentResponse();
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
