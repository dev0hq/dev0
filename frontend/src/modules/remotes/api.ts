import * as wailsRemotes from '../../../bindings/github.com/dev0hq/dev0/internal/app/remotesapi';
import * as wailsSSH from '../../../bindings/github.com/dev0hq/dev0/internal/app/sshapi';
import type * as wapp from '../../../bindings/github.com/dev0hq/dev0/internal/app/models';
import type * as wremote from '../../../bindings/github.com/dev0hq/dev0/internal/remote/models';
import type { SSHHost, SSHTunnelStatus } from '../../lib/types';
import { invoke } from '../../lib/invoke';

export type Devbox = wremote.Devbox & {
  schemaVersion?: number;
  sshHostFingerprint?: string;
};
export interface TunneledEndpoint {
  devboxId: string;
  devboxName: string;
  env: string;
  tunnelName?: string;
  kind: 'postgres' | 'mysql' | 'redis' | 'http' | 'tcp' | string;
  localAddr: string;
  localPort: number;
  remoteHost: string;
  remotePort: number;
  active: boolean;
}
export type TunnelSpec = wremote.TunnelSpec;
export type TrustRecord = wremote.TrustRecord;
export type TrustStatus = wremote.TrustStatus;
export type RemoteService = wremote.RemoteService;
export type TunnelValidationResult = wremote.TunnelValidationResult;
export type RemoteStatusReport = wapp.RemoteStatusReport;
export type RemoteServiceActionResult = wapp.RemoteServiceActionResult;
export type RemoteLogsResult = wapp.RemoteLogsResult;
export interface RemoteWithTrust {
  devbox: Devbox;
  trust: TrustStatus;
  activeTunnels: SSHTunnelStatus[];
}
export interface RemoteLogStreamInfo {
  streamId: string;
  devboxId: string;
  service: string;
  source: string;
  active: boolean;
}
export interface RemoteLogBatchEvent {
  streamId: string;
  devboxId: string;
  service: string;
  source: string;
  lines: string[];
}
export interface RemoteLogEndedEvent {
  streamId: string;
  devboxId: string;
  service: string;
  source: string;
  error?: string;
}
export interface RemoteSyncResult {
  synced: Devbox[];
  skipped: string[];
  errors: string[];
}

export const DEVBOX_ID_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$/;
export const SERVICE_NAME_RE = /^[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,127}$/;

export function isProdEnv(env?: string): boolean {
  const low = (env ?? '').trim().toLowerCase();
  return low === 'prod' || low === 'production';
}

export function shortSha(sha?: string): string {
  if (!sha) return '—';
  return sha.length > 16 ? `${sha.slice(0, 12)}…${sha.slice(-4)}` : sha;
}

export function isLoopbackBind(addr?: string): boolean {
  const a = (addr ?? '').trim().toLowerCase();
  if (!a) return true;
  if (a === 'localhost' || a === '127.0.0.1' || a === '::1' || a === '[::1]') return true;
  if (/^127(?:\.\d{1,3}){3}$/.test(a)) {
    return a.split('.').every((oct) => {
      const n = Number(oct);
      return Number.isInteger(n) && n >= 0 && n <= 255;
    });
  }
  return false;
}

function canonicalLoopbackKey(addr: string | undefined, port: number): string {
  let norm = (addr ?? '').trim().toLowerCase();
  if (!norm || norm === 'localhost') norm = '127.0.0.1';
  norm = norm.replace(/^\[|\]$/g, '');
  return `${norm}:${port}`;
}

export function canonicalTunnels(tunnels: TunnelSpec[]): string {
  return [...(tunnels ?? [])]
    .map((t) => {
      const bind = (t.bindAddr ?? '').trim() || '127.0.0.1';
      const rHost = (t.remoteHost ?? '').trim() || '127.0.0.1';
      return `${bind}:${t.localPort}->${rHost}:${t.remotePort}`;
    })
    .sort()
    .join(',');
}

