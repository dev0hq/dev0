import {
  httpApi,
  type CapturedExchange,
  type CollectionRunResult,
  type CollectionStepResult,
  type HTTPEnvironmentV4,
  type HTTPRequestSpecV4,
  type HTTPResponseWithTimings,
  type MultipartFileSpec,
  type SessionVarView,
} from '../../modules/http/api';
import type {
  AssertionRule,
  ExtractorRule,
  HTTPCollection,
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
export type HttpRespTab = 'body' | 'headers' | 'tests' | 'extractors' | 'diff';
export const MAX_HTTP_TABS = 8;

export interface HttpTabSummary {
  id: string;
  title: string;
  method: string;
}

interface HttpTabState {
  id: string;
  selectedRequestId: string;
  selectedRequestName: string;
  selectedCollectionId: string;
  reqTab: HttpReqTab;
  method: string;
  url: string;
  paramRows: KvRow[];
  headerRows: KvRow[];
  headersText: string;
  headersRawMode: boolean;
  bodyMode: HttpBodyMode;
  reqBody: string;
  multipartRows: KvRow[];
  multipartFiles: MultipartFileSpec[];
  timeoutSec: number;
  authType: HttpAuthType;
  authUser: string;
  authToken: string;
  authHeader: string;
  secretRef: string;
  hasAuthSecret: boolean;
  resp: HTTPResponseWithTimings | null;
  respTab: HttpRespTab;
  evalResult: HTTPRuleEvalResult | null;
  errMsg: string;
}

function makeDefaultHttpTab(seq: number): HttpTabState {
  return {
    id: `htab-${seq}`,
    selectedRequestId: '',
    selectedRequestName: '',
    selectedCollectionId: '',
    reqTab: 'headers',
    method: 'GET',
    url: 'http://127.0.0.1:8025/api/v1/messages',
    paramRows: [],
    headerRows: parseHeadersToKvRows('Accept: application/json'),
    headersText: 'Accept: application/json',
    headersRawMode: false,
    bodyMode: 'raw',
    reqBody: '',
    multipartRows: [],
    multipartFiles: [],
    timeoutSec: 30,
    authType: 'none',
    authUser: '',
    authToken: '',
    authHeader: 'X-Api-Key',
    secretRef: '',
    hasAuthSecret: false,
    resp: null,
    respTab: 'body',
    evalResult: null,
    errMsg: '',
  };
}

function deriveTabTitle(t: { selectedRequestName: string; url: string }): string {
  if (t.selectedRequestName.trim()) return t.selectedRequestName.trim();
  const raw = t.url.trim();
  if (!raw) return 'New request';
  try {
    const u = new URL(raw);
    return u.pathname && u.pathname !== '/' ? u.pathname : u.host;
  } catch {
    return raw.slice(0, 28);
  }
}

export class HttpClientState {
  private tabSeq = 1;
  private tabStore = $state.raw<HttpTabState[]>([makeDefaultHttpTab(1)]);
  activeTabId = $state('htab-1');

  collections = $state.raw<HTTPCollection[]>([]);
  savedRequests = $state.raw<HTTPSavedRequest[]>([]);
  history = $state.raw<HTTPHistoryItem[]>([]);
  environments = $state.raw<HTTPEnvironmentV4[]>([]);
  activeEnvId = $state('');
  sessionVars = $state.raw<SessionVarView[]>([]);

  runningCollection = $state(false);
  runnerDialogOpen = $state(false);
  runnerCollectionId = $state('');
  runnerStopOnError = $state(false);
  runnerResult = $state.raw<CollectionRunResult | null>(null);
  runnerProgressSteps = $state.raw<CollectionStepResult[]>([]);
  runnerHistoryVersion = $state(0);
  runnerErr = $state('');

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
  multipartFiles = $state.raw<MultipartFileSpec[]>([]);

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
  secretRef = $state('');
  hasAuthSecret = $state(false);
  errMsg = $state('');
  jsonHintErr = $state('');

  tabSummaries = $derived<HttpTabSummary[]>(
    this.tabStore.map((t) =>
      t.id === this.activeTabId
        ? {
            id: t.id,
            method: this.method,
            title: deriveTabTitle({ selectedRequestName: this.selectedRequestName, url: this.url }),
          }
        : { id: t.id, method: t.method, title: deriveTabTitle(t) },
    ),
  );

  private readonly onLog: LogFn;

  constructor(onLog: LogFn) {
    this.onLog = onLog;
  }

  private snapshotActiveTab(): HttpTabState {
    return {
      id: this.activeTabId,
      selectedRequestId: this.selectedRequestId,
      selectedRequestName: this.selectedRequestName,
      selectedCollectionId: this.selectedCollectionId,
      reqTab: this.reqTab,
      method: this.method,
      url: this.url,
      paramRows: this.paramRows,
      headerRows: this.headerRows,
      headersText: this.headersText,
      headersRawMode: this.headersRawMode,
      bodyMode: this.bodyMode,
      reqBody: this.reqBody,
      multipartRows: this.multipartRows,
      multipartFiles: this.multipartFiles,
      timeoutSec: this.timeoutSec,
      authType: this.authType,
      authUser: this.authUser,
      authToken: this.authToken,
      authHeader: this.authHeader,
      secretRef: this.secretRef,
      hasAuthSecret: this.hasAuthSecret,
      resp: this.resp,
      respTab: this.respTab,
      evalResult: this.evalResult,
      errMsg: this.errMsg,
    };
  }

  private hydrateTab(t: HttpTabState) {
    this.activeTabId = t.id;
    this.selectedRequestId = t.selectedRequestId;
    this.selectedRequestName = t.selectedRequestName;
    this.selectedCollectionId = t.selectedCollectionId;
    this.reqTab = t.reqTab;
    this.method = t.method;
    this.url = t.url;
    this.paramRows = t.paramRows;
    this.headerRows = t.headerRows;
    this.headersText = t.headersText;
    this.headersRawMode = t.headersRawMode;
    this.bodyMode = t.bodyMode;
    this.reqBody = t.reqBody;
    this.multipartRows = t.multipartRows;
    this.multipartFiles = t.multipartFiles;
    this.timeoutSec = t.timeoutSec;
    this.authType = t.authType;
    this.authUser = t.authUser;
    this.authToken = t.authToken;
    this.authHeader = t.authHeader;
    this.secretRef = t.secretRef;
    this.hasAuthSecret = t.hasAuthSecret;
    this.resp = t.resp;
    this.respTab = t.respTab;
    this.evalResult = t.evalResult;
    this.errMsg = t.errMsg;
    this.respShowFull = false;
    this.respFormatted = '';
    this.jsonHintErr = '';
  }

  selectTab(id: string) {
    if (id === this.activeTabId) return;
    const saved = this.snapshotActiveTab();
    this.tabStore = this.tabStore.map((t) => (t.id === saved.id ? saved : t));
    const target = this.tabStore.find((t) => t.id === id);
    if (!target) return;
    this.hydrateTab(target);
    void this.refreshRules();
  }

  addTab() {
    if (this.tabStore.length >= MAX_HTTP_TABS) return;
    const saved = this.snapshotActiveTab();
    const fresh = makeDefaultHttpTab(++this.tabSeq);
    this.tabStore = [...this.tabStore.map((t) => (t.id === saved.id ? saved : t)), fresh];
    this.hydrateTab(fresh);
    void this.refreshRules();
  }

  closeTab(id: string) {
    if (this.tabStore.length <= 1) return;
    const saved = this.snapshotActiveTab();
    const updated = this.tabStore.map((t) => (t.id === saved.id ? saved : t));
    const idx = updated.findIndex((t) => t.id === id);
    if (idx < 0) return;
    const next = updated.filter((t) => t.id !== id);
    this.tabStore = next;
    if (this.activeTabId === id) {
      const fallback = next[Math.min(idx, next.length - 1)];
      this.hydrateTab(fallback);
      void this.refreshRules();
    }
  }

  handleCollectionProgress(payload: unknown) {
    const step = payload as CollectionStepResult | null;
    if (!step || typeof step.index !== 'number') return;
    const next = this.runnerProgressSteps.filter((s) => s.index !== step.index);
    next.push(step);
    next.sort((a, b) => a.index - b.index);
    this.runnerProgressSteps = next;
  }

  async runCollection(collectionId: string, stopOnError = this.runnerStopOnError) {
    if (!collectionId || this.runningCollection) return;
    this.runnerCollectionId = collectionId;
    this.runnerStopOnError = stopOnError;
    this.runnerDialogOpen = true;
    this.runningCollection = true;
    this.runnerResult = null;
    this.runnerProgressSteps = [];
    this.runnerErr = '';
    try {
      const res = await httpApi.runHTTPCollection(collectionId, this.activeEnvId, stopOnError);
      this.runnerResult = res;
      this.onLog(
        'http',
        res.failedSteps === 0 ? 'ok' : 'warn',
        `Collection "${res.collectionName}": ${res.passedSteps}/${res.executedSteps} passed (${res.durationMs} ms)`,
      );
      void this.refreshEnvsAndVars();
    } catch (err) {
      this.runnerErr = String(err);
      this.onLog('http', 'err', this.runnerErr);
    } finally {
      this.runningCollection = false;
      this.runnerHistoryVersion++;
    }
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

  setMultipartFiles(next: MultipartFileSpec[]) {
    this.multipartFiles = next;
  }

  setMethod(next: string) {
    this.method = next;
    if ((next === 'GET' || next === 'HEAD') && this.reqTab === 'body') {
      this.reqTab = 'headers';
    }
  }

  buildRequestSpec(): HTTPRequestSpecV4 {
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
      secretRef: this.secretRef || undefined,
      hasAuthSecret: this.hasAuthSecret || undefined,
    };
  }

  loadRequestSpec(req: HTTPRequestSpecV4) {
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
    this.secretRef = req.secretRef ?? '';
    this.hasAuthSecret = Boolean(req.hasAuthSecret);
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
      const spec = this.buildRequestSpec();
      if (this.bodyMode === 'multipart' && this.multipartFiles.length > 0) {
        const scope = this.activeEnvId ? `env:${this.activeEnvId}` : 'default';
        this.resp = await httpApi.sendHTTPMultipartRequest(reqId, this.activeEnvId, scope, spec, this.multipartFiles);
      } else {
        this.resp = await httpApi.sendHTTPRequestTracked(reqId, spec);
      }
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
