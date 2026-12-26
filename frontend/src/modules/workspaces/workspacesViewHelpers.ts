import type { Site } from '../../lib/types';
import type { WorkspaceInspection } from './api';
import { shortDirLabel } from './workspacesHelpers';
import type { WorkspaceRailEntry } from './WorkspacesSitePicker.svelte';

export function buildWorkspaceRailEntries(localSites: Site[], recentDirs: string[]): WorkspaceRailEntry[] {
  const out: WorkspaceRailEntry[] = [];
  const seen = new Set<string>();
  for (const s of localSites) {
    const key = s.path.trim().toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push({ path: s.path, label: s.domain || s.name, subtitle: s.path, isSite: true });
  }
  for (const dir of recentDirs) {
    const key = dir.trim().toLowerCase();
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push({ path: dir, label: shortDirLabel(dir), subtitle: dir, isSite: false });
  }
  return out;
}

export function getTrustHookEntries(inspection: WorkspaceInspection | null): [string, string][] {
  const hooks = inspection?.manifest?.hooks;
  if (!hooks) return [];
  return Object.entries(hooks).filter(([, cmd]) => Boolean(cmd?.trim())) as [string, string][];
}

export function nextRailDirForArrowKey(
  railEntries: WorkspaceRailEntry[],
  currentDir: string,
  key: 'ArrowDown' | 'ArrowUp',
): string | null {
  if (railEntries.length === 0) return null;
  const idx = railEntries.findIndex((r) => r.path.toLowerCase() === currentDir.trim().toLowerCase());
  const step = key === 'ArrowDown' ? 1 : -1;
  const nextIdx =
    idx < 0 ? (step > 0 ? 0 : railEntries.length - 1) : (idx + step + railEntries.length) % railEntries.length;
  return railEntries[nextIdx]?.path ?? null;
}
