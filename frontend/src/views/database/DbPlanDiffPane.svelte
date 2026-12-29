<script lang="ts">
  import { UiButton, UiEmptyState, UiMetaRow } from '../../components/ui';
  import type { ExplainPlanResult } from '../../modules/database/api';
  import { dbPlanDiffApi, type ExplainPlanDiff } from './dbPlanDiffApi';

  interface Props {
    connId?: string;
    baselinePlan?: ExplainPlanResult | null;
    candidatePlan?: ExplainPlanResult | null;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { connId = '', baselinePlan = null, candidatePlan = null, onLog }: Props = $props();

  let mode = $state<'diff' | 'drift'>('diff');
  let busy = $state(false);
  let errMsg = $state('');
  let diff = $state.raw<ExplainPlanDiff | null>(null);
  let reqSeq = 0;

  $effect(() => {
    void baselinePlan;
    void candidatePlan;
    reqSeq++;
    diff = null;
    errMsg = '';
    busy = false;
  });

  async function runDiff() {
    if (!baselinePlan || !candidatePlan) return;
    const seq = ++reqSeq;
    busy = true;
    errMsg = '';
    try {
      const next = await dbPlanDiffApi.diffExplainPlans(baselinePlan, candidatePlan);
      if (seq !== reqSeq) return;
      diff = next;
      onLog?.('db', next.verdict === 'regression' ? 'warn' : 'info', `Plan diff: ${next.summary}`);
    } catch (err) {
      if (seq === reqSeq) errMsg = String(err);
    } finally {
      if (seq === reqSeq) busy = false;
    }
  }

  function fmtDelta(val?: number, suffix = ''): string {
    if (val === undefined || val === null) return '—';
    const sign = val > 0 ? '+' : '';
    return `${sign}${Number.isInteger(val) ? val : val.toFixed(1)}${suffix}`;
  }
</script>

<div class="pdiff-root">
  <div class="pdiff-bar">
    <div class="row-gap-sm min-w-0">
      <UiButton size="sm" variant={mode === 'diff' ? 'default' : 'ghost'} onclick={() => (mode = 'diff')}>
        Compare Plans
      </UiButton>
      <UiButton size="sm" variant={mode === 'drift' ? 'default' : 'ghost'} onclick={() => (mode = 'drift')}>
        Drift &amp; Alerts
      </UiButton>
      {#if mode === 'diff' && diff}
        <span
          class={[
            'badge mono',
            { err: Boolean(diff.verdict === 'regression'), ok: Boolean(diff.verdict === 'improved') },
          ]}
        >
          {diff.verdict}
        </span>
        <UiMetaRow
          mono
          items={[
            diff.totalCostDelta !== undefined ? `cost ${fmtDelta(diff.totalCostDelta)}` : null,
            `rows ${fmtDelta(diff.totalRowsDelta)}`,
            `seq scans ${diff.baselineSeqScans}->${diff.candidateSeqScans}`,
          ]}
        />
      {:else if mode === 'diff'}
        <span class="muted pdiff-meta">
          Compare two captured EXPLAIN plans for cost, row, seq-scan, and index regressions
        </span>
      {/if}
    </div>
    {#if mode === 'diff'}
      <UiButton
        size="sm"
        variant="primary"
        icon="zap"
        loading={busy}
        disabled={busy || !baselinePlan || !candidatePlan}
        onclick={runDiff}
      >
        Compare Plans
      </UiButton>
    {/if}
  </div>

  {#if mode === 'drift'}
    {#await import('./DbPlanDriftSection.svelte') then mod}
      <mod.default {connId} {onLog} />
    {/await}
  {:else}
    {#if errMsg}
      <div class="inline-banner err" role="alert">{errMsg}</div>
    {/if}

    {#if diff}
      <div class={['inline-banner', { warn: Boolean(diff.verdict === 'regression') }]}>
        {diff.summary}
      </div>
    {/if}

    <div class="pdiff-body">
      {#if !diff}
        <UiEmptyState
          centered
          icon="layers"
          title="No plan comparison yet"
          description="Capture a baseline and candidate EXPLAIN plan, then click Compare Plans."
        />
      {:else}
        <table class="pdiff-table mono">
          <thead>
            <tr>
              <th>Status</th>
              <th>Relation / Key</th>
              <th>Baseline Op</th>
              <th>Candidate Op</th>
              <th>Cost Δ</th>
              <th>Rows Δ</th>
              <th>Index</th>
            </tr>
          </thead>
          <tbody>
            {#each diff.nodeDiffs as nd (nd.key)}
              <tr class={{ 'is-reg': Boolean(nd.change === 'regressed'), 'is-imp': Boolean(nd.change === 'improved') }}>
                <td><span class="badge">{nd.change}</span></td>
                <td class="truncate">{nd.relation || nd.key}</td>
                <td>{nd.opBaseline || '—'}</td>
                <td>{nd.opCandidate || '—'}</td>
                <td>{fmtDelta(nd.costDelta)}</td>
                <td>{fmtDelta(nd.rowsDelta)}</td>
                <td>
                  {nd.indexRemoved
                    ? `−${nd.indexBaseline}`
                    : nd.indexAdded
                      ? `+${nd.indexCandidate}`
                      : nd.indexCandidate || '—'}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
  {/if}
</div>

<style>
  .pdiff-root,
  .pdiff-body {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .pdiff-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex-wrap: wrap;
  }
  .pdiff-meta {
    font-size: 0.7857rem;
  }
  .pdiff-body {
    overflow: auto;
    background: var(--bg-deep);
  }
  .pdiff-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.7857rem;
  }
  .pdiff-table th,
  .pdiff-table td {
    text-align: left;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
  }
  .pdiff-table th {
    color: var(--text-2);
    font-weight: 600;
    background: var(--bg);
    position: sticky;
    top: 0;
  }
  .pdiff-table tr.is-reg {
    background: var(--accent-bg);
  }
  .pdiff-table tr.is-imp {
    background: var(--surface-2);
  }
</style>
