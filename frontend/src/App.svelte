<script lang="ts">
  import { onMount } from 'svelte';
  import AppOverlays from './components/shell/AppOverlays.svelte';
  import ShellMainFrame from './components/shell/ShellMainFrame.svelte';
  import { createShellActions } from './components/shell/shellActions';
  import {
    applyShellAppearance,
    buildShellCommands,
    getPopoutBaseTitle,
    partitionStatusItems,
  } from './components/shell/shellHelpers';
  import {
    clearAllShellLogs,
    closeShellWindowByName,
    createOverlayLoader,
    createShellBus,
    startShellSession,
    type ShellOverlays,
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
    createShellComponentLoaders,
    createShellContext,
    removeModalEntry,
    type LoadedModalComp,
    type LoadedViewComp,
  } from './lib/shellHelpers';
  import { loadPref, savePref } from './lib/ui';
  import { parseWindowLocation } from './lib/window';
  import type { BootstrapPayload, Config, Site } from './lib/types';
  import './components/shell/appShell.css';

  const winLoc = parseWindowLocation(typeof window !== 'undefined' ? window.location.search : '');
  const {
    mode: windowMode,
    moduleId: popoutModuleId,
    targetId: popoutTargetId,
    windowName: currentWindowName,
  } = winLoc;
  const popoverModulePromise = windowMode === 'popover' ? import('./components/TrayPopover.svelte') : null;
  const popoutModulePromise =
    windowMode === 'module' && popoutModuleId ? import('./components/shell/ShellPopout.svelte') : null;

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
  let mcpActive = $state(false);
  let localLogSeq = 0;
  let unmounted = false;

  // Lazy-loaded shell overlays keep the eager index.js bundle <= 80 kB raw / <= 26 kB gz.
  let overlays = $state<ShellOverlays>({ palette: null, logDrawer: null, mcpModal: null });
  const ensureOverlay = createOverlayLoader({
    getOverlays: () => overlays,
    setOverlays: (next) => (overlays = next),
    isUnmounted: () => unmounted,
  });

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
  const { selectView, setTheme, handleSaveConfig, handleConfigImported, toggleModule } = createShellActions({
    getAllModules: () => allModules,
    getVisibleModules: () => visibleModules,
    getCfg: () => cfg,
    setCfg: (next) => (cfg = next),
    getActiveView: () => activeView,
    setActiveView: (id) => (activeView = id),
    getVisitedKeepAlive: () => visitedKeepAlive,
    setVisitedKeepAlive: (next) => (visitedKeepAlive = next),
    setSaveState: (msg) => (saveState = msg),
    isUnmounted: () => unmounted,
    ensureViewLoaded,
    pushLog,
    emit: bus.emit,
  });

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
    paletteOpen && shellCtx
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
    if (paletteOpen) ensureOverlay('palette', () => import('./components/CommandPalette.svelte'));
    if (drawerVisible) ensureOverlay('logDrawer', () => import('./components/LogDrawer.svelte'));
    if ((mcpActive || cfg?.mcp?.enabled) && coreApi.isDesktop()) {
      ensureOverlay('mcpModal', () => import('./components/shell/McpApprovalModal.svelte'));
    }
  });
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
        onMcpActivity: () => (mcpActive = true),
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
    {const Popover = $derived(mod.default)}
    <Popover />
  {/await}
{:else if windowMode === 'module' && popoutModuleId && popoutModulePromise}
  {#await popoutModulePromise then mod}
    {const Popout = $derived(mod.default)}
    <Popout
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
  {/await}
{:else}
  <TooltipProvider delayDuration={350} skipDelayDuration={200}>
    <ShellMainFrame
      {payload}
      {cfg}
      {shellCtx}
      {loadError}
      {currentWindowName}
      {activeView}
      {railExpanded}
      {drawerVisible}
      {logCollapsed}
      {logDrawerHeight}
      railGroups={rail.groups}
      railBottom={rail.bottom}
      {activeSpec}
      {keepAliveVisible}
      {loadedViews}
      {overlays}
      statusLeft={partitionedStatus.left}
      statusRight={partitionedStatus.right}
      onOpenPalette={() => (paletteOpen = true)}
      onSelectView={selectView}
      onToggleRail={toggleRail}
      onToggleLogs={toggleLogs}
      onClearLogs={clearAllShellLogs}
      onResizeLogDrawer={setLogDrawerHeight}
    />
    <AppOverlays
      {overlays}
      {paletteOpen}
      {commands}
      toasts={toast.items}
      shellCtx={payload && cfg ? shellCtx : null}
      {allModals}
      {openModals}
      {loadedModals}
      onCloseModal={closeModal}
      onClosePalette={() => (paletteOpen = false)}
      onLog={pushLog}
      onBus={bus.on}
      onDismissToast={toast.dismiss}
      onPauseToast={toast.pause}
      onResumeToast={toast.resume}
    />
  </TooltipProvider>
{/if}
