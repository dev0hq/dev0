<script lang="ts">
  import { UiButton, UiDialog, UiTabs, type UiTabItem } from '../../components/ui';
  import type { CollectionRunResult, CollectionStepResult } from '../../modules/http/api';
  import { methodBadgeTone, statusTone } from './httpHelpers';
  import HttpRunnerHistoryTab from './HttpRunnerHistoryTab.svelte';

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
        onValueChange={(v) => (tab = v as 'latest' | 'history')}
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
      <HttpRunnerHistoryTab {open} collectionId={result?.collectionId ?? ''} {historyVersion} />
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
  .runner-controls {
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
