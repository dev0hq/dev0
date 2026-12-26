import { isProdEnv } from '../../lib/prodEnv';
import { invalidateCache } from '../../lib/ttlCache';
import { copyText, loadPref, savePref } from '../../lib/ui';
import { redisApi, type RedisConnection, type RedisKeyspaceDB, type RedisModuleInfo } from '../../modules/redis/api';
import type { RedisKeyDetail, RedisKeyInfo, SSHHost } from '../../lib/types';
import type { UiSelectItem } from '../../components/ui';
import { isMutatingCommand, MAX_CLI_HISTORY, type RedisInspectorTab } from './redisHelpers';
import {
  buildConnMenuItems,
  buildKeyMenuItems,
  deleteRedisConnection,
  fetchConsoleHistoryCommands,
  fetchRedisConnectionsAndSSH,
  fetchSlowLogFormatted,
  formatRedisTestSummary,
  mergeScannedKeys,
  type PendingProdAction,
} from './redisOps';

export class RedisController {
  private readonly onLog: (source: string, level: string, message: string) => void;
  private scanSeq = 0;
  private inspectSeq = 0;
  private cliSeq = 0;
  private keyspaceSeq = 0;
  private histSeq = 0;

  connections = $state.raw<RedisConnection[]>([]);
  folders = $state.raw<Record<string, string>>({});
  modules = $state.raw<RedisModuleInfo[]>([]);
  sshHosts = $state.raw<SSHHost[]>([]);
  selectedId = $state(loadPref('redisConnId', ''));
  pattern = $state('*');
  keyFilter = $state('');
  keyTypeFilter = $state('all');
  keys = $state.raw<RedisKeyInfo[]>([]);
  nextCursorToken = $state('0');
  selectedKeys = $state.raw<string[]>([]);
  keyspaceDbs = $state.raw<RedisKeyspaceDB[]>([]);
  activeDbIndex = $state(0);
  hasScanned = $state(false);
  detail = $state.raw<RedisKeyDetail | null>(null);
  editKeyOpen = $state(false);
  editKeyName = $state('');
  editKeyValue = $state('');
  editKeyTTL = $state(0);
  renameVal = $state('');
  ttlVal = $state('');
  cliCmd = $state('PING');
  cliOut = $state('');
  cliHistory = $state.raw<string[]>([]);
  cliHistIdx = $state(-1);
  errMsg = $state('');
  formOpen = $state(false);
  editingConn = $state<RedisConnection | null>(null);
  inspectorTab = $state<RedisInspectorTab>('value');
  mainPaneMode = $state<'explorer' | 'stats' | 'lua' | 'memory' | 'snapshots'>('explorer');
  loadingConns = $state(false);
  testingId = $state('');
  scanning = $state(false);
  loadingMore = $state(false);
  inspecting = $state(false);
  cliRunning = $state(false);
  deleteConnTarget = $state<RedisConnection | null>(null);
  pendingCliConfirm = $state<{ conn: RedisConnection; cmd: string } | null>(null);
  pendingDeleteKey = $state<string | null>(null);
  pendingBulkDeleteKeys = $state.raw<string[]>([]);
  pendingProdAction = $state<PendingProdAction | null>(null);

