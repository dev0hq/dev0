import type { SFTPTransferProgress } from '../../lib/types';

const WINDOWS_RESERVED_RE = /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(\..*)?$/i;
const INVALID_WIN_CHARS_RE = new RegExp('[<>:"/\\\\|?*\\x00-\\x1f]', 'g'); // eslint-disable-line no-control-regex

export function sanitizeDownloadName(name: string): string {
  const parts = name.trim().split(/[/\\]/);
  const raw = parts[parts.length - 1] ?? '';
  const cleaned = raw.replace(INVALID_WIN_CHARS_RE, '_').replace(/[. ]+$/, '');
  if (!cleaned || cleaned === '.' || cleaned === '..') return 'download';
  if (WINDOWS_RESERVED_RE.test(cleaned)) return `_${cleaned}`;
  return cleaned;
}

export function parentLocalDir(localPath: string): string {
  const trimmed = localPath.replace(/[/\\]+$/, '');
  const idx = Math.max(trimmed.lastIndexOf('\\'), trimmed.lastIndexOf('/'));
  if (idx < 0) return trimmed;
  if (idx === 2 && trimmed[1] === ':') return `${trimmed.slice(0, 2)}\\`;
  if (idx === 0) return trimmed[0] ?? '/';
  return trimmed.slice(0, idx);
}

export function formatBytesCompact(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes >= 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${Math.round(bytes)} B`;
}

export function formatTransferSpeed(bytesPerSecond: number): string {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return '';
  return `${formatBytesCompact(bytesPerSecond)}/s`;
}

export function formatTransferEta(bytesDone: number, totalBytes: number, bytesPerSecond: number): string {
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0 || totalBytes <= 0 || bytesDone >= totalBytes) {
    return '';
  }
  const secs = Math.ceil((totalBytes - bytesDone) / bytesPerSecond);
  if (secs < 60) return `~${secs}s left`;
  const mins = Math.floor(secs / 60);
  const rem = secs % 60;
  return rem > 0 ? `~${mins}m ${rem}s left` : `~${mins}m left`;
}

export function isTerminalTransfer(status: string): boolean {
  return status === 'completed' || status === 'cancelled' || status === 'error';
}

export function upsertSftpTransfer(
  list: SFTPTransferProgress[],
  incoming: SFTPTransferProgress,
  maxRecentTerminal = 3,
): SFTPTransferProgress[] {
  const next = list.slice();
  const idx = next.findIndex((t) => t.transferId === incoming.transferId);
  if (idx >= 0) next[idx] = incoming;
  else next.unshift(incoming);

  const active = next.filter((t) => !isTerminalTransfer(t.status));
  const done = next.filter((t) => isTerminalTransfer(t.status)).slice(0, maxRecentTerminal);
  return [...active, ...done];
}

export interface TransferQueueSummary {
  total: number;
  active: number;
  queued: number;
  completed: number;
  failed: number;
  terminal: number;
}

export function summarizeTransferQueue(list: SFTPTransferProgress[]): TransferQueueSummary {
  let active = 0;
  let queued = 0;
  let completed = 0;
  let failed = 0;
  for (const t of list) {
    if (t.status === 'running' || t.status === 'starting') active++;
    else if (t.status === 'queued') queued++;
    else if (t.status === 'completed') completed++;
    else if (t.status === 'error' || t.status === 'cancelled') failed++;
  }
  const terminal = completed + failed;
  return { total: list.length, active, queued, completed, failed, terminal };
}

export function clearTerminalTransfers(list: SFTPTransferProgress[]): SFTPTransferProgress[] {
  return list.filter((t) => !isTerminalTransfer(t.status));
}

export function toggleSelectedPath(selected: string[], path: string): string[] {
  return selected.includes(path) ? selected.filter((p) => p !== path) : [...selected, path];
}
