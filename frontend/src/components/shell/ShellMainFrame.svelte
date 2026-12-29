<script lang="ts">
  import TitleBar from '../TitleBar.svelte';
  import ShellRail from './ShellRail.svelte';
  import ShellSkeleton from './ShellSkeleton.svelte';
  import ShellStatusBar from './ShellStatusBar.svelte';
  import type { ShellOverlays } from './shellRuntime';
  import { coreApi } from '../../lib/coreApi';
  import type { RailCluster } from '../../lib/moduleRegistry';
  import type { ModuleSpec, ShellContext, StatusItemSpec } from '../../lib/moduleTypes';
  import type { LoadedViewComp } from '../../lib/shellHelpers';
  import { isPopoutModule } from '../../lib/window';
  import type { BootstrapPayload, Config } from '../../lib/types';

  interface Props {
    payload: BootstrapPayload | null;
    cfg: Config | null;
    shellCtx: ShellContext | null;
    loadError: string;
    currentWindowName: string;
    activeView: string;
    railExpanded: boolean;
    drawerVisible: boolean;
    logCollapsed: boolean;
    logDrawerHeight: number;
    railGroups: RailCluster[];
    railBottom: ModuleSpec[];
    activeSpec: ModuleSpec | null;
    keepAliveVisible: ModuleSpec[];
    loadedViews: Record<string, LoadedViewComp>;
    overlays: ShellOverlays;
    statusLeft: StatusItemSpec[];
    statusRight: StatusItemSpec[];
    onOpenPalette: () => void;
    onSelectView: (id: string) => void | Promise<void>;
    onToggleRail: () => void;
    onToggleLogs: () => void;
    onClearLogs: () => void | Promise<void>;
    onResizeLogDrawer: (px: number) => void;
  }

  let {
    payload,
    cfg,
    shellCtx,
    loadError,
    currentWindowName,
    activeView,
    railExpanded,
    drawerVisible,
    logCollapsed,
    logDrawerHeight,
    railGroups,
    railBottom,
    activeSpec,
    keepAliveVisible,
    loadedViews,
    overlays,
    statusLeft,
    statusRight,
    onOpenPalette,
    onSelectView,
    onToggleRail,
    onToggleLogs,
    onClearLogs,
    onResizeLogDrawer,
  }: Props = $props();
</script>

<div class="window">
  <TitleBar
    ready={Boolean(payload)}
    minimizeToTray={cfg?.minimizeToTray ?? true}
    windowName={currentWindowName}
    paletteShortcut={cfg?.keybindings?.palette || 'Ctrl+K'}
    ctx={shellCtx}
    {onOpenPalette}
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
      class={['shell', { 'log-collapsed': Boolean(!drawerVisible), 'rail-expanded': Boolean(railExpanded) }]}
      style:grid-template-rows={drawerVisible ? `1fr ${logDrawerHeight}px` : undefined}
    >
      <ShellRail
        groups={railGroups}
        bottom={railBottom}
        ctx={shellCtx}
        {activeView}
        expanded={railExpanded}
        paletteShortcut={cfg?.keybindings?.palette || 'Ctrl+K'}
        onSelectView={(id) => void onSelectView(id)}
        onToggleExpanded={onToggleRail}
      />
      <main class="main">
        {#if activeSpec && !activeSpec.keepAlive}
          {const ActiveView = $derived(loadedViews[activeSpec.id])}
          {#if ActiveView}<ActiveView ctx={shellCtx} />{/if}
        {/if}
        {#each keepAliveVisible as mod (mod.id)}
          {const KeptView = $derived(loadedViews[mod.id])}
          <div class={['view-keep', { hidden: Boolean(activeView !== mod.id) }]}><KeptView ctx={shellCtx} /></div>
        {/each}
      </main>
      {#if overlays.logDrawer}
        {const LogDrawerComp = $derived(overlays.logDrawer)}
        <LogDrawerComp
          collapsed={!drawerVisible}
          shortcut={cfg?.keybindings?.logs || 'Ctrl+`'}
          onOpenLogs={() => onSelectView('logs')}
          onToggle={onToggleLogs}
          onClear={onClearLogs}
          onResizeHeight={onResizeLogDrawer}
        />
      {/if}
    </div>
    <ShellStatusBar
      left={statusLeft}
      right={statusRight}
      ctx={shellCtx}
      {logCollapsed}
      logShortcut={cfg?.keybindings?.logs || 'Ctrl+`'}
      showLogToggle={activeView !== 'logs'}
      {onToggleLogs}
    />
  {/if}
</div>
