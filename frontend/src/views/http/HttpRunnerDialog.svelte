<script lang="ts">
  import { UiButton, UiDialog, UiSelect, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import {
    httpApi,
    type CollectionRunResult,
    type CollectionStepResult,
    type HTTPRunDiffResult,
    type HTTPRunRecord,
  } from '../../modules/http/api';
  import { methodBadgeTone, statusTone } from './httpHelpers';

  interface Props {
    open: boolean;
    running: boolean;
    result: CollectionRunResult | null;
    progressSteps?: CollectionStepResult[];
    historyVersion?: number;
    error: string;
    stopOnError: boolean;
    onStopOnErrorChange: (val: boolean) => void;
    onRerun: () => void;
    onClose: () => void;
  }

  let {
    open,
    running,
    result,
    progressSteps = [],
    historyVersion = 0,
    error,
    stopOnError,
    onStopOnErrorChange,
    onRerun,
    onClose,
  }: Props = $props();

  const TABS: UiTabItem[] = [
    { id: 'latest', label: 'Latest Run' },
    { id: 'history', label: 'History & Diff' },
  ];

  let tab = $state<'latest' | 'history'>('latest');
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
    if (open && tab === 'history' && v !== lastHistVersion) {
      lastHistVersion = v;
      void loadHistory();
    }
  });

  async function loadHistory() {
    loadingHist = true;
    histErr = '';
    try {
      const colId = result?.collectionId ?? '';
      const list = await httpApi.listHTTPRunHistory(colId, 30);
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
      await httpApi.clearHTTPRunHistory(result?.collectionId ?? '');
      history = [];
      diffRes = null;
    } catch (err) {
      histErr = String(err);
    }
  }
</script>

<UiDialog {open} {onClose} title={result ? `Run: ${result.collectionName}` : 'Collection Runner'} width="680px">
  <div class="runner-stack">
    <div class="runner-bar">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Collection runner view"
        items={TABS}
        value={tab}
        onValueChange={(v) => {
          tab = v as 'latest' | 'history';
          if (tab === 'history') void loadHistory();
        }}
      />
      <div class="runner-controls">
        <label class="chk">
          <input
            type="checkbox"
            checked={stopOnError}
            onchange={(e) => onStopOnErrorChange((e.currentTarget as HTMLInputElement).checked)}
          />
          <span>Stop on fail</span>
        </label>
        <UiButton size="sm" variant="primary" icon="play" loading={running} disabled={running} onclick={onRerun}>
          Re-run
        </UiButton>
      </div>
    </div>

    {#if tab === 'history'}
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
    {:else}
      {#if error}
        <div class="inline-banner err" role="alert">{error}</div>
      {/if}

      {#if running && !result}
        <div class="muted runner-note">
          Executing collection steps sequentially…{#if progressSteps.length > 0}
            ({progressSteps.length} done){/if}
        </div>
        {#if progressSteps.length > 0}
          <div class="runner-steps">
            {#each progressSteps as step (step.index)}
              <div class="step-row">
                <div class="step-head">
                  <span class="badge {step.passed ? 'ok' : 'err'}">{step.passed ? 'PASS' : 'FAIL'}</span>
                  <span class="mono m-tag tone-{methodBadgeTone(step.method)}">{step.method}</span>
                  <span class="step-name truncate">{step.name}</span>
                  {#if step.status > 0}
                    <span class="mono tone-{statusTone(step.status)}">{step.status}</span>
                  {/if}
                  <span class="mono muted">{step.durationMs}ms</span>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      {:else if result}
        <div class="runner-summary mono">
          <span class="badge {result.failedSteps === 0 ? 'ok' : 'err'}">
            {result.passedSteps}/{result.executedSteps} passed
          </span>
          {#if result.totalAssertions > 0}
            <span class="badge {result.failedAssertions === 0 ? 'ok' : 'err'}">
              {result.passedAssertions}/{result.totalAssertions} assertions
            </span>
          {/if}
          <span class="muted">{result.durationMs} ms</span>
          {#if result.aborted}<span class="badge warn">aborted</span>{/if}
        </div>

        <div class="runner-steps">
          {#each result.steps as step (step.index)}
            <div class="step-row">
              <div class="step-head">
                <span class="badge {step.passed ? 'ok' : 'err'}">{step.passed ? 'PASS' : 'FAIL'}</span>
                <span class="mono m-tag tone-{methodBadgeTone(step.method)}">{step.method}</span>
                <span class="step-name truncate">{step.name}</span>
                {#if step.status > 0}
                  <span class="mono tone-{statusTone(step.status)}">{step.status}</span>
                {/if}
                <span class="mono muted">{step.durationMs}ms</span>
              </div>
              <div class="mono muted step-url truncate">{step.url}</div>
              {#if step.error}
                <div class="step-err">{step.error}</div>
              {/if}
              {#if step.assertions && step.assertions.length > 0}
                <div class="step-asserts">
                  {#each step.assertions as ar (ar.ruleId)}
                    <div class={['assert-line mono', { fail: Boolean(!ar.passed) }]}>
                      <span>{ar.passed ? '✓' : '✗'}</span>
                      <span>{ar.message}</span>
                    </div>
                  {/each}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</UiDialog>

<style>
  .runner-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .runner-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
  }
  .runner-controls,
  .runner-diff-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .chk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    cursor: pointer;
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
  .step-url {
    font-size: 0.7857rem;
  }
  .step-err {
    font-size: 0.7857rem;
    color: var(--red);
  }
  .step-asserts {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding-left: 8px;
  }
  .assert-line {
    font-size: 0.7857rem;
    color: var(--teal);
    display: flex;
    gap: 6px;
  }
  .assert-line.fail {
    color: var(--red);
  }
  .runner-note {
    font-size: 0.8571rem;
  }
  .m-tag {
    font-size: 0.7143rem;
    font-weight: 700;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
</style>
