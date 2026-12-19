<script lang="ts">
  import { onMount, type Component } from 'svelte';
  import Icon from './components/Icon.svelte';
  import TitleBar from './components/TitleBar.svelte';
  import LogDrawer from './components/LogDrawer.svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import ToastStack from './components/ToastStack.svelte';
  import { coreApi } from './lib/coreApi';
  import { logsApi } from './modules/logs/api';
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
  import type {
    CommandEntry,
    ModuleSpec,
    ShellContext,
    ShellEventHandler,
  } from './lib/moduleTypes';
  import { accentInkFor, loadPref, savePref, type ToastItem } from './lib/ui';
  import type { BootstrapPayload, Config, LogEntry, ThemeMode } from './lib/types';

  let payload = $state<BootstrapPayload | null>(null);
  let cfg = $state<Config | null>(null);
  let logs = $state<LogEntry[]>([]);
  let moduleData = $state<Record<string, unknown>>({});
  let activeView = $state('services');
  let visitedKeepAlive = $state<Record<string, boolean>>({});
  let loadedViews = $state<Record<string, Component<{ ctx: ShellContext }>>>({});
  let loadedModals = $state<Record<string, Component<{ ctx: ShellContext; onClose: () => void }>>>({});
  let openModals = $state<Record<string, boolean>>({});
  let paletteOpen = $state(false);
  let logCollapsed = $state(loadPref('logCollapsed', 'true') === 'true');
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

  const allModules = $derived<ModuleSpec[]>(
    mergeModulesWithManifests(DISCOVERED_MODULES, payload?.modules),
  );
  const keepAliveIds = $derived(getKeepAliveIds(allModules));
  const visibleModules = $derived(getVisibleModules(allModules, cfg?.enabledModules));
  const rail = $derived(partitionRailModules(visibleModules));
  const allModals = $derived(collectModals(visibleModules));

  function clearToastTimer(id: number) {
    const timer = toastTimers.get(id);
    if (timer !== undefined) {
      clearTimeout(timer);
      toastTimers.delete(id);
    }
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
    const timer = setTimeout(() => {
      toastTimers.delete(id);
      toasts = toasts.filter((t) => t.id !== id);
    }, 3200);
    toastTimers.set(id, timer);
  }

  function dismissToast(id: number) {
    clearToastTimer(id);
    toasts = toasts.filter((t) => t.id !== id);
  }

  function toggleLogs() {
    logCollapsed = !logCollapsed;
    savePref('logCollapsed', String(logCollapsed));
  }

  function pushLog(source: string, level: string, message: string) {
    const ts = new Date().toTimeString().slice(0, 8);
    logs = [{ id: -++localLogSeq, ts, source, level, message, raw: message }, ...logs.slice(0, 149)];
    if (level === 'ok' || level === 'err' || level === 'warn') {
      showToast(level, message);
    }
  }

  function applyAppearance(nextCfg: Config) {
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
    await ensureViewLoaded(allowed);
    await coreApi.saveLastView(allowed);
  }

  async function setTheme(mode: ThemeMode) {
    if (!cfg) return;
    cfg = { ...cfg, theme: mode };
    applyAppearance(cfg);
    await handleSaveConfig(cfg, `Theme set to ${mode}`);
  }

  function syncKeptAliveModules(nextCfg: Config) {
    const enabled = new Set(getVisibleModules(allModules, nextCfg.enabledModules).map((m) => m.id));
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
    const set = new Set(cfg.enabledModules);
    if (set.has(id)) {
      if (set.size <= 2) return;
      set.delete(id);
    } else {
      set.add(id);
    }
    const nextCfg = { ...cfg, enabledModules: Array.from(set) };
    cfg = nextCfg;
    syncKeptAliveModules(nextCfg);
  }

  async function clearAllLogs() {
    await logsApi.clearLogs();
    logs = [];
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
      logs,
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
  const commands = $derived.by<CommandEntry[]>(() => {
    if (!shellCtx) return [];
    const themeCmds: CommandEntry[] = (['system', 'dark', 'light'] as ThemeMode[]).map((mode) => ({
      id: `theme-${mode}`,
      label: `Theme: ${mode[0].toUpperCase() + mode.slice(1)}`,
      group: 'Appearance',
      action: () => setTheme(mode),
    }));
    return [...collectCommands(visibleModules, shellCtx), ...themeCmds];
  });

  const activeSpec = $derived(visibleModules.find((m) => m.id === activeView) ?? null);
  const keepAliveVisible = $derived(
    visibleModules.filter((m) => m.keepAlive && visitedKeepAlive[m.id] && loadedViews[m.id]),
  );

  $effect(() => {
    const enabled = cfg?.enabledModules;
    if (keepAliveIds.has(activeView) && (!enabled || enabled.includes(activeView)) && !visitedKeepAlive[activeView]) {
      visitedKeepAlive = { ...visitedKeepAlive, [activeView]: true };
    }
  });

  $effect(() => {
    if (!shellCtx) return;
    for (const mod of visibleModules) {
      if (mod.onBoot && !bootedModuleIds.has(mod.id)) {
        bootedModuleIds.add(mod.id);
        void mod.onBoot(shellCtx);
      }
    }
  });

  $effect(() => {
    if (payload && cfg && activeView) {
      void ensureViewLoaded(activeView);
    }
  });

  onMount(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onScheme = () => { if (cfg && cfg.theme === 'system') applyAppearance(cfg); };
    mq.addEventListener('change', onScheme);

    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        paletteOpen = !paletteOpen;
      } else if ((e.ctrlKey || e.metaKey) && e.key === '`') {
        e.preventDefault();
        toggleLogs();
      }
    };
    window.addEventListener('keydown', onKey);

    (async () => {
      try {
        const boot = await coreApi.bootstrap();
        if (unmounted) return;
        payload = boot;
        cfg = boot.config;
        moduleData = seedModuleData(boot);
        logs = boot.logs;
        const merged = mergeModulesWithManifests(DISCOVERED_MODULES, boot.modules);
        const visible = getVisibleModules(merged, boot.config.enabledModules);
        const initial = visible.some((m) => m.id === boot.lastView)
          ? boot.lastView
          : (visible[0]?.id ?? 'settings');
        activeView = initial;
        applyAppearance(boot.config);
        await ensureViewLoaded(initial);
      } catch (err) {
        if (unmounted) return;
        loadError = String(err);
      }
    })();

    return () => {
      unmounted = true;
      for (const timer of toastTimers.values()) clearTimeout(timer);
      toastTimers.clear();
      mq.removeEventListener('change', onScheme);
      window.removeEventListener('keydown', onKey);
    };
  });
