<script lang="ts">
  import { UiButton, UiEmptyState, UiTabs, type UiTabItem } from '../../components/ui';
  import { httpApi, type HTTPResponseWithTimings } from '../../modules/http/api';
  import type { ResponseDiffResult, ResponseSnapshot } from '../../lib/types';
  import { buildSideDiffRows, toResponseSnapshot } from './httpSpecHelpers';

  interface Props {
    resp: HTTPResponseWithTimings;
    baseline: ResponseSnapshot | null;
    onPinBaseline: (snap: ResponseSnapshot) => void;
    onClearBaseline: () => void;
  }

  let { resp, baseline, onPinBaseline, onClearBaseline }: Props = $props();

  const LAYOUT_TABS: UiTabItem[] = [
    { id: 'unified', label: 'Unified' },
    { id: 'split', label: 'Side-by-side' },
  ];

  let layout = $state<'unified' | 'split'>('unified');
  let diff = $state.raw<ResponseDiffResult | null>(null);
  let busy = $state(false);
  let errMsg = $state('');
  let diffSeq = 0;

  async function computeDiff(left: ResponseSnapshot, right: HTTPResponseWithTimings) {
    const seq = ++diffSeq;
    busy = true;
    errMsg = '';
    try {
      const res = await httpApi.diffHTTPResponses(left, toResponseSnapshot(right));
      if (seq === diffSeq) diff = res;
    } catch (err) {
      if (seq === diffSeq) errMsg = String(err);
    } finally {
      if (seq === diffSeq) busy = false;
    }
  }

  $effect(() => {
    if (!baseline) {
      diff = null;
      return;
    }
    void computeDiff(baseline, resp);
  });

  const sideRows = $derived(buildSideDiffRows(diff?.bodyHunks ?? []));

  const deltaLabel = $derived.by(() => {
    if (!diff) return '';
    const d = diff.durationDeltaMs;
    return d >= 0 ? `+${d} ms` : `${d} ms`;
  });
</script>

<div class="diff-wrap">
  <div class="diff-bar">
    <div class="row-gap-sm">
      <UiButton size="sm" variant="primary" icon="bookmark" onclick={() => onPinBaseline(toResponseSnapshot(resp))}>
        {baseline ? 'Replace baseline' : 'Pin baseline'}
      </UiButton>
      {#if baseline}
        <UiButton size="sm" variant="ghost" onclick={onClearBaseline}>Clear</UiButton>
      {/if}
    </div>
    {#if baseline}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Diff view layout"
        items={LAYOUT_TABS}
        value={layout}
        onValueChange={(v) => (layout = v as 'unified' | 'split')}
      />
    {/if}
  </div>

  {#if errMsg}
    <div class="inline-banner err" role="alert">{errMsg}</div>
  {/if}

  {#if !baseline}
    <UiEmptyState
      centered
      icon="bookmark"
      title="No baseline pinned"
      description="Pin this response, then re-send the request to compare status, headers, and body hunks."
    />
  {:else if busy && !diff}
    <div class="muted diff-loading">Computing diff…</div>
  {:else if diff}
    <div class="summary-strip mono">
      <span class="badge {diff.statusChanged ? 'warn' : 'ok'}">
        {diff.statusChanged ? `${diff.leftStatus} → ${diff.rightStatus}` : `HTTP ${diff.rightStatus} unchanged`}
      </span>
      <span class="muted">Δ {deltaLabel}</span>
      <span class="muted">{diff.headerDiffs.length} header diff(s)</span>
      <span class="muted">
        {diff.bodyChanged
          ? `${diff.bodyHunks.filter((h) => h.op !== 'equal').length} line change(s)`
          : 'body identical'}
      </span>
      {#if diff.truncated}
        <span class="badge warn">truncated</span>
      {/if}
    </div>

    {#if diff.headerDiffs.length > 0}
      <div class="sec-cap muted">Headers</div>
      <div class="hdr-diffs mono">
        {#each diff.headerDiffs as hd (hd.name)}
          <div class="hd-row">
            <span class="badge {hd.change === 'added' ? 'ok' : hd.change === 'removed' ? 'err' : 'warn'}">
              {hd.change}
            </span>
            <span class="hd-name">{hd.name}</span>
            <span class="hd-val truncate" title={`${hd.left} → ${hd.right}`}>
              {hd.change === 'added' ? hd.right : hd.change === 'removed' ? hd.left : `${hd.left} → ${hd.right}`}
            </span>
          </div>
        {/each}
      </div>
    {/if}

    <div class="sec-cap muted">Body</div>
    <div class="body-diff mono">
      {#if diff.bodyHunks.length === 0}
        <div class="muted diff-loading">(empty body)</div>
      {:else if layout === 'unified'}
        {#each diff.bodyHunks as hunk, idx (idx)}
          <div class="hunk-row op-{hunk.op}">
            <span class="ln muted">{hunk.leftNo ?? ''}</span>
            <span class="ln muted">{hunk.rightNo ?? ''}</span>
            <span class="sig">{hunk.op === 'add' ? '+' : hunk.op === 'remove' ? '-' : ' '}</span>
            <pre class="hunk-txt">{hunk.text}</pre>
          </div>
        {/each}
      {:else}
        {#each sideRows as row, idx (idx)}
          <div class="split-row">
            <div class="split-cell op-{row.leftOp}">
              <span class="ln muted">{row.leftNo ?? ''}</span>
              <pre class="hunk-txt">{row.leftText}</pre>
            </div>
            <div class="split-cell op-{row.rightOp}">
              <span class="ln muted">{row.rightNo ?? ''}</span>
              <pre class="hunk-txt">{row.rightText}</pre>
            </div>
          </div>
        {/each}
      {/if}
    </div>
  {/if}
</div>

<style>
  .diff-wrap {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .diff-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .summary-strip {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    flex: none;
  }
  .sec-cap {
    padding: 5px 12px;
    font-size: 0.7857rem;
    font-weight: 600;
    border-bottom: 1px solid var(--border);
    background: var(--surface);
    flex: none;
  }
  .hdr-diffs {
    display: flex;
    flex-direction: column;
    font-size: 0.7857rem;
  }
  .hd-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 12px;
    border-bottom: 1px solid var(--border);
  }
  .hd-name {
    font-weight: 600;
    flex: none;
  }
  .hd-val {
    flex: 1;
    min-width: 0;
    color: var(--text-2);
  }
  .body-diff {
    flex: 1;
    min-height: 0;
    overflow: auto;
    font-size: 0.7857rem;
  }
  .hunk-row {
    display: grid;
    grid-template-columns: 36px 36px 16px 1fr;
    gap: 4px;
    padding: 1px 8px;
  }
  .split-row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    border-bottom: 1px solid var(--border);
  }
  .split-cell {
    display: grid;
    grid-template-columns: 34px 1fr;
    gap: 4px;
    padding: 1px 6px;
    min-width: 0;
  }
  .split-cell:first-child {
    border-right: 1px solid var(--border);
  }
  .ln {
    text-align: right;
    user-select: none;
  }
  .sig {
    text-align: center;
    font-weight: 700;
  }
  .hunk-txt {
    margin: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .op-add {
    background: var(--teal-bg);
    color: var(--text);
  }
  .op-remove {
    background: var(--red-bg);
    color: var(--text);
  }
  .op-empty {
    background: var(--bg-deep);
  }
  .diff-loading {
    padding: 16px 12px;
    font-size: 0.8571rem;
  }
</style>
