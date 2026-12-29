<script lang="ts">
  import type { Component } from 'svelte';
  import TitleBar from '../TitleBar.svelte';
  import ToastStack from '../ToastStack.svelte';
  import { TooltipProvider } from '../ui';
  import type { ModalSpec, ShellContext } from '../../lib/moduleTypes';
  import type { ToastItem } from '../../lib/ui';

  interface Props {
    ready: boolean;
    windowName: string;
    popoutModuleId: string;
    popoutBaseTitle: string;
    popoutTitleSuffix: string;
    loadError: string;
    shellCtx: ShellContext | null;
    loadedViews: Record<string, Component<{ ctx: ShellContext }>>;
    loadedModals: Record<string, Component<{ ctx: ShellContext; onClose: () => void }>>;
    openModals: Record<string, boolean>;
    allModals: ModalSpec[];
    toasts: ToastItem[];
    onOpenPalette: () => void;
    onCloseModal: (id: string) => void;
    onCloseWindow: () => void;
    onDismissToast: (id: number) => void;
    onPauseToast: (id: number) => void;
    onResumeToast: (id: number) => void;
  }

  let {
    ready,
    windowName,
    popoutModuleId,
    popoutBaseTitle,
    popoutTitleSuffix,
    loadError,
    shellCtx,
    loadedViews,
    loadedModals,
    openModals,
    allModals,
    toasts,
    onOpenPalette,
    onCloseModal,
    onCloseWindow,
    onDismissToast,
    onPauseToast,
    onResumeToast,
  }: Props = $props();
</script>

<TooltipProvider delayDuration={350} skipDelayDuration={200}>
  <div class="window popout-window">
    <TitleBar
      {ready}
      {windowName}
      ctx={shellCtx}
      paletteShortcut={shellCtx?.cfg?.keybindings?.palette || 'Ctrl+K'}
      popoutTitle={`dev0 — ${popoutBaseTitle}${popoutTitleSuffix ? ` · ${popoutTitleSuffix}` : ''}`}
      {onOpenPalette}
    />
    {#if loadError}
      <div class="fatal" role="alert">
        <h1>Startup failed</h1>
        <p>{loadError}</p>
        <div class="actions">
          <button class="btn btn-primary" type="button" onclick={() => window.location.reload()}>Retry</button>
        </div>
      </div>
    {:else if ready && shellCtx}
      <main class="main">
        {#if popoutModuleId !== 'mailpit' && loadedViews[popoutModuleId]}
          {const PopView = $derived(loadedViews[popoutModuleId])}
          <PopView ctx={shellCtx} />
        {/if}
      </main>
    {/if}
    {#if shellCtx}
      {#each allModals as modal (modal.id)}
        {#if openModals[modal.id] && loadedModals[modal.id]}
          {const ModalComp = $derived(loadedModals[modal.id])}
          <ModalComp
            ctx={shellCtx}
            onClose={() => (popoutModuleId === 'mailpit' ? onCloseWindow() : onCloseModal(modal.id))}
          />
        {/if}
      {/each}
    {/if}
    <ToastStack items={toasts} onDismiss={onDismissToast} onPause={onPauseToast} onResume={onResumeToast} />
  </div>
</TooltipProvider>

<style>
  .window.popout-window {
    display: grid;
    grid-template-rows: var(--titlebar-h, 38px) 1fr;
    height: 100dvh;
    background: var(--bg);
    border: 1px solid var(--border);
    overflow: hidden;
  }
  .window.popout-window > :global(.titlebar) {
    grid-row: 1 / 2;
  }
  .window.popout-window > .main,
  .window.popout-window > .fatal {
    grid-row: 2 / 3;
    min-height: 0;
  }
  .main {
    overflow: hidden;
    padding: 0;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .fatal {
    padding: 40px;
    color: var(--text-2);
  }
</style>
