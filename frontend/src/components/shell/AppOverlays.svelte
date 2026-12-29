<script lang="ts">
  import ToastStack from '../ToastStack.svelte';
  import ShellV7Drawers from './ShellV7Drawers.svelte';
  import type { CommandEntry, ModalSpec, ShellContext } from '../../lib/moduleTypes';
  import type { LoadedModalComp } from '../../lib/shellHelpers';
  import type { ShellOverlays } from './shellRuntime';
  import type { ToastItem } from '../../lib/ui';

  interface Props {
    overlays: ShellOverlays;
    paletteOpen: boolean;
    commands: CommandEntry[];
    toasts: ToastItem[];
    shellCtx?: ShellContext | null;
    allModals?: ModalSpec[];
    openModals?: Record<string, boolean>;
    loadedModals?: Record<string, LoadedModalComp>;
    onCloseModal?: (id: string) => void;
    onClosePalette: () => void;
    onLog: (source: string, level: string, message: string) => void;
    onBus: (event: string, fn: (payload?: unknown) => void) => () => void;
    onDismissToast: (id: number) => void;
    onPauseToast: (id: number) => void;
    onResumeToast: (id: number) => void;
  }

  let {
    overlays,
    paletteOpen,
    commands,
    toasts,
    shellCtx = null,
    allModals = [],
    openModals = {},
    loadedModals = {},
    onCloseModal,
    onClosePalette,
    onLog,
    onBus,
    onDismissToast,
    onPauseToast,
    onResumeToast,
  }: Props = $props();

  const paletteComp = $derived(overlays.palette);
  const mcpModalComp = $derived(overlays.mcpModal);
</script>

{#if shellCtx && onCloseModal}
  {#each allModals as modal (modal.id)}
    {#if openModals[modal.id] && loadedModals[modal.id]}
      {@render renderModal(loadedModals[modal.id], shellCtx, modal.id, onCloseModal)}
    {/if}
  {/each}
{/if}
{#if paletteComp}
  {@render renderPalette(paletteComp)}
{/if}
{#if mcpModalComp}
  {@render renderMcpModal(mcpModalComp)}
{/if}
<ShellV7Drawers on={onBus} {onLog} />
<ToastStack items={toasts} onDismiss={onDismissToast} onPause={onPauseToast} onResume={onResumeToast} />

{#snippet renderModal(ModalComp: LoadedModalComp, ctx: ShellContext, id: string, close: (id: string) => void)}
  <ModalComp {ctx} onClose={() => close(id)} />
{/snippet}

{#snippet renderPalette(PaletteComp: NonNullable<ShellOverlays['palette']>)}
  <PaletteComp open={paletteOpen} {commands} onClose={onClosePalette} />
{/snippet}
{#snippet renderMcpModal(McpModalComp: NonNullable<ShellOverlays['mcpModal']>)}
  <McpModalComp {onLog} />
{/snippet}
