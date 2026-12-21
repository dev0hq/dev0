import type { UiSelectItem } from '../../components/ui';
import type { SFTPEntry } from '../../lib/types';

export const envGuardItems: UiSelectItem[] = [
  { value: 'confirm-prod', label: 'Confirm on production' },
  { value: 'none', label: 'No extra snippet guard' },
];

export function connTone(state: string): 'ok' | 'warn' | 'err' | 'idle' {
  if (state === 'connected') return 'ok';
  if (state === 'connecting') return 'warn';
  if (state === 'error') return 'err';
  return 'idle';
}

const SETTINGS_EXTS = new Set(['json', 'yaml', 'yml', 'toml', 'xml', 'ini', 'conf', 'cfg', 'env']);
const CODE_EXTS = new Set([
  'php',
  'js',
  'mjs',
  'ts',
  'jsx',
  'tsx',
  'go',
  'py',
  'rb',
  'rs',
  'sh',
  'bash',
  'zsh',
  'html',
  'css',
  'scss',
  'svelte',
  'vue',
  'c',
  'h',
  'java',
]);
const DB_EXTS = new Set(['sql', 'db', 'sqlite', 'sqlite3']);
const IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'svg', 'webp', 'ico', 'bmp']);
const ARCHIVE_EXTS = new Set(['zip', 'tar', 'gz', 'tgz', 'bz2', 'xz', '7z', 'rar']);
const DOC_EXTS = new Set(['md', 'txt', 'log', 'csv', 'pdf']);

export function fileIconKind(
  entry: SFTPEntry,
): 'folder' | 'code' | 'settings' | 'database' | 'image' | 'archive' | 'doc' | 'file' {
  if (entry.isDir) return 'folder';
  const lower = entry.name.toLowerCase();
  const dot = lower.lastIndexOf('.');
  const ext = dot >= 0 ? lower.slice(dot + 1) : '';
  if (lower.startsWith('.env') || lower === '.htaccess' || lower === '.gitignore' || SETTINGS_EXTS.has(ext)) {
    return 'settings';
  }
  if (CODE_EXTS.has(ext)) return 'code';
  if (DB_EXTS.has(ext)) return 'database';
  if (IMAGE_EXTS.has(ext)) return 'image';
  if (ARCHIVE_EXTS.has(ext)) return 'archive';
  if (DOC_EXTS.has(ext)) return 'doc';
  return 'file';
}

export function formatSftpSize(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${bytes} B`;
}