</script>

<div class="window">
  <TitleBar
    ready={Boolean(payload)}
    theme={cfg?.theme}
    minimizeToTray={cfg?.minimizeToTray ?? true}
    {quickActions}
    ctx={shellCtx}
    onOpenPalette={() => (paletteOpen = true)}
    onSetTheme={setTheme}
  />

  {#if loadError}
    <div class="fatal"><h1>Startup failed</h1><p>{loadError}</p></div>
  {:else if !payload || !cfg || !shellCtx}
    <div class="shell log-collapsed" aria-busy="true" aria-label="Loading dev0">
      <div class="rail">
        {#each [1, 2, 3, 4, 5, 6] as n (n)}
          <div class="skel" style="width:42px;height:42px;border-radius:6px;"></div>
        {/each}
      </div>
      <main class="main">
        <div class="page-head">
          <div style="display:flex;flex-direction:column;gap:8px;width:45%;">
            <div class="skel" style="height:26px;width:140px;"></div>
            <div class="skel" style="height:14px;width:100%;"></div>
          </div>
        </div>
        <div class="table-wrap" style="padding:14px;display:flex;flex-direction:column;gap:12px;">
          {#each [1, 2, 3, 4, 5] as n (n)}
            <div class="skel" style="height:24px;width:100%;"></div>
          {/each}
        </div>
      </main>
      <section class="log-drawer-skel">
        <div class="log-head-skel"><div class="skel" style="height:12px;width:110px;"></div></div>
      </section>
    </div>
    <footer class="statusbar">
      <div class="skel" style="height:10px;width:180px;"></div>
      <div class="skel" style="height:10px;width:120px;"></div>
    </footer>
  {:else}
    <div class="shell" class:log-collapsed={logCollapsed}>
      <nav class="rail" aria-label="Primary modules">
        {#each rail.top as mod (mod.id)}
          {@const CustomIcon = mod.iconComponent}
          <button
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            title={mod.label}
            aria-label={mod.label}
            onclick={() => selectView(mod.id)}
          >
            {#if CustomIcon}
              <CustomIcon size={18} />
            {:else}
              <Icon name={mod.icon} size={18} />
            {/if}
          </button>
        {/each}
        <div class="rail-spacer"></div>
        {#each rail.bottom as mod (mod.id)}
          {@const CustomIcon = mod.iconComponent}
          <button
            class="rail-btn"
            class:active={activeView === mod.id}
            type="button"
            title={mod.label}
            aria-label={mod.label}
            onclick={() => selectView(mod.id)}
          >
            {#if CustomIcon}
              <CustomIcon size={18} />
            {:else}
              <Icon name={mod.icon} size={18} />
            {/if}
          </button>
        {/each}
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

      <LogDrawer {logs} collapsed={logCollapsed} onOpenLogs={() => selectView('logs')} onToggle={toggleLogs} />
    </div>

    <footer class="statusbar">
      <div class="status-group">
        {#each statusItems.filter((i) => (i.order ?? 100) < 80) as item (item.id)}
          {@const tone = item.tone?.(shellCtx) ?? 'muted'}
          {#if item.onClick}
            <button
              class="status-link"
              class:status-ok={tone === 'ok'}
              class:status-warn={tone === 'warn'}
              type="button"
              onclick={() => item.onClick?.(shellCtx)}
            >{item.label(shellCtx)}</button>
          {:else}
            <span class:status-ok={tone === 'ok'} class:status-warn={tone === 'warn'}>{item.label(shellCtx)}</span>
          {/if}
        {/each}
      </div>
      <div class="status-group">
        {#each statusItems.filter((i) => (i.order ?? 100) >= 80) as item (item.id)}
          {@const tone = item.tone?.(shellCtx) ?? 'muted'}
          {#if item.onClick}
            <button
              class="status-link"
              class:status-ok={tone === 'ok'}
              class:status-warn={tone === 'warn'}
              type="button"
              onclick={() => item.onClick?.(shellCtx)}
            >{item.label(shellCtx)}</button>
          {:else}
            <span class:status-ok={tone === 'ok'} class:status-warn={tone === 'warn'}>{item.label(shellCtx)}</span>
          {/if}
        {/each}
        <span>Theme: {cfg.theme}</span>
        <span>{payload.goVersion}</span>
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
<ToastStack items={toasts} onDismiss={dismissToast} />

<style>
  .window { display: grid; grid-template-rows: 40px 1fr 28px; height: 100dvh; background: var(--bg); border: 1px solid var(--border); overflow: hidden; }
  .shell { display: grid; grid-template-columns: 60px 1fr; grid-template-rows: 1fr 148px; min-height: 0; }
  .shell.log-collapsed { grid-template-rows: 1fr 40px; }
  .rail { grid-row: 1 / 3; background: var(--bg-deep); border-right: 1px solid var(--border); display: flex; flex-direction: column; align-items: center; padding: 10px 0; gap: 6px; overflow-y: auto; }
  .rail-btn { width: 42px; height: 42px; flex: none; border-radius: 6px; display: grid; place-items: center; color: var(--muted); }
  .rail-btn:hover { background: var(--surface); color: var(--text); }
  .rail-btn.active { background: var(--accent-bg); color: var(--accent); border: 1px solid var(--accent-border); }
  .rail-spacer { flex: 1; }

  .main { grid-row: 1 / 2; overflow-y: auto; padding: 18px 24px 24px; display: flex; flex-direction: column; gap: 16px; min-width: 0; }
  .view-keep { display: flex; flex-direction: column; flex: 1; min-height: 0; gap: 16px; }
  .view-keep.hidden { display: none; }

  .log-drawer-skel { grid-column: 2 / -1; background: var(--bg-deep); border-top: 1px solid var(--border); }
  .log-head-skel { min-height: 40px; display: flex; align-items: center; padding: 6px 14px; background: var(--bg-ctx); }

  .statusbar { display: flex; align-items: center; justify-content: space-between; padding: 0 14px; background: var(--bg-deep); border-top: 1px solid var(--border); font-family: var(--font-mono); font-size: 12px; color: var(--muted); }
  .status-group { display: flex; align-items: center; gap: 16px; }
  .status-ok { color: var(--teal); }
  .status-warn { color: var(--accent); }
  .status-link { font-family: var(--font-mono); font-size: 12px; color: inherit; }
  .status-link:hover { text-decoration: underline; }
  .fatal { padding: 40px; color: var(--text-2); }

  @media (max-width: 980px) {
    .shell { grid-template-columns: 56px 1fr; }
  }
</style>