  redisConns = $derived(this.connections);
  activeConn = $derived(this.redisConns.find((c) => c.id === this.selectedId) ?? null);
  connSelectItems = $derived<UiSelectItem[]>(
    this.redisConns.map((c) => {
      const f = this.folders[c.id]?.trim();
      return { value: c.id, label: f ? `${f} / ${c.label}` : c.label };
    }),
  );
  sshSelectItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Direct (no SSH)' },
    ...this.sshHosts.map((h) => ({ value: h.id, label: `SSH: ${h.label}` })),
  ]);

  connMenuItems = $derived(
    buildConnMenuItems({
      activeConn: this.activeConn,
      testingId: this.testingId,
      onNewConn: () => this.openConnForm(),
      onTestConn: (c) => void this.testConn(c),
      onEditConn: (c) => this.openConnForm(c),
      onDeleteConn: (c) => (this.deleteConnTarget = c),
      onRefresh: () => void this.refresh(true),
    }),
  );

  keyMenuItems = $derived(
    buildKeyMenuItems({
      detail: this.detail,
      activeConn: this.activeConn,
      onCopyKey: (k) => void this.safeCopy(k, 'Key name copied'),
      onCopyVal: (v) => void this.safeCopy(v, 'Value copied'),
      onEditKey: (d) => this.openKeyEditor(d),
      onDeleteKey: (k) => (this.pendingDeleteKey = k),
    }),
  );

  constructor(onLog: (source: string, level: string, message: string) => void) {
    this.onLog = onLog;
  }

  openConnForm = (c: RedisConnection | null = null) => {
    this.editingConn = c;
    this.formOpen = true;
  };

  openKeyEditor = (d?: RedisKeyDetail) => {
    this.editKeyName = d?.key ?? '';
    this.editKeyValue = d?.value ?? '';
    this.editKeyTTL = d && d.ttlMs > 0 ? Math.ceil(d.ttlMs / 1000) : 0;
    this.editKeyOpen = true;
  };

  safeCopy = async (text: string, okMsg: string) => {
    const ok = await copyText(text);
    this.onLog('redis', ok ? 'ok' : 'warn', ok ? okMsg : 'Clipboard write failed — copy manually.');
  };

  loadKeyspaceDBs = async (connId: string) => {
    const conn = this.redisConns.find((c) => c.id === connId);
    if (!conn || conn.mode === 'cluster') {
      this.keyspaceDbs = [];
      return;
    }
    const seq = ++this.keyspaceSeq;
    try {
      const list = await redisApi.redisKeyspaceDBs(connId);
      if (seq === this.keyspaceSeq && this.selectedId === connId) this.keyspaceDbs = list;
    } catch {
      if (seq === this.keyspaceSeq && this.selectedId === connId) this.keyspaceDbs = [];
    }
  };

  loadConsoleHistory = async (connId: string) => {
    if (!connId) return void (this.cliHistory = []);
    const seq = ++this.histSeq;
    try {
      const cmds = await fetchConsoleHistoryCommands(connId, MAX_CLI_HISTORY);
      if (seq === this.histSeq && this.selectedId === connId) {
        this.cliHistory = cmds;
        this.cliHistIdx = -1;
      }
    } catch {
      if (seq === this.histSeq && this.selectedId === connId) this.cliHistory = [];
    }
  };

  clearConsoleHistory = async () => {
    const connId = this.selectedId;
    if (!connId) return;
    try {
      await redisApi.clearRedisConsoleHistory(connId);
      if (this.selectedId !== connId) return;
      this.cliHistory = [];
      this.cliHistIdx = -1;
      this.onLog('redis', 'ok', 'Cleared persisted Redis console history');
    } catch (err) {
      if (this.selectedId === connId) this.errMsg = String(err);
    }
  };

  private resetTransientState() {
    this.scanning = this.loadingMore = this.inspecting = this.cliRunning = false;
    this.keys = [];
    this.selectedKeys = [];
    this.nextCursorToken = '0';
    this.hasScanned = false;
    this.keyFilter = '';
    this.detail = null;
    this.renameVal = this.ttlVal = this.cliOut = this.errMsg = '';
    this.keyspaceDbs = [];
  }

  selectConn = (id: string) => {
    this.selectedId = id;
    savePref('redisConnId', id);
    this.scanSeq++;
    this.inspectSeq++;
    this.cliSeq++;
    this.keyspaceSeq++;
    this.resetTransientState();
    const target = this.connections.find((c) => c.id === id);
    this.activeDbIndex = target?.mode === 'cluster' ? 0 : Math.max(0, target?.databaseIndex ?? 0);
    this.modules = [];
    if (id) {
      void redisApi
        .redisDetectModules(id)
        .then((list) => {
          if (this.selectedId === id) this.modules = list;
        })
        .catch(() => undefined);
    }
    if (id && target && target.mode !== 'cluster') void this.loadKeyspaceDBs(id);
    void this.loadConsoleHistory(id);
  };

  switchLogicalDB = async (dbIdx: number) => {
    if (!this.activeConn || this.activeConn.mode === 'cluster') return;
    const connId = this.activeConn.id;
    const label = this.activeConn.label;
    this.errMsg = '';
    try {
      await redisApi.redisSelectDB(connId, dbIdx);
      if (this.selectedId !== connId) return;
      this.activeDbIndex = dbIdx;
      this.keys = [];
      this.selectedKeys = [];
      this.nextCursorToken = '0';
      this.detail = null;
      this.hasScanned = false;
      this.onLog('redis', 'info', `Switched "${label}" to db${dbIdx}`);
      await this.scan(false);
    } catch (err) {
      if (this.selectedId === connId) this.errMsg = String(err);
    }
  };

  refresh = async (forceConns = false) => {
    this.loadingConns = true;
    this.errMsg = '';
    try {
      const [data, folderMap] = await Promise.all([
        fetchRedisConnectionsAndSSH(forceConns),
        redisApi.listRedisConnectionFolders().catch(() => ({})),
      ]);
      this.connections = data.connections;
      this.folders = folderMap;
      this.sshHosts = data.sshHosts;
      const nextRedis = data.connections;
      if (nextRedis.length === 0) {
        this.selectedId = '';
        this.resetTransientState();
      } else if (!nextRedis.some((c) => c.id === this.selectedId)) {
        this.selectConn(nextRedis[0].id);
      } else if (this.selectedId) {
        const cur = nextRedis.find((c) => c.id === this.selectedId);
        if (cur && cur.mode !== 'cluster') void this.loadKeyspaceDBs(cur.id);
        void this.loadConsoleHistory(this.selectedId);
      }
    } catch (err) {
      this.errMsg = String(err);
      this.onLog('redis', 'err', this.errMsg);
    } finally {
      this.loadingConns = false;
    }
  };

  testConn = async (c: RedisConnection) => {
    this.testingId = c.id;
    this.errMsg = '';
    try {
      const res = await redisApi.redisTestConnection(c.id);
      this.onLog('redis', 'ok', formatRedisTestSummary(c.label, res));
    } catch (err) {
      this.errMsg = `Test failed for "${c.label}": ${String(err)}`;
      this.onLog('redis', 'err', this.errMsg);
    } finally {
      this.testingId = '';
    }
  };

  confirmDeleteConn = async () => {
    const tgt = this.deleteConnTarget;
    this.deleteConnTarget = null;
    if (!tgt) return;
    try {
      await deleteRedisConnection(tgt.id);
      if (this.editingConn?.id === tgt.id) this.editingConn = null;
      if (this.selectedId === tgt.id) this.selectedId = '';
      this.onLog('redis', 'ok', `Deleted connection "${tgt.label}"`);
      await this.refresh(true);
    } catch (err) {
      this.errMsg = String(err);
      this.onLog('redis', 'err', this.errMsg);
    }
  };

  scan = async (append = false) => {
    if (!this.selectedId) return;
    const seq = ++this.scanSeq;
    if (append) this.loadingMore = true;
    else this.scanning = true;
    this.errMsg = '';
    try {
      const cursorTok = append ? this.nextCursorToken : '0';
      const res = await redisApi.redisScanCursor(this.selectedId, this.pattern.trim() || '*', cursorTok, 100);
      if (seq !== this.scanSeq) return;
      this.keys = append ? mergeScannedKeys(this.keys, res.keys) : res.keys;
      if (!append) this.selectedKeys = [];
      this.nextCursorToken = res.nextCursor ?? String(res.cursor ?? 0);
      this.hasScanned = true;
    } catch (err) {
      if (seq === this.scanSeq) this.errMsg = String(err);
    } finally {
      if (seq === this.scanSeq) this.scanning = this.loadingMore = false;
    }
  };

  inspect = async (k: string) => {
    if (!this.selectedId) return;
    const seq = ++this.inspectSeq;
    this.inspecting = true;
    this.errMsg = '';
    try {
      const res = await redisApi.redisGetKey(this.selectedId, k);
      if (seq !== this.inspectSeq) return;
      this.detail = res;
      this.inspectorTab = 'value';
    } catch (err) {
      if (seq === this.inspectSeq) this.errMsg = String(err);
    } finally {
      if (seq === this.inspectSeq) this.inspecting = false;
    }
  };

  runCliCall = async (fn: () => Promise<string>, connId?: string, saveCmd?: string) => {
    const seq = ++this.cliSeq;
    if (saveCmd) this.cliRunning = true;
    this.errMsg = '';
    try {
      const out = await fn();
      if (seq !== this.cliSeq || (connId && this.selectedId !== connId)) return;
      this.cliOut = out;
      if (saveCmd) {
        this.cliHistIdx = -1;
        if (connId) void this.loadConsoleHistory(connId);
        else if (this.cliHistory[0] !== saveCmd)
          this.cliHistory = [saveCmd, ...this.cliHistory].slice(0, MAX_CLI_HISTORY);
      }
    } catch (err) {
      if (seq === this.cliSeq && (!connId || this.selectedId === connId)) this.errMsg = String(err);
    } finally {
      if (saveCmd && seq === this.cliSeq) this.cliRunning = false;
    }
  };

  guardProdMutation = (
    title: string,
    message: string,
    confirmLabel: string,
    run: (confirmProd: boolean) => Promise<void>,
    includeReadOnly = false,
  ) => {
    if (!this.activeConn) return;
    if (isProdEnv(this.activeConn.env) && (includeReadOnly || !this.activeConn.readOnly)) {
      this.pendingProdAction = { title, message, confirmLabel, run: () => run(true) };
      return;
    }
    void run(false);
  };

  runMutateKey = async (connId: string, fn: () => Promise<unknown>, onDone?: () => Promise<void> | void) => {
    this.errMsg = '';
    try {
      await fn();
      if (this.selectedId === connId) await onDone?.();
    } catch (err) {
      if (this.selectedId === connId) this.errMsg = String(err);
    }
  };

  saveKeyEntry = () => {
    if (!this.activeConn || !this.editKeyName.trim()) return;
    const connId = this.activeConn.id;
    const keyName = this.editKeyName.trim();
    this.guardProdMutation(
      `Save key "${keyName}" on production?`,
      `Overwrite "${keyName}" on production Redis "${this.activeConn.label}"?`,
      'Save key',
      (cp) =>
        this.runMutateKey(
          connId,
          () => redisApi.redisSetKey(connId, keyName, this.editKeyValue, Number(this.editKeyTTL) || 0, cp),
          async () => {
            this.onLog('redis', 'ok', `Saved key "${keyName}"`);
            this.editKeyOpen = false;
            await this.scan(false);
            if (this.selectedId === connId) await this.inspect(keyName);
          },
        ),
    );
  };

  renameActiveKey = () => {
    const nextName = this.renameVal.trim();
    if (!this.activeConn || !this.detail || !nextName || nextName === this.detail.key) return;
    const connId = this.activeConn.id;
    const oldKey = this.detail.key;
    this.guardProdMutation(
      `Rename "${oldKey}" on production?`,
      `Rename "${oldKey}" to "${nextName}" on production Redis "${this.activeConn.label}"?`,
      'Rename key',
      (cp) =>
        this.runMutateKey(
          connId,
          () => redisApi.redisRenameKey(connId, oldKey, nextName, cp),
          async () => {
            this.onLog('redis', 'ok', `Renamed key to "${nextName}"`);
            this.renameVal = '';
            await this.scan(false);
            if (this.selectedId === connId) await this.inspect(nextName);
          },
        ),
    );
  };

  updateActiveTTL = () => {
    if (!this.activeConn || !this.detail || this.ttlVal.trim() === '') return;
    const secs = Number(this.ttlVal);
    if (!Number.isInteger(secs) || secs < -1) return void (this.errMsg = 'TTL must be -1 (persist) or >= 0 seconds.');
    const connId = this.activeConn.id;
    const targetKey = this.detail.key;
    this.guardProdMutation(
      'Update TTL on production?',
      `Set TTL for "${targetKey}" to ${secs}s on production Redis "${this.activeConn.label}"?`,
      'Set TTL',
      (cp) =>
        this.runMutateKey(
          connId,
          () => redisApi.redisSetTTL(connId, targetKey, secs, cp),
          async () => {
            this.onLog('redis', 'ok', `Updated TTL for "${targetKey}" to ${secs}s`);
            this.ttlVal = '';
            await this.inspect(targetKey);
          },
        ),
    );
  };

  requestRunCli = (explicit?: string) => {
    const cmd = (explicit ?? this.cliCmd).trim();
    if (!this.activeConn || !cmd || this.cliRunning) return;
    this.cliCmd = cmd;
    if (
      !this.activeConn.readOnly &&
      (this.activeConn.env === 'staging' || isProdEnv(this.activeConn.env)) &&
      isMutatingCommand(cmd)
    ) {
      this.pendingCliConfirm = { conn: this.activeConn, cmd };
      return;
    }
    void this.runCliCall(() => redisApi.redisExecConfirmed(this.activeConn!.id, cmd, false), this.activeConn.id, cmd);
  };

  handleCliKeydown = (e: KeyboardEvent) => {
    if (e.key === 'Enter' && !this.cliRunning) {
      e.preventDefault();
      this.requestRunCli();
    } else if (e.key === 'ArrowUp' && this.cliHistory.length > 0) {
      e.preventDefault();
      this.cliHistIdx = Math.min(this.cliHistory.length - 1, this.cliHistIdx + 1);
      this.cliCmd = this.cliHistory[this.cliHistIdx];
    } else if (e.key === 'ArrowDown' && this.cliHistIdx >= 0) {
      e.preventDefault();
      this.cliHistIdx = this.cliHistIdx - 1;
      this.cliCmd = this.cliHistIdx >= 0 ? this.cliHistory[this.cliHistIdx] : '';
    }
  };

  private deleteKeysBatch(targets: string[], clearSelected: boolean) {
    if (!this.activeConn || targets.length === 0) return;
    const connId = this.activeConn.id;
    const confirmProd = isProdEnv(this.activeConn.env) && !this.activeConn.readOnly;
    const drop = new Set(targets);
    void this.runMutateKey(
      connId,
      () => redisApi.redisDeleteKeys(connId, targets, confirmProd),
      () => {
        this.onLog(
          'redis',
          'ok',
          targets.length === 1 ? `Deleted key "${targets[0]}"` : `Deleted ${targets.length} keys`,
        );
        if (this.detail && drop.has(this.detail.key)) this.detail = null;
        this.keys = this.keys.filter((item) => !drop.has(item.key));
        this.selectedKeys = clearSelected ? [] : this.selectedKeys.filter((item) => !drop.has(item));
        if (clearSelected) void this.loadKeyspaceDBs(connId);
      },
    );
  }

  confirmDeleteSingleKey = () => {
    const k = this.pendingDeleteKey;
    this.pendingDeleteKey = null;
    if (k) this.deleteKeysBatch([k], false);
  };

  confirmBulkDelete = () => {
    const targets = this.pendingBulkDeleteKeys;
    this.pendingBulkDeleteKeys = [];
    this.deleteKeysBatch(targets, true);
  };

  handleSavedConn = async (saved: RedisConnection) => {
    this.editingConn = null;
    this.formOpen = false;
    this.onLog('redis', 'ok', `Saved Redis connection "${saved.label}"`);
    invalidateCache('redis:connections');
    this.selectConn(saved.id);
    await this.refresh(true);
  };

  loadServerInfo = () => {
    if (this.activeConn) void this.runCliCall(() => redisApi.redisInfo(this.activeConn!.id, ''), this.activeConn.id);
  };

  loadSlowLog = () => {
    if (this.activeConn) void this.runCliCall(() => fetchSlowLogFormatted(this.activeConn!.id), this.activeConn.id);
  };
}
