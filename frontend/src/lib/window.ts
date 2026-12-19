export const POPOUT_MODULES = [
  'services',
  'sites',
  'logs',
  'ssh',
  'database',
  'redis',
  'http',
  'reviews',
  'terminal',
] as const;
export type PopoutModuleId = (typeof POPOUT_MODULES)[number];

export interface WindowLocation {
  mode: 'main' | 'popover' | 'module';
  moduleId: string;
  targetId: string;
  windowName: string;
}

export function isPopoutModule(id: string): id is PopoutModuleId {
  return (POPOUT_MODULES as readonly string[]).includes(id);
}

/** Parses Wails window query parameters so every window knows its exact name and target. */
export function parseWindowLocation(search: string): WindowLocation {
  const params = new URLSearchParams(search);
  const rawMode = (params.get('window') ?? 'main').toLowerCase();
  const mode: WindowLocation['mode'] = rawMode === 'popover' || rawMode === 'module' ? rawMode : 'main';
  const moduleId = mode === 'module' ? (params.get('id') ?? '').trim().toLowerCase() : '';
  const targetId = mode === 'module' ? (params.get('target') ?? '').trim() : '';
  const explicitWin = (params.get('win') ?? '').trim();

  let windowName = 'main';
  if (mode === 'popover') {
    windowName = explicitWin || 'tray-popover';
  } else if (mode === 'module' && moduleId) {
    if (explicitWin) {
      windowName = explicitWin;
    } else if (moduleId === 'logs' || moduleId === 'mailpit') {
      windowName = `module-${moduleId}`;
    } else {
      windowName = `module-${moduleId}-${targetId || 'default'}`;
    }
  }
  return { mode, moduleId, targetId, windowName };
}

/** Returns true only when an event targeted at a specific window matches the current window. */
export function shouldHandleWindowEvent(eventWindow: string | undefined, currentWindowName = 'main'): boolean {
  const cur = currentWindowName.trim() || 'main';
  const target = (eventWindow ?? '').trim();
  if (!target) return cur === 'main';
  return target === cur;
}

/** Generates a per-window-instance prefix so PTY session IDs never collide across windows. */
export function makeWindowInstanceTag(windowName = 'main'): string {
  const safeName = (windowName || 'main').replace(/[^a-zA-Z0-9_-]/g, '-').slice(0, 24);
  const rand =
    typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function'
      ? crypto.randomUUID().replace(/-/g, '').slice(0, 8)
      : Math.random().toString(36).slice(2, 10).padEnd(8, '0');
  return `${safeName}-${rand}`;
}
