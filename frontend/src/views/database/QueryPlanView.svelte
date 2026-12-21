<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import type { AnalyzedPlanNode, AnalyzedQueryPlan } from '../../modules/database/api';

  interface Props {
    plan: AnalyzedQueryPlan | null;
    loading?: boolean;
    error?: string;
    isProd?: boolean;
    onRunExplain?: () => void;
    onRunAnalyze?: () => void;
  }

  let { plan, loading = false, error = '', isProd = false, onRunExplain, onRunAnalyze }: Props = $props();

  let mode = $state<'tree' | 'raw'>('tree');

  const modeTabs: UiTabItem[] = [
    { id: 'tree', label: 'Plan' },
    { id: 'raw', label: 'Raw' },
  ];

  interface FlatNode {
    node: AnalyzedPlanNode;
    depth: number;
  }

  const flatNodes = $derived.by<FlatNode[]>(() => {
    const nodes = plan?.nodes ?? [];
    if (nodes.length === 0) return [];
    const byParent = new Map<string, AnalyzedPlanNode[]>();
    const ids = new Set(nodes.map((n) => n.id));
    for (const n of nodes) {
      const parentKey = n.parentId && ids.has(n.parentId) ? n.parentId : '';
      const list = byParent.get(parentKey) ?? [];
      list.push(n);
      byParent.set(parentKey, list);
    }
    const out: FlatNode[] = [];
    const seen = new Set<string>();
    function visit(parentKey: string, depth: number) {
      const children = byParent.get(parentKey) ?? [];
      for (const ch of children) {
        if (seen.has(ch.id)) continue;
        seen.add(ch.id);
        out.push({ node: ch, depth });
        visit(ch.id, depth + 1);
      }
    }
    visit('', 0);
    for (const n of nodes) {
      if (!seen.has(n.id)) out.push({ node: n, depth: 0 });
    }
    return out;
  });

  const formattedJSON = $derived.by(() => {
    if (!plan?.rawJson) return '';
    try {
      return JSON.stringify(JSON.parse(plan.rawJson), null, 2);
    } catch {
      return plan.rawJson;
    }
  });

  function opTone(op: string): 'warn' | 'ok' | 'neutral' {
    const up = op.toUpperCase();
    if (up.includes('SEQ SCAN') || up === 'SCAN' || up === 'ALL') return 'warn';
    if (up.includes('INDEX') || up === 'SEARCH' || up === 'REF' || up === 'EQ_REF' || up === 'CONST') return 'ok';
    return 'neutral';
  }
</script>

