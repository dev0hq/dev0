<script lang="ts">
  interface Props {
    open: boolean;
    title: string;
    message: string;
    detail?: string;
    confirmLabel?: string;
    danger?: boolean;
    onConfirm: () => void;
    onCancel: () => void;
  }

  let {
    open,
    title,
    message,
    detail = '',
    confirmLabel = 'Confirm',
    danger = false,
    onConfirm,
    onCancel,
  }: Props = $props();

  $effect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onCancel();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  });
</script>

{#if open}
  <div
    class="veil"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) onCancel();
    }}
  >
    <div class="modal" role="dialog" aria-modal="true" aria-label={title}>
      <h2>{title}</h2>
      <p>{message}</p>
      {#if detail}
        <pre class="detail">{detail}</pre>
      {/if}
      <div class="actions">
        <button class="btn" type="button" onclick={onCancel}>Cancel</button>
        <button
          class="btn {danger ? 'btn-danger' : 'btn-primary'}"
          type="button"
          onclick={onConfirm}
        >
          {confirmLabel}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .veil {
    position: fixed;
    inset: 0;
    background: var(--overlay);
    display: grid;
    place-items: center;
    z-index: 90;
  }
  .modal {
    width: 460px;
    max-width: 92vw;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: 8px;
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    box-shadow: var(--shadow-lg);
  }
  h2 {
    margin: 0;
    font-family: var(--font-display);
    font-size: 18px;
  }
  p {
    margin: 0;
    font-size: 14px;
    color: var(--text-2);
    line-height: 1.5;
  }
  .detail {
    margin: 0;
    padding: 10px 12px;
    border-radius: 5px;
    background: var(--bg-deep);
    border: 1px solid var(--border);
    font-family: var(--font-mono);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-x: auto;
    color: var(--term-text);
  }
  .actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  .btn-danger {
    background: var(--red-bg);
    border-color: var(--red-border);
    color: var(--red);
    font-weight: 600;
  }
  .btn-danger:hover {
    filter: brightness(1.08);
  }
</style>
