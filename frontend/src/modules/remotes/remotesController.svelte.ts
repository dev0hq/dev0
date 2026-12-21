import type { SSHTunnelStatus } from '../../lib/types';
import {
  computeSpecSha256,
  isProdEnv,
  remotesApi,
  shortSha,
  type Devbox,
  type RemoteLogBatchEvent,
  type RemoteLogEndedEvent,
  type RemoteLogsResult,
  type RemoteStatusReport,
  type TrustStatus,
  type TunnelValidationResult,
} from './api';

export interface RemotesControllerDeps {
  pushLog: (source: string, level: string, message: string) => void;
}

export class RemotesController {
  devboxes = $state.raw<Devbox[]>([]);
  sshHosts = $state.raw<{ id: string; label: string; host: string; port: number }[]>([]);
  selectedId = $state('');
  filter = $state('');
  loading = $state(false);
  syncing = $state(false);
  loadErr = $state('');
  bannerErr = $state('');
  saving = $state(false);

  trustMap = $state<Record<string, TrustStatus>>({});
  shaMap = $state<Record<string, string>>({});
  reportMap = $state<Record<string, RemoteStatusReport>>({});
  tunnelMap = $state<Record<string, TunnelValidationResult>>({});
  activeTunnelsMap = $state<Record<string, SSHTunnelStatus[]>>({});
  checkingId = $state('');
  validatingId = $state('');
  startingTunnelsId = $state('');
  stoppingTunnelsId = $state('');
  busyService = $state('');

  formOpen = $state(false);
  editingBox = $state<Devbox | null>(null);
  trustTarget = $state<Devbox | null>(null);
  revokeTarget = $state<Devbox | null>(null);
  deleteTarget = $state<Devbox | null>(null);
  prodAction = $state<{ box: Devbox; service: string; action: 'start' | 'stop' | 'restart' } | null>(null);
  prodTunnelTarget = $state<{ box: Devbox; mode: 'validate' | 'start' } | null>(null);

  logsOpen = $state(false);
  logsService = $state('');
  logsLines = $state(200);
  logsLoading = $state(false);
  logsErr = $state('');
  logsResult = $state<RemoteLogsResult | null>(null);
  logsStreaming = $state(false);
  logsStreamId = $state('');
  logsStreamBusy = $state(false);

  private readonly deps: RemotesControllerDeps;

  constructor(deps: RemotesControllerDeps) {
    this.deps = deps;
  }

  readonly filtered = $derived.by(() => {
    const q = this.filter.trim().toLowerCase();
    if (!q) return this.devboxes;
    return this.devboxes.filter(
      (b) =>
        b.name.toLowerCase().includes(q) ||
        b.id.toLowerCase().includes(q) ||
        b.host.toLowerCase().includes(q) ||
        (b.env ?? '').toLowerCase().includes(q),
    );
  });

  readonly selected = $derived(this.devboxes.find((b) => b.id === this.selectedId) ?? null);

  refresh = async () => {
    this.loading = true;
    this.loadErr = '';
    this.bannerErr = '';
    try {
      const [boxesRes, hostsRes] = await Promise.allSettled([
        remotesApi.listRemotesWithTrust(),
        remotesApi.listSSHHosts(),
      ]);
      if (boxesRes.status === 'fulfilled') {
        const items = boxesRes.value;
        this.devboxes = items.map((i) => i.devbox);
        const nextTrust: Record<string, TrustStatus> = {};
        const nextSha: Record<string, string> = {};
        const nextActive: Record<string, SSHTunnelStatus[]> = {};
        for (const item of items) {
          nextTrust[item.devbox.id] = item.trust;
          nextSha[item.devbox.id] = item.trust.currentSha256 || (await computeSpecSha256(item.devbox));
          nextActive[item.devbox.id] = item.activeTunnels ?? [];
        }
        this.trustMap = nextTrust;
        this.shaMap = nextSha;
        this.activeTunnelsMap = nextActive;
        if (!this.selectedId || !this.devboxes.some((b) => b.id === this.selectedId)) {
          this.selectedId = this.devboxes[0]?.id ?? '';
        }
      } else {
        this.loadErr = String(boxesRes.reason);
        this.bannerErr = this.loadErr;
        this.deps.pushLog('remotes', 'err', this.loadErr);
      }
      if (hostsRes.status === 'fulfilled') {
        this.sshHosts = hostsRes.value.map((h) => ({ id: h.id, label: h.label, host: h.host, port: h.port }));
      }
    } finally {
      this.loading = false;
    }
  };

  handleSave = async (box: Devbox) => {
    this.saving = true;
    this.bannerErr = '';
    try {
      const saved = await remotesApi.saveRemote(box);
      const sha = await computeSpecSha256(saved);
      const prevTrust = this.trustMap[saved.id];
      if (prevTrust?.approvedSha256 && prevTrust.approvedSha256 !== sha) {
        this.trustMap = {
          ...this.trustMap,
          [saved.id]: {
            ...prevTrust,
            trusted: false,
            currentSha256: sha,
            reason: 'canonical spec changed since approval (drift detected)',
          },
        };
      }
      this.formOpen = false;
      this.editingBox = null;
      this.selectedId = saved.id;
      this.deps.pushLog('remotes', 'ok', `Saved remote devbox "${saved.name}"`);
      await this.refresh();
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.saving = false;
    }
  };

