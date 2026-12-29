<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { httpApi, type HTTPRunDiffResult, type HTTPRunRecord } from '../../modules/http/api';

  interface Props {
    open: boolean;
    collectionId: string;
    historyVersion: number;
  }

  let { open, collectionId, historyVersion }: Props = $props();

  let history = $state.raw<HTTPRunRecord[]>([]);
  let leftRunId = $state('');
  let rightRunId = $state('');
  let diffRes = $state.raw<HTTPRunDiffResult | null>(null);
  let histErr = $state('');
  let loadingHist = $state(false);

  const runItems = $derived<UiSelectItem[]>(
    history.map((r) => ({
      value: r.id,
      label: `${r.executedAt.slice(0, 19).replace('T', ' ')} (${r.passedSteps}/${r.executedSteps})`,
    })),
  );

  let lastHistVersion = -1;
  $effect(() => {
    const v = historyVersion;
    if (open && v !== lastHistVersion) {
      lastHistVersion = v;
      void loadHistory();
    }
  });

  async function loadHistory() {
    loadingHist = true;
    histErr = '';
    try {
      const list = await httpApi.listHTTPRunHistory(collectionId, 30);
      history = list;
      if (list.length >= 2) {
        rightRunId = list[0].id;
        leftRunId = list[1].id;
      } else if (list.length === 1) {
        rightRunId = list[0].id;
        leftRunId = list[0].id;
      }
      diffRes = null;
    } catch (err) {
      histErr = String(err);
    } finally {
      loadingHist = false;
    }
  }

  async function runDiff() {
    if (!leftRunId || !rightRunId) return;
    histErr = '';
    try {
      diffRes = await httpApi.diffHTTPRuns(leftRunId, rightRunId);
    } catch (err) {
      histErr = String(err);
      diffRes = null;
    }
  }

  async function clearHistory() {
    histErr = '';
    try {
      await httpApi.clearHTTPRunHistory(collectionId);
      history = [];
      diffRes = null;
    } catch (err) {
      histErr = String(err);
    }
  }
</script>

{#if histErr}
  <div class="inline-banner err" role="alert">{histErr}</div>
{/if}
<div class="runner-diff-bar">
  <UiSelect
    compact
    ariaLabel="Baseline run"
    placeholder="Baseline run"
    items={runItems}
    value={leftRunId}
    onValueChange={(v) => (leftRunId = v)}
  />
  <span class="muted">→</span>
  <UiSelect
    compact
    ariaLabel="Compare run"
    placeholder="Compare run"
    items={runItems}
    value={rightRunId}
    onValueChange={(v) => (rightRunId = v)}
  />
  <UiButton
    size="sm"
    variant="primary"
    disabled={loadingHist || !leftRunId || !rightRunId}
    onclick={() => void runDiff()}
  >
    Diff
  </UiButton>
  <UiButton size="sm" variant="ghost" disabled={history.length === 0} onclick={() => void clearHistory()}>
    Clear
  </UiButton>
</div>
{#if diffRes}
  <div class="runner-summary mono">
    <span class="badge {diffRes.failedDelta <= 0 ? 'ok' : 'err'}">
      passed {diffRes.passedDelta >= 0 ? `+${diffRes.passedDelta}` : diffRes.passedDelta}
    </span>
    <span class="muted">
      {diffRes.durationDeltaMs >= 0 ? `+${diffRes.durationDeltaMs}` : diffRes.durationDeltaMs} ms
    </span>
  </div>
  <div class="runner-steps">
    {#each diffRes.steps as s (s.key)}
      <div class="step-row">
        <div class="step-head mono">
          <span class="badge {s.change === 'regressed' ? 'err' : s.change === 'fixed' ? 'ok' : 'warn'}">
            {s.change}
          </span>
          <span class="step-name truncate">{s.method} {s.name}</span>
          <span>{s.leftStatus || '-'} → {s.rightStatus || '-'}</span>
          <span class="muted">{s.durationDeltaMs >= 0 ? `+${s.durationDeltaMs}` : s.durationDeltaMs}ms</span>
        </div>
      </div>
    {/each}
  </div>
{:else if history.length === 0 && !loadingHist}
  <div class="muted runner-note">No persisted runs yet. Execute a collection to record history.</div>
{:else}
  <div class="runner-steps">
    {#each history as r (r.id)}
      <div class="step-row mono">
        <div class="step-head">
          <span class="badge {r.failedSteps === 0 ? 'ok' : 'err'}">{r.passedSteps}/{r.executedSteps}</span>
          <span class="step-name truncate">{r.collectionName}</span>
          <span class="muted">{r.durationMs}ms</span>
          <span class="muted">{r.executedAt.slice(0, 19).replace('T', ' ')}</span>
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .runner-diff-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .runner-summary {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    font-size: 0.8571rem;
  }
  .runner-steps {
    display: flex;
    flex-direction: column;
    max-height: 360px;
    overflow-y: auto;
    border-top: 1px solid var(--border);
  }
  .step-row {
    padding: 8px 4px;
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .step-head {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
  }
  .step-name {
    flex: 1;
    min-width: 0;
    font-weight: 600;
  }
  .runner-note {
    font-size: 0.8571rem;
  }
</style>
