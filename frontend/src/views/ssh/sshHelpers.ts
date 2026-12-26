import type { UiMenuItem } from '../../components/ui';
import { isProdEnv } from '../../lib/prodEnv';
import type { SSHHost } from '../../lib/types';

export interface SessionTab {
  tabId: string;
  ptySeq: number;
  ptyMounted: boolean;
  hostId: string;
  label: string;
  env: string;
  mode: 'pty' | 'cmd';
  status: 'connecting' | 'connected' | 'error' | 'closed' | 'idle';
  cmdOut: string;
}

export interface ConfirmState {
  title: string;
  message: string;
  detail: string;
  confirmLabel: string;
  danger: boolean;
  run: () => void | Promise<void>;
}

export interface TofuModalState {
  challengeId: string;
  host: string;
  keyType: string;
  fp: string;
  authorized: boolean;
  tabId: string;
  pendingCmd: string;
  isPTY: boolean;
}

export interface TofuPayload {
  challengeId: string;
  host: string;
  keyType: string;
  fingerprint: string;
  authorized?: boolean;
}

export const MAX_SSH_TABS = 12;
export const MAX_CMD_OUTPUT_CHARS = 128 * 1024;
export const TOFU_SENTINEL = 'Host key verification required';

export function emptyHost(): SSHHost {
  return {
    id: '',
    label: '',
    host: '',
    port: 22,
    username: 'deploy',
    authType: 'key',
    keyPath: '',
    secretRef: '',
    jumpHostId: '',
    env: 'staging',
    folder: '',
    forwardAgent: false,
  };
}

export function connDotTone(state?: string): 'ok' | 'warn' | 'err' | 'idle' {
  if (state === 'connected') return 'ok';
  if (state === 'connecting') return 'warn';
  if (state === 'error') return 'err';
  return 'idle';
}

export function formatCmdOutput(raw: string): string {
  const body = raw || '(no output)';
  if (body.length <= MAX_CMD_OUTPUT_CHARS) return body;
  return `${body.slice(0, MAX_CMD_OUTPUT_CHARS)}\n\n…[output truncated at 128 KiB; ${body.length} chars received]`;
}

export function envShort(env: string): string {
  if (isProdEnv(env)) return 'prod';
  if (env === 'staging') return 'stg';
  return 'loc';
}

export function envBadgeClass(env: string): string {
  if (isProdEnv(env)) return 'red';
  if (env === 'staging') return 'warn';
  return 'ok';
}

export function currentPtySessionId(tab: SessionTab): string {
  return tab.ptySeq > 1 ? `${tab.tabId}-${tab.ptySeq}` : tab.tabId;
}

export function computeHostConnStateMap(
  tabs: SessionTab[],
): Map<string, 'connected' | 'connecting' | 'error' | 'idle'> {
  const map = new Map<string, 'connected' | 'connecting' | 'error' | 'idle'>();
  for (const t of tabs) {
    const cur = map.get(t.hostId);
    if (t.status === 'connected') {
      map.set(t.hostId, 'connected');
    } else if (t.status === 'connecting' && cur !== 'connected') {
      map.set(t.hostId, 'connecting');
    } else if (t.status === 'error' && cur !== 'connected' && cur !== 'connecting') {
      map.set(t.hostId, 'error');
    } else if (!cur) {
      map.set(t.hostId, 'idle');
    }
  }
  return map;
}

export function groupSshHosts(hosts: SSHHost[], search: string): Array<[string, SSHHost[]]> {
  const q = search.trim().toLowerCase();
  const filtered = hosts.filter(
    (h) =>
      !q ||
      h.label.toLowerCase().includes(q) ||
      h.host.toLowerCase().includes(q) ||
      h.username.toLowerCase().includes(q) ||
      (h.folder || '').toLowerCase().includes(q),
  );
  const map = new Map<string, SSHHost[]>();
  for (const h of filtered) {
    const grp = h.folder?.trim() || 'General';
    if (!map.has(grp)) map.set(grp, []);
    map.get(grp)!.push(h);
  }
  return Array.from(map.entries()).sort(([a], [b]) => a.localeCompare(b));
}

export function parseTofuError(msg: string): TofuPayload | null {
  const marker = 'TOFU_REQUIRED_JSON:';
  const idx = msg.indexOf(marker);
  if (idx < 0) return null;
  try {
    const parsed = JSON.parse(msg.slice(idx + marker.length).trim()) as Partial<TofuPayload>;
    if (
      typeof parsed.challengeId !== 'string' ||
      !parsed.challengeId ||
      typeof parsed.host !== 'string' ||
      !parsed.host ||
      typeof parsed.keyType !== 'string' ||
      typeof parsed.fingerprint !== 'string'
    ) {
      return null;
    }
    return {
      challengeId: parsed.challengeId,
      host: parsed.host,
      keyType: parsed.keyType,
      fingerprint: parsed.fingerprint,
      authorized: Boolean(parsed.authorized),
    };
  } catch {
    return null;
  }
}

export function buildSshToolbarMenuItems(opts: {
  hostsCount: number;
  activeHost: SSHHost | null;
  onImport: () => void;
  onKeygen: () => void;
  onMultiHost: () => void;
  onEditActive: (h: SSHHost) => void;
}): UiMenuItem[] {
  return [
    { id: 'import', label: 'Import ~/.ssh/config', icon: 'download', onSelect: opts.onImport },
    { id: 'keygen', label: 'Generate Ed25519 key…', icon: 'key', onSelect: opts.onKeygen },
    {
      id: 'multi-host',
      label: 'Run multi-host snippet…',
      icon: 'terminal',
      disabled: opts.hostsCount === 0,
      onSelect: opts.onMultiHost,
    },
    ...(opts.activeHost
      ? [
          { id: 'sep-host', kind: 'separator' as const },
          {
            id: 'edit-host',
            label: 'Edit active host…',
            icon: 'edit',
            onSelect: () => opts.activeHost && opts.onEditActive(opts.activeHost),
          },
        ]
      : []),
  ];
}

export function buildHostContextMenuItems(
  host: SSHHost,
  isDesktop: boolean,
  handlers: {
    onConnect: (h: SSHHost) => void;
    onCmd: (h: SSHHost) => void;
    onPopout: (h: SSHHost) => void;
    onEdit: (h: SSHHost) => void;
    onDuplicate: (h: SSHHost) => void;
    onDelete: (h: SSHHost) => void;
  },
): UiMenuItem[] {
  const items: UiMenuItem[] = [
    { id: 'connect', label: 'Connect (Shell)', icon: 'terminal', onSelect: () => handlers.onConnect(host) },
    { id: 'cmd', label: 'Open Cmd Runner', icon: 'code', onSelect: () => handlers.onCmd(host) },
  ];
  if (isDesktop) {
    items.push({
      id: 'popout',
      label: 'Open in new window',
      icon: 'external',
      onSelect: () => handlers.onPopout(host),
    });
  }
  items.push(
    { id: 'sep-1', kind: 'separator' },
    { id: 'edit', label: 'Edit host details…', icon: 'edit', onSelect: () => handlers.onEdit(host) },
    { id: 'dup', label: 'Duplicate host', icon: 'copy', onSelect: () => handlers.onDuplicate(host) },
    { id: 'sep-2', kind: 'separator' },
    { id: 'delete', label: 'Delete host', icon: 'trash', danger: true, onSelect: () => handlers.onDelete(host) },
  );
  return items;
}
