import { loadPref, savePref } from '../../lib/ui';

export const SHA256_RE = /^[a-fA-F0-9]{64}$/;

export function loadRecentWorkspaceDirs(): string[] {
  try {
    const parsed: unknown = JSON.parse(loadPref('workspacesRecentDirs', '[]'));
    return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
  } catch {
    return [];
  }
}

export function rememberWorkspaceDir(current: string[], dir: string): string[] {
  const trimmed = dir.trim();
  if (!trimmed) return current;
  savePref('workspacesLastDir', trimmed);
  const next = [trimmed, ...current.filter((d) => d.toLowerCase() !== trimmed.toLowerCase())].slice(0, 8);
  savePref('workspacesRecentDirs', JSON.stringify(next));
  return next;
}

export function shortDirLabel(dir: string): string {
  return dir.split(/[\\/]/).filter(Boolean).pop() ?? dir;
}

export function sanitizeBundleBaseName(name: string): string {
  const cleaned = name
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9._-]+/g, '-')
    .replace(/^-+|-+$/g, '');
  return cleaned || 'team';
}

export function resolveBundleOutputPath(outDir: string, fileName: string): string {
  const dir = outDir.trim().replace(/[\\/]+$/, '');
  const rawName = fileName.trim();
  if (!dir || !rawName) return '';
  const safeName = rawName.toLowerCase().endsWith('.dev0.bundle') ? rawName : `${rawName}.dev0.bundle`;
  const sep = dir.includes('\\') && !dir.includes('/') ? '\\' : '/';
  return `${dir}${sep}${safeName}`;
}
