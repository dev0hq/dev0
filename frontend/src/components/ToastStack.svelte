<script lang="ts">
  import Icon from './Icon.svelte';
  import { copyText, type ToastItem } from '../lib/ui';

  interface Props {
    items: ToastItem[];
    onDismiss: (id: number) => void;
    onPause?: (id: number) => void;
    onResume?: (id: number) => void;
  }

  let { items, onDismiss, onPause, onResume }: Props = $props();
  let copiedId = $state<number | null>(null);

  async function copyItem(item: ToastItem) {
    const ok = await copyText(item.message);
    if (ok) {
      copiedId = item.id;
      setTimeout(() => {
        if (copiedId === item.id) copiedId = null;
      }, 1400);
    }
  }
</script>

{#if items.length > 0}
  <div class="toasts" role="region" aria-label="Notifications">
    {#each items as item (item.id)}
      <div
        class="toast {item.kind}"
        role={item.kind === 'err' ? 'alert' : 'status'}
        aria-live={item.kind === 'err' ? 'assertive' : 'polite'}
        onmouseenter={() => onPause?.(item.id)}
        onmouseleave={() => onResume?.(item.id)}
      >
        <span class="dot" aria-hidden="true"></span>
        <span class="msg">{item.message}</span>
        {#if item.kind === 'err' || item.kind === 'warn'}
          <button
            class="t-btn"
            type="button"
            title={copiedId === item.id ? 'Copied' : 'Copy message'}
            aria-label="Copy notification message"
            onclick={() => copyItem(item)}
          >
            <Icon name={copiedId === item.id ? 'check' : 'copy'} size={12} />
          </button>
        {/if}
        <button
          class="t-btn"
          type="button"
          title="Dismiss"
          aria-label="Dismiss notification"
          onclick={() => onDismiss(item.id)}
        >
          <Icon name="close" size={12} />
        </button>
      </div>
    {/each}
  </div>
{/if}

<style>
  .toasts {
    position: fixed;
    right: 18px;
    bottom: 38px;
    z-index: var(--z-toast);
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: min(420px, calc(100vw - 36px));
    pointer-events: none;
  }
  .toast {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 9px 10px 9px 12px;
    border-radius: var(--radius-lg);
    background: var(--surface);
    border: 1px solid var(--border-strong);
    color: var(--text);
    font-size: 0.9286rem;
    text-align: left;
    box-shadow: var(--shadow-sm);
    user-select: text;
    pointer-events: auto;
  }
  .toast.err {
    border-color: var(--red-border);
  }
  .toast.warn {
    border-color: var(--accent-border);
  }
  .msg {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
    line-height: 1.4;
  }
  .dot {
    width: 8px;
    height: 8px;
    margin-top: 5px;
    border-radius: var(--radius-full);
    flex: none;
    background: var(--accent);
  }
  .toast.ok .dot {
    background: var(--teal);
  }
  .toast.err .dot {
    background: var(--red);
  }
  .toast.warn .dot {
    background: var(--accent);
  }
  .toast.info .dot {
    background: var(--text-2);
  }
  .t-btn {
    min-width: 24px;
    min-height: 24px;
    width: 24px;
    height: 24px;
    flex: none;
    border-radius: var(--radius-sm);
    display: grid;
    place-items: center;
    color: var(--muted);
  }
  .t-btn:hover,
  .t-btn:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }
</style>
