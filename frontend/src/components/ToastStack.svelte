<script lang="ts">
  import type { ToastItem } from '../lib/ui';

  interface Props {
    items: ToastItem[];
    onDismiss: (id: number) => void;
  }

  let { items, onDismiss }: Props = $props();
</script>

{#if items.length > 0}
  <div class="toasts" role="status" aria-live="polite">
    {#each items as item (item.id)}
      <button class="toast {item.kind}" type="button" onclick={() => onDismiss(item.id)}>
        <span class="dot"></span>
        <span>{item.message}</span>
      </button>
    {/each}
  </div>
{/if}

<style>
  .toasts {
    position: fixed;
    right: 18px;
    bottom: 38px;
    z-index: 80;
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 380px;
  }
  .toast {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    color: var(--text);
    font-size: 13px;
    text-align: left;
    box-shadow: var(--shadow-sm);
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
    background: var(--accent);
  }
  .toast.ok .dot { background: var(--teal); }
  .toast.err .dot { background: var(--red); }
  .toast.warn .dot { background: var(--accent); }
  .toast.info .dot { background: var(--text-2); }
</style>
