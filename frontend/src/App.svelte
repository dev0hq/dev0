<script lang="ts">
  import { onMount, tick } from 'svelte';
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
    writeLastViewHint,
  } from './components/shell/shellHelpers';
  import {
    clearAllShellLogs,
    closeShellWindowByName,
    createShellBus,
    startShellSession,
  } from './components/shell/shellRuntime';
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
  import type { ModuleSpec } from './lib/moduleTypes';
  import {
    clampLogDrawerHeight,
    computeNextModuleToggleConfig,
    createShellComponentLoaders,
    createShellContext,
    persistShellConfig,
    pruneVisitedKeepAlive,
    removeModalEntry,
    resolveAllowedView,
    type LoadedModalComp,
    type LoadedViewComp,
  } from './lib/shellHelpers';
  import { loadPref, savePref } from './lib/ui';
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
  let loadedViews = $state<Record<string, LoadedViewComp>>({});
  let loadedModals = $state<Record<string, LoadedModalComp>>({});
  let openModals = $state<Record<string, boolean>>({});
  let paletteOpen = $state(false);
  let popoutTitleSuffix = $state('');
  let railExpanded = $state(loadPref('railExpanded', 'false') === 'true');
  let logCollapsed = $state(loadPref('logCollapsed', 'true') === 'true');
  let logDrawerHeight = $state(clampLogDrawerHeight(loadPref('logDrawerHeight', '160')));
  let saveState = $state('');
  let loadError = $state('');
  let localLogSeq = 0;
  let unmounted = false;

  const bootedModuleIds = new Set<string>();
  const allModules = $derived<ModuleSpec[]>(mergeModulesWithManifests(DISCOVERED_MODULES, payload?.modules));
  const keepAliveIds = $derived(getKeepAliveIds(allModules));
  const visibleModules = $derived(getVisibleModules(allModules, cfg?.enabledModules, cfg?.disabledModules));
  const rail = $derived(partitionRailModules(visibleModules));
  const allModals = $derived(collectModals(visibleModules));
  const popoutBaseTitle = $derived(getPopoutBaseTitle(popoutModuleId));
  const { ensureViewLoaded, ensureModalLoaded } = createShellComponentLoaders({
    getAllModules: () => allModules,
    getAllModals: () => allModals,
    getLoadedViews: () => loadedViews,
    getLoadedModals: () => loadedModals,
    isUnmounted: () => unmounted,
    onViewLoaded: (id, comp) => (loadedViews = { ...loadedViews, [id]: comp }),
    onModalLoaded: (id, comp) => (loadedModals = { ...loadedModals, [id]: comp }),
    onError: (msg) => pushLog('shell', 'err', msg),
  });

  const setLogDrawerHeight = (px: number) => {
    logDrawerHeight = px;
    savePref('logDrawerHeight', String(px));
  };
  const toggleLogs = () => {
    logCollapsed = !logCollapsed;
    savePref('logCollapsed', String(logCollapsed));
  };
  const toggleRail = () => {
    railExpanded = !railExpanded;
    savePref('railExpanded', String(railExpanded));
  };
  function pushLog(source: string, level: string, message: string) {
    const ts = new Date().toTimeString().slice(0, 8);
    logStore.prepend({ id: -++localLogSeq, ts, source, level, message, raw: message });
    if (level === 'ok' || level === 'err' || level === 'warn') toast.show(level, message);
  }
  const getData = <T,>(key: string, fallback: T): T => (key in moduleData ? (moduleData[key] as T) : fallback);
  const setData = <T,>(key: string, value: T) => {
    moduleData = { ...moduleData, [key]: value };
  };

  async function openModal(id: string) {
    openModals = { ...openModals, [id]: true };
    await ensureModalLoaded(id);
  }

  function closeModal(id: string) {
    const next = removeModalEntry(openModals, id);
    if (next) openModals = next;
  }

  async function selectView(id: string) {
    const allowed = resolveAllowedView(visibleModules, id);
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
    visitedKeepAlive = pruneVisitedKeepAlive(visitedKeepAlive, enabled);
    if (!enabled.has(activeView)) {
      void selectView(allModules.find((m) => enabled.has(m.id))?.id ?? 'settings');
    }
  }

  function handleSaveConfig(next: Config, note = 'Settings saved'): Promise<Config | null> {
    const prev = cfg;
    return persistShellConfig({
      next,
      saveConfig: coreApi.saveConfig,
      isUnmounted: () => unmounted,
      onSaving: () => (saveState = 'Saving'),
      onSaved: (saved) => {
        cfg = saved;
        applyShellAppearance(saved);
        syncKeptAliveModules(saved);
        saveState = note;
        pushLog('config', 'ok', note);
        bus.emit('config:saved', { prev, next: saved });
      },
      onError: (msg) => {
        saveState = msg;
        pushLog('config', 'err', msg);
      },
    });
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
    const nextCfg = computeNextModuleToggleConfig(allModules, visibleModules, cfg, id);
    if (!nextCfg) return;
    cfg = nextCfg;
    syncKeptAliveModules(nextCfg);
  }

  const closeCurrentWindow = () => closeShellWindowByName(currentWindowName);

  const shellCtx = $derived(
    createShellContext(payload, cfg, {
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
      clearLogs: clearAllShellLogs,
      toggleLogs,
      openModal,
      closeModal,
      openPalette: () => (paletteOpen = true),
      runDeduped: bus.runDeduped,
      emit: bus.emit,
      on: bus.on,
    }),
  );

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

  onMount(() =>
    startShellSession({
      listeners: {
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
      },
      ensureViewLoaded,
      openModal,
      isUnmounted: () => unmounted,
      onHydrated: (boot, seeded) => {
        payload = boot;
        cfg = boot.config;
        moduleData = seeded;
      },
      onActiveView: (id) => (activeView = id),
      onError: (msg) => (loadError = msg),
      onDispose: () => {
        unmounted = true;
        toast.dispose();
      },
    }),
  );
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
            onClear={clearAllShellLogs}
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
