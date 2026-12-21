<script lang="ts">
  import type { ShellContext, StatusItemSpec } from '../../lib/moduleTypes';

  interface Props {
    left: StatusItemSpec[];
    right: StatusItemSpec[];
    goVersion: string;
    ctx: ShellContext;
  }

  let { left, right, goVersion, ctx }: Props = $props();
</script>

{#snippet statusList(items: StatusItemSpec[])}
  {#each items as item (item.id)}
    {@const tone = item.tone?.(ctx) ?? 'muted'}
    {#if item.onClick}
      <button
        class="status-link"
        class:status-ok={tone === 'ok'}
        class:status-warn={tone === 'warn'}
        class:status-err={tone === 'err'}
        type="button"
        title={item.tooltip?.(ctx)}
        onclick={() => item.onClick?.(ctx)}
      >
        {item.label(ctx)}
      </button>
    {:else}
      <span
        class:status-ok={tone === 'ok'}
        class:status-warn={tone === 'warn'}
        class:status-err={tone === 'err'}
        title={item.tooltip?.(ctx)}
      >
        {item.label(ctx)}
      </span>
    {/if}
  {/each}
{/snippet}

<footer class="statusbar">
  <div class="status-group">
    {@render statusList(left)}
  </div>
  <div class="status-group">
    {@render statusList(right)}
    <span class="status-meta">{goVersion}</span>
  </div>
</footer>

<style>
  .statusbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 0 14px;
    background: var(--bg-deep);
    border-top: 1px solid var(--border);
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    color: var(--muted);
    overflow: hidden;
    white-space: nowrap;
  }
  .status-group {
    display: flex;
    align-items: center;
    gap: 16px;
    min-width: 0;
    overflow: hidden;
  }
  .status-group > * {
    flex: none;
  }
  .status-ok {
    color: var(--teal);
  }
  .status-warn {
    color: var(--accent);
  }
  .status-err {
    color: var(--red);
  }
  .status-link {
    font-family: var(--font-ui);
    font-size: 0.8571rem;
    color: inherit;
  }
  .status-link:hover,
  .status-link:focus-visible {
    text-decoration: underline;
  }
  .status-meta {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
  }
  @media (max-width: 980px) {
    .status-group {
      gap: 10px;
    }
  }
  @media (max-width: 880px) {
    .status-meta {
      display: none;
    }
  }
</style>
