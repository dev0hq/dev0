<script lang="ts">
  import { UiButton } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import type { CheckAnnotation, PRChecksSummary } from '../../modules/reviews/api';

  interface Props {
    summary: PRChecksSummary | null;
    loading: boolean;
    error: string;
    onRefresh: () => void;
    onOpenLogs: () => void;
  }

  let { summary, loading, error, onRefresh, onOpenLogs }: Props = $props();
  let expandedRunId = $state('');

  function badgeClass(status: string, conclusion?: string): string {
    const con = (conclusion || '').toLowerCase();
    const st = (status || '').toLowerCase();
    if (con === 'failure' || con === 'timed_out' || con === 'action_required' || con === 'failed') return 'err';
    if (con === 'success' || con === 'passed') return 'ok';
    if (st !== 'completed' && st !== '') return 'warn';
    return '';
  }

  function annotationsFor(name: string): CheckAnnotation[] {
    if (!summary?.annotations?.length) return [];
    const key = name.trim().toLowerCase();
    return summary.annotations.filter((a) => (a.checkName || '').trim().toLowerCase() === key);
  }
</script>

<div class="chk-wrap">
  <div class="chk-head">
    <div class="row-gap-sm">
      {#if summary}
        <span class="badge {badgeClass(summary.status === 'pending' ? 'in_progress' : 'completed', summary.status)}">
          {summary.status || 'unknown'}
        </span>
        <span class="mono muted chk-counts">
          {summary.passedCount} passed · {summary.failedCount} failed · {summary.pendingCount} pending
        </span>
      {:else}
        <span class="muted">CI Check Runs</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" icon="terminal" onclick={onOpenLogs}>Raw logs</UiButton>
      <UiButton size="sm" variant="ghost" icon="refresh" {loading} onclick={onRefresh}>Refresh</UiButton>
    </div>
  </div>

  {#if error}
    <div class="inline-banner warn" role="status">{error}</div>
  {:else if loading && !summary}
    <div class="chk-skel">
      <div class="skel chk-row-skel"></div>
      <div class="skel chk-row-skel"></div>
    </div>
  {:else if !summary || summary.runs.length === 0}
    <div class="muted chk-empty">No structured check runs reported for this commit.</div>
  {:else}
    <div class="chk-list">
      {#each summary.runs as run (run.id)}
        {const runAnns = $derived(annotationsFor(run.name))}
        {const isOpen = $derived(expandedRunId === run.id)}
        <div class="chk-item">
          <div class="chk-row">
            <button
              type="button"
              class="chk-toggle"
              aria-expanded={isOpen}
              onclick={() => (expandedRunId = isOpen ? '' : run.id)}
            >
              <span class="badge {badgeClass(run.status, run.conclusion)}">{run.conclusion || run.status}</span>
              <span class="chk-name">{run.name}</span>
              {#if runAnns.length > 0 || run.annotationsCount > 0}
                <span class="badge warn">{runAnns.length || run.annotationsCount} note(s)</span>
              {/if}
            </button>
            {#if run.htmlUrl && /^https?:\/\//i.test(run.htmlUrl)}
              <UiButton
                size="sm"
                variant="icon"
                icon="external"
                ariaLabel="Open {run.name} in browser"
                onclick={() => void coreApi.openURL(run.htmlUrl!)}
              />
            {/if}
          </div>
          {#if isOpen}
            <div class="chk-detail">
              {#if run.summary}
                <div class="chk-summary">{run.summary}</div>
              {/if}
              {#if runAnns.length > 0}
                {#each runAnns as ann, i (`${ann.path}:${ann.startLine}:${i}`)}
                  <div class="chk-ann">
                    <span class="badge {ann.level === 'failure' ? 'err' : ann.level === 'warning' ? 'warn' : ''}">
                      {ann.level}
                    </span>
                    <span class="mono">{ann.path}:{ann.startLine}</span>
                    <span class="chk-ann-msg">{ann.message}</span>
                  </div>
                {/each}
              {:else if !run.summary}
                <div class="muted">No annotations or summary for this check run.</div>
              {/if}
            </div>
          {/if}
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .chk-wrap {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 12px 14px 20px;
  }
  .chk-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding-bottom: 8px;
    border-bottom: 1px solid var(--border);
  }
  .chk-counts {
    font-size: 0.7857rem;
  }
  .chk-skel {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .chk-row-skel {
    height: 36px;
    width: 100%;
  }
  .chk-empty {
    font-size: 0.8571rem;
    padding: 8px 2px;
  }
  .chk-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .chk-item {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
  }
  .chk-row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding-right: 6px;
  }
  .chk-toggle {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 10px;
    text-align: left;
    color: var(--text);
  }
  .chk-name {
    font-weight: 600;
    font-size: 0.8571rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chk-detail {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border-top: 1px solid var(--border);
    background: var(--bg-deep);
    font-size: 0.7857rem;
  }
  .chk-summary {
    color: var(--text-2);
    white-space: pre-wrap;
  }
  .chk-ann {
    display: flex;
    align-items: baseline;
    gap: 6px;
    flex-wrap: wrap;
  }
  .chk-ann-msg {
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
</style>
