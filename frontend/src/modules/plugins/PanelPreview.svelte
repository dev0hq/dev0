<script lang="ts">
  import { UiButton } from '../../components/ui';
  import type { PluginPanelSchema } from './api';

  let {
    pluginName,
    schema,
    loading = false,
    busyAction = '',
    onRefresh,
    onClose,
    onAction,
  }: {
    pluginName: string;
    schema: PluginPanelSchema;
    loading?: boolean;
    busyAction?: string;
    onRefresh: () => void;
    onClose: () => void;
    onAction: (method: string, id: string) => void;
  } = $props();

  function toneClass(tone?: string): string {
    if (tone === 'ok' || tone === 'warn' || tone === 'err' || tone === 'muted') return tone;
    return '';
  }

  function buttonVariant(tone?: string): 'primary' | 'danger' | 'default' {
    if (tone === 'primary' || tone === 'danger') return tone;
    return 'default';
  }
</script>

<section class="pp-wrap" aria-label="Plugin panel preview">
  <header class="pp-head">
    <div class="pp-title-group">
      <strong class="pp-title">{schema.title}</strong>
      <span class="mono muted pp-sub">{pluginName} · safe schema preview</span>
    </div>
    <div class="pp-head-actions">
      <UiButton size="sm" icon="refresh" {loading} onclick={onRefresh}>Refresh</UiButton>
      <UiButton size="sm" variant="icon" icon="close" ariaLabel="Close panel preview" onclick={onClose} />
    </div>
  </header>

  {#if (schema.cards?.length ?? 0) > 0}
    <div class="pp-cards">
      {#each schema.cards ?? [] as card (card.id)}
        <div class="pp-card {toneClass(card.tone)}">
          <div class="pp-card-label">{card.label}</div>
          <div class="pp-card-val mono">{card.value}</div>
          {#if card.hint}
            <div class="pp-card-hint">{card.hint}</div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}

  {#if (schema.tables?.length ?? 0) > 0}
    {#each schema.tables ?? [] as tbl (tbl.id)}
      <div class="pp-table-wrap">
        {#if tbl.title}
          <div class="pp-table-title">{tbl.title}</div>
        {/if}
        <div class="pp-table-scroll">
          <table class="pp-table">
            <thead>
              <tr>
                {#each tbl.columns as col, cIdx (`${tbl.id}-h-${cIdx}`)}
                  <th>{col}</th>
                {/each}
              </tr>
            </thead>
            <tbody>
              {#each tbl.rows as row, rIdx (`${tbl.id}-r-${rIdx}`)}
                <tr>
                  {#each row as cell, cIdx (`${tbl.id}-c-${rIdx}-${cIdx}`)}
                    <td class="mono">{cell}</td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>
    {/each}
  {/if}

  {#if (schema.actions?.length ?? 0) > 0}
    <div class="pp-actions">
      {#each schema.actions ?? [] as action (action.id)}
        <UiButton
          size="sm"
          variant={buttonVariant(action.tone)}
          loading={busyAction === action.id}
          disabled={busyAction !== ''}
          onclick={() => onAction(action.method, action.id)}
        >
          {action.label}
        </UiButton>
      {/each}
    </div>
  {/if}
</section>

<style>
  .pp-wrap {
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--bg-ctx);
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .pp-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .pp-title-group {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pp-title {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .pp-sub {
    font-size: 0.7857rem;
  }
  .pp-head-actions {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .pp-cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 8px;
  }
  .pp-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .pp-card.ok {
    border-color: color-mix(in srgb, var(--teal) 45%, var(--border));
  }
  .pp-card.warn {
    border-color: var(--accent-border);
  }
  .pp-card.err {
    border-color: var(--red-border);
  }
  .pp-card-label {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .pp-card-val {
    font-size: 1rem;
    font-weight: 600;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .pp-card-hint {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .pp-table-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pp-table-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .pp-table-scroll {
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
  }
  .pp-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .pp-table th,
  .pp-table td {
    text-align: left;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .pp-table th {
    font-weight: 600;
    color: var(--muted);
    background: var(--surface-2);
  }
  .pp-table tbody tr:last-child td {
    border-bottom: none;
  }
  .pp-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
</style>
