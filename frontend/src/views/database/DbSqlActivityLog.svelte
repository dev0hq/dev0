<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiStatusDot } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { ActivityLogEntry } from './dbActivityLogStore.svelte';

  interface Props {
    entries: ActivityLogEntry[];
    open?: boolean;
    onToggleOpen?: () => void;
    onClear: () => void;
    onOpenInQuery: (sql: string) => void;
  }

  let { entries, open = false, onToggleOpen, onClear, onOpenInQuery }: Props = $props();
  let copiedId = $state(0);

  function formatTime(ts: number): string {
    const d = new Date(ts);
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  }

  function singleLine(sql: string): string {
    return sql.replace(/\s+/g, ' ').trim();
  }

  async function handleCopy(entry: ActivityLogEntry) {
    const ok = await copyText(entry.sql);
    if (ok) {
      copiedId = entry.id;
      setTimeout(() => {
        if (copiedId === entry.id) copiedId = 0;
      }, 1200);
    }
  }
</script>

<section class="act-log" aria-label="SQL activity log">
  <div class="act-head">
    <button class="act-toggle" type="button" aria-expanded={open} onclick={() => onToggleOpen?.()}>
      <Icon name={open ? 'chevron-down' : 'chevron-up'} size={13} />
      <span class="act-title">SQL Log ({entries.length})</span>
    </button>
    <span class="flex-1"></span>
    {#if open}
      <UiButton variant="ghost" size="sm" icon="eraser" disabled={entries.length === 0} onclick={onClear}>
        Clear
      </UiButton>
      <UiButton variant="ghost" size="sm" onclick={() => onToggleOpen?.()}>Hide</UiButton>
    {/if}
  </div>

  {#if open}
    <div class="act-body">
      {#if entries.length === 0}
        <div class="act-empty muted">No SQL statements recorded yet.</div>
      {:else}
        {#each entries as entry (entry.id)}
          <div class="list-row act-row">
            <span class="mono muted act-time">{formatTime(entry.timestamp)}</span>
            <UiStatusDot
              tone={entry.status === 'ok' ? 'ok' : 'err'}
              title={entry.status === 'err' && entry.error ? entry.error : entry.status}
            />
            {#if entry.database}
              <span class="badge off act-db">{entry.database}</span>
            {/if}
            <span class="mono muted act-num">{entry.durationMs}ms</span>
            <span class="mono muted act-num">{entry.rowCount}r</span>
            <span
              class="mono act-sql truncate"
              class:text-err={entry.status === 'err'}
              title={entry.error ? `${entry.sql}\nError: ${entry.error}` : entry.sql}
            >
              {singleLine(entry.sql)}
            </span>
            <div class="row-hover-actions">
              <UiButton
                variant="icon"
                size="sm"
                icon={copiedId === entry.id ? 'check' : 'copy'}
                title="Copy SQL"
                ariaLabel="Copy SQL"
                onclick={() => void handleCopy(entry)}
              />
              <UiButton
                variant="ghost"
                size="sm"
                icon="code"
                title="Open in Query"
                ariaLabel="Open SQL in query editor"
                onclick={() => onOpenInQuery(entry.sql)}
              >
                Open in Query
              </UiButton>
            </div>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</section>

<style>
  .act-log {
    display: flex;
    flex-direction: column;
    flex: none;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .act-head {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 28px;
    padding: 0 10px;
    border-bottom: 1px solid transparent;
  }
  .act-toggle {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--text-2);
    font-size: 0.7857rem;
    font-weight: 600;
    padding: 2px 4px;
    border-radius: var(--radius-xs);
  }
  .act-toggle:hover {
    color: var(--text);
    background: var(--surface-2);
  }
  .act-title {
    white-space: nowrap;
  }
  .act-body {
    max-height: 168px;
    overflow-y: auto;
    border-top: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .act-empty {
    padding: 10px 12px;
    font-size: 0.8214rem;
  }
  .act-row {
    padding: 3px 10px;
    gap: 8px;
    font-size: 0.7857rem;
  }
  .act-time,
  .act-num {
    flex: none;
    font-size: 0.7857rem;
  }
  .act-db {
    flex: none;
    font-size: 0.7143rem;
    padding: 1px 5px;
  }
  .act-sql {
    flex: 1;
    min-width: 0;
    font-size: 0.7857rem;
    color: var(--text-2);
  }
</style>
