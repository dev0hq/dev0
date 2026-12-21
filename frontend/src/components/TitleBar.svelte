<script lang="ts">
  import Icon from './Icon.svelte';
  import BrandMark from './BrandMark.svelte';
  import WorkspaceSwitcher from './shell/WorkspaceSwitcher.svelte';
  import { coreApi } from '../lib/coreApi';
  import type { ShellContext } from '../lib/moduleTypes';
  import type { ThemeMode } from '../lib/types';

  interface Props {
    ready: boolean;
    theme?: ThemeMode;
    minimizeToTray?: boolean;
    windowName?: string;
    popoutTitle?: string;
    paletteShortcut?: string;
    ctx?: ShellContext | null;
    onOpenPalette: () => void;
    onSetTheme?: (mode: ThemeMode) => void;
    onPopOut?: () => void;
  }

  let {
    ready,
    minimizeToTray = true,
    windowName = 'main',
    popoutTitle = '',
    paletteShortcut = 'Ctrl+K',
    ctx = null,
    onOpenPalette,
    onPopOut,
  }: Props = $props();

  const isPopout = $derived(Boolean(popoutTitle) || (Boolean(windowName) && windowName !== 'main'));

  function handleMinimize() {
    if (isPopout && coreApi.isDesktop()) {
      void coreApi.windowControl(windowName, 'minimize');
      return;
    }
    void coreApi.windowMinimize();
  }

  function handleToggleMaximize() {
    if (isPopout && coreApi.isDesktop()) {
      void coreApi.windowControl(windowName, 'toggle-maximize');
      return;
    }
    void coreApi.windowToggleMaximize();
  }

  function handleClose() {
    if (isPopout) {
      if (coreApi.isDesktop()) {
        void coreApi.windowControl(windowName, 'close');
      } else {
        window.close();
      }
      return;
    }
    void coreApi.windowClose();
  }

  function handleTitlebarDblClick(e: MouseEvent) {
    const target = e.target as HTMLElement | null;
    if (target?.closest('button, input, select, a, nav, .win-controls, .ws-switcher')) {
      return;
    }
    handleToggleMaximize();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<header class="titlebar" ondblclick={handleTitlebarDblClick}>
  <div class="top-left">
    <div class="brand">
      <BrandMark size={18} />
      <span class="brand-name">{popoutTitle || 'dev0'}</span>
    </div>
  </div>

  {#if !popoutTitle}
    <button
      class="search-trigger"
      type="button"
      aria-label="Open command palette"
      aria-keyshortcuts="Control+K"
      onclick={onOpenPalette}
    >
      <span class="search-lead">
        <Icon name="search" size={13} />
        <span class="search-label">Search…</span>
      </span>
      <span class="kbd">{paletteShortcut}</span>
    </button>
  {/if}

  <div class="top-right">
    {#if ready && !popoutTitle}
      <WorkspaceSwitcher
        compact={true}
        align="end"
        onSwitched={(res) => {
          ctx?.pushLog(
            'workspaces',
            res.errors?.length ? 'warn' : 'ok',
            `${res.action === 'down' ? 'Stopped' : 'Switched'} workspace: ${res.path}`,
          );
        }}
        onError={(msg) => ctx?.pushLog('workspaces', 'err', msg)}
        onOpenWorkspaces={ctx ? () => void ctx!.selectView('workspaces') : undefined}
      />
    {/if}
    {#if onPopOut && !popoutTitle}
      <button
        class="btn-icon pop-btn"
        type="button"
        title="Pop out active view"
        aria-label="Pop out"
        onclick={onPopOut}
      >
        <Icon name="external" size={13} />
      </button>
    {/if}
    <div class="win-controls" role="group" aria-label="Window controls">
      {#if !popoutTitle && !minimizeToTray}
        <button
          class="win-btn"
          type="button"
          title="Hide to tray"
          aria-label="Hide to tray"
          onclick={() => coreApi.windowHideToTray()}
        >
          <Icon name="tray" size={14} />
        </button>
      {/if}
      <button class="win-btn" type="button" title="Minimize" aria-label="Minimize" onclick={handleMinimize}>
        <Icon name="minimize" size={13} />
      </button>
      <button
        class="win-btn"
        type="button"
        title="Maximize or restore"
        aria-label="Maximize or restore"
        onclick={handleToggleMaximize}
      >
        <Icon name="maximize" size={12} />
      </button>
      <button
        class="win-btn close"
        type="button"
        title={!popoutTitle && minimizeToTray ? 'Minimize to tray (Exit via tray menu)' : 'Close'}
        aria-label="Close"
        onclick={handleClose}
      >
        <Icon name="close" size={14} />
      </button>
    </div>
  </div>
</header>

<style>
  .titlebar {
    --wails-draggable: drag;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    height: var(--titlebar-h, 38px);
    padding: 0 0 0 12px;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
    user-select: none;
    min-width: 0;
  }
  .top-left {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: none;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    font-family: var(--font-display);
    font-weight: 600;
    font-size: 1rem;
    letter-spacing: -0.015em;
    white-space: nowrap;
  }
  .search-trigger {
    --wails-draggable: no-drag;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex: 1;
    min-width: 140px;
    max-width: 320px;
    height: 24px;
    padding: 0 6px 0 9px;
    border-radius: var(--radius-sm);
    background: var(--surface);
    border: 1px solid transparent;
    color: var(--muted);
    font-family: var(--font-ui);
    font-size: 0.8571rem;
  }
  .search-lead {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .search-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .search-trigger:hover,
  .search-trigger:focus-visible {
    background: var(--surface-2);
    border-color: var(--border);
    color: var(--text);
  }
  .top-right {
    display: flex;
    align-items: center;
    gap: 4px;
    height: 100%;
    flex: none;
    --wails-draggable: no-drag;
  }
  .pop-btn {
    margin-right: 4px;
  }
  .win-controls {
    display: flex;
    align-items: stretch;
    height: 100%;
    margin-left: 2px;
    padding-left: 4px;
    border-left: 1px solid var(--border);
  }
  .win-btn {
    width: 38px;
    height: 100%;
    display: grid;
    place-items: center;
    color: var(--text-2);
  }
  .win-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .win-btn.close:hover {
    background: var(--win-close-bg);
    color: var(--win-close-fg);
  }
</style>
