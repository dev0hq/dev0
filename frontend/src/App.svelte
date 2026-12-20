<script lang="ts">
  import { onMount, tick, type Component } from 'svelte';
  import { Events, JSONStream, type JSONSocket } from '@wailsio/runtime';
  import Icon from './components/Icon.svelte';
  import TitleBar from './components/TitleBar.svelte';
  import LogDrawer from './components/LogDrawer.svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import ToastStack from './components/ToastStack.svelte';
  import { TooltipProvider, UiContextMenu, UiTooltip, type UiMenuItem } from './components/ui';
  import { coreApi } from './lib/coreApi';
  import { logStore } from './lib/logStore.svelte';
  import { invalidateCache } from './lib/ttlCache';
  import { DISCOVERED_MODULES } from './lib/moduleLoader';
  import {
    collectCommands,
    collectModals,
    collectQuickActions,
    collectStatusItems,
    getKeepAliveIds,
    getVisibleModules,
    mergeModulesWithManifests,
    partitionRailModules,
  } from './lib/moduleRegistry';
  import type { CommandEntry, ModuleSpec, ShellContext, ShellEventHandler } from './lib/moduleTypes';
  import { accentInkFor, loadPref, savePref, setClipboardFallback, type ToastItem } from './lib/ui';
  import { isPopoutModule, parseWindowLocation, POPOUT_MODULES } from './lib/window';
  import type { BootstrapPayload, Config, LogEntry, ServiceStatus, Site, ThemeMode } from './lib/types';

  const winLoc = parseWindowLocation(typeof window !== 'undefined' ? window.location.search : '');
  const windowMode = winLoc.mode;
  const popoutModuleId = winLoc.moduleId;
  const popoutTargetId = winLoc.targetId;
  const currentWindowName = winLoc.windowName;
  const popoverModulePromise = windowMode === 'popover' ? import('./components/TrayPopover.svelte') : null;

  let payload = $state<BootstrapPayload | null>(null);
  let cfg = $state<Config | null>(null);
  let moduleData = $state<Record<string, unknown>>({});
  let activeView = $state('services');
  let visitedKeepAlive = $state<Record<string, boolean>>({});
  let loadedViews = $state<Record<string, Component<{ ctx: ShellContext }>>>({});
  let loadedModals = $state<Record<string, Component<{ ctx: ShellContext; onClose: () => void }>>>({});
  let openModals = $state<Record<string, boolean>>({});
  let paletteOpen = $state(false);
  let popoutTitleSuffix = $state('');
  let railExpanded = $state(loadPref('railExpanded', 'false') === 'true');
  let logCollapsed = $state(loadPref('logCollapsed', 'true') === 'true');
  let logDrawerHeight = $state(Math.min(360, Math.max(96, parseInt(loadPref('logDrawerHeight', '160'), 10) || 160)));
  let saveState = $state('');
  let loadError = $state('');
  let toasts = $state<ToastItem[]>([]);
  let toastSeq = 0;
  let localLogSeq = 0;
  let unmounted = false;

  const toastTimers = new Map<number, ReturnType<typeof setTimeout>>();
  const inFlight = new Map<string, Promise<void>>();
  const eventBus = new Map<string, Set<ShellEventHandler>>();
  const loadingViewIds = new Set<string>();
  const loadingModalIds = new Set<string>();
  const bootedModuleIds = new Set<string>();

  const allModules = $derived<ModuleSpec[]>(mergeModulesWithManifests(DISCOVERED_MODULES, payload?.modules));
  const keepAliveIds = $derived(getKeepAliveIds(allModules));
  const visibleModules = $derived(getVisibleModules(allModules, cfg?.enabledModules, cfg?.disabledModules));
  const rail = $derived(partitionRailModules(visibleModules));
  const allModals = $derived(collectModals(visibleModules));

  function clearToastTimer(id: number) {
    const timer = toastTimers.get(id);
    if (timer !== undefined) {
      clearTimeout(timer);
      toastTimers.delete(id);
    }
  }

  function scheduleToastDismiss(id: number, durationMs: number) {
    clearToastTimer(id);
    const timer = setTimeout(() => {
      toastTimers.delete(id);
      toasts = toasts.filter((t) => t.id !== id);
    }, durationMs);
    toastTimers.set(id, timer);
  }

  function showToast(kind: ToastItem['kind'], message: string) {
    const id = ++toastSeq;
    const next = [...toasts, { id, kind, message }];
    if (next.length > 4) {
      for (const evicted of next.slice(0, next.length - 4)) {
        clearToastTimer(evicted.id);
      }
      toasts = next.slice(-4);
    } else {
      toasts = next;
    }
    const ms = kind === 'err' ? 10000 : kind === 'warn' ? 5600 : 3200;
    scheduleToastDismiss(id, ms);
  }

  function pauseToast(id: number) {
    clearToastTimer(id);
  }

  function resumeToast(id: number) {
    const item = toasts.find((t) => t.id === id);
    if (item) scheduleToastDismiss(id, item.kind === 'err' ? 6000 : 2400);
  }

  function dismissToast(id: number) {
    clearToastTimer(id);
    toasts = toasts.filter((t) => t.id !== id);
  }

  function setLogDrawerHeight(px: number) {
    logDrawerHeight = px;
    savePref('logDrawerHeight', String(px));
  }

  function toggleLogs() {
    logCollapsed = !logCollapsed;
    savePref('logCollapsed', String(logCollapsed));
  }

  function toggleRail() {
    railExpanded = !railExpanded;
    savePref('railExpanded', String(railExpanded));
  }

  function readLastViewHint(): string {
    try {
      const saved = localStorage.getItem('dev0-last-view');
      if (saved && DISCOVERED_MODULES.some((m) => m.id === saved)) return saved;
    } catch {
      // Ignore restricted storage.
    }
    return 'services';
  }

  function writeLastViewHint(id: string) {
    try {
      localStorage.setItem('dev0-last-view', id);
    } catch {
      // Ignore restricted storage.
    }
  }

  function pushLog(source: string, level: string, message: string) {
    const ts = new Date().toTimeString().slice(0, 8);
    logStore.prepend({ id: -++localLogSeq, ts, source, level, message, raw: message });
    if (level === 'ok' || level === 'err' || level === 'warn') {
      showToast(level, message);
    }
  }

  function applyAppearance(nextCfg: Pick<Config, 'theme' | 'density' | 'fontSize' | 'accentOverride'>) {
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

  function runDeduped(key: string, task: () => Promise<void>): Promise<void> {
    const existing = inFlight.get(key);
    if (existing) return existing;
    const p = task().finally(() => inFlight.delete(key));
    inFlight.set(key, p);
    return p;
  }

  function emit(event: string, data?: unknown) {
    const handlers = eventBus.get(event);
    if (!handlers) return;
    for (const handler of handlers) {
      handler(data);
    }
  }

  function on(event: string, handler: ShellEventHandler): () => void {
    let set = eventBus.get(event);
    if (!set) {
      set = new Set();
      eventBus.set(event, set);
    }
    set.add(handler);
    return () => {
      set?.delete(handler);
    };
  }

  function getData<T>(key: string, fallback: T): T {
    return key in moduleData ? (moduleData[key] as T) : fallback;
  }

  function setData<T>(key: string, value: T) {
    moduleData = { ...moduleData, [key]: value };
  }

  async function ensureViewLoaded(id: string) {
    if (loadedViews[id] || loadingViewIds.has(id)) return;
    const spec = allModules.find((m) => m.id === id);
    if (!spec) return;
    loadingViewIds.add(id);
    try {
      const mod = await spec.load();
      if (!unmounted) {
        loadedViews = { ...loadedViews, [id]: mod.default };
      }
    } catch (err) {
      if (!unmounted) pushLog('shell', 'err', `Failed to load module ${id}: ${String(err)}`);
    } finally {
      loadingViewIds.delete(id);
    }
  }

  async function openModal(id: string) {
    openModals = { ...openModals, [id]: true };
    if (loadedModals[id] || loadingModalIds.has(id)) return;
    const spec = allModals.find((m) => m.id === id);
    if (!spec) return;
    loadingModalIds.add(id);
    try {
      const mod = await spec.load();
      if (!unmounted) {
        loadedModals = { ...loadedModals, [id]: mod.default };
      }
    } catch (err) {
      if (!unmounted) pushLog('shell', 'err', `Failed to load modal ${id}: ${String(err)}`);
    } finally {
      loadingModalIds.delete(id);
    }
  }

  function closeModal(id: string) {
    if (!openModals[id]) return;
    const next = { ...openModals };
    delete next[id];
    openModals = next;
  }

  async function selectView(id: string) {
    const allowed = visibleModules.some((m) => m.id === id) ? id : (visibleModules[0]?.id ?? 'settings');
    activeView = allowed;
    writeLastViewHint(allowed);
    await ensureViewLoaded(allowed);
    await tick();
    await coreApi.saveLastView(allowed);
  }

  async function setTheme(mode: ThemeMode) {
    if (!cfg) return;
    cfg = { ...cfg, theme: mode };
    applyAppearance(cfg);
    await handleSaveConfig(cfg, `Theme set to ${mode}`);
  }

  function syncKeptAliveModules(nextCfg: Config) {
    const enabled = new Set(
      getVisibleModules(allModules, nextCfg.enabledModules, nextCfg.disabledModules).map((m) => m.id),
    );
    const nextVisited: Record<string, boolean> = {};
    for (const id of Object.keys(visitedKeepAlive)) {
      if (enabled.has(id)) nextVisited[id] = visitedKeepAlive[id];
    }
    visitedKeepAlive = nextVisited;
    if (!enabled.has(activeView)) {
      const fallback = allModules.find((m) => enabled.has(m.id))?.id ?? 'settings';
      void selectView(fallback);
    }
  }

  async function handleSaveConfig(next: Config, note = 'Settings saved'): Promise<Config | null> {
    saveState = 'Saving';
    const prev = cfg;
    try {
      const saved = await coreApi.saveConfig(next);
      if (unmounted) return null;
      cfg = saved;
      applyAppearance(saved);
      syncKeptAliveModules(saved);
      saveState = note;
      pushLog('config', 'ok', note);
      emit('config:saved', { prev, next: saved });
      return saved;
    } catch (err) {
      if (unmounted) return null;
      saveState = String(err);
      pushLog('config', 'err', String(err));
      return null;
    }
  }

  async function handleConfigImported(next: Config) {
    cfg = next;
    applyAppearance(next);
    syncKeptAliveModules(next);
    emit('services:refresh');
    emit('sites:refresh');
  }

  function toggleModule(id: string) {
    if (!cfg) return;
    const spec = allModules.find((m) => m.id === id);
    if (spec?.required) return;
    const visible = getVisibleModules(allModules, cfg.enabledModules, cfg.disabledModules).map((m) => m.id);
    const set = new Set(visible);
    if (set.has(id)) {
      if (set.size <= 2) return;
      set.delete(id);
    } else {
      set.add(id);
    }
    const disabledModules = allModules.filter((m) => !m.required && !set.has(m.id)).map((m) => m.id);
    const nextCfg = { ...cfg, enabledModules: Array.from(set), disabledModules };
    cfg = nextCfg;
    syncKeptAliveModules(nextCfg);
  }

  async function clearAllLogs() {
    const { logsApi } = await import('./modules/logs/api');
    await logsApi.clearLogs();
    logStore.clear();
  }

  // Seed moduleData map uniformly from both structured moduleData and top-level boot fields.
  function seedModuleData(boot: BootstrapPayload): Record<string, unknown> {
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

  const shellCtx = $derived.by<ShellContext | null>(() => {
    if (!payload || !cfg) return null;
    return {
      version: payload.version,
      platform: payload.platform,
      goVersion: payload.goVersion,
      paths: payload.paths,
      cfg,
      saveState,
      activeView,
      windowName: currentWindowName,
      windowTargetId: popoutTargetId,
      modules: allModules,
      moduleData,
      getData,
      setData,
      selectView,
      setTheme,
      applyAppearance,
      saveConfig: handleSaveConfig,
      onConfigImported: handleConfigImported,
      toggleModule,
      pushLog,
      clearLogs: clearAllLogs,
      toggleLogs,
      openModal,
      closeModal,
      openPalette: () => (paletteOpen = true),
      runDeduped,
      emit,
      on,
    };
  });

  const quickActions = $derived(shellCtx ? collectQuickActions(visibleModules, shellCtx) : []);
  const statusItems = $derived(shellCtx ? collectStatusItems(visibleModules, shellCtx) : []);
  const partitionedStatusItems = $derived.by(() => {
    const left: typeof statusItems = [];
    const right: typeof statusItems = [];
    for (let i = 0; i < statusItems.length; i++) {
      const item = statusItems[i];
      if ((item.order ?? 100) < 80) left.push(item);
      else right.push(item);
    }
    return { left, right };
  });
  const commands = $derived.by<CommandEntry[]>(() => {
    if (!shellCtx) return [];
    const sitesList = getData<Site[]>('sites', []);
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
    const svcsList = getData<ServiceStatus[]>('services', []);
    const svcCmds: CommandEntry[] = svcsList
      .filter((s) => s.status !== 'missing')
      .flatMap((s) => {
        const items: CommandEntry[] = [
          {
            id: `svc-nav-${s.id}`,
            label: `Service: ${s.name} (${s.status}${s.activePort ? ` :${s.activePort}` : ''})`,
            group: 'Services',
            keywords: [s.id, s.category],
            action: () => {
              void selectView('services');
            },
          },
        ];
        if (s.status === 'running') {
          items.push(
            {
              id: `svc-stop-${s.id}`,
              label: `Service: Stop ${s.name}`,
              group: 'Services',
              keywords: ['stop', s.id, s.name],
              action: () => {
                void import('./modules/services/api').then(({ servicesApi }) =>
                  servicesApi
                    .stopService(s.id)
                    .then(() => {
                      emit('services:refresh');
                      showToast('ok', `Stopped ${s.name}`);
                    })
                    .catch((err) => showToast('err', String(err))),
                );
              },
            },
            {
              id: `svc-restart-${s.id}`,
              label: `Service: Restart ${s.name}`,
              group: 'Services',
              keywords: ['restart', s.id, s.name],
              action: () => {
                void import('./modules/services/api').then(({ servicesApi }) =>
                  servicesApi
                    .restartService(s.id)
                    .then(() => {
                      emit('services:refresh');
                      showToast('ok', `Restarted ${s.name}`);
                    })
                    .catch((err) => showToast('err', String(err))),
                );
              },
            },
          );
        } else {
          items.push({
            id: `svc-start-${s.id}`,
            label: `Service: Start ${s.name}`,
            group: 'Services',
            keywords: ['start', s.id, s.name],
            action: () => {
              void import('./modules/services/api').then(({ servicesApi }) =>
                servicesApi
                  .startService(s.id)
                  .then(() => {
                    emit('services:refresh');
                    showToast('ok', `Started ${s.name}`);
                  })
                  .catch((err) => showToast('err', String(err))),
              );
            },
          });
        }
        return items;
      });
    const themeCmds: CommandEntry[] = (['system', 'dark', 'light'] as ThemeMode[]).map((mode) => ({
      id: `theme-${mode}`,
      label: `Theme: ${mode[0].toUpperCase() + mode.slice(1)}`,
      group: 'Appearance',
      keywords: ['color', 'appearance', 'mode'],
      action: () => setTheme(mode),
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
                  showToast(
                    st.available ? 'info' : 'ok',
                    st.available ? `Update available: v${st.latestVersion}` : 'dev0 is up to date',
                  );
                })
                .catch((err) => showToast('warn', String(err)));
            },
          },
        ]
      : [];
    return [...collectCommands(visibleModules, shellCtx), ...siteCmds, ...svcCmds, ...wailsCmds, ...themeCmds];
  });

  const activeSpec = $derived(visibleModules.find((m) => m.id === activeView) ?? null);
  const keepAliveVisible = $derived(
    visibleModules.filter((m) => m.keepAlive && visitedKeepAlive[m.id] && loadedViews[m.id]),
  );

  $effect(() => {
    if (windowMode === 'popover') return;
    if (
      keepAliveIds.has(activeView) &&
      visibleModules.some((m) => m.id === activeView) &&
      !visitedKeepAlive[activeView]
    ) {
      visitedKeepAlive = { ...visitedKeepAlive, [activeView]: true };
    }
  });

  $effect(() => {
    if (windowMode === 'popover' || !shellCtx) return;
    for (const mod of visibleModules) {
      if (mod.onBoot && !bootedModuleIds.has(mod.id)) {
        bootedModuleIds.add(mod.id);
        void mod.onBoot(shellCtx);
      }
    }
  });

  $effect(() => {
    if (windowMode === 'popover') return;
    if (payload && cfg && activeView) {
      void ensureViewLoaded(activeView);
    }
  });

  onMount(() => {
    if (coreApi.isDesktop()) {
      setClipboardFallback((text) => coreApi.setClipboardText(text));
    }

    if (windowMode === 'popover') {
      return () => {
        unmounted = true;
      };
    }

    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onScheme = () => {
      if (cfg && cfg.theme === 'system') applyAppearance(cfg);
    };
    mq.addEventListener('change', onScheme);

    async function bootApp() {
      loadError = '';
      try {
        const predictedView = windowMode === 'main' ? readLastViewHint() : '';
        const predictedLoad = predictedView ? ensureViewLoaded(predictedView) : null;
        const boot = await coreApi.bootstrap();
        if (unmounted) return;
        payload = boot;
        cfg = boot.config;
        moduleData = seedModuleData(boot);
        logStore.replace(boot.logs);
        const merged = mergeModulesWithManifests(DISCOVERED_MODULES, boot.modules);
        const visible = getVisibleModules(merged, boot.config.enabledModules, boot.config.disabledModules);
        if (windowMode === 'module' && popoutModuleId) {
          if (popoutModuleId === 'mailpit') {
            activeView = 'services';
            applyAppearance(boot.config);
            await openModal('mailpit');
          } else {
            activeView = popoutModuleId;
            applyAppearance(boot.config);
            await ensureViewLoaded(popoutModuleId);
          }
        } else {
          const initial = visible.some((m) => m.id === boot.lastView) ? boot.lastView : (visible[0]?.id ?? 'settings');
          activeView = initial;
          writeLastViewHint(initial);
          applyAppearance(boot.config);
          if (initial === predictedView && predictedLoad) {
            await predictedLoad;
          } else {
            await ensureViewLoaded(initial);
          }
        }
      } catch (err) {
        if (unmounted) return;
        loadError = String(err);
      }
    }

    const onKey = (e: KeyboardEvent) => {
      const ctrl = e.ctrlKey || e.metaKey;
      if (ctrl && !e.shiftKey && !e.altKey && e.key >= '1' && e.key <= '9') {
        const idx = parseInt(e.key, 10) - 1;
        const target = visibleModules[idx];
        if (target && windowMode === 'main') {
          e.preventDefault();
          void selectView(target.id);
          return;
        }
      }
      if (coreApi.isDesktop()) return;
      if (ctrl && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
      } else if (ctrl && e.key === '`') {
        e.preventDefault();
        toggleLogs();
      }
    };
    window.addEventListener('keydown', onKey);

    const eventUnsubs: Array<() => void> = [];
    let logStream: JSONSocket | null = null;

    const offPopoutTitle = on('shell:popout-title', (next) => {
      if (windowMode !== 'module') return;
      popoutTitleSuffix = typeof next === 'string' ? next.trim() : '';
    });
    eventUnsubs.push(offPopoutTitle);

    if (coreApi.isDesktop()) {
      eventUnsubs.push(
        Events.On('shell:config-changed', (event) => {
          const next = event.data as Config | undefined;
          if (!next) return;
          cfg = next;
          applyAppearance(next);
        }),
        Events.On('shell:open-palette', () => {
          if (windowMode === 'main') paletteOpen = !paletteOpen;
        }),
        Events.On('shell:open-modal', (event) => {
          const modalId = typeof event.data === 'string' ? event.data : '';
          if (windowMode === 'main' && modalId) void openModal(modalId);
        }),
        Events.On('shell:toggle-logs', () => {
          if (windowMode === 'main') toggleLogs();
        }),
        Events.On('shell:navigate', (event) => {
          const target = typeof event.data === 'string' ? event.data : '';
          if (windowMode === 'main' && target) void selectView(target);
        }),
        Events.On('shell:refresh', () => {
          invalidateCache();
          emit('shell:refresh');
        }),
        Events.On('shell:update-available', (event) => {
          const data = event.data as { version?: string; notes?: string } | undefined;
          const ver = data?.version?.trim() ?? '';
          if (ver) {
            showToast('info', `Update available: v${ver}`);
          }
          emit('updater:status', data);
        }),
        Events.On('shell:update-progress', (event) => {
          emit('updater:progress', event.data);
        }),
        Events.On('shell:update-error', (event) => {
          const data = event.data as { message?: string } | string | undefined;
          const msg = typeof data === 'string' ? data : data?.message || 'Update check failed';
          pushLog('updater', 'warn', msg);
          emit('updater:error', data);
        }),
        Events.On('shell:update-ready', () => {
          showToast('info', 'Update staged — restart dev0 from Settings to apply.');
        }),
        Events.On('shell:second-instance', (event) => {
          if (windowMode !== 'main') return;
          const payloadData = event.data as { args?: string[] } | undefined;
          const args = Array.isArray(payloadData?.args) ? payloadData.args : [];
          for (const raw of args) {
            if (typeof raw !== 'string') continue;
            if (!raw.toLowerCase().startsWith('dev0://')) continue;
            try {
              const parsed = new URL(raw);
              if (parsed.protocol !== 'dev0:') continue;
              const target = parsed.hostname.trim().toLowerCase();
              const sub = parsed.pathname.replace(/^\/+|\/+$/g, '').toLowerCase();
              if (target === 'modal' && sub && allModals.some((m) => m.id === sub)) {
                void openModal(sub);
                continue;
              }
              if (target && visibleModules.some((m) => m.id === target)) {
                void selectView(target);
              }
            } catch {
              pushLog('app', 'warn', `Ignored malformed URI: ${raw}`);
            }
          }
        }),
      );

      if (windowMode === 'main' || (windowMode === 'module' && popoutModuleId === 'logs')) {
        logStream = JSONStream('logs:live');
        logStream.onmessage = (ev) => {
          const incoming = ev.data as LogEntry[] | undefined;
          if (!Array.isArray(incoming) || incoming.length === 0) return;
          logStore.prependBatch(incoming.slice().reverse());
        };
      }
    }

    void bootApp();

    return () => {
      unmounted = true;
      for (const timer of toastTimers.values()) clearTimeout(timer);
      toastTimers.clear();
      for (const off of eventUnsubs) off();
      try {
        logStream?.close();
      } catch {
        // Ignore teardown stream errors.
      }
      mq.removeEventListener('change', onScheme);
      window.removeEventListener('keydown', onKey);
    };
  });

  function closeCurrentWindow() {
    if (coreApi.isDesktop() && currentWindowName !== 'main') {
      void coreApi.windowControl(currentWindowName, 'close');
    } else {
      window.close();
    }
  }

  function getRailCtxItems(mod: { id: string; label: string }): UiMenuItem[] {
    return [
      {
        id: `open-${mod.id}`,
        label: `Open ${mod.label}`,
        onSelect: () => {
          void selectView(mod.id);
        },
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

  const popoutBaseTitle = $derived(
    popoutModuleId === 'ssh' ? 'SSH' : popoutModuleId ? popoutModuleId[0].toUpperCase() + popoutModuleId.slice(1) : '',
  );
</script>

{#snippet railButtonContent(mod: ModuleSpec, railBadge: { tone: 'ok' | 'warn' | 'err'; title?: string } | null)}
  {@const CustomIcon = mod.iconComponent}
  {#if CustomIcon}
    <CustomIcon size={18} />
  {:else}
    <Icon name={mod.icon} size={18} />
  {/if}
  {#if railExpanded}
    <span class="rail-label">{mod.label}</span>
  {/if}
  {#if railBadge}
    <span class="rail-dot {railBadge.tone}" aria-hidden="true"></span>
  {/if}
{/snippet}

{#snippet railItem(mod: ModuleSpec, ctx: ShellContext, shortcutIdx: number | null)}
  {@const railBadge = mod.badge?.(ctx) ?? null}
  {@const tipContent = `${mod.label}${shortcutIdx !== null && shortcutIdx < 9 ? ` · Ctrl+${shortcutIdx + 1}` : ''}${coreApi.isDesktop() && isPopoutModule(mod.id) ? ' · Right-click to pop out' : ''}${railBadge?.title ? ` — ${railBadge.title}` : ''}`}
  {#if coreApi.isDesktop() && isPopoutModule(mod.id)}
    <UiContextMenu items={getRailCtxItems(mod)}>
      <UiTooltip side="right" disabled={railExpanded && !railBadge?.title} content={tipContent}>
        {#snippet child({ props })}
          <button
            {...props}
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            aria-current={activeView === mod.id ? 'page' : undefined}
            aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
            onclick={() => selectView(mod.id)}
          >
            {@render railButtonContent(mod, railBadge)}
          </button>
        {/snippet}
      </UiTooltip>
    </UiContextMenu>
  {:else}
    <UiTooltip side="right" disabled={railExpanded && !railBadge?.title} content={tipContent}>
      {#snippet child({ props })}
        <button
          {...props}
          class="rail-btn"
          class:active={activeView === mod.id}
          type="button"
          aria-current={activeView === mod.id ? 'page' : undefined}
          aria-label={railBadge?.title ? `${mod.label} (${railBadge.title})` : mod.label}
          onclick={() => selectView(mod.id)}
        >
          {@render railButtonContent(mod, railBadge)}
        </button>
      {/snippet}
    </UiTooltip>
  {/if}
{/snippet}

{#if windowMode === 'popover' && popoverModulePromise}
  {#await popoverModulePromise then mod}
    {@const Popover = mod.default}
    <Popover />
  {/await}
{:else if windowMode === 'module' && popoutModuleId}
  <TooltipProvider delayDuration={350} skipDelayDuration={200}>
    <div class="window popout-window">
      <TitleBar
        ready={Boolean(payload)}
        windowName={currentWindowName}
        popoutTitle={`dev0 — ${popoutBaseTitle}${popoutTitleSuffix ? ` · ${popoutTitleSuffix}` : ''}`}
        onOpenPalette={() => (paletteOpen = true)}
      />
      {#if loadError}
        <div class="fatal" role="alert">
          <h1>Startup failed</h1>
          <p>{loadError}</p>
          <div class="actions">
            <button class="btn btn-primary" type="button" onclick={() => window.location.reload()}>Retry</button>
          </div>
        </div>
      {:else if payload && cfg && shellCtx}
        <main class="main">
          {#if popoutModuleId !== 'mailpit' && loadedViews[popoutModuleId]}
            {@const PopView = loadedViews[popoutModuleId]}
            <PopView ctx={shellCtx} />
          {/if}
        </main>
      {/if}
      {#if shellCtx}
        {#each allModals as modal (modal.id)}
          {#if openModals[modal.id] && loadedModals[modal.id]}
            {@const ModalComp = loadedModals[modal.id]}
            <ModalComp
              ctx={shellCtx}
              onClose={() => (popoutModuleId === 'mailpit' ? closeCurrentWindow() : closeModal(modal.id))}
            />
          {/if}
        {/each}
      {/if}
      <ToastStack items={toasts} onDismiss={dismissToast} onPause={pauseToast} onResume={resumeToast} />
    </div>
  </TooltipProvider>
{:else}
  <TooltipProvider delayDuration={350} skipDelayDuration={200}>
    <div class="window">
      <TitleBar
        ready={Boolean(payload)}
        minimizeToTray={cfg?.minimizeToTray ?? true}
        windowName={currentWindowName}
        paletteShortcut={cfg?.keybindings?.palette || 'Ctrl+K'}
        {quickActions}
        ctx={shellCtx}
        onOpenPalette={() => (paletteOpen = true)}
        onPopOut={coreApi.isDesktop() && isPopoutModule(activeView)
          ? () => void coreApi.openModuleWindow(activeView)
          : undefined}
      />

      {#if loadError}
        <div class="fatal" role="alert">
          <h1>Startup failed</h1>
          <p>{loadError}</p>
          <div class="actions">
            <button class="btn btn-primary" type="button" onclick={() => window.location.reload()}>Retry</button>
          </div>
        </div>
      {:else if !payload || !cfg || !shellCtx}
        <div class="shell log-collapsed" class:rail-expanded={railExpanded} aria-busy="true" aria-label="Loading dev0">
          <div class="rail">
            {#each [1, 2, 3, 4, 5, 6] as n (n)}
              <div class="skel skel-rail"></div>
            {/each}
          </div>
          <main class="main">
            <div class="skel-page">
              <div class="page-head">
                <div class="skel-head-stack">
                  <div class="skel skel-title"></div>
                  <div class="skel skel-sub"></div>
                </div>
              </div>
              <div class="table-wrap skel-table">
                {#each [1, 2, 3, 4, 5] as n (n)}
                  <div class="skel skel-row"></div>
                {/each}
              </div>
            </div>
          </main>
          <section class="log-drawer-skel">
            <div class="log-head-skel"><div class="skel skel-log-title"></div></div>
          </section>
        </div>
        <footer class="statusbar">
          <div class="skel skel-status-left"></div>
          <div class="skel skel-status-right"></div>
        </footer>
      {:else}
        <div
          class="shell"
          class:log-collapsed={logCollapsed}
          class:rail-expanded={railExpanded}
          style:grid-template-rows={logCollapsed ? undefined : `1fr ${logDrawerHeight}px`}
        >
          <nav class="rail" aria-label="Primary modules">
            {#each rail.top as mod, idx (mod.id)}
              {@render railItem(mod, shellCtx, idx)}
            {/each}
            <div class="rail-spacer"></div>
            {#each rail.bottom as mod (mod.id)}
              {@render railItem(mod, shellCtx, null)}
            {/each}
            <UiTooltip side="right" disabled={railExpanded} content="Expand navigation">
              {#snippet child({ props })}
                <button
                  {...props}
                  class="rail-btn rail-toggle"
                  type="button"
                  aria-expanded={railExpanded}
                  aria-label={railExpanded ? 'Collapse navigation rail' : 'Expand navigation rail'}
                  onclick={toggleRail}
                >
                  <Icon name="panel-left" size={16} />
                  {#if railExpanded}
                    <span class="rail-label">Collapse</span>
                  {/if}
                </button>
              {/snippet}
            </UiTooltip>
          </nav>

          <main class="main">
            {#if activeSpec && !activeSpec.keepAlive}
              {@const ActiveView = loadedViews[activeSpec.id]}
              {#if ActiveView}
                <ActiveView ctx={shellCtx} />
              {/if}
            {/if}

            {#each keepAliveVisible as mod (mod.id)}
              {@const KeptView = loadedViews[mod.id]}
              <div class="view-keep" class:hidden={activeView !== mod.id}>
                <KeptView ctx={shellCtx} />
              </div>
            {/each}
          </main>

          <LogDrawer
            collapsed={logCollapsed}
            shortcut={cfg?.keybindings?.logs || 'Ctrl+`'}
            onOpenLogs={() => selectView('logs')}
            onToggle={toggleLogs}
            onClear={clearAllLogs}
            onResizeHeight={setLogDrawerHeight}
          />
        </div>

        <footer class="statusbar">
          <div class="status-group">
            {#each partitionedStatusItems.left as item (item.id)}
              {@const tone = item.tone?.(shellCtx) ?? 'muted'}
              {#if item.onClick}
                <button
                  class="status-link"
                  class:status-ok={tone === 'ok'}
                  class:status-warn={tone === 'warn'}
                  class:status-err={tone === 'err'}
                  type="button"
                  title={item.tooltip?.(shellCtx)}
                  onclick={() => item.onClick?.(shellCtx)}
                >
                  {item.label(shellCtx)}
                </button>
              {:else}
                <span
                  class:status-ok={tone === 'ok'}
                  class:status-warn={tone === 'warn'}
                  class:status-err={tone === 'err'}
                  title={item.tooltip?.(shellCtx)}
                >
                  {item.label(shellCtx)}
                </span>
              {/if}
            {/each}
          </div>
          <div class="status-group">
            {#each partitionedStatusItems.right as item (item.id)}
              {@const tone = item.tone?.(shellCtx) ?? 'muted'}
              {#if item.onClick}
                <button
                  class="status-link"
                  class:status-ok={tone === 'ok'}
                  class:status-warn={tone === 'warn'}
                  class:status-err={tone === 'err'}
                  type="button"
                  title={item.tooltip?.(shellCtx)}
                  onclick={() => item.onClick?.(shellCtx)}
                >
                  {item.label(shellCtx)}
                </button>
              {:else}
                <span
                  class:status-ok={tone === 'ok'}
                  class:status-warn={tone === 'warn'}
                  class:status-err={tone === 'err'}
                  title={item.tooltip?.(shellCtx)}
                >
                  {item.label(shellCtx)}
                </span>
              {/if}
            {/each}
            <span class="status-meta">{payload.goVersion}</span>
          </div>
        </footer>

        {#each allModals as modal (modal.id)}
          {#if openModals[modal.id] && loadedModals[modal.id]}
            {@const ModalComp = loadedModals[modal.id]}
            <ModalComp ctx={shellCtx} onClose={() => closeModal(modal.id)} />
          {/if}
        {/each}
      {/if}
    </div>

    <CommandPalette open={paletteOpen} {commands} onClose={() => (paletteOpen = false)} />
    <ToastStack items={toasts} onDismiss={dismissToast} onPause={pauseToast} onResume={resumeToast} />
  </TooltipProvider>
{/if}

<style>
  .window {
    display: grid;
    grid-template-rows: 40px 1fr 28px;
    height: 100dvh;
    background: var(--bg);
    border: 1px solid var(--border);
    overflow: hidden;
  }
  .window.popout-window {
    grid-template-rows: 40px 1fr;
  }
  .window.popout-window > :global(.titlebar) {
    grid-row: 1 / 2;
  }
  .window.popout-window > .main,
  .window.popout-window > .fatal {
    grid-row: 2 / 3;
    min-height: 0;
  }
  .shell {
    display: grid;
    grid-template-columns: var(--rail-w) minmax(0, 1fr);
    grid-template-rows: 1fr 148px;
    min-height: 0;
  }
  .shell.rail-expanded {
    grid-template-columns: var(--rail-w-expanded) minmax(0, 1fr);
  }
  .shell.log-collapsed {
    grid-template-rows: 1fr 40px;
  }
  .rail {
    grid-row: 1 / 3;
    background: var(--bg-deep);
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    align-items: stretch;
    padding: 6px 0 0;
    gap: 2px;
    overflow-y: auto;
    overflow-x: hidden;
  }
  .rail-btn {
    width: 100%;
    height: 40px;
    flex: none;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 0;
    color: var(--muted);
    position: relative;
    font-family: var(--font-ui);
    border-radius: 0;
  }
  .shell.rail-expanded .rail-btn {
    justify-content: flex-start;
    padding: 0 14px;
  }
  .rail-btn:focus-visible {
    outline-offset: -2px;
  }
  .rail-label {
    font-size: 0.9286rem;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1;
    text-align: left;
  }
  .rail-dot {
    position: absolute;
    top: 9px;
    right: 12px;
    width: 7px;
    height: 7px;
    border-radius: var(--radius-full);
    pointer-events: none;
  }
  .shell.rail-expanded .rail-dot {
    position: static;
    flex: none;
    margin-left: auto;
  }
  .rail-dot.ok {
    background: var(--teal);
  }
  .rail-dot.warn {
    background: var(--accent);
  }
  .rail-dot.err {
    background: var(--red);
  }
  .rail-btn:hover {
    background: var(--surface-hover);
    color: var(--text);
  }
  .rail-btn.active {
    background: var(--surface-2);
    color: var(--text);
  }
  .rail-btn.active .rail-label {
    font-weight: 600;
  }
  .rail-btn.active::before {
    content: '';
    position: absolute;
    left: 0;
    top: 0;
    bottom: 0;
    width: var(--indicator-w);
    background: var(--accent);
    pointer-events: none;
  }
  .rail-toggle {
    margin-top: 4px;
    border-top: 1px solid var(--border);
  }
  .rail-spacer {
    flex: 1;
  }

  .main {
    grid-row: 1 / 2;
    overflow: hidden;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 0;
    min-width: 0;
    min-height: 0;
  }
  .view-keep {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    gap: 0;
    overflow: hidden;
  }
  .view-keep.hidden {
    display: none;
  }

  .skel-rail {
    width: 36px;
    height: 36px;
    margin: 0 auto;
    border-radius: var(--radius-md);
  }
  .shell.rail-expanded .skel-rail {
    width: calc(100% - 24px);
    height: 32px;
  }
  .skel-page {
    padding: 18px 24px 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .skel-head-stack {
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 45%;
  }
  .skel-title {
    height: 26px;
    width: 140px;
  }
  .skel-sub {
    height: 14px;
    width: 100%;
  }
  .skel-table {
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .skel-row {
    height: 24px;
    width: 100%;
  }
  .skel-log-title {
    height: 12px;
    width: 110px;
  }
  .skel-status-left {
    height: 10px;
    width: 180px;
  }
  .skel-status-right {
    height: 10px;
    width: 120px;
  }

  .log-drawer-skel {
    grid-column: 2 / -1;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
  }
  .log-head-skel {
    min-height: 40px;
    display: flex;
    align-items: center;
    padding: 6px 14px;
    background: var(--bg-ctx);
  }

  .statusbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 0 14px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    color: var(--muted);
    overflow: hidden;
    white-space: nowrap;
  }
  .status-group {
    display: flex;
    align-items: center;
    gap: 16px;
    min-width: 0;
    overflow: hidden;
  }
  .status-group > * {
    flex: none;
  }
  .status-ok {
    color: var(--teal);
  }
  .status-warn {
    color: var(--accent);
  }
  .status-err {
    color: var(--red);
  }
  .status-link {
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    color: inherit;
  }
  .status-link:hover {
    text-decoration: underline;
  }
  .status-meta {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  .fatal {
    padding: 40px;
    color: var(--text-2);
  }

  @media (max-width: 980px) {
    .status-group {
      gap: 10px;
    }
  }
  @media (max-width: 880px) {
    .status-meta {
      display: none;
    }
  }
</style>
