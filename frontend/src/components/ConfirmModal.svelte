<script lang="ts">
  import { UiAlertDialog } from './ui';

  interface Props {
    open: boolean;
    title: string;
    message: string;
    detail?: string;
    confirmLabel?: string;
    danger?: boolean;
    busy?: boolean;
    onConfirm: () => void | Promise<void>;
    onCancel: () => void;
  }

  let {
    open,
    title,
    message,
    detail = '',
    confirmLabel = 'Confirm',
    danger = false,
    busy = false,
    onConfirm,
    onCancel,
  }: Props = $props();

  let submitting = $state(false);
  const isBusy = $derived(busy || submitting);

  async function handleConfirm() {
    if (isBusy) return;
    submitting = true;
    try {
      await onConfirm();
    } finally {
      submitting = false;
    }
  }
</script>

<UiAlertDialog
  {open}
  {title}
  description={message}
  dismissible={!isBusy}
  initialFocus={danger ? '.confirm-cancel' : '.confirm-ok'}
  onClose={onCancel}
>
  {#snippet body()}
    {#if detail}
      <pre class="detail">{detail}</pre>
    {/if}
  {/snippet}
  {#snippet actions()}
    <button class="btn confirm-cancel" type="button" disabled={isBusy} onclick={onCancel}>Cancel</button>
    <button
      class="btn confirm-ok {danger ? 'btn-danger' : 'btn-primary'}"
      type="button"
      disabled={isBusy}
      onclick={handleConfirm}
    >
      {isBusy ? 'Working…' : confirmLabel}
    </button>
  {/snippet}
</UiAlertDialog>

<style>
  .detail {
    margin: 0;
    padding: 10px 12px;
    border-radius: var(--radius-md);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-x: auto;
    color: var(--term-text);
  }
</style>
