<script lang="ts">
  import type { LogEntry } from '../lib/types';

  interface Props {
    logs: LogEntry[];
    collapsed: boolean;
    onOpenLogs: () => void;
    onToggle: () => void;
  }

  let { logs, collapsed, onOpenLogs, onToggle }: Props = $props();
</script>

<section class="log-drawer">
  <div class="log-head">
    <span class="mono">System log ({logs.length})</span>
    <div class="actions">
      <button class="btn btn-sm" type="button" onclick={onOpenLogs}>Open Logs</button>
      <button class="btn btn-sm" type="button" onclick={onToggle}>
        {collapsed ? 'Expand' : 'Collapse'}
      </button>
    </div>
  </div>
  {#if !collapsed}
    <div class="log-lines">
      {#each logs.slice(0, 20) as entry (`${entry.id}-${entry.ts}-${entry.message}`)}
        <div class="log-line">
          <span class="log-ts">{entry.ts}</span>
          <span class="log-svc">{entry.source}</span>
          <span class="log-msg {entry.level}">{entry.message}</span>
        </div>
      {/each}
    </div>
  {/if}
</section>

<style>
  .log-drawer { grid-column: 2 / -1; background: var(--bg-deep); border-top: 1px solid var(--border); display: flex; flex-direction: column; min-height: 0; }
  .log-head { min-height: 40px; display: flex; align-items: center; justify-content: space-between; padding: 6px 14px; border-bottom: 1px solid var(--border); background: var(--bg-ctx); }
  .log-lines { flex: 1; overflow-y: auto; padding: 8px 14px; font-family: var(--font-mono); font-size: 13px; line-height: 1.5; }
  .log-line { display: flex; gap: 12px; }
  .log-ts { color: var(--muted); flex: none; }
  .log-svc { color: var(--text-2); width: 82px; flex: none; }
  .log-msg.ok { color: var(--teal); }
  .log-msg.warn { color: var(--accent); }
  .log-msg.err { color: var(--red); }

  @media (max-width: 980px) {
    .log-drawer { grid-column: 2 / -1; }
  }
</style>
