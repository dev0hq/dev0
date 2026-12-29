<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { FlatExplainNode } from './explainPlanUtils';

  interface Props {
    rows: FlatExplainNode[];
    analyzed: boolean;
  }

  let { rows, analyzed }: Props = $props();
</script>

<div class="exp-scroll">
  <table class="exp-table">
    <thead>
      <tr>
        <th>Operation</th>
        <th>Relation / Index</th>
        <th>Cost</th>
        <th>Rows{analyzed ? ' (act / est)' : ''}</th>
        {#if analyzed}
          <th class="num-col">Time ms</th>
          <th class="num-col">Buffers</th>
        {/if}
        <th>Detail</th>
      </tr>
    </thead>
    <tbody>
      {#each rows as item (item.node.id)}
        <tr class={{ 'seq-row': Boolean(item.isSeqScan) }}>
          <td>
            <div class="op-cell" style={`padding-left: ${item.depth * 16}px`}>
              {#if item.depth > 0}<span class="muted mono" aria-hidden="true">└</span>{/if}
              <span class={['op-badge mono', { warn: Boolean(item.isSeqScan), ok: Boolean(item.isIndexScan) }]}>
                {item.node.op}
              </span>
              {#if item.hasWarning}
                <span class="warn-icon" title={item.warningText} aria-label={item.warningText}>
                  <Icon name="alert-triangle" size={12} />
                </span>
              {/if}
            </div>
          </td>
          <td class="mono rel-cell">
            <span>{item.node.relation || '—'}</span>
            {#if item.node.indexName}
              <span class="idx-tag muted">{item.node.indexName}</span>
            {/if}
          </td>
          <td class="bar-cell">
            <div class="bar-line">
              <span class="mono bar-val">
                {item.node.estimatedCost != null ? item.node.estimatedCost.toFixed(1) : '—'}
              </span>
              {#if item.costPct > 0}
                <div class="bar-track" aria-hidden="true">
                  <div class={['bar-fill', { warn: Boolean(item.isSeqScan) }]} style={`width: ${item.costPct}%`}></div>
                </div>
              {/if}
            </div>
          </td>
          <td class="bar-cell">
            <div class="bar-line">
              <span class="mono bar-val">
                {#if analyzed && item.node.actualRows != null}
                  {item.node.actualRows.toLocaleString()}{#if item.node.estimatedRows != null}<span class="muted">
                      /{item.node.estimatedRows.toLocaleString()}
                    </span>{/if}
                {:else if item.node.estimatedRows != null}
                  {item.node.estimatedRows.toLocaleString()}
                {:else}
                  —
                {/if}
              </span>
              {#if item.rowsPct > 0}
                <div class="bar-track" aria-hidden="true">
                  <div class="bar-fill rows" style={`width: ${item.rowsPct}%`}></div>
                </div>
              {/if}
            </div>
          </td>
          {#if analyzed}
            <td class="mono num-col">
              {item.node.actualTimeMs != null ? item.node.actualTimeMs.toFixed(2) : '—'}
            </td>
            <td class="mono num-col muted">
              {#if item.node.buffersHit != null || item.node.buffersRead != null}
                {item.node.buffersHit ?? 0}/{item.node.buffersRead ?? 0}
              {:else}
                —
              {/if}
            </td>
          {/if}
          <td class="mono detail-cell">
            {item.node.detail || (item.hasWarning && item.isSeqScan ? item.warningText : '—')}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>

<style>
  .exp-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .exp-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .exp-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    padding: 6px 10px;
    text-align: left;
    font-weight: 600;
    color: var(--text-2);
    white-space: nowrap;
  }
  .exp-table td {
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }
  .exp-table tbody tr:hover {
    background: var(--row-hover);
  }
  .exp-table tbody tr.seq-row {
    background: color-mix(in srgb, var(--accent) 6%, transparent);
  }
  .op-cell {
    display: flex;
    align-items: center;
    gap: 5px;
    white-space: nowrap;
  }
  .op-badge {
    font-size: 0.7857rem;
    font-weight: 600;
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    border: 1px solid var(--border);
    color: var(--text);
  }
  .op-badge.warn {
    color: var(--accent);
    background: var(--accent-bg);
    border-color: var(--accent-border);
  }
  .op-badge.ok {
    color: var(--teal);
    background: var(--teal-bg);
    border-color: color-mix(in srgb, var(--teal) 42%, var(--border));
  }
  .warn-icon {
    display: inline-flex;
    color: var(--accent);
  }
  .rel-cell {
    white-space: nowrap;
    font-weight: 600;
  }
  .idx-tag {
    display: block;
    font-size: 0.7143rem;
    font-weight: 400;
  }
  .bar-cell {
    min-width: 112px;
  }
  .bar-line {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .bar-val {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .bar-track {
    height: 4px;
    width: 100%;
    border-radius: var(--radius-full);
    background: var(--surface-2);
    overflow: hidden;
  }
  .bar-fill {
    height: 100%;
    background: var(--teal);
  }
  .bar-fill.warn {
    background: var(--accent);
  }
  .bar-fill.rows {
    background: color-mix(in srgb, var(--teal) 72%, var(--accent));
  }
  .num-col {
    text-align: right;
    white-space: nowrap;
  }
  .detail-cell {
    color: var(--text-2);
    overflow-wrap: anywhere;
    min-width: 140px;
  }
</style>
