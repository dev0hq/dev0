<script lang="ts">
  import { AlertDialog } from 'bits-ui';
  import type { Snippet } from 'svelte';

  interface Props {
    open: boolean;
    title: string;
    description: string;
    dismissible?: boolean;
    initialFocus?: string;
    width?: string;
    onClose: () => void;
    body?: Snippet;
    actions: Snippet;
  }

  let {
    open,
    title,
    description,
    dismissible = true,
    initialFocus,
    width = '460px',
    onClose,
    body,
    actions,
  }: Props = $props();

  let contentEl = $state<HTMLElement | null>(null);

  function handleOpenChange(next: boolean) {
    if (!next && dismissible) {
      onClose();
    }
  }

  function handleOpenAutoFocus(e: Event) {
    if (!initialFocus) return;
    e.preventDefault();
    queueMicrotask(() => {
      const target = contentEl?.querySelector<HTMLElement>(initialFocus);
      target?.focus();
    });
  }
</script>

<AlertDialog.Root {open} onOpenChange={handleOpenChange}>
  <AlertDialog.Portal>
    <AlertDialog.Overlay class="ui-overlay level-alert" />
    <AlertDialog.Content
      bind:ref={contentEl}
      class="ui-dialog ui-alert level-alert"
      style="width: min({width}, calc(100vw - 32px)); padding: 20px;"
      trapFocus={true}
      preventScroll={false}
      escapeKeydownBehavior={dismissible ? 'close' : 'ignore'}
      interactOutsideBehavior="ignore"
      onOpenAutoFocus={handleOpenAutoFocus}
    >
      <AlertDialog.Title class="ui-alert-title">{title}</AlertDialog.Title>
      <AlertDialog.Description class="ui-alert-desc">{description}</AlertDialog.Description>
      {#if body}
        {@render body()}
      {/if}
      <div class="ui-alert-actions">
        {@render actions()}
      </div>
    </AlertDialog.Content>
  </AlertDialog.Portal>
</AlertDialog.Root>

<style>
  :global(.ui-overlay.level-alert) {
    z-index: var(--z-alert);
  }
  :global(.ui-dialog.ui-alert.level-alert) {
    z-index: var(--z-alert);
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  :global(.ui-alert-title) {
    margin: 0;
    font-family: var(--font-display);
    font-size: 1.2857rem;
    font-weight: 700;
    line-height: 1.25;
  }
  :global(.ui-alert-desc) {
    margin: 0;
    font-size: 1rem;
    color: var(--text-2);
    line-height: 1.5;
  }
  .ui-alert-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 2px;
  }
</style>
