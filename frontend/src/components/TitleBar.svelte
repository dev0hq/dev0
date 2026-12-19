<script lang="ts">
  import Icon from './Icon.svelte';
  import { backend } from '../lib/backend';
  import type { ThemeMode } from '../lib/types';

  interface Props {
    ready: boolean;
    theme?: ThemeMode;
    minimizeToTray?: boolean;
    onSelectView: (id: string) => void;
    onOpenDoctor: () => void;
    onToggleLogs: () => void;
    onOpenPalette: () => void;
    onSetTheme: (mode: ThemeMode) => void;
  }

  let {
    ready,
    theme,
    minimizeToTray = true,
    onSelectView,
    onOpenDoctor,
    onToggleLogs,
    onOpenPalette,
    onSetTheme,
  }: Props = $props();

  function handleTitlebarDblClick(e: MouseEvent) {
    const target = e.target as HTMLElement | null;
    if (target?.closest('button, input, select, a, nav, .theme-seg, .win-controls')) {
      return;
    }
    backend.windowToggleMaximize();
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<header class="titlebar" ondblclick={handleTitlebarDblClick}>
  <div class="top-left">
    <div class="brand">
      <div class="brand-mark">d0</div>
      <span>dev0</span>
    </div>
    {#if ready}
      <nav class="title-menus" aria-label="App quick actions">
        <button class="menu-item" type="button" onclick={() => onSelectView('services')}>Services</button>
        <button class="menu-item" type="button" onclick={() => onSelectView('sites')}>Sites</button>
        <button class="menu-item" type="button" onclick={() => onSelectView('settings')}>Settings</button>
        <button class="menu-item" type="button" onclick={onOpenDoctor}>Doctor</button>
        <button class="menu-item" type="button" onclick={onToggleLogs}>Logs</button>
      </nav>
    {/if}
  </div>

  <button class="search-trigger" type="button" onclick={onOpenPalette}>
    <span>Search commands, sites, servers</span>
    <span class="kbd">Ctrl+K</span>
  </button>

  <div class="top-right">
    {#if theme}
      <div class="theme-seg" role="group" aria-label="Theme mode">
        {#each ['system', 'dark', 'light'] as mode (mode)}
          <button
            class="theme-opt"
            class:active={theme === mode}
            type="button"
            onclick={() => onSetTheme(mode as ThemeMode)}
          >
            {mode[0].toUpperCase() + mode.slice(1)}
          </button>
        {/each}
      </div>
    {/if}
    <div class="win-controls" role="group" aria-label="Window controls">
      <button class="win-btn" type="button" title="Hide to tray" aria-label="Hide to tray" onclick={() => backend.windowHideToTray()}>
        <Icon name="tray" size={14} />
      </button>
      <button class="win-btn" type="button" title="Minimize" aria-label="Minimize" onclick={() => backend.windowMinimize()}>
        <Icon name="minimize" size={13} />
      </button>
      <button class="win-btn" type="button" title="Maximize or restore" aria-label="Maximize" onclick={() => backend.windowToggleMaximize()}>
        <Icon name="maximize" size={12} />
      </button>
      <button
        class="win-btn close"
        type="button"
        title={minimizeToTray ? 'Minimize to tray (Exit via tray menu)' : 'Close'}
        aria-label="Close"
        onclick={() => backend.windowClose()}
      >
        <Icon name="close" size={14} />
      </button>
    </div>
  </div>
</header>

<style>
  .titlebar {
    --wails-draggable: drag;
    display: flex; align-items: center; justify-content: space-between; gap: 12px;
    padding: 0 0 0 12px;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
    user-select: none;
  }
  .top-left { display: flex; align-items: center; gap: 14px; min-width: 0; }
  .brand { display: flex; align-items: center; gap: 8px; font-family: var(--font-display); font-weight: 700; font-size: 14px; }
  .brand-mark { width: 26px; height: 20px; border-radius: 4px; background: var(--accent); color: var(--accent-ink); display: grid; place-items: center; font-family: var(--font-mono); font-weight: 600; font-size: 12px; }
  .title-menus { display: flex; align-items: center; gap: 2px; --wails-draggable: no-drag; }
  .menu-item { height: 26px; padding: 0 9px; border-radius: 4px; font-size: 13px; color: var(--text-2); }
  .menu-item:hover { background: var(--surface-2); color: var(--text); }
  .search-trigger { --wails-draggable: no-drag; display: flex; align-items: center; justify-content: space-between; gap: 24px; min-width: 300px; height: 26px; padding: 0 10px; border-radius: 5px; background: var(--surface); border: 1px solid var(--border); color: var(--text-2); font-size: 13px; }
  .search-trigger:hover { border-color: var(--border-strong); color: var(--text); }
  .kbd { font-family: var(--font-mono); font-size: 12px; padding: 0 6px; border-radius: 3px; background: var(--surface-2); border: 1px solid var(--border-strong); }
  .top-right { display: flex; align-items: center; gap: 8px; height: 100%; --wails-draggable: no-drag; }
  .theme-seg { display: inline-flex; align-items: center; border: 1px solid var(--border); background: var(--surface); border-radius: 5px; padding: 2px 3px; gap: 1px; }
  .theme-opt { height: 22px; padding: 0 7px; border-radius: 3px; font-family: var(--font-mono); font-size: 12px; color: var(--muted); }
  .theme-opt:hover { color: var(--text); }
  .theme-opt.active { background: var(--surface-2); color: var(--text); font-weight: 600; }
  .win-controls { display: flex; align-items: stretch; height: 100%; margin-left: 4px; }
  .win-btn { width: 42px; height: 100%; display: grid; place-items: center; color: var(--text-2); }
  .win-btn:hover { background: var(--surface-2); color: var(--text); }
  .win-btn.close:hover { background: var(--win-close-bg); color: var(--win-close-fg); }

  @media (max-width: 980px) {
    .search-trigger { min-width: 180px; }
  }
</style>
