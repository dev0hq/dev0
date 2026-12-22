import type { Component } from 'svelte';
import { Events, JSONStream, type JSONSocket } from '@wailsio/runtime';
import { coreApi } from '../../lib/coreApi';
import { logStore } from '../../lib/logStore.svelte';
import type { CommandEntry, ModuleSpec, ShellEventHandler } from '../../lib/moduleTypes';
import { invalidateCache } from '../../lib/ttlCache';
import { DISCOVERED_MODULES } from '../../lib/moduleLoader';
import { getVisibleModules, mergeModulesWithManifests } from '../../lib/moduleRegistry';
import {
  mountShellLifecycle,
  runShellBootstrap,
  type LoadedModalComp,
  type LoadedViewComp,
} from '../../lib/shellHelpers';
import { setClipboardFallback } from '../../lib/ui';
import type { BootstrapPayload, Config, LogEntry } from '../../lib/types';
import {
  applyShellAppearance,
  handleSecondInstanceArgs,
  readLastViewHint,
  seedModuleData,
  writeLastViewHint,
} from './shellHelpers';

export function createShellBus() {
  const inFlight = new Map<string, Promise<void>>();
  const eventBus = new Map<string, Set<ShellEventHandler>>();

  function runDeduped(key: string, task: () => Promise<void>): Promise<void> {
    const existing = inFlight.get(key);
    if (existing) return existing;
    const p = task().finally(() => inFlight.delete(key));
    inFlight.set(key, p);
    return p;
  }

  function emit(event: string, data?: unknown) {
    const handlers = eventBus.get(event);
    if (handlers) for (const handler of handlers) handler(data);
  }

  function on(event: string, handler: ShellEventHandler): () => void {
    let set = eventBus.get(event);
    if (!set) {
      set = new Set();
      eventBus.set(event, set);
    }
    set.add(handler);
    return () => set?.delete(handler);
  }

  return { runDeduped, emit, on };
}

export interface ShellEventHandlers {
  windowMode: 'main' | 'module' | 'popover';
  popoutModuleId: string;
  getVisibleModules: () => ModuleSpec[];
  getRailTopModules?: () => ModuleSpec[];
  getAllModalIds: () => Set<string>;
  getTheme: () => Config | null;
  onConfigChanged: (next: Config) => void;
  onTogglePalette: () => void;
  onOpenModal: (id: string) => void;
  onToggleLogs: () => void;
  onSelectView: (id: string) => void;
  onEmitRefresh: () => void;
  onPopoutTitle: (suffix: string) => void;
  onToast: (kind: 'info' | 'ok' | 'warn' | 'err', message: string) => void;
  onPushLog: (source: string, level: string, message: string) => void;
  onBus: (event: string, handler: ShellEventHandler) => () => void;
  onMcpActivity?: () => void;
}

export function attachShellListeners(h: ShellEventHandlers): () => void {
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const onScheme = () => {
    const cur = h.getTheme();
    if (cur && cur.theme === 'system') applyShellAppearance(cur);
  };
  mq.addEventListener('change', onScheme);

  const onKey = (e: KeyboardEvent) => {
    const ctrl = e.ctrlKey || e.metaKey;
    if (ctrl && !e.shiftKey && !e.altKey && e.key >= '1' && e.key <= '9') {
      const navList = h.getRailTopModules ? h.getRailTopModules() : h.getVisibleModules();
      const target = navList[parseInt(e.key, 10) - 1];
      if (target && h.windowMode === 'main') {
        e.preventDefault();
        h.onSelectView(target.id);
        return;
      }
    }
    if (coreApi.isDesktop()) return;
    if (ctrl && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      h.onTogglePalette();
    } else if (ctrl && e.key === '`') {
      e.preventDefault();
      h.onToggleLogs();
    }
  };
  window.addEventListener('keydown', onKey);

  const eventUnsubs: Array<() => void> = [
    h.onBus('shell:popout-title', (next) => {
      if (h.windowMode === 'module') h.onPopoutTitle(typeof next === 'string' ? next.trim() : '');
    }),
  ];
  let logStream: JSONSocket | null = null;

  if (coreApi.isDesktop()) {
    eventUnsubs.push(
      Events.On('shell:config-changed', (event) => {
        const next = event.data as Config | undefined;
        if (!next) return;
        h.onConfigChanged(next);
        applyShellAppearance(next);
      }),
      Events.On('shell:open-palette', () => {
        if (h.windowMode === 'main') h.onTogglePalette();
      }),
      Events.On('shell:open-modal', (event) => {
        const modalId = typeof event.data === 'string' ? event.data : '';
        if (h.windowMode === 'main' && modalId) h.onOpenModal(modalId);
      }),
      Events.On('shell:toggle-logs', () => {
        if (h.windowMode === 'main') h.onToggleLogs();
      }),
      Events.On('shell:navigate', (event) => {
        const target = typeof event.data === 'string' ? event.data : '';
        if (h.windowMode === 'main' && target) h.onSelectView(target);
      }),
      Events.On('shell:refresh', () => {
        invalidateCache();
        h.onEmitRefresh();
      }),
      Events.On('shell:update-available', (event) => {
        const ver = (event.data as { version?: string } | undefined)?.version?.trim() ?? '';
        if (ver) h.onToast('info', `Update available: v${ver}`);
      }),
      Events.On('shell:update-error', (event) => {
        const data = event.data as { message?: string } | string | undefined;
        h.onPushLog('updater', 'warn', typeof data === 'string' ? data : data?.message || 'Update check failed');
      }),
      Events.On('shell:update-ready', () => {
        h.onToast('info', 'Update staged — restart dev0 from Settings to apply.');
      }),
      Events.On('mcp:write-pending', () => {
        h.onMcpActivity?.();
      }),
      Events.On('mcp:hub-updated', () => {
        h.onMcpActivity?.();
      }),
      Events.On('shell:second-instance', (event) => {
        if (h.windowMode !== 'main') return;
        const payloadData = event.data as { args?: string[] } | undefined;
        handleSecondInstanceArgs(
          payloadData?.args,
          h.getAllModalIds(),
          new Set(h.getVisibleModules().map((m) => m.id)),
          {
            onOpenModal: h.onOpenModal,
            onSelectView: h.onSelectView,
            onWarn: (msg) => h.onPushLog('app', 'warn', msg),
          },
        );
      }),
    );

    if (h.windowMode === 'main' || (h.windowMode === 'module' && h.popoutModuleId === 'logs')) {
      logStream = JSONStream('logs:live');
      logStream.onmessage = (ev) => {
        const incoming = ev.data as LogEntry[] | undefined;
        if (!Array.isArray(incoming) || incoming.length === 0) return;
        logStore.prependBatch(incoming.slice().reverse());
      };
    }
  }

  return () => {
    for (const off of eventUnsubs) off();
    try {
      logStream?.close();
    } catch {
      // Ignore teardown stream errors.
    }
    mq.removeEventListener('change', onScheme);
    window.removeEventListener('keydown', onKey);
  };
}

