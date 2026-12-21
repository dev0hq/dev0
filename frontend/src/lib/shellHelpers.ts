import type { Component } from 'svelte';
import type { ModalSpec, ModuleManifest, ModuleSpec, ShellContext } from './moduleTypes';
import type { BootstrapPayload, Config, LogEntry } from './types';

export type LoadedViewComp = Component<{ ctx: ShellContext }>;
export type LoadedModalComp = Component<{ ctx: ShellContext; onClose: () => void }>;

export function clampLogDrawerHeight(raw: string): number {
  return Math.min(360, Math.max(96, parseInt(raw, 10) || 160));
}

export function resolveAllowedView(visibleModules: ModuleSpec[], id: string): string {
  return visibleModules.some((m) => m.id === id) ? id : (visibleModules[0]?.id ?? 'settings');
}

export function pruneVisitedKeepAlive(
  visited: Record<string, boolean>,
  enabledIds: Set<string>,
): Record<string, boolean> {
  const next: Record<string, boolean> = {};
  for (const id of Object.keys(visited)) {
    if (enabledIds.has(id)) next[id] = visited[id];
  }
  return next;
}

export function computeNextModuleToggleConfig(
  allModules: ModuleSpec[],
  visibleModules: ModuleSpec[],
  cfg: Config,
  id: string,
): Config | null {
  const spec = allModules.find((m) => m.id === id);
  if (spec?.required) return null;
  const set = new Set(visibleModules.map((m) => m.id));
  if (set.has(id)) {
    if (set.size <= 2) return null;
    set.delete(id);
  } else {
    set.add(id);
  }
  const disabledModules = allModules.filter((m) => !m.required && !set.has(m.id)).map((m) => m.id);
  return { ...cfg, enabledModules: Array.from(set), disabledModules };
}

export function removeModalEntry(openModals: Record<string, boolean>, id: string): Record<string, boolean> | null {
  if (!openModals[id]) return null;
  const next = { ...openModals };
  delete next[id];
  return next;
}

export function createShellComponentLoaders(opts: {
  getAllModules: () => ModuleSpec[];
  getAllModals: () => ModalSpec[];
  getLoadedViews: () => Record<string, LoadedViewComp>;
  getLoadedModals: () => Record<string, LoadedModalComp>;
  isUnmounted: () => boolean;
  onViewLoaded: (id: string, comp: LoadedViewComp) => void;
  onModalLoaded: (id: string, comp: LoadedModalComp) => void;
  onError: (msg: string) => void;
}) {
  const loadingViewIds = new Set<string>();
  const loadingModalIds = new Set<string>();

  async function ensureViewLoaded(id: string): Promise<void> {
    await loadModuleViewComponent({
      id,
      allModules: opts.getAllModules(),
      loadedViews: opts.getLoadedViews(),
      loadingIds: loadingViewIds,
      isUnmounted: opts.isUnmounted,
      onLoaded: opts.onViewLoaded,
      onError: (modId, err) => opts.onError(`Failed to load module ${modId}: ${String(err)}`),
    });
  }

  async function ensureModalLoaded(id: string): Promise<void> {
    await loadShellModalComponent({
      id,
      allModals: opts.getAllModals(),
      loadedModals: opts.getLoadedModals(),
      loadingIds: loadingModalIds,
      isUnmounted: opts.isUnmounted,
      onLoaded: opts.onModalLoaded,
      onError: (modalId, err) => opts.onError(`Failed to load modal ${modalId}: ${String(err)}`),
    });
  }

  return { ensureViewLoaded, ensureModalLoaded };
}

export async function loadModuleViewComponent(opts: {
  id: string;
  allModules: ModuleSpec[];
  loadedViews: Record<string, LoadedViewComp>;
  loadingIds: Set<string>;
  isUnmounted: () => boolean;
  onLoaded: (id: string, comp: LoadedViewComp) => void;
  onError: (id: string, err: unknown) => void;
}): Promise<void> {
  const { id, allModules, loadedViews, loadingIds, isUnmounted, onLoaded, onError } = opts;
  if (loadedViews[id] || loadingIds.has(id)) return;
  const spec = allModules.find((m) => m.id === id);
  if (!spec) return;
  loadingIds.add(id);
  try {
    const mod = await spec.load();
    if (!isUnmounted()) onLoaded(id, mod.default);
  } catch (err) {
    if (!isUnmounted()) onError(id, err);
  } finally {
    loadingIds.delete(id);
  }
}

