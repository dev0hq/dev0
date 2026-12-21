<script lang="ts">
  import { onMount, tick, type Component } from 'svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import LogDrawer from './components/LogDrawer.svelte';
  import TitleBar from './components/TitleBar.svelte';
  import ToastStack from './components/ToastStack.svelte';
  import McpApprovalModal from './components/shell/McpApprovalModal.svelte';
  import ShellPopout from './components/shell/ShellPopout.svelte';
  import ShellRail from './components/shell/ShellRail.svelte';
  import ShellSkeleton from './components/shell/ShellSkeleton.svelte';
  import ShellStatusBar from './components/shell/ShellStatusBar.svelte';
  import {
    applyShellAppearance,
    buildShellCommands,
    getPopoutBaseTitle,
    partitionStatusItems,
    readLastViewHint,
    seedModuleData,
    writeLastViewHint,
  } from './components/shell/shellHelpers';
  import { attachShellListeners, createShellBus } from './components/shell/shellRuntime';
  import { createToastState } from './components/shell/toastState.svelte';
  import { TooltipProvider } from './components/ui';
  import { coreApi } from './lib/coreApi';
  import { logStore } from './lib/logStore.svelte';
  import { DISCOVERED_MODULES } from './lib/moduleLoader';
  import {
    collectModals,
    collectStatusItems,
    getKeepAliveIds,
    getVisibleModules,
    mergeModulesWithManifests,
    partitionRailModules,
  } from './lib/moduleRegistry';
  import type { ModuleSpec, ShellContext } from './lib/moduleTypes';
  import { loadPref, savePref, setClipboardFallback } from './lib/ui';
  import { isPopoutModule, parseWindowLocation } from './lib/window';
  import type { BootstrapPayload, Config, Site, ThemeMode } from './lib/types';

  const winLoc = parseWindowLocation(typeof window !== 'undefined' ? window.location.search : '');
  const windowMode = winLoc.mode;
  const popoutModuleId = winLoc.moduleId;
  const popoutTargetId = winLoc.targetId;
  const currentWindowName = winLoc.windowName;
  const popoverModulePromise = windowMode === 'popover' ? import('./components/TrayPopover.svelte') : null;

  const toast = createToastState();
  const bus = createShellBus();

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
  let localLogSeq = 0;
  let unmounted = false;

  const loadingViewIds = new Set<string>();
  const loadingModalIds = new Set<string>();
  const bootedModuleIds = new Set<string>();

  const allModules = $derived<ModuleSpec[]>(mergeModulesWithManifests(DISCOVERED_MODULES, payload?.modules));
  const keepAliveIds = $derived(getKeepAliveIds(allModules));
  const visibleModules = $derived(getVisibleModules(allModules, cfg?.enabledModules, cfg?.disabledModules));
  const rail = $derived(partitionRailModules(visibleModules));
  const allModals = $derived(collectModals(visibleModules));
  const popoutBaseTitle = $derived(getPopoutBaseTitle(popoutModuleId));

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
  function pushLog(source: string, level: string, message: string) {
    const ts = new Date().toTimeString().slice(0, 8);
    logStore.prepend({ id: -++localLogSeq, ts, source, level, message, raw: message });
    if (level === 'ok' || level === 'err' || level === 'warn') toast.show(level, message);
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
      if (!unmounted) loadedViews = { ...loadedViews, [id]: mod.default };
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
      if (!unmounted) loadedModals = { ...loadedModals, [id]: mod.default };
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
    applyShellAppearance(cfg);
    await handleSaveConfig(cfg, `Theme set to ${mode}`);
  }

  function syncKeptAliveModules(nextCfg: Config) {
    const enabled = new Set(
      getVisibleModules(allModules, nextCfg.enabledModules, nextCfg.disabledModules).map((m) => m.id),
    );
    const nextVisited: Record<string, boolean> = {};
    for (const id of Object.keys(visitedKeepAlive)) if (enabled.has(id)) nextVisited[id] = visitedKeepAlive[id];
    visitedKeepAlive = nextVisited;
    if (!enabled.has(activeView)) {
      void selectView(allModules.find((m) => enabled.has(m.id))?.id ?? 'settings');
    }
  }

  async function handleSaveConfig(next: Config, note = 'Settings saved'): Promise<Config | null> {
    saveState = 'Saving';
    const prev = cfg;
    try {
      const saved = await coreApi.saveConfig(next);
      if (unmounted) return null;
      cfg = saved;
      applyShellAppearance(saved);
      syncKeptAliveModules(saved);
      saveState = note;
      pushLog('config', 'ok', note);
      bus.emit('config:saved', { prev, next: saved });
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
    applyShellAppearance(next);
    syncKeptAliveModules(next);
    bus.emit('services:refresh');
    bus.emit('sites:refresh');
  }

  function toggleModule(id: string) {
    if (!cfg) return;
    const spec = allModules.find((m) => m.id === id);
    if (spec?.required) return;
    const set = new Set(getVisibleModules(allModules, cfg.enabledModules, cfg.disabledModules).map((m) => m.id));
    if (set.has(id)) {
      if (set.size <= 2) return;
      set.delete(id);
    } else set.add(id);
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

  function closeCurrentWindow() {
    if (coreApi.isDesktop() && currentWindowName !== 'main') void coreApi.windowControl(currentWindowName, 'close');
    else window.close();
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
      applyAppearance: applyShellAppearance,
      saveConfig: handleSaveConfig,
      onConfigImported: handleConfigImported,
      toggleModule,
      pushLog,
      clearLogs: clearAllLogs,
      toggleLogs,
      openModal,
      closeModal,
      openPalette: () => (paletteOpen = true),
      runDeduped: bus.runDeduped,
      emit: bus.emit,
      on: bus.on,
    };
  });

  const partitionedStatus = $derived(
    partitionStatusItems(shellCtx ? collectStatusItems(visibleModules, shellCtx) : []),
  );
  const drawerVisible = $derived(!logCollapsed && activeView !== 'logs');
  const commands = $derived(
    shellCtx
      ? buildShellCommands({
          shellCtx,
          visibleModules,
          sitesList: getData<Site[]>('sites', []),
          onSetTheme: setTheme,
          onToast: toast.show,
        })
      : [],
  );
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
    if (windowMode !== 'popover' && payload && cfg && activeView) void ensureViewLoaded(activeView);
  });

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
          applyShellAppearance(boot.config);
          await openModal('mailpit');
        } else {
          activeView = popoutModuleId;
          applyShellAppearance(boot.config);
          await ensureViewLoaded(popoutModuleId);
        }
      } else {
        const initial = visible.some((m) => m.id === boot.lastView) ? boot.lastView : (visible[0]?.id ?? 'settings');
        activeView = initial;
        writeLastViewHint(initial);
        applyShellAppearance(boot.config);
        if (initial === predictedView && predictedLoad) await predictedLoad;
        else await ensureViewLoaded(initial);
      }
    } catch (err) {
      if (!unmounted) loadError = String(err);
    }
  }

  onMount(() => {
    if (coreApi.isDesktop()) setClipboardFallback((text) => coreApi.setClipboardText(text));
    if (windowMode === 'popover') {
      return () => {
        unmounted = true;
      };
    }
    const detach = attachShellListeners({
      windowMode,
      popoutModuleId,
      getVisibleModules: () => visibleModules,
      getRailTopModules: () => rail.top,
      getAllModalIds: () => new Set(allModals.map((m) => m.id)),
      getTheme: () => cfg,
      onConfigChanged: (next) => (cfg = next),
      onTogglePalette: () => (paletteOpen = !paletteOpen),
      onOpenModal: (id) => void openModal(id),
      onToggleLogs: toggleLogs,
      onSelectView: (id) => void selectView(id),
      onEmitRefresh: () => bus.emit('shell:refresh'),
      onPopoutTitle: (s) => (popoutTitleSuffix = s),
      onToast: toast.show,
      onPushLog: pushLog,
      onBus: bus.on,
    });
    void bootApp();
    return () => {
      unmounted = true;
      toast.dispose();
      detach();
    };
  });
