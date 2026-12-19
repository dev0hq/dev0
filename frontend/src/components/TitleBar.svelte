<script lang="ts">
  import Icon from './Icon.svelte';
  import { UiDropdownMenu, type UiMenuItem } from './ui';
  import { coreApi } from '../lib/coreApi';
  import type { QuickActionSpec, ShellContext } from '../lib/moduleTypes';
  import type { ThemeMode } from '../lib/types';

  interface Props {
    ready: boolean;
    theme?: ThemeMode;
    minimizeToTray?: boolean;
    windowName?: string;
    popoutTitle?: string;
    paletteShortcut?: string;
    quickActions?: QuickActionSpec[];
    ctx?: ShellContext | null;
    onOpenPalette: () => void;
    onSetTheme: (mode: ThemeMode) => void;
    onPopOut?: () => void;
  }

  let {
    ready,
    theme,
    minimizeToTray = true,
    windowName = 'main',
    popoutTitle = '',
    paletteShortcut = 'Ctrl+K',
    quickActions = [],
    ctx = null,
    onOpenPalette,
    onSetTheme,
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

  const compactMenuItems = $derived<UiMenuItem[]>(
    ctx
      ? quickActions.map((act) => ({
          id: act.id,
          label: act.label,
          onSelect: () => act.onClick(ctx),
        }))
      : [],
  );

  function handleTitlebarDblClick(e: MouseEvent) {
    const target = e.target as HTMLElement | null;
    if (target?.closest('button, input, select, a, nav, .theme-seg, .win-controls, .compact-menu')) {
      return;
    }
    handleToggleMaximize();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<header class="titlebar" ondblclick={handleTitlebarDblClick}>
  <div class="top-left">
    <div class="brand">
      <div class="brand-mark">d0</div>
      <span class="brand-name">{popoutTitle || 'dev0'}</span>
    </div>
    {#if !popoutTitle && ready && ctx && quickActions.length > 0}
      <nav class="title-menus" aria-label="App quick actions">
        {#each quickActions as act (act.id)}
          <button class="menu-item" type="button" onclick={() => act.onClick(ctx!)}>{act.label}</button>
        {/each}
      </nav>
      <div class="compact-menu">
        <UiDropdownMenu label="Menu" items={compactMenuItems} showChevron={true} ariaLabel="Open quick actions menu" />
      </div>
    {/if}
  </div>

  {#if !popoutTitle}
    <button
      class="search-trigger"
      type="button"
      aria-label="Open command palette"
      aria-keyshortcuts="Control+K"
      onclick={onOpenPalette}
    >
      <span class="search-label">Search commands, sites, servers</span>
      <span class="kbd">{paletteShortcut}</span>
    </button>
  {/if}

  <div class="top-right">
    {#if theme}
      <div class="theme-seg" role="group" aria-label="Theme mode">
        {#each ['system', 'dark', 'light'] as mode (mode)}
          <button
            class="theme-opt"
            class:active={theme === mode}
            type="button"
            aria-pressed={theme === mode}
            onclick={() => onSetTheme(mode as ThemeMode)}
          >
            {mode[0].toUpperCase() + mode.slice(1)}
          </button>
        {/each}
      </div>
    {/if}
    {#if onPopOut && !popoutTitle}
      <button class="win-btn pop-btn" type="button" title="Pop out active view" aria-label="Pop out" onclick={onPopOut}>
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
      <button
        class="win-btn"
        type="button"
        title="Minimize"
        aria-label="Minimize"
        onclick={handleMinimize}
      >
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
    padding: 0 0 0 12px;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
    user-select: none;
    min-width: 0;
  }
  .top-left {
    display: flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
    flex: none;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    font-family: var(--font-display);
    font-weight: 700;
    font-size: 14px;
    white-space: nowrap;
  }
  .brand-mark {
    width: 26px;
    height: 20px;
    border-radius: 4px;
    background: var(--accent);
    color: var(--accent-ink);
    display: grid;
    place-items: center;
    font-family: var(--font-mono);
    font-weight: 600;
    font-size: 12px;
  }
  .title-menus {
    display: flex;
    align-items: center;
    gap: 2px;
    --wails-draggable: no-drag;
  }
  .compact-menu {
    display: none;
    --wails-draggable: no-drag;
  }
  .menu-item,
  :global(.compact-menu .menu-item) {
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    font-size: 13px;
    color: var(--text-2);
    white-space: nowrap;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .menu-item:hover,
  :global(.compact-menu .menu-item:hover) {
    background: var(--surface-2);
    color: var(--text);
  }
  .search-trigger {
    --wails-draggable: no-drag;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex: 1;
    min-width: 140px;
    max-width: 340px;
    height: 26px;
    padding: 0 10px;
    border-radius: 5px;
    background: var(--surface);
    border: 1px solid var(--border);
    color: var(--text-2);
    font-size: 13px;
  }
  .search-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .search-trigger:hover {
    border-color: var(--border-strong);
    color: var(--text);
  }
  .kbd {
    font-family: var(--font-mono);
    font-size: 11px;
    padding: 0 6px;
    border-radius: 3px;
    background: var(--surface-2);
    border: 1px solid var(--border-strong);
    flex: none;
  }
  .top-right {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 100%;
    flex: none;
    --wails-draggable: no-drag;
  }
  .theme-seg {
    display: inline-flex;
    align-items: center;
    border: 1px solid var(--border);
    background: var(--surface);
    border-radius: 5px;
    padding: 2px 3px;
    gap: 1px;
  }
  .theme-opt {
    height: 22px;
    padding: 0 7px;
    border-radius: 3px;
    font-family: var(--font-mono);
    font-size: 11px;
    color: var(--muted);
  }
  .theme-opt:hover {
    color: var(--text);
  }
  .theme-opt.active {
    background: var(--surface-2);
    color: var(--text);
    font-weight: 600;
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
  .pop-btn {
    width: 32px;
  }
  .win-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }
  .win-btn.close:hover {
    background: var(--win-close-bg);
    color: var(--win-close-fg);
  }

  @media (max-width: 1060px) {
    .title-menus {
      display: none;
    }
    .compact-menu {
      display: flex;
      align-items: center;
    }
  }
</style>
