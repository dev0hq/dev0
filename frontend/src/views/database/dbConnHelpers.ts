import { loadPref } from '../../lib/ui';
import type { BackupInfo, DBConnection } from '../../lib/types';
import type { ActivityLogEntryInput } from './dbActivityLogStore.svelte';
import type { ConnGroupMode } from './dbConnGrouping';

export type ObjectKindFilter = 'all' | 'table' | 'view' | 'trigger' | 'routine' | 'event';

export interface DbConnStoreCallbacks {
  onLog: (source: string, level: string, message: string) => void;
  getIsPopout: () => boolean;
  getInitialTargetId: () => string;
  onBackupsLoaded: (backups: BackupInfo[]) => void;
  onResetForConnSwitch: (id: string) => void;
  onSelectTablePreview: (connId: string, tbl: string) => Promise<void>;
  onError: (msg: string) => void;
  onDatabaseSelected?: (connId: string, dbName: string) => void;
  onLogActivity?: (entry: ActivityLogEntryInput) => void;
}

export function loadPinnedDbs(): Record<string, boolean> {
  try {
    const raw = JSON.parse(loadPref('dbPinnedDatabases', '[]')) as unknown;
    const out: Record<string, boolean> = {};
    const keys = Array.isArray(raw)
      ? raw
      : raw && typeof raw === 'object'
        ? Object.keys(raw).filter((k) => Boolean((raw as Record<string, unknown>)[k]))
        : [];
    for (const k of keys) if (typeof k === 'string') out[k] = true;
    return out;
  } catch {
    return {};
  }
}

export function validateConnForm(form: DBConnection): string {
  if (!form.label.trim()) return 'Enter a connection label.';
  if (form.engine === 'sqlite') {
    return form.filePath.trim() ? '' : 'Select or enter a SQLite file path.';
  }
  if (!form.host.trim()) return 'Enter a database host.';
  const p = Number(form.port);
  if (!Number.isInteger(p) || p < 1 || p > 65535) return 'Enter a valid port (1–65535).';
  if (!form.username.trim()) return 'Enter a username.';
  return '';
}

export function loadConnGroupMode(): ConnGroupMode {
  const raw = loadPref('dbConnGroupMode', 'folder');
  return raw === 'folder' || raw === 'env' || raw === 'flat' ? raw : 'folder';
}

export function loadCollapsedGroups(): Record<string, boolean> {
  try {
    const raw = JSON.parse(loadPref('dbConnCollapsedGroups', '{}')) as unknown;
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
    const out: Record<string, boolean> = {};
    for (const [k, v] of Object.entries(raw as Record<string, unknown>)) {
      if (v) out[k] = true;
    }
    return out;
  } catch {
    return {};
  }
}

export function buildConnPayload(form: DBConnection, editingId: string): DBConnection {
  return {
    ...form,
    id: editingId || '',
    label: form.label.trim(),
    folder: (form.folder ?? '').trim(),
    host: form.host.trim(),
    port: Number(form.port) || 0,
    username: form.username.trim(),
    databaseName: form.databaseName.trim(),
    filePath: form.filePath.trim(),
    readOnly: Boolean(form.readOnly),
    tlsMode: form.engine === 'sqlite' ? '' : form.tlsMode || '',
  };
}