export function canonicalSpec(box: Devbox): string {
  const sshHostId = (box.sshHostId ?? '').trim();
  const fp = (box.sshHostFingerprint ?? '').trim();
  const host = (box.host ?? '').trim().toLowerCase();
  const user = (box.user ?? '').trim();
  const sup = (box.supervisor ?? 'systemd').trim().toLowerCase();
  const services = [...new Set((box.services ?? []).map((s) => s.trim()).filter(Boolean))].sort().join(',');
  return `v4:${sshHostId}:${fp}:${host}:${box.port}:${user}:${sup}:${services}:${canonicalTunnels(box.tunnels ?? [])}`;
}

export async function computeSpecSha256(box: Devbox): Promise<string> {
  const spec = canonicalSpec(box);
  if (typeof crypto !== 'undefined' && crypto.subtle) {
    const data = new TextEncoder().encode(spec);
    const digest = await crypto.subtle.digest('SHA-256', data);
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  }
  let hash = 2166136261;
  for (let i = 0; i < spec.length; i++) {
    hash ^= spec.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return (hash >>> 0).toString(16).padStart(8, '0').repeat(8);
}

export function validateTunnelsLocal(
  tunnels: TunnelSpec[],
  env: string | undefined,
  confirmProd: boolean,
): TunnelValidationResult {
  const errors: string[] = [];
  const warnings: string[] = [];
  const conflicts: string[] = [];
  const normalized: TunnelSpec[] = [];
  const used = new Map<string, number>();

  tunnels.forEach((raw, i) => {
    const bindAddr = (raw.bindAddr ?? '').trim() || '127.0.0.1';
    const remoteHost = (raw.remoteHost ?? '').trim() || '127.0.0.1';
    if (!isLoopbackBind(bindAddr)) {
      errors.push(`tunnel[${i}]: bind address "${bindAddr}" must be loopback-only (127.0.0.1, ::1, or localhost)`);
      return;
    }
    if (!Number.isInteger(raw.localPort) || raw.localPort < 1 || raw.localPort > 65535) {
      errors.push(`tunnel[${i}]: local port ${raw.localPort} out of range (1-65535)`);
      return;
    }
    if (!Number.isInteger(raw.remotePort) || raw.remotePort < 1 || raw.remotePort > 65535) {
      errors.push(`tunnel[${i}]: remote port ${raw.remotePort} out of range (1-65535)`);
      return;
    }
    const key = canonicalLoopbackKey(bindAddr, raw.localPort);
    const prev = used.get(key);
    if (prev !== undefined) {
      const msg = `local endpoint ${key} conflicts between tunnel[${prev}] and tunnel[${i}]`;
      conflicts.push(msg);
      errors.push(msg);
    } else {
      used.set(key, i);
    }
    normalized.push({
      name: (raw.name ?? '').trim(),
      bindAddr,
      localPort: raw.localPort,
      remoteHost,
      remotePort: raw.remotePort,
    });
  });

  const requiresProdConfirm = isProdEnv(env) && !confirmProd;
  if (requiresProdConfirm) {
    errors.push(`production environment "${env}" requires explicit confirmProd=true`);
  }

  return {
    valid: errors.length === 0,
    errors,
    warnings,
    conflicts,
    requiresProdConfirm,
    normalized,
  };
}

// Browser-preview in-memory store (desktop runtime always calls Wails RPC).
const previewDevboxes = new Map<string, Devbox>();
const previewTrust = new Map<string, TrustRecord>();

function previewCheckTrust(box: Devbox, currentSha256: string): TrustStatus {
  const rec = previewTrust.get(box.id);
  if (!rec) {
    return { id: box.id, trusted: false, reason: 'devbox is not yet trusted', currentSha256 };
  }
  if (rec.specSha256 !== currentSha256) {
    return {
      id: box.id,
      trusted: false,
      reason: 'canonical spec changed since approval (drift detected)',
      currentSha256,
      approvedSha256: rec.specSha256,
      approvedAt: rec.approvedAt,
    };
  }
  return {
    id: box.id,
    trusted: true,
    currentSha256,
    approvedSha256: rec.specSha256,
    approvedAt: rec.approvedAt,
  };
}

export const remotesApi = {
  listSSHHosts: () =>
    invoke<Pick<SSHHost, 'id' | 'label' | 'host' | 'port'>[]>(
      'SSHAPI',
      'ListSSHHosts',
      () => wailsSSH.ListSSHHosts(),
      () => [],
    ),
  listRemotes: () =>
    invoke<Devbox[]>(
      'RemotesAPI',
      'ListRemotes',
      () => wailsRemotes.ListRemotes(),
      () => Array.from(previewDevboxes.values()).sort((a, b) => a.name.localeCompare(b.name)),
    ),
  listRemotesWithTrust: () =>
    invoke<RemoteWithTrust[]>(
      'RemotesAPI',
      'ListRemotesWithTrust',
      () => wailsRemotes.ListRemotesWithTrust(),
      async () => {
        const boxes = Array.from(previewDevboxes.values()).sort((a, b) => a.name.localeCompare(b.name));
        const out: RemoteWithTrust[] = [];
        for (const box of boxes) {
          const sha = await computeSpecSha256(box);
          out.push({ devbox: box, trust: previewCheckTrust(box, sha), activeTunnels: [] });
        }
        return out;
      },
    ),
  saveRemote: (box: Devbox) =>
    invoke<Devbox>(
      'RemotesAPI',
      'SaveRemote',
      () => wailsRemotes.SaveRemote(box as wremote.Devbox),
      () => {
        const clean: Devbox = {
          ...structuredClone(box),
          id: box.id.trim(),
          name: box.name.trim(),
          host: box.host.trim().toLowerCase(),
          user: box.user.trim(),
          env: (box.env ?? 'dev').trim(),
          supervisor: (box.supervisor ?? 'systemd').trim().toLowerCase(),
          services: [...new Set((box.services ?? []).map((s) => s.trim()).filter(Boolean))].sort(),
          tunnels: (box.tunnels ?? []).map((t) => ({
            ...t,
            bindAddr: (t.bindAddr ?? '').trim() || '127.0.0.1',
            remoteHost: (t.remoteHost ?? '').trim() || '127.0.0.1',
          })),
          updatedAt: new Date().toISOString(),
        };
        previewDevboxes.set(clean.id, clean);
        return clean;
      },
    ),
  deleteRemote: (id: string) =>
    invoke<void>(
      'RemotesAPI',
      'DeleteRemote',
      () => wailsRemotes.DeleteRemote(id),
      () => {
        previewDevboxes.delete(id);
        previewTrust.delete(id);
      },
    ),
  trustRemote: (id: string) =>
    invoke<TrustRecord>(
      'RemotesAPI',
      'TrustRemote',
      () => wailsRemotes.TrustRemote(id),
      async () => {
        const box = previewDevboxes.get(id);
        if (!box) throw new Error(`remote devbox "${id}" not found`);
        const rec: TrustRecord = {
          id,
          specSha256: await computeSpecSha256(box),
          approvedAt: new Date().toISOString(),
        };
        previewTrust.set(id, rec);
        return rec;
      },
    ),
  revokeRemoteTrust: (id: string) =>
    invoke<void>(
      'RemotesAPI',
      'RevokeRemoteTrust',
      () => wailsRemotes.RevokeRemoteTrust(id),
      () => {
        previewTrust.delete(id);
      },
    ),
  checkRemoteStatus: (id: string) =>
    invoke<RemoteStatusReport>(
      'RemotesAPI',
      'CheckRemoteStatus',
      () => wailsRemotes.CheckRemoteStatus(id),
      async () => {
        const box = previewDevboxes.get(id);
        if (!box) throw new Error(`remote devbox "${id}" not found`);
        const sha = await computeSpecSha256(box);
        const trust = previewCheckTrust(box, sha);
        if (!trust.trusted) {
          throw new Error(trust.reason || 'devbox is not trusted');
        }
        return {
          id: box.id,
          name: box.name,
          host: box.host,
          port: box.port,
          user: box.user,
          env: box.env ?? 'dev',
          supervisor: box.supervisor,
          trust,
          services: (box.services ?? []).map((name) => ({
            name,
            state: 'unknown',
            subState: 'preview',
            supervisor: box.supervisor,
          })),
          exitCode: 0,
          durationMs: 0,
          output: 'Browser preview mode: SSH execution requires desktop runtime.',
        };
      },
    ),
  controlRemoteService: (id: string, service: string, action: string, confirmProd: boolean) =>
    invoke<RemoteServiceActionResult>('RemotesAPI', 'ControlRemoteService', () =>
      wailsRemotes.ControlRemoteService(id, service, action, confirmProd),
    ),
  getRemoteLogs: (id: string, service: string, lines: number) =>
    invoke<RemoteLogsResult>('RemotesAPI', 'GetRemoteLogs', () => wailsRemotes.GetRemoteLogs(id, service, lines)),
  streamRemoteLogs: (id: string, service: string, lines: number) =>
    invoke<RemoteLogStreamInfo>('RemotesAPI', 'StreamRemoteLogs', () =>
      wailsRemotes.StreamRemoteLogs(id, service, lines),
    ),
  stopRemoteLogStream: (streamId: string) =>
    invoke<void>(
      'RemotesAPI',
      'StopRemoteLogStream',
      () => wailsRemotes.StopRemoteLogStream(streamId),
      () => undefined,
    ),
  listRemoteLogStreams: () =>
    invoke<RemoteLogStreamInfo[]>(
      'RemotesAPI',
      'ListRemoteLogStreams',
      () => wailsRemotes.ListRemoteLogStreams(),
      () => [],
    ),
  validateRemoteTunnels: (id: string, confirmProd: boolean) =>
    invoke<TunnelValidationResult>(
      'RemotesAPI',
      'ValidateRemoteTunnels',
      () => wailsRemotes.ValidateRemoteTunnels(id, confirmProd),
      () => {
        const box = previewDevboxes.get(id);
        if (!box) throw new Error(`remote devbox "${id}" not found`);
        return validateTunnelsLocal(box.tunnels ?? [], box.env, confirmProd);
      },
    ),
  startRemoteTunnels: (id: string, confirmProd: boolean) =>
    invoke<SSHTunnelStatus[]>('RemotesAPI', 'StartRemoteTunnels', () =>
      wailsRemotes.StartRemoteTunnels(id, confirmProd),
    ),
  stopRemoteTunnels: (id: string) =>
    invoke<number>('RemotesAPI', 'StopRemoteTunnels', () => wailsRemotes.StopRemoteTunnels(id)),
  syncWorkspaceRemotes: (projectDir = '') =>
    invoke<RemoteSyncResult>(
      'RemotesAPI',
      'SyncWorkspaceRemotes',
      () => wailsRemotes.SyncWorkspaceRemotes(projectDir),
      () => ({ synced: [], skipped: [], errors: [] }),
    ),
  listActiveTunneledEndpoints: () =>
    invoke<TunneledEndpoint[]>(
      'RemotesAPI',
      'ListActiveTunneledEndpoints',
      () => {
        const api = wailsRemotes as unknown as {
          ListActiveTunneledEndpoints?: () => Promise<TunneledEndpoint[]>;
        };
        return api.ListActiveTunneledEndpoints ? api.ListActiveTunneledEndpoints() : Promise.resolve([]);
      },
      () => [],
    ),
  autoStartRemoteTunnels: () =>
    invoke<SSHTunnelStatus[]>(
      'RemotesAPI',
      'AutoStartRemoteTunnels',
      () => {
        const api = wailsRemotes as unknown as {
          AutoStartRemoteTunnels?: () => Promise<SSHTunnelStatus[]>;
        };
        return api.AutoStartRemoteTunnels ? api.AutoStartRemoteTunnels() : Promise.resolve([]);
      },
      () => [],
    ),
};
