<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import Icon from '../../components/Icon.svelte';
  import { UiButton, UiEmptyState, UiMetaRow, UiTabs, type UiTabItem } from '../../components/ui';
  import { databaseApi, type ExplainPlanResult } from '../../modules/database/api';
  import DbExplainTable from './DbExplainTable.svelte';
  import { flattenExplainPlan, formatRawExplainPlan, summarizeExplainPlan } from './explainPlanUtils';

  interface Props {
    connId: string;
    database?: string;
    sql: string;
    engine?: string;
    isProd?: boolean;
    connLabel?: string;
    triggerSeq?: number;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let {
    connId,
    database = '',
    sql,
    engine = '',
    isProd = false,
    connLabel = '',
    triggerSeq = 0,
    onLog,
  }: Props = $props();

  let plan = $state.raw<ExplainPlanResult | null>(null);
  let baselinePlan = $state.raw<ExplainPlanResult | null>(null);
  let loading = $state(false);
  let errMsg = $state('');
  let analyzeMode = $state(false);
  let viewMode = $state<'tree' | 'raw' | 'diff'>('tree');
  let prodConfirmOpen = $state(false);
  let reqSeq = 0;
  let lastTrigger = 0;

  const modeTabs: UiTabItem[] = [
    { id: 'tree', label: 'Tree' },
    { id: 'raw', label: 'Raw' },
    { id: 'diff', label: 'Diff' },
  ];

  const rows = $derived(flattenExplainPlan(plan));
  const summary = $derived(summarizeExplainPlan(plan));
  const rawFormatted = $derived(formatRawExplainPlan(plan?.rawPlan));

  async function executeExplain(withAnalyze: boolean, confirmProd: boolean) {
    const stmt = sql.trim();
    if (!connId || !stmt) return;
    const targetConn = connId;
    const seq = ++reqSeq;
    loading = true;
    errMsg = '';
    try {
      const next = await databaseApi.explainDBQueryPlan(targetConn, database, stmt, withAnalyze, confirmProd);
      if (seq !== reqSeq || connId !== targetConn) return;
      plan = next;
      const s = summarizeExplainPlan(next);
      onLog?.(
        'db',
        s.seqScanCount > 0 ? 'warn' : 'info',
        `EXPLAIN${withAnalyze ? ' ANALYZE' : ''}: ${s.totalSteps} step(s), ${s.seqScanCount} seq scan(s) (${next.durationMs} ms)`,
      );
    } catch (err) {
      if (seq !== reqSeq || connId !== targetConn) return;
      plan = null;
      errMsg = String(err);
      onLog?.('db', 'err', `EXPLAIN failed: ${errMsg}`);
    } finally {
      if (seq === reqSeq) loading = false;
    }
  }

  function handleRunClick(overrideAnalyze?: boolean) {
    const wantAnalyze = overrideAnalyze ?? analyzeMode;
    if (!connId || !sql.trim() || loading) return;
    if (wantAnalyze && isProd) {
      prodConfirmOpen = true;
      return;
    }
    void executeExplain(wantAnalyze, false);
  }

  $effect(() => {
    void connId;
    plan = null;
    errMsg = '';
  });

  $effect(() => {
    if (triggerSeq > 0 && triggerSeq !== lastTrigger) {
      lastTrigger = triggerSeq;
      handleRunClick(analyzeMode);
    }
  });
</script>

<div class="exp-root">
  <div class="exp-bar">
    <div class="row-gap-sm min-w-0">
      {#if plan}
        <span class="exp-chip mono">{plan.engine || engine}</span>
        {#if plan.analyzed}
          <span class="badge warn mono">{plan.rolledBack ? 'ANALYZED · rolled back' : 'ANALYZED'}</span>
        {/if}
        <UiMetaRow
          mono
          items={[
            plan.format,
            `${summary.totalSteps} steps`,
            summary.totalCost > 0 ? `cost ${summary.totalCost.toFixed(1)}` : null,
            summary.totalTimeMs > 0 ? `${summary.totalTimeMs.toFixed(2)} ms` : `${plan.durationMs} ms`,
          ]}
        />
        {#if summary.seqScanCount > 0}
          <span class="seq-chip mono" title="Sequential/full table scans detected">
            <Icon name="alert-triangle" size={11} />
            <span>{summary.seqScanCount} seq scan{summary.seqScanCount === 1 ? '' : 's'}</span>
          </span>
        {/if}
      {:else}
        <span class="exp-meta muted">Multi-engine visual EXPLAIN tree (cost/row bars &amp; scan warnings)</span>
      {/if}
    </div>

    <div class="row-gap-sm exp-actions">
      <label
        class="exp-toggle"
        title={isProd
          ? 'Requires production confirmation before running'
          : 'Execute inside rollback transaction for actual rows & timing'}
      >
        <input type="checkbox" bind:checked={analyzeMode} disabled={loading} />
        <span>ANALYZE{isProd ? ' (prod)' : ''}</span>
      </label>
      {#if plan}
        <UiButton
          size="sm"
          variant="ghost"
          icon="bookmark"
          title="Save current plan as baseline for regression diff"
          onclick={() => {
            baselinePlan = plan;
            onLog?.('db', 'info', 'Pinned current EXPLAIN plan as regression diff baseline');
          }}
        >
          {baselinePlan === plan ? 'Pinned' : 'Pin baseline'}
        </UiButton>
        <UiTabs
          variant="segmented"
          size="sm"
          ariaLabel="Explain plan view mode"
          items={modeTabs}
          value={viewMode}
          onValueChange={(v) => (viewMode = v === 'raw' ? 'raw' : v === 'diff' ? 'diff' : 'tree')}
        />
      {/if}
      <UiButton
        size="sm"
        variant={analyzeMode ? 'default' : 'primary'}
        icon="zap"
        disabled={!connId || !sql.trim() || loading}
        {loading}
        onclick={() => handleRunClick()}
      >
        {loading ? 'Explaining…' : analyzeMode ? 'Explain Analyze' : 'Explain'}
      </UiButton>
    </div>
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  {#if plan && summary.warnings.length > 0 && viewMode === 'tree'}
    <div class="inline-banner warn exp-warn-strip">
      <Icon name="alert-triangle" size={13} />
      <span class="truncate">
        {summary.warnings[0]}{summary.warnings.length > 1 ? ` (+${summary.warnings.length - 1} more)` : ''}
      </span>
    </div>
  {/if}

  <div class="exp-body">
    {#if loading}
      <div class="exp-skel-wrap">
        <div class="skel exp-skel"></div>
        <div class="skel exp-skel"></div>
        <div class="skel exp-skel"></div>
      </div>
    {:else if !plan}
      <UiEmptyState
        centered
        icon="layers"
        title="No explain plan yet"
        description="Run Explain (or toggle ANALYZE for actual rows & timing) to visualize query cost, row estimates, and scan warnings."
      />
    {:else if viewMode === 'diff'}
      {#await import('./DbPlanDiffPane.svelte') then mod}
        <mod.default {baselinePlan} candidatePlan={plan} {onLog} />
      {/await}
    {:else if viewMode === 'raw'}
      {#if rawFormatted}
        <pre class="exp-raw mono">{rawFormatted}</pre>
      {:else}
        <UiEmptyState centered icon="code" title="No raw plan output" />
      {/if}
    {:else if rows.length === 0}
      <UiEmptyState centered icon="layers" title="Empty plan" description="The database returned no plan nodes." />
    {:else}
      <DbExplainTable {rows} analyzed={plan.analyzed} />
    {/if}
  </div>
</div>

<ConfirmModal
  open={prodConfirmOpen}
  title="Run EXPLAIN ANALYZE on production?"
  message={`Execute rollback-wrapped EXPLAIN ANALYZE against production connection "${connLabel || connId}"? It runs inside a rolled-back transaction, but still executes the plan and consumes CPU/IO.`}
  confirmLabel="Run EXPLAIN ANALYZE"
  danger={true}
  onCancel={() => (prodConfirmOpen = false)}
  onConfirm={() => {
    prodConfirmOpen = false;
    void executeExplain(true, true);
  }}
/>

<style>
  .exp-root,
  .exp-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .exp-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .exp-actions {
    flex: none;
  }
  .exp-chip,
  .seq-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-radius: var(--radius-xs);
    padding: 1px 6px;
    white-space: nowrap;
  }
  .exp-chip {
    color: var(--text);
    background: var(--surface-2);
    border: 1px solid var(--border-strong);
  }
  .seq-chip {
    color: var(--banner-warn-fg);
    background: var(--accent-bg);
    border: 1px solid var(--accent-border);
  }
  .exp-meta,
  .exp-toggle,
  .exp-warn-strip {
    font-size: 0.7857rem;
  }
  .exp-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--text-2);
    cursor: pointer;
    white-space: nowrap;
  }
  .exp-toggle input {
    margin: 0;
  }
  .exp-warn-strip {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .exp-skel-wrap {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .exp-skel {
    height: 24px;
    width: 100%;
  }
  .exp-raw {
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