  confirmTrust = async () => {
    const box = this.trustTarget;
    this.trustTarget = null;
    if (!box) return;
    this.bannerErr = '';
    try {
      const rec = await remotesApi.trustRemote(box.id);
      this.trustMap = {
        ...this.trustMap,
        [box.id]: {
          id: box.id,
          trusted: true,
          currentSha256: rec.specSha256,
          approvedSha256: rec.specSha256,
          approvedAt: rec.approvedAt,
        },
      };
      this.deps.pushLog('remotes', 'ok', `Trusted "${box.name}" (${shortSha(rec.specSha256)})`);
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    }
  };

  confirmRevoke = async () => {
    const box = this.revokeTarget;
    this.revokeTarget = null;
    if (!box) return;
    this.bannerErr = '';
    try {
      await remotesApi.revokeRemoteTrust(box.id);
      this.trustMap = {
        ...this.trustMap,
        [box.id]: { id: box.id, trusted: false, currentSha256: this.shaMap[box.id], reason: 'trust revoked by user' },
      };
      this.deps.pushLog('remotes', 'info', `Revoked trust for "${box.name}"`);
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    }
  };

  confirmDelete = async () => {
    const box = this.deleteTarget;
    this.deleteTarget = null;
    if (!box) return;
    this.bannerErr = '';
    try {
      await remotesApi.deleteRemote(box.id);
      const nextTrust = { ...this.trustMap };
      delete nextTrust[box.id];
      const nextReports = { ...this.reportMap };
      delete nextReports[box.id];
      this.trustMap = nextTrust;
      this.reportMap = nextReports;
      if (this.selectedId === box.id) this.selectedId = '';
      this.deps.pushLog('remotes', 'info', `Deleted devbox "${box.name}"`);
      await this.refresh();
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    }
  };

  checkStatus = async (box: Devbox) => {
    this.checkingId = box.id;
    this.bannerErr = '';
    try {
      const report = await remotesApi.checkRemoteStatus(box.id);
      this.reportMap = { ...this.reportMap, [box.id]: report };
      if (report.trust) this.trustMap = { ...this.trustMap, [box.id]: report.trust };
      this.deps.pushLog('remotes', 'ok', `Checked status for "${box.name}" (${report.services.length} services)`);
    } catch (err) {
      const msg = String(err);
      this.bannerErr = msg;
      if (/trust|drift|pinned|approved/i.test(msg)) {
        this.trustMap = {
          ...this.trustMap,
          [box.id]: { id: box.id, trusted: false, currentSha256: this.shaMap[box.id], reason: msg },
        };
      }
      this.deps.pushLog('remotes', 'err', msg);
    } finally {
      this.checkingId = '';
    }
  };

  requestServiceAction = (box: Devbox, service: string, action: 'start' | 'stop' | 'restart') => {
    if (isProdEnv(box.env)) {
      this.prodAction = { box, service, action };
      return;
    }
    void this.runServiceAction(box, service, action, false);
  };

  runServiceAction = async (
    box: Devbox,
    service: string,
    action: 'start' | 'stop' | 'restart',
    confirmProd: boolean,
  ) => {
    this.busyService = service;
    this.bannerErr = '';
    try {
      const res = await remotesApi.controlRemoteService(box.id, service, action, confirmProd);
      this.deps.pushLog(
        'remotes',
        res.exitCode === 0 ? 'ok' : 'warn',
        `${action} ${service} on ${box.name} (exit ${res.exitCode})`,
      );
      await this.checkStatus(box);
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.busyService = '';
    }
  };

  fetchLogs = async (box: Devbox, service: string, lines: number) => {
    this.logsLoading = true;
    this.logsErr = '';
    try {
      this.logsResult = await remotesApi.getRemoteLogs(box.id, service, lines);
    } catch (err) {
      this.logsErr = String(err);
      this.deps.pushLog('remotes', 'err', this.logsErr);
    } finally {
      this.logsLoading = false;
    }
  };

  openLogs = (box: Devbox, service: string) => {
    if (this.logsStreamId) void this.stopLiveLogs();
    this.logsService = service;
    this.logsResult = null;
    this.logsErr = '';
    this.logsOpen = true;
    void this.fetchLogs(box, service, this.logsLines);
  };

  closeLogs = () => {
    this.logsOpen = false;
    if (this.logsStreamId) void this.stopLiveLogs();
  };

  toggleLiveLogs = async (box: Devbox, service: string) => {
    if (this.logsStreamBusy) return;
    if (this.logsStreaming && this.logsStreamId) {
      await this.stopLiveLogs();
      return;
    }
    this.logsStreamBusy = true;
    this.logsErr = '';
    try {
      const info = await remotesApi.streamRemoteLogs(box.id, service, this.logsLines);
      this.logsStreamId = info.streamId;
      this.logsStreaming = true;
      if (!this.logsResult) {
        this.logsResult = {
          id: box.id,
          service,
          supervisor: box.supervisor,
          lines: [],
          truncated: false,
          exitCode: 0,
          durationMs: 0,
        };
      }
      this.deps.pushLog('remotes', 'info', `Live log stream started (${info.source})`);
    } catch (err) {
      this.logsErr = String(err);
      this.deps.pushLog('remotes', 'err', this.logsErr);
    } finally {
      this.logsStreamBusy = false;
    }
  };

