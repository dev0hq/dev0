const MAX_SAVED_TABS = 12;

export interface SavedTerminalTab {
  workDir: string;
  shell: string;
  title: string;
  customTitle?: boolean;
}

export interface SavedTerminalLayout {
  tabs: SavedTerminalTab[];
  activeIdx: number;
  splitMode: 'none' | 'horizontal' | 'vertical';
  secondaryIdx: number;
}

export const SPLIT_MIN = 180;
export const SPLIT_DEFAULT_H = 420;
export const SPLIT_DEFAULT_V = 260;

export function clampSplitSize(val: number, total?: number): number {
  const maxAllowed = total && total > SPLIT_MIN * 2 ? total - SPLIT_MIN : Math.max(SPLIT_MIN, val);
  return Math.round(Math.max(SPLIT_MIN, Math.min(maxAllowed, val)));
}

export function terminalLayoutStorageKey(workspaceKey?: string): string {
  const raw = (workspaceKey || '').trim().toLowerCase();
  const safe = raw ? raw.replace(/[^a-z0-9._-]+/g, '_').slice(0, 96) : 'default';
  return `dev0-term-layout:${safe || 'default'}`;
}

export function loadTerminalLayout(
  workspaceKey?: string,
  storage?: Pick<Storage, 'getItem'>,
): SavedTerminalLayout | null {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : null);
  if (!store) return null;
  try {
    const raw = store.getItem(terminalLayoutStorageKey(workspaceKey));
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<SavedTerminalLayout>;
    if (!Array.isArray(parsed.tabs) || parsed.tabs.length === 0) return null;
    const tabs: SavedTerminalTab[] = [];
    for (const item of parsed.tabs.slice(0, MAX_SAVED_TABS)) {
      if (!item || typeof item !== 'object') continue;
      const workDir = typeof item.workDir === 'string' && item.workDir.trim() ? item.workDir.trim() : '.';
      const shell = typeof item.shell === 'string' && item.shell.trim() ? item.shell.trim() : '';
      const title = typeof item.title === 'string' && item.title.trim() ? item.title.trim().slice(0, 80) : '';
      if (!title && !workDir) continue;
      tabs.push({ workDir, shell, title, customTitle: Boolean(item.customTitle) });
    }
    if (tabs.length === 0) return null;
    const splitMode = parsed.splitMode === 'horizontal' || parsed.splitMode === 'vertical' ? parsed.splitMode : 'none';
    const activeIdx =
      typeof parsed.activeIdx === 'number' && parsed.activeIdx >= 0 && parsed.activeIdx < tabs.length
        ? parsed.activeIdx
        : 0;
    const secondaryIdx =
      typeof parsed.secondaryIdx === 'number' &&
      parsed.secondaryIdx >= 0 &&
      parsed.secondaryIdx < tabs.length &&
      parsed.secondaryIdx !== activeIdx
        ? parsed.secondaryIdx
        : -1;
    return { tabs, activeIdx, splitMode: tabs.length >= 2 ? splitMode : 'none', secondaryIdx };
  } catch {
    return null;
  }
}

export function saveTerminalLayout(
  workspaceKey: string | undefined,
  layout: SavedTerminalLayout,
  storage?: Pick<Storage, 'setItem'>,
): void {
  const store = storage ?? (typeof localStorage !== 'undefined' ? localStorage : null);
  if (!store) return;
  try {
    const payload: SavedTerminalLayout = {
      tabs: layout.tabs.slice(0, MAX_SAVED_TABS),
      activeIdx: layout.activeIdx,
      splitMode: layout.tabs.length >= 2 ? layout.splitMode : 'none',
      secondaryIdx: layout.secondaryIdx,
    };
    store.setItem(terminalLayoutStorageKey(workspaceKey), JSON.stringify(payload));
  } catch {
    // Ignore restricted/quota storage errors.
  }
}