export async function clearAllShellLogs(): Promise<void> {
  const { logsApi } = await import('../../modules/logs/api');
  await logsApi.clearLogs();
  logStore.clear();
}

export function closeShellWindowByName(windowName: string): void {
  if (coreApi.isDesktop() && windowName !== 'main') void coreApi.windowControl(windowName, 'close');
  else window.close();
}

export function startShellSession(opts: {
  listeners: ShellEventHandlers;
  ensureViewLoaded: (id: string) => Promise<void>;
  openModal: (id: string) => Promise<void>;
  isUnmounted: () => boolean;
  onHydrated: (boot: BootstrapPayload, seededData: Record<string, unknown>) => void;
  onActiveView: (id: string) => void;
  onError: (msg: string) => void;
  onDispose: () => void;
}): () => void {
  return mountShellLifecycle({
    windowMode: opts.listeners.windowMode,
    initDesktopClipboard: () => {
      if (coreApi.isDesktop()) setClipboardFallback((text) => coreApi.setClipboardText(text));
    },
    attachListeners: () => attachShellListeners(opts.listeners),
    boot: () =>
      runShellBootstrap({
        windowMode: opts.listeners.windowMode,
        popoutModuleId: opts.listeners.popoutModuleId,
        resolveVisibleModules: (manifests, enabledIds, disabledIds) =>
          getVisibleModules(mergeModulesWithManifests(DISCOVERED_MODULES, manifests), enabledIds, disabledIds),
        fetchBootstrap: coreApi.bootstrap,
        replaceLogs: (entries) => logStore.replace(entries),
        readLastViewHint,
        writeLastViewHint,
        seedModuleData,
        applyAppearance: applyShellAppearance,
        ensureViewLoaded: opts.ensureViewLoaded,
        openModal: opts.openModal,
        isUnmounted: opts.isUnmounted,
        onHydrated: opts.onHydrated,
        onActiveView: opts.onActiveView,
        onError: opts.onError,
      }),
    onDispose: opts.onDispose,
  });
}

export interface ShellOverlays {
  palette: Component<{ open: boolean; commands: CommandEntry[]; onClose: () => void }> | null;
  logDrawer: Component<{
    collapsed: boolean;
    shortcut: string;
    onOpenLogs: () => void;
    onToggle: () => void;
    onClear: () => void;
    onResizeHeight: (px: number) => void;
  }> | null;
  mcpModal: Component<{ onLog?: (source: string, level: string, message: string) => void }> | null;
}

export function createOverlayLoader(opts: {
  getOverlays: () => ShellOverlays;
  setOverlays: (next: ShellOverlays) => void;
  isUnmounted: () => boolean;
}) {
  const loading = new Set<string>();
  return function ensureOverlay<K extends keyof ShellOverlays>(
    key: K,
    loader: () => Promise<{ default: NonNullable<ShellOverlays[K]> }>,
  ) {
    if (opts.getOverlays()[key] || loading.has(key)) return;
    loading.add(key);
    void loader()
      .then((m) => {
        if (!opts.isUnmounted()) opts.setOverlays({ ...opts.getOverlays(), [key]: m.default });
      })
      .finally(() => loading.delete(key));
  };
}

export type { LoadedModalComp, LoadedViewComp };