  stopLiveLogs = async () => {
    const id = this.logsStreamId;
    this.logsStreaming = false;
    this.logsStreamId = '';
    if (!id) return;
    try {
      await remotesApi.stopRemoteLogStream(id);
    } catch (err) {
      this.deps.pushLog('remotes', 'warn', String(err));
    }
  };

  applyLogBatch = (ev: RemoteLogBatchEvent) => {
    if (!this.logsOpen || !this.logsStreamId || ev.streamId !== this.logsStreamId) return;
    const prev = this.logsResult;
    const merged = [...(prev?.lines ?? []), ...(ev.lines ?? [])];
    const capped = merged.length > 2000 ? merged.slice(merged.length - 2000) : merged;
    this.logsResult = {
      id: prev?.id ?? ev.devboxId,
      service: prev?.service ?? ev.service,
      supervisor: prev?.supervisor ?? this.selected?.supervisor ?? 'systemd',
      lines: capped,
      truncated: Boolean(prev?.truncated) || merged.length > 2000,
      exitCode: prev?.exitCode ?? 0,
      durationMs: prev?.durationMs ?? 0,
    };
  };

  applyLogEnded = (ev: RemoteLogEndedEvent) => {
    if (!this.logsStreamId || ev.streamId !== this.logsStreamId) return;
    this.logsStreaming = false;
    this.logsStreamId = '';
    if (ev.error) this.logsErr = ev.error;
  };

  requestValidateTunnels = (box: Devbox) => {
    if (isProdEnv(box.env)) {
      this.prodTunnelTarget = { box, mode: 'validate' };
      return;
    }
    void this.runValidateTunnels(box, false);
  };

  requestStartTunnels = (box: Devbox) => {
    if (isProdEnv(box.env)) {
      this.prodTunnelTarget = { box, mode: 'start' };
      return;
    }
    void this.runStartTunnels(box, false);
  };

  runValidateTunnels = async (box: Devbox, confirmProd: boolean) => {
    this.validatingId = box.id;
    this.bannerErr = '';
    try {
      const res = await remotesApi.validateRemoteTunnels(box.id, confirmProd);
      this.tunnelMap = { ...this.tunnelMap, [box.id]: res };
      this.deps.pushLog(
        'remotes',
        res.valid ? 'ok' : 'warn',
        `Tunnels for ${box.name}: ${res.valid ? 'valid' : `${res.errors.length} issue(s)`}`,
      );
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.validatingId = '';
    }
  };

  runStartTunnels = async (box: Devbox, confirmProd: boolean) => {
    this.startingTunnelsId = box.id;
    this.bannerErr = '';
    try {
      const started = await remotesApi.startRemoteTunnels(box.id, confirmProd);
      this.activeTunnelsMap = { ...this.activeTunnelsMap, [box.id]: started };
      this.deps.pushLog('remotes', 'ok', `Started ${started.length} tunnel(s) for "${box.name}"`);
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.startingTunnelsId = '';
    }
  };

  runStopTunnels = async (box: Devbox) => {
    this.stoppingTunnelsId = box.id;
    this.bannerErr = '';
    try {
      const stopped = await remotesApi.stopRemoteTunnels(box.id);
      this.activeTunnelsMap = { ...this.activeTunnelsMap, [box.id]: [] };
      this.deps.pushLog('remotes', 'info', `Stopped ${stopped} tunnel(s) for "${box.name}"`);
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.stoppingTunnelsId = '';
    }
  };

  syncWorkspaces = async () => {
    this.syncing = true;
    this.bannerErr = '';
    try {
      const res = await remotesApi.syncWorkspaceRemotes('');
      if (res.errors.length > 0) {
        this.bannerErr = res.errors.join('; ');
      }
      if (res.synced.length > 0) {
        this.deps.pushLog(
          'remotes',
          'ok',
          `Synced ${res.synced.length} remote devbox(es) from workspaces (approve trust before running actions)`,
        );
        await this.refresh();
      } else if (res.errors.length === 0) {
        this.deps.pushLog('remotes', 'info', 'No new or changed workspace remote specs found');
      }
    } catch (err) {
      this.bannerErr = String(err);
      this.deps.pushLog('remotes', 'err', this.bannerErr);
    } finally {
      this.syncing = false;
    }
  };

  applyLiveTunnels = (list: SSHTunnelStatus[]) => {
    const next: Record<string, SSHTunnelStatus[]> = {};
    for (const box of this.devboxes) {
      const prefix = `remote:${box.id}:`;
      next[box.id] = list.filter((t) => t.id.startsWith(prefix) && t.active);
    }
    this.activeTunnelsMap = next;
  };
}
