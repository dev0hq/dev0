<script lang="ts">
  import { UiButton, UiCodeEditor } from '../../components/ui';
  import type { QueryResult } from '../../lib/types';

  interface Props {
    sql: string;
    sqlSchema: Record<string, string[]>;
    draggingSQL: boolean;
    activeTable: string;
    result: QueryResult | null;
    errorMsg: string;
    hasActive: boolean;
    isReadOnly: boolean;
    historyOpen: boolean;
    running: boolean;
    timeoutSec?: number;
    onTimeoutChange?: (sec: number) => void;
    onRun: () => void;
    onClear: () => void;
    onOpenImport: () => void;
    onToggleHistory: () => void;
    onDismissError: () => void;
  }

  let {
    sql = $bindable(),
    sqlSchema,
    draggingSQL,
    activeTable,
    result,
    errorMsg,
    hasActive,
    isReadOnly,
    historyOpen,
    running,
    timeoutSec = 30,
    onTimeoutChange,
    onRun,
    onClear,
    onOpenImport,
    onToggleHistory,
    onDismissError,
  }: Props = $props();

  let editorRef: UiCodeEditor | undefined = $state();

  export function focus() {
    editorRef?.focus();
  }
</script>

<div class="wb-pane sql-pane">
  <div class="wb-pane-head sql-head">
    <div class="row-gap min-w-0">
      <span class="pane-label">
        {draggingSQL ? 'Drop .sql to import' : activeTable ? activeTable : 'SQL'}
      </span>
      {#if !draggingSQL && result}
        <span class="mono muted pane-metrics">{result.rowCount} rows · {result.durationMs} ms</span>
      {/if}
    </div>
    <div class="row-gap-sm">
      {#if onTimeoutChange}
        <label class="timeout-wrap mono muted" title="Query timeout in seconds (1–300)">
          <span>Timeout</span>
          <input
            class="ui-input mono timeout-in"
            type="number"
            min="1"
            max="300"
            aria-label="Query timeout in seconds"
            value={timeoutSec}
            onchange={(e) => {
              const raw = Number((e.currentTarget as HTMLInputElement).value);
              const clamped = Number.isFinite(raw) ? Math.min(300, Math.max(1, Math.round(raw))) : 30;
              onTimeoutChange(clamped);
            }}
          />
          <span>s</span>
        </label>
      {/if}
      {#if sql}
        <UiButton
          variant="icon"
          size="sm"
          icon="eraser"
          title="Clear editor"
          ariaLabel="Clear SQL editor"
          onclick={onClear}
        />
      {/if}
      <UiButton
        variant="icon"
        size="sm"
        icon="upload"
        disabled={!hasActive || isReadOnly}
        title="Import CSV or JSON into table"
        ariaLabel="Import CSV or JSON"
        onclick={onOpenImport}
      />
      <UiButton
        variant="icon"
        size="sm"
        icon="history"
        active={historyOpen}
        disabled={!hasActive}
        title="Query history"
        ariaLabel="Query history"
        onclick={onToggleHistory}
      />
    </div>
  </div>
  <UiCodeEditor
    bind:this={editorRef}
    ariaLabel="SQL query editor"
    lang="sql"
    {sqlSchema}
    placeholder="Select a table on the left or write SQL (Ctrl+Enter to run)"
    bind:value={sql}
    onRun={() => {
      if (hasActive && sql.trim() && !running) onRun();
    }}
  />
  {#if errorMsg}
    <div class="inline-banner err db-err" role="alert">
      <span class="err-text">{errorMsg}</span>
      <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={onDismissError} />
    </div>
  {/if}
</div>

<style>
  .sql-pane {
    height: 100%;
  }
  .sql-head {
    min-height: 34px;
  }
  .pane-label {
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .pane-metrics {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .timeout-wrap {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .timeout-in {
    width: 54px;
    height: var(--input-h-sm);
    padding: 0 5px;
    font-size: 0.7857rem;
    text-align: right;
  }
  .db-err {
    border-top: 1px solid var(--red-border);
    border-bottom: none;
    max-height: 88px;
    overflow-y: auto;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
</style>