<div class="plan-root">
  <div class="plan-bar">
    <div class="row-gap-sm min-w-0">
      {#if plan}
        <span class="plan-chip mono">{plan.engine}</span>
        {#if plan.analyzed}
          <span class="badge warn mono">{plan.rolledBack ? 'ANALYZED · rolled back' : 'ANALYZED'}</span>
        {/if}
        <UiMetaRow mono items={[plan.format, `${plan.nodes.length} steps`, `${plan.durationMs} ms`]} />
      {:else}
        <span class="plan-meta muted">Read-only EXPLAIN (or rollback-wrapped EXPLAIN ANALYZE on local DBs)</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if plan}
        <UiTabs
          variant="segmented"
          size="sm"
          ariaLabel="Query plan view mode"
          items={modeTabs}
          value={mode}
          onValueChange={(v) => (mode = v as 'tree' | 'raw')}
        />
      {/if}
      {#if onRunExplain}
        <UiButton size="sm" icon="zap" disabled={loading} {loading} onclick={onRunExplain}>
          {loading ? 'Explaining…' : 'Explain'}
        </UiButton>
      {/if}
      {#if onRunAnalyze}
        <UiButton
          size="sm"
          variant="ghost"
          icon="activity"
          disabled={loading}
          title={isProd
            ? 'Run rollback-wrapped EXPLAIN ANALYZE (requires production confirmation)'
            : 'Run rollback-wrapped EXPLAIN ANALYZE (actual rows & timing)'}
          onclick={onRunAnalyze}
        >
          Analyze
        </UiButton>
      {/if}
    </div>
  </div>

  {#if error}
    <div class="inline-banner err" role="alert">{error}</div>
  {/if}

  <div class="plan-body">
    {#if loading}
      <div class="plan-skel-wrap">
        <div class="skel plan-skel"></div>
        <div class="skel plan-skel"></div>
        <div class="skel plan-skel"></div>
      </div>
    {:else if !plan}
      <UiEmptyState
        centered
        icon="layers"
        title="No query plan"
        description="Write a read-only SELECT query and click Explain or Analyze to inspect execution steps."
      />
    {:else if mode === 'raw'}
      {#if formattedJSON}
        <pre class="plan-raw mono">{formattedJSON}</pre>
      {:else if plan.columns && plan.rawRows && plan.rawRows.length > 0}
        <div class="plan-table-scroll">
          <table class="plan-table">
            <thead>
              <tr>
                {#each plan.columns as col, idx (idx)}
                  <th class="mono">{col}</th>
                {/each}
              </tr>
            </thead>
            <tbody>
              {#each plan.rawRows as row, ri (ri)}
                <tr>
                  {#each row as cell, ci (ci)}
                    <td class="mono">{cell === null ? 'NULL' : String(cell)}</td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {:else}
        <UiEmptyState centered icon="code" title="No raw plan output" />
      {/if}
    {:else if flatNodes.length === 0}
      <UiEmptyState centered icon="layers" title="Empty plan" description="The database returned no plan rows." />
    {:else}
      <div class="plan-table-scroll">
        <table class="plan-table">
          <thead>
            <tr>
              <th>Operation</th>
              <th>Relation</th>
              <th>Detail</th>
              <th class="num-col">Cost</th>
              <th class="num-col">Est. rows</th>
              {#if plan.analyzed}
                <th class="num-col">Actual rows</th>
                <th class="num-col">Actual ms</th>
              {/if}
            </tr>
          </thead>
          <tbody>
            {#each flatNodes as item (item.node.id)}
              {@const tone = opTone(item.node.op)}
              <tr>
                <td>
                  <div class="op-cell" style={`padding-left: ${item.depth * 18}px`}>
                    {#if item.depth > 0}
                      <span class="op-branch mono muted" aria-hidden="true">└</span>
                    {/if}
                    <span class="op-badge mono" class:warn={tone === 'warn'} class:ok={tone === 'ok'}>
                      {item.node.op}
                    </span>
                  </div>
                </td>
                <td class="mono rel-cell">{item.node.relation || '—'}</td>
                <td class="mono detail-cell">{item.node.detail || '—'}</td>
                <td class="mono num-col muted">{item.node.cost !== undefined ? item.node.cost.toFixed(2) : '—'}</td>
                <td class="mono num-col muted">
                  {item.node.rows !== undefined ? item.node.rows.toLocaleString() : '—'}
                </td>
                {#if plan.analyzed}
                  <td class="mono num-col">
                    {item.node.actualRows !== undefined ? item.node.actualRows.toLocaleString() : '—'}
                  </td>
                  <td class="mono num-col muted">
                    {item.node.actualTimeMs !== undefined ? item.node.actualTimeMs.toFixed(2) : '—'}
                  </td>
                {/if}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
</div>

<style>
  .plan-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .plan-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .plan-chip {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--text);
    background: var(--surface-2);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-xs);
    padding: 1px 6px;
  }
  .plan-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .plan-body {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .plan-skel-wrap {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .plan-skel {
    height: 24px;
    width: 100%;
  }
  .plan-table-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .plan-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .plan-table thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-sticky);
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    padding: 7px 12px;
    text-align: left;
    font-weight: 600;
    color: var(--text-2);
    white-space: nowrap;
  }
  .plan-table td {
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    vertical-align: top;
  }
  .plan-table tbody tr:hover {
    background: var(--row-hover);
  }
  .op-cell {
    display: flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .op-branch {
    font-size: 0.7857rem;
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
  .rel-cell {
    font-weight: 600;
    color: var(--text);
    white-space: nowrap;
  }
  .detail-cell {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .num-col {
    text-align: right;
    white-space: nowrap;
  }
  .plan-raw {
    margin: 0;
    padding: 12px 14px;
    flex: 1;
    min-height: 0;
    overflow: auto;
    background: var(--bg-deep);
    color: var(--term-text);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
