import { coreApi } from '../../lib/coreApi';
import { collectCommands } from '../../lib/moduleRegistry';
import type { CommandEntry, ModuleSpec, ShellContext, StatusItemSpec } from '../../lib/moduleTypes';
import { DISCOVERED_MODULES } from '../../lib/moduleLoader';
import { accentInkFor } from '../../lib/ui';
import { POPOUT_MODULES } from '../../lib/window';
import type { BootstrapPayload, Config, Site, ThemeMode } from '../../lib/types';
import type { UiMenuItem } from '../ui';

export function readLastViewHint(): string {
  try {
    const saved = localStorage.getItem('dev0-last-view');
    if (saved && DISCOVERED_MODULES.some((m) => m.id === saved)) return saved;
  } catch {
    // Ignore restricted storage.
  }
  return 'services';
}

export function writeLastViewHint(id: string) {
  try {
    localStorage.setItem('dev0-last-view', id);
  } catch {
    // Ignore restricted storage.
  }
}

export function applyShellAppearance(nextCfg: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>) {
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const resolved = nextCfg.theme === 'system' ? (mq.matches ? 'dark' : 'light') : nextCfg.theme;
  const root = document.documentElement;
  root.dataset.resolvedTheme = resolved;
  root.dataset.density = nextCfg.density;
  root.style.setProperty('--ui-font-size', `${nextCfg.fontSize}px`);
  if (nextCfg.accentOverride && /^#[0-9a-fA-F]{6}$/.test(nextCfg.accentOverride)) {
    root.style.setProperty('--accent', nextCfg.accentOverride);
    root.style.setProperty('--accent-ink', accentInkFor(nextCfg.accentOverride));
  } else {
    root.style.removeProperty('--accent');
    root.style.removeProperty('--accent-ink');
  }
  try {
    localStorage.setItem('dev0-theme', nextCfg.theme);
    localStorage.setItem('dev0-density', nextCfg.density);
    localStorage.setItem('dev0-font-size', String(nextCfg.fontSize));
    if (nextCfg.accentOverride && /^#[0-9a-fA-F]{6}$/.test(nextCfg.accentOverride)) {
      localStorage.setItem('dev0-accent', nextCfg.accentOverride);
    } else {
      localStorage.removeItem('dev0-accent');
    }
  } catch {
    // Ignore restricted storage.
  }
}

export function seedModuleData(boot: BootstrapPayload): Record<string, unknown> {
  const out: Record<string, unknown> = {
    services: boot.services,
    watchers: boot.watchers,
    mailpitUnread: boot.mailpitUnread,
    sites: boot.sites,
    shareTunnels: boot.shareTunnels,
  };
  if (boot.moduleData) {
    for (const value of Object.values(boot.moduleData)) {
      if (value && typeof value === 'object' && !Array.isArray(value)) {
        Object.assign(out, value as Record<string, unknown>);
      }
    }
  }
  return out;
}

export function partitionStatusItems(items: StatusItemSpec[]): { left: StatusItemSpec[]; right: StatusItemSpec[] } {
  const left: StatusItemSpec[] = [];
  const right: StatusItemSpec[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if ((item.order ?? 100) < 80) left.push(item);
    else right.push(item);
  }
  return { left, right };
}

export function getPopoutBaseTitle(popoutModuleId: string): string {
  return popoutModuleId === 'ssh'
    ? 'SSH'
    : popoutModuleId
      ? popoutModuleId[0].toUpperCase() + popoutModuleId.slice(1)
      : '';
}

export function buildRailCtxItems(
  mod: { id: string; label: string },
  onSelectView: (id: string) => void,
): UiMenuItem[] {
  return [
    {
      id: `open-${mod.id}`,
      label: `Open ${mod.label}`,
      onSelect: () => onSelectView(mod.id),
    },
    {
      id: `popout-${mod.id}`,
      label: 'Open in new window',
      icon: 'external',
      onSelect: () => {
        void coreApi.openModuleWindow(mod.id);
      },
    },
  ];
}

export function buildShellCommands(opts: {
  shellCtx: ShellContext;
  visibleModules: ModuleSpec[];
  sitesList: Site[];
  onSetTheme: (mode: ThemeMode) => void | Promise<void>;
  onToast: (kind: 'info' | 'ok' | 'warn' | 'err', message: string) => void;
}): CommandEntry[] {
  const { shellCtx, visibleModules, sitesList, onSetTheme, onToast } = opts;
  const siteCmds: CommandEntry[] = sitesList.map((s) => {
    const url = `${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`;
    return {
      id: `site-open-${s.domain}`,
      label: `Site: Open ${s.domain}`,
      group: 'Sites',
      keywords: [s.name, s.runtime, s.path],
      action: () => {
        void coreApi.openURL(url);
      },
    };
  });
  const themeCmds: CommandEntry[] = (['system', 'dark', 'light'] as ThemeMode[]).map((mode) => ({
    id: `theme-${mode}`,
    label: `Theme: ${mode[0].toUpperCase() + mode.slice(1)}`,
    group: 'Appearance',
    keywords: ['color', 'appearance', 'mode'],
    action: () => onSetTheme(mode),
  }));
  const wailsCmds: CommandEntry[] = coreApi.isDesktop()
    ? [
        ...[...POPOUT_MODULES, 'mailpit'].map((id) => ({
          id: `popout-${id}`,
          label: `Pop out ${id === 'ssh' ? 'SSH' : id[0].toUpperCase() + id.slice(1)} window`,
          group: 'Windows',
          keywords: ['window', 'detach', 'popout'],
          action: () => {
            void coreApi.openModuleWindow(id);
          },
        })),
        {
          id: 'check-updates',
          label: 'Check for dev0 updates',
          group: 'App',
          keywords: ['upgrade', 'version'],
          action: () => {
            void coreApi
              .checkForUpdates()
              .then((st) => {
                onToast(
                  st.available ? 'info' : 'ok',
                  st.available ? `Update available: v${st.latestVersion}` : 'dev0 is up to date',
                );
              })
              .catch((err) => onToast('warn', String(err)));
          },
        },
      ]
    : [];
  return [...collectCommands(visibleModules, shellCtx), ...siteCmds, ...wailsCmds, ...themeCmds];
}

export function handleSecondInstanceArgs(
  args: unknown,
  allModalIds: Set<string>,
  visibleModuleIds: Set<string>,
  handlers: {
    onOpenModal: (id: string) => void;
    onSelectView: (id: string) => void;
    onWarn: (msg: string) => void;
  },
) {
  const list = Array.isArray(args) ? args : [];
  for (const raw of list) {
    if (typeof raw !== 'string') continue;
    if (!raw.toLowerCase().startsWith('dev0://')) continue;
    try {
      const parsed = new URL(raw);
      if (parsed.protocol !== 'dev0:') continue;
      const target = parsed.hostname.trim().toLowerCase();
      const sub = parsed.pathname.replace(/^\/+|\/+$/g, '').toLowerCase();
      if (target === 'modal' && sub && allModalIds.has(sub)) {
        handlers.onOpenModal(sub);
        continue;
      }
      if (target && visibleModuleIds.has(target)) {
        handlers.onSelectView(target);
      }
    } catch {
      handlers.onWarn(`Ignored malformed URI: ${raw}`);
    }
  }
}
