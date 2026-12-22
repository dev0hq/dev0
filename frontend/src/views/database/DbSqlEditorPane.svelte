<script lang="ts">
  import { EditorView } from '@codemirror/view';
  import { UiButton, UiCodeEditor, UiMetaRow } from '../../components/ui';
  import type { QueryResult } from '../../lib/types';
  import type { DBTxStatus } from '../../modules/database/api';
  import { extractStatementAtCursor, MAX_SQL_TABS, type SqlTab } from './sqlUtils';

  interface Props {
    sql: string;
    sqlTabs: SqlTab[];
    activeSqlTabId: string;
    sqlSchema: Record<string, string[]>;
    draggingSQL: boolean;
    activeTable: string;
    result: QueryResult | null;
    errorMsg: string;
    hasActive: boolean;
    isReadOnly: boolean;
    running: boolean;
    explaining?: boolean;
    txStatus?: DBTxStatus | null;
    txBusy?: boolean;
    timeoutSec?: number;
    onTimeoutChange?: (sec: number) => void;
    onBeginTx?: () => void;
    onCommitTx?: () => void;
    onRollbackTx?: () => void;
    onRun: (explicitSql?: string) => void;
    onExplain?: () => void;
    onOpenDdl?: () => void;
    onFormat: () => void;
    onSelectTab: (id: string) => void;
    onAddTab: () => void;
    onCloseTab: (id: string) => void;
    onClear: () => void;
    onOpenImport: () => void;
    onDismissError: () => void;
  }

  let {
    sql = $bindable(),
    sqlTabs,
    activeSqlTabId,
    sqlSchema,
    draggingSQL,
    activeTable,
    result,
    errorMsg,
    hasActive,
    isReadOnly,
    running,
    explaining = false,
    txStatus = null,
    txBusy = false,
    timeoutSec = 30,
    onTimeoutChange,
    onBeginTx,
    onCommitTx,
    onRollbackTx,
    onRun,
    onExplain,
    onOpenDdl,
    onFormat,
    onSelectTab,
    onAddTab,
    onCloseTab,
    onClear,
    onOpenImport,
    onDismissError,
  }: Props = $props();

  let editorRef: UiCodeEditor | undefined = $state();
  let editorHostWrap: HTMLDivElement | undefined = $state();

  export function focus() {
    editorRef?.focus();
  }

  function resolveStatementToRun(): string {
    const cmDom = editorHostWrap?.querySelector<HTMLElement>('.cm-content');
    const view = cmDom ? EditorView.findFromDOM(cmDom) : null;
    if (view) {
      const sel = view.state.selection.main;
      if (!sel.empty) {
        const selected = view.state.sliceDoc(sel.from, sel.to).trim();
        if (selected) return selected;
      }
      const atCursor = extractStatementAtCursor(view.state.doc.toString(), sel.head);
      if (atCursor) return atCursor;
    }
    return sql.trim();
  }

  function handleRunShortcut() {
    if (!hasActive || running) return;
    const stmt = resolveStatementToRun();
    if (stmt) onRun(stmt);
  }

  function handlePaneKeydown(e: KeyboardEvent) {
    if (e.shiftKey && e.altKey && (e.key === 'F' || e.key === 'f')) {
      e.preventDefault();
      onFormat();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey) {
      if (e.key === 't' || e.key === 'T') {
        e.preventDefault();
        if (sqlTabs.length < MAX_SQL_TABS) onAddTab();
      } else if (e.key === 'w' || e.key === 'W') {
        if (sqlTabs.length > 1) {
          e.preventDefault();
          onCloseTab(activeSqlTabId);
        }
      }
    }
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="wb-pane sql-pane" onkeydown={handlePaneKeydown}>
  <div class="wb-pane-head sql-head">
    <div class="sql-tabs-strip" role="tablist" aria-label="SQL editor tabs">
      {#each sqlTabs as tab (tab.id)}
        {@const isCurrent = tab.id === activeSqlTabId}
        <div class="sql-tab" class:active={isCurrent}>
          <button
            type="button"
            role="tab"
            class="sql-tab-btn"
            aria-selected={isCurrent}
            onclick={() => onSelectTab(tab.id)}
          >
            {tab.title}
          </button>
          {#if sqlTabs.length > 1}
            <button
              type="button"
              class="sql-tab-close"
              aria-label={`Close ${tab.title}`}
              onclick={() => onCloseTab(tab.id)}
            >
              ×
            </button>
          {/if}
        </div>
      {/each}
      {#if sqlTabs.length < MAX_SQL_TABS}
        <UiButton
          variant="icon"
          size="sm"
          icon="plus"
          title="New SQL tab (Ctrl+T)"
          ariaLabel="New SQL tab"
          onclick={onAddTab}
        />
      {/if}
      {#if draggingSQL}
        <span class="pane-label">Drop .sql to import</span>
      {:else if activeTable}
        <span class="pane-label muted">{activeTable}</span>
      {/if}
      {#if !draggingSQL && result}
        <UiMetaRow mono items={[`${result.rowCount} rows`, `${result.durationMs} ms`]} />
      {/if}
    </div>
    <div class="row-gap-sm sql-head-actions">
      {#if hasActive && !isReadOnly && onBeginTx && onCommitTx && onRollbackTx}
        {#if txStatus?.active}
          <span class="badge warn mono" title="Pinned session transaction (5m idle auto-rollback)">
            TX ({txStatus.statementCount ?? 0})
          </span>
          <UiButton size="sm" variant="ghost" disabled={txBusy} onclick={onCommitTx}>Commit</UiButton>
          <UiButton size="sm" variant="ghost" disabled={txBusy} onclick={onRollbackTx}>Rollback</UiButton>
        {:else}
          <UiButton size="sm" variant="ghost" disabled={txBusy} title="Begin pinned transaction" onclick={onBeginTx}>
            Begin Tx
          </UiButton>
        {/if}
      {/if}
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
      {#if onExplain}
        <UiButton
          size="sm"
          variant="ghost"
          icon="zap"
          disabled={!hasActive || !sql.trim() || explaining}
          loading={explaining}
          title="Explain query plan"
          onclick={onExplain}
        >
          Explain
        </UiButton>
      {/if}
      {#if onOpenDdl}
        <UiButton
          size="sm"
          variant="ghost"
          icon="layers"
          disabled={!hasActive}
          title={activeTable ? `Inspect DDL for ${activeTable}` : 'Open visual DDL designer'}
          onclick={onOpenDdl}
        >
          DDL
        </UiButton>
      {/if}
      <UiButton
        variant="icon"
        size="sm"
        icon="code"
        disabled={!sql.trim()}
        title="Format SQL (Shift+Alt+F)"
        ariaLabel="Format SQL"
        onclick={onFormat}
      />
      {#if sql}
        <UiButton
          variant="icon"
          size="sm"
          icon="eraser"
          title="Clear active tab"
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
    </div>
  </div>
  <div class="editor-host-wrap" bind:this={editorHostWrap}>
    <UiCodeEditor
      bind:this={editorRef}
      ariaLabel="SQL query editor"
      lang="sql"
      {sqlSchema}
      placeholder="Write SQL (Ctrl+Enter runs statement at cursor, Shift+Alt+F formats)"
      bind:value={sql}
      onRun={handleRunShortcut}
    />
  </div>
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
    gap: 8px;
  }
  .sql-tabs-strip {
    display: flex;
    align-items: center;
    gap: 4px;
    min-width: 0;
    flex: 1;
    overflow-x: auto;
  }
  .sql-tab {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-sm);
    background: transparent;
    border: 1px solid transparent;
    flex: none;
  }
  .sql-tab.active {
    background: var(--surface-2);
    border-color: var(--border);
  }
  .sql-tab-btn {
    border: none;
    background: transparent;
    color: var(--text-2);
    font-size: 0.7857rem;
    font-weight: 500;
    padding: 3px 7px;
    cursor: pointer;
    white-space: nowrap;
  }
  .sql-tab.active .sql-tab-btn {
    color: var(--text);
    font-weight: 600;
  }
  .sql-tab-close {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 0 5px 0 0;
    font-size: 0.8571rem;
    cursor: pointer;
    line-height: 1;
  }
  .sql-tab-close:hover,
  .sql-tab-close:focus-visible {
    color: var(--text);
  }
  .sql-tab-close:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
    border-radius: var(--radius-xs);
  }
  .sql-head-actions {
    flex: none;
  }
  .pane-label {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    font-weight: 600;
    margin-left: 6px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .editor-host-wrap {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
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