export async function loadShellModalComponent(opts: {
  id: string;
  allModals: ModalSpec[];
  loadedModals: Record<string, LoadedModalComp>;
  loadingIds: Set<string>;
  isUnmounted: () => boolean;
  onLoaded: (id: string, comp: LoadedModalComp) => void;
  onError: (id: string, err: unknown) => void;
}): Promise<void> {
  const { id, allModals, loadedModals, loadingIds, isUnmounted, onLoaded, onError } = opts;
  if (loadedModals[id] || loadingIds.has(id)) return;
  const spec = allModals.find((m) => m.id === id);
  if (!spec) return;
  loadingIds.add(id);
  try {
    const mod = await spec.load();
    if (!isUnmounted()) onLoaded(id, mod.default);
  } catch (err) {
    if (!isUnmounted()) onError(id, err);
  } finally {
    loadingIds.delete(id);
  }
}

export async function persistShellConfig(opts: {
  next: Config;
  saveConfig: (next: Config) => Promise<Config>;
  isUnmounted: () => boolean;
  onSaving: () => void;
  onSaved: (saved: Config) => void;
  onError: (msg: string) => void;
}): Promise<Config | null> {
  opts.onSaving();
  try {
    const saved = await opts.saveConfig(opts.next);
    if (opts.isUnmounted()) return null;
    opts.onSaved(saved);
    return saved;
  } catch (err) {
    if (opts.isUnmounted()) return null;
    opts.onError(String(err));
    return null;
  }
}

export async function runShellBootstrap(opts: {
  windowMode: 'main' | 'module' | 'popover';
  popoutModuleId: string;
  resolveVisibleModules: (
    manifests: ModuleManifest[] | undefined,
    enabledIds: string[] | undefined,
    disabledIds: string[] | undefined,
  ) => ModuleSpec[];
  fetchBootstrap: () => Promise<BootstrapPayload>;
  replaceLogs: (entries: LogEntry[]) => void;
  readLastViewHint: () => string;
  writeLastViewHint: (id: string) => void;
  seedModuleData: (boot: BootstrapPayload) => Record<string, unknown>;
  applyAppearance: (cfg: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>) => void;
  ensureViewLoaded: (id: string) => Promise<void>;
  openModal: (id: string) => Promise<void>;
  isUnmounted: () => boolean;
  onHydrated: (boot: BootstrapPayload, seededData: Record<string, unknown>) => void;
  onActiveView: (id: string) => void;
  onError: (msg: string) => void;
}): Promise<void> {
  opts.onError('');
  try {
    const predictedView = opts.windowMode === 'main' ? opts.readLastViewHint() : '';
    const predictedLoad = predictedView ? opts.ensureViewLoaded(predictedView) : null;
    const boot = await opts.fetchBootstrap();
    if (opts.isUnmounted()) return;
    opts.onHydrated(boot, opts.seedModuleData(boot));
    opts.replaceLogs(boot.logs);
    const visible = opts.resolveVisibleModules(boot.modules, boot.config.enabledModules, boot.config.disabledModules);
    if (opts.windowMode === 'module' && opts.popoutModuleId) {
      if (opts.popoutModuleId === 'mailpit') {
        opts.onActiveView('services');
        opts.applyAppearance(boot.config);
        await opts.openModal('mailpit');
      } else {
        opts.onActiveView(opts.popoutModuleId);
        opts.applyAppearance(boot.config);
        await opts.ensureViewLoaded(opts.popoutModuleId);
      }
    } else {
      const initial = resolveAllowedView(visible, boot.lastView);
      opts.onActiveView(initial);
      opts.writeLastViewHint(initial);
      opts.applyAppearance(boot.config);
      if (initial === predictedView && predictedLoad) await predictedLoad;
      else await opts.ensureViewLoaded(initial);
    }
  } catch (err) {
    if (!opts.isUnmounted()) opts.onError(String(err));
  }
}

export function mountShellLifecycle(opts: {
  windowMode: 'main' | 'module' | 'popover';
  initDesktopClipboard: () => void;
  attachListeners: () => () => void;
  boot: () => Promise<void>;
  onDispose: () => void;
}): () => void {
  opts.initDesktopClipboard();
  if (opts.windowMode === 'popover') return opts.onDispose;
  const detach = opts.attachListeners();
  void opts.boot();
  return () => {
    opts.onDispose();
    detach();
  };
}

export function createShellContext(
  payload: BootstrapPayload | null,
  cfg: Config | null,
  base: Omit<ShellContext, 'version' | 'platform' | 'goVersion' | 'paths' | 'cfg'>,
): ShellContext | null {
  if (!payload || !cfg) return null;
  return {
    version: payload.version,
    platform: payload.platform,
    goVersion: payload.goVersion,
    paths: payload.paths,
    cfg,
    ...base,
  };
}