</script>

{#if windowMode === 'popover' && popoverModulePromise}
  {#await popoverModulePromise then mod}
    {@const Popover = mod.default}
    <Popover />
  {/await}
{:else if windowMode === 'module' && popoutModuleId}
  <ShellPopout
    ready={Boolean(payload)}
    windowName={currentWindowName}
    {popoutModuleId}
    {popoutBaseTitle}
    {popoutTitleSuffix}
    {loadError}
    {shellCtx}
    {loadedViews}
    {loadedModals}
    {openModals}
    {allModals}
    toasts={toast.items}
    onOpenPalette={() => (paletteOpen = true)}
    onCloseModal={closeModal}
    onCloseWindow={closeCurrentWindow}
    onDismissToast={toast.dismiss}
    onPauseToast={toast.pause}
    onResumeToast={toast.resume}
  />
{:else}
  <TooltipProvider delayDuration={350} skipDelayDuration={200}>
    <div class="window">
      <TitleBar
        ready={Boolean(payload)}
        minimizeToTray={cfg?.minimizeToTray ?? true}
        windowName={currentWindowName}
        paletteShortcut={cfg?.keybindings?.palette || 'Ctrl+K'}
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
        <ShellSkeleton {railExpanded} />
      {:else}
        <div
          class="shell"
          class:log-collapsed={!drawerVisible}
          class:rail-expanded={railExpanded}
          style:grid-template-rows={drawerVisible ? `1fr ${logDrawerHeight}px` : undefined}
        >
          <ShellRail
            groups={rail.groups}
            bottom={rail.bottom}
            ctx={shellCtx}
            {activeView}
            expanded={railExpanded}
            paletteShortcut={cfg?.keybindings?.palette || 'Ctrl+K'}
            onSelectView={(id) => void selectView(id)}
            onToggleExpanded={toggleRail}
          />
          <main class="main">
            {#if activeSpec && !activeSpec.keepAlive}
              {@const ActiveView = loadedViews[activeSpec.id]}
              {#if ActiveView}<ActiveView ctx={shellCtx} />{/if}
            {/if}
            {#each keepAliveVisible as mod (mod.id)}
              {@const KeptView = loadedViews[mod.id]}
              <div class="view-keep" class:hidden={activeView !== mod.id}><KeptView ctx={shellCtx} /></div>
            {/each}
          </main>
          <LogDrawer
            collapsed={!drawerVisible}
            shortcut={cfg?.keybindings?.logs || 'Ctrl+`'}
            onOpenLogs={() => selectView('logs')}
            onToggle={toggleLogs}
            onClear={clearAllLogs}
            onResizeHeight={setLogDrawerHeight}
          />
        </div>
        <ShellStatusBar
          left={partitionedStatus.left}
          right={partitionedStatus.right}
          ctx={shellCtx}
          {logCollapsed}
          logShortcut={cfg?.keybindings?.logs || 'Ctrl+`'}
          showLogToggle={activeView !== 'logs'}
          onToggleLogs={toggleLogs}
        />
        {#each allModals as modal (modal.id)}
          {#if openModals[modal.id] && loadedModals[modal.id]}
            {@const ModalComp = loadedModals[modal.id]}
            <ModalComp ctx={shellCtx} onClose={() => closeModal(modal.id)} />
          {/if}
        {/each}
      {/if}
    </div>
    <CommandPalette open={paletteOpen} {commands} onClose={() => (paletteOpen = false)} />
    <McpApprovalModal onLog={pushLog} />
    <ToastStack items={toast.items} onDismiss={toast.dismiss} onPause={toast.pause} onResume={toast.resume} />
  </TooltipProvider>
{/if}

<style>
  .window {
    display: grid;
    grid-template-rows: var(--titlebar-h, 38px) 1fr var(--statusbar-h, 26px);
    height: 100dvh;
    background: var(--bg);
    border: 1px solid var(--border);
    overflow: hidden;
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
    grid-template-rows: 1fr 0px;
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
  .fatal {
    padding: 40px;
    color: var(--text-2);
  }
</style>
