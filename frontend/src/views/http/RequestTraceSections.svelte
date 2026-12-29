<script lang="ts">
  import { UiEmptyState } from '../../components/ui';
  import type { RequestTraceDetail } from '../../modules/http/api';

  interface RedisTraceCmd {
    id: string;
    timestampMs: number;
    command: string;
    durationMs: number;
    error?: string;
  }

  interface Props {
    section: 'sql' | 'redis' | 'logs' | 'mail';
    detail: RequestTraceDetail;
    redisCommands: RedisTraceCmd[];
  }

  let { section, detail, redisCommands }: Props = $props();

  function levelTone(level: string): string {
    const low = level.toLowerCase();
    if (low === 'err' || low === 'error' || low === 'fatal') return 'err';
    if (low === 'warn' || low === 'warning') return 'warn';
    if (low === 'ok' || low === 'success') return 'ok';
    return 'info';
  }

  function formatTsMs(ms: number): string {
    if (!ms) return '';
    try {
      return new Date(ms).toISOString().slice(11, 23);
    } catch {
      return '';
    }
  }
</script>

{#if section === 'redis'}
  {#if redisCommands.length === 0}
    <UiEmptyState
      centered
      icon="database"
      title="No Redis commands"
      description="No Redis commands correlated within this request window."
    />
  {:else}
    <div class="td-list">
      {#each redisCommands as cmd (cmd.id)}
        <div class={['td-card', Boolean(cmd.error) && 'has-err']}>
          <div class="td-card-head mono">
            <span class="muted">{formatTsMs(cmd.timestampMs)}</span>
            <span class="td-dur">{cmd.durationMs} ms</span>
          </div>
          <pre class="td-code mono">{cmd.command}</pre>
          {#if cmd.error}
            <div class="td-err mono">{cmd.error}</div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
{:else if section === 'sql'}
  {#if detail.sqlQueries.length === 0}
    <UiEmptyState
      centered
      icon="database"
      title="No SQL queries"
      description="No database queries correlated within this request window."
    />
  {:else}
    <div class="td-list">
      {#each detail.sqlQueries as q (q.id)}
        <div class={['td-card', Boolean(q.error) && 'has-err']}>
          <div class="td-card-head mono">
            <span class="muted">{formatTsMs(q.timestampMs)}</span>
            {#if q.database}
              <span class="td-chip">{q.database}</span>
            {/if}
            <span class="td-dur">{q.durationMs} ms</span>
          </div>
          <pre class="td-code mono">{q.query}</pre>
          {#if q.error}
            <div class="td-err mono">{q.error}</div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
{:else if section === 'logs'}
  {#if detail.logs.length === 0}
    <UiEmptyState
      centered
      icon="logs"
      title="No log entries"
      description="No application logs matched this request window."
    />
  {:else}
    <div class="td-list">
      {#each detail.logs as entry (entry.id)}
        <div class="td-card">
          <div class="td-card-head mono">
            <span class="muted">{entry.ts}</span>
            <span class="td-lvl lvl-{levelTone(entry.level)}">{entry.level}</span>
            <span class="td-chip">{entry.source}</span>
          </div>
          <div class="td-msg mono">{entry.message}</div>
          {#if entry.details}
            <pre class="td-code mono muted">{entry.details}</pre>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
{:else if detail.emails.length === 0}
  <UiEmptyState
    centered
    icon="mail"
    title="No Mailpit messages"
    description="No captured emails correlated within this request window."
  />
{:else}
  <div class="td-list">
    {#each detail.emails as mail (mail.id)}
      <div class="td-card">
        <div class="td-card-head">
          <strong class="td-subject">{mail.subject || '(no subject)'}</strong>
          <span class="mono muted td-meta">{mail.created}</span>
        </div>
        <div class="mono muted td-mail-meta">{mail.from} → {mail.to}</div>
        {#if mail.snippet}
          <div class="td-msg">{mail.snippet}</div>
        {/if}
      </div>
    {/each}
  </div>
{/if}

<style>
  .td-list {
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .td-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .td-card.has-err {
    border-color: var(--red-border);
  }
  .td-card-head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.7857rem;
    flex-wrap: wrap;
  }
  .td-dur {
    margin-left: auto;
    color: var(--accent);
    font-weight: 600;
  }
  .td-code {
    margin: 0;
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text);
  }
  .td-err {
    font-size: 0.7857rem;
    color: var(--red);
    overflow-wrap: anywhere;
  }
  .td-lvl {
    font-weight: 700;
    text-transform: uppercase;
    font-size: 0.7143rem;
  }
  .lvl-err {
    color: var(--red);
  }
  .lvl-warn {
    color: var(--accent);
  }
  .lvl-ok {
    color: var(--teal);
  }
  .lvl-info {
    color: var(--text-2);
  }
  .td-msg,
  .td-mail-meta {
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .td-subject {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .td-meta {
    font-size: 0.7857rem;
  }
  .td-chip {
    font-size: 0.7143rem;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--text-2);
    border: 1px solid var(--border);
  }
</style>
