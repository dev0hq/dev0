<script lang="ts">
  import { Dialog } from 'bits-ui';
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
    title?: string;
    description?: string;
    ariaLabel?: string;
    ariaBusy?: boolean;
    level?: 'palette' | 'modal' | 'dialog' | 'top';
    align?: 'center' | 'top';
    width?: string;
    height?: string;
    padding?: string;
    overflow?: 'auto' | 'hidden';
    dismissible?: boolean;
    initialFocus?: string;
    onOpenAutoFocus?: (e: Event) => void;
    onCloseAutoFocus?: (e: Event) => void;
    children: Snippet;
  }

  let {
    open,
    onClose,
    title,
    description,
    ariaLabel,
    ariaBusy,
    level = 'dialog',
    align = 'center',
    width = '520px',
    height,
    padding = '20px',
    overflow = 'auto',
    dismissible = true,
    initialFocus,
    onOpenAutoFocus,
    onCloseAutoFocus,
    children,
  }: Props = $props();

  let contentEl = $state<HTMLElement | null>(null);

  function handleOpenChange(next: boolean) {
    if (!next && dismissible) {
      onClose();
    }
  }

  function handleOpenAutoFocus(e: Event) {
    if (onOpenAutoFocus) {
      onOpenAutoFocus(e);
      return;
    }
    if (initialFocus) {
      e.preventDefault();
      queueMicrotask(() => {
        const target = contentEl?.querySelector<HTMLElement>(initialFocus);
        target?.focus();
      });
    }
  }
</script>

<Dialog.Root {open} onOpenChange={handleOpenChange}>
  <Dialog.Portal>
    <Dialog.Overlay class="ui-overlay level-{level}" />
    <Dialog.Content
      bind:ref={contentEl}
      class="ui-dialog level-{level} {align === 'top' ? 'align-top' : ''}"
      style="width: min({width}, calc(100vw - 32px));{height
        ? ` height: ${height};`
        : ''} padding: {padding}; overflow: {overflow};"
      aria-label={ariaLabel ?? title}
      aria-busy={ariaBusy}
      trapFocus={true}
      preventScroll={false}
      escapeKeydownBehavior={dismissible ? 'close' : 'ignore'}
      interactOutsideBehavior={dismissible ? 'close' : 'ignore'}
      onOpenAutoFocus={handleOpenAutoFocus}
      {onCloseAutoFocus}
    >
      {#if title}
        <div class="ui-dialog-head">
          <div class="min-w-0">
            <Dialog.Title class="ui-dialog-title">{title}</Dialog.Title>
            {#if description}
              <Dialog.Description class="ui-dialog-desc">{description}</Dialog.Description>
            {/if}
          </div>
          {#if dismissible}
            <button class="btn-icon" type="button" aria-label="Close dialog" onclick={onClose}>
              <Icon name="close" size={14} />
            </button>
          {/if}
        </div>
      {/if}
      {@render children()}
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>

<style>
  :global(.ui-overlay.level-palette) {
    z-index: var(--z-palette);
  }
  :global(.ui-overlay.level-modal) {
    z-index: var(--z-modal);
  }
  :global(.ui-overlay.level-dialog) {
    z-index: var(--z-dialog);
  }
  :global(.ui-overlay.level-top) {
    z-index: var(--z-dialog-top);
  }
  :global(.ui-dialog.level-palette) {
    z-index: var(--z-palette);
  }
  :global(.ui-dialog.level-modal) {
    z-index: var(--z-modal);
  }
  :global(.ui-dialog.level-dialog) {
    z-index: var(--z-dialog);
  }
  :global(.ui-dialog.level-top) {
    z-index: var(--z-dialog-top);
  }
  :global(.ui-dialog.align-top) {
    top: min(112px, 14vh);
    transform: translateX(-50%);
  }
  .ui-dialog-head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    padding-bottom: 12px;
    margin-bottom: 14px;
    border-bottom: 1px solid var(--border);
  }
  :global(.ui-dialog-title) {
    margin: 0;
    font-family: var(--font-display);
    font-size: 1.1429rem;
    font-weight: 700;
    letter-spacing: -0.02em;
    line-height: 1.25;
  }
  :global(.ui-dialog-desc) {
    margin: 4px 0 0;
    font-size: 0.8571rem;
    color: var(--muted);
    line-height: 1.4;
  }
  @media (prefers-reduced-motion: no-preference) {
    @keyframes uiDialogTopIn {
      from {
        opacity: 0;
        transform: translate(-50%, -6px) scale(0.99);
      }
      to {
        opacity: 1;
        transform: translate(-50%, 0) scale(1);
      }
    }
    :global(.ui-dialog.align-top[data-state='open']) {
      animation: uiDialogTopIn 140ms var(--ease-out);
    }
  }
</style>
