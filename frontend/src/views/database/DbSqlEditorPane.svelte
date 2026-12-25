<script lang="ts">
  import { EditorView } from '@codemirror/view';
  import { UiButton, UiCodeEditor, UiDropdownMenu, UiMetaRow, type UiMenuItem } from '../../components/ui';
  import type { QueryResult } from '../../lib/types';
  import type { DBTxStatus } from '../../modules/database/api';
  import {
    extractNamedParams,
    extractStatementAtCursor,
    MAX_SQL_TABS,
    SQL_SNIPPETS,
    substituteNamedParams,
    type SqlTab,
  } from './sqlUtils';

  interface Props {
    sql: string;
    sqlTabs: SqlTab[];
    activeSqlTabId: string;
    sqlSchema: Record<string, string[]>;
    draggingSQL: boolean;
    activeDatabase?: string;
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
    onRenameTab?: (id: string, title: string) => void;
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
    activeDatabase = '',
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
    onRenameTab,
    onClear,
    onOpenImport,
    onDismissError,
  }: Props = $props();

  let editorRef: UiCodeEditor | undefined = $state();
  let editorHostWrap: HTMLDivElement | undefined = $state();
  let editingTabId = $state('');
  let editingTabTitle = $state('');
  let paramValues = $state<Record<string, string>>({});

  const namedParams = $derived(extractNamedParams(sql));
  const paneLabel = $derived(draggingSQL ? 'Drop .sql to import' : activeTable);
  const snippetItems: UiMenuItem[] = SQL_SNIPPETS.map((s) => ({
    id: s.id,
    label: s.label,
    icon: 'code',
    onSelect: () => {
      sql = sql.trim() ? `${sql.trimEnd()}\n\n${s.sql}` : s.sql;
      queueMicrotask(() => editorRef?.focus());
    },
  }));

  export function focus() {
    editorRef?.focus();
  }
  export function resolveRawStatement(): string {
    return resolveStatementToRun();
  }
  export function resolveSqlForRun(): string {
    const raw = resolveStatementToRun();
    return !raw || namedParams.length === 0 ? raw : substituteNamedParams(raw, paramValues);
  }

  function resolveStatementToRun(): string {
    const cmDom = editorHostWrap?.querySelector<HTMLElement>('.cm-content');
    const view = cmDom ? EditorView.findFromDOM(cmDom) : null;
    if (view) {
      const sel = view.state.selection.main;
      const picked = sel.empty ? '' : view.state.sliceDoc(sel.from, sel.to).trim();
      return picked || extractStatementAtCursor(view.state.doc.toString(), sel.head) || sql.trim();
    }
    return sql.trim();
  }

  function handleRunShortcut() {
    const stmt = hasActive && !running ? resolveSqlForRun() : '';
    if (stmt) onRun(stmt);
  }

  function commitRename() {
    if (editingTabId && onRenameTab && editingTabTitle.trim()) onRenameTab(editingTabId, editingTabTitle.trim());
    editingTabId = '';
  }

  function handlePaneKeydown(e: KeyboardEvent) {
    if (e.shiftKey && e.altKey && e.key.toLowerCase() === 'f') {
      e.preventDefault();
      onFormat();
    } else if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey) {
      const k = e.key.toLowerCase();
      if (k === 't' && sqlTabs.length < MAX_SQL_TABS) {
        e.preventDefault();
        onAddTab();
      } else if (k === 'w' && sqlTabs.length > 1) {
        e.preventDefault();
        onCloseTab(activeSqlTabId);
      }
    }
  }

  function onTimeoutInput(e: Event) {
    const v = Number((e.currentTarget as HTMLInputElement).value);
    onTimeoutChange?.(Number.isFinite(v) ? Math.min(300, Math.max(1, Math.round(v))) : 30);
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="wb-pane sql-pane" onkeydown={handlePaneKeydown}>
  <div class="wb-pane-head sql-head">
    <div class="sql-strip flex-1 min-w-0" role="tablist" aria-label="SQL editor tabs">
      {#each sqlTabs as tab (tab.id)}
        {@const active = tab.id === activeSqlTabId}
        <div class="sql-tab" class:active>
          {#if editingTabId === tab.id}
            <input
              class="ui-input tab-rename"
              aria-label="Rename SQL tab"
              bind:value={editingTabTitle}
              onblur={commitRename}
              onkeydown={(e) => {
                if (e.key === 'Enter') commitRename();
                if (e.key === 'Escape') editingTabId = '';
              }}
            />
          {:else}
            <button
              type="button"
              role="tab"
              class="tab-btn"
              aria-selected={active}
              title={onRenameTab ? 'Double-click to rename' : tab.title}
              onclick={() => onSelectTab(tab.id)}
              ondblclick={() => onRenameTab && ((editingTabId = tab.id), (editingTabTitle = tab.title))}
            >
              <span>{tab.title}</span>{#if tab.dirty}<span class="dirty-dot" aria-label="Unsaved changes"></span>{/if}
            </button>
          {/if}
          {#if sqlTabs.length > 1}
            <button type="button" class="tab-x" aria-label={`Close ${tab.title}`} onclick={() => onCloseTab(tab.id)}>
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
      {#if activeDatabase}<span class="badge warn mono" title="Active database context">{activeDatabase}</span>{/if}
      {#if paneLabel}<span class="pane-lbl mono" class:muted={!draggingSQL}>{paneLabel}</span>{/if}
      {#if !draggingSQL && result}<UiMetaRow mono items={[`${result.rowCount} rows`, `${result.durationMs} ms`]} />{/if}
    </div>
    <div class="row-gap-sm sql-actions">
      <UiDropdownMenu
        label="Snippets"
        triggerClass="btn btn-ghost btn-sm"
        triggerIcon="code"
        triggerIconSize={13}
        showChevron={true}
        align="end"
        ariaLabel="Insert SQL snippet"
        items={snippetItems}
      />
      {#if hasActive && !isReadOnly && onBeginTx && onCommitTx && onRollbackTx}
        {#if txStatus?.active}
          <span class="badge warn mono">TX ({txStatus.statementCount ?? 0})</span>
          <UiButton size="sm" variant="ghost" disabled={txBusy} onclick={onCommitTx}>Commit</UiButton>
          <UiButton size="sm" variant="ghost" disabled={txBusy} onclick={onRollbackTx}>Rollback</UiButton>
        {:else}
          <UiButton size="sm" variant="ghost" disabled={txBusy} onclick={onBeginTx}>Begin Tx</UiButton>
        {/if}
      {/if}
      {#if onTimeoutChange}
        <label class="inline-kv mono muted" title="Query timeout in seconds (1–300)">
          <input
            class="ui-input mono timeout-in"
            type="number"
            min="1"
            max="300"
            aria-label="Query timeout in seconds"
            value={timeoutSec}
            onchange={onTimeoutInput}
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
          onclick={onExplain}
        >
          Explain
        </UiButton>
      {/if}
      {#if onOpenDdl}
        <UiButton size="sm" variant="ghost" icon="layers" disabled={!hasActive} onclick={onOpenDdl}>DDL</UiButton>
      {/if}
      <UiButton variant="icon" size="sm" icon="code" disabled={!sql.trim()} ariaLabel="Format SQL" onclick={onFormat} />
      {#if sql}<UiButton variant="icon" size="sm" icon="eraser" ariaLabel="Clear SQL editor" onclick={onClear} />{/if}
      <UiButton
        variant="icon"
        size="sm"
        icon="upload"
        disabled={!hasActive || isReadOnly}
        ariaLabel="Import CSV or JSON"
        onclick={onOpenImport}
      />
    </div>
  </div>
  {#if namedParams.length > 0}
    <div class="params-bar" role="group" aria-label="Named SQL parameters">
      <span class="muted inline-kv">Params</span>
      {#each namedParams as name (name)}
        <label class="inline-kv">
          <span class="param-name mono">:{name}</span>
          <input
            class="ui-input mono param-in"
            type="text"
            placeholder="value"
            aria-label={`Parameter ${name}`}
            value={paramValues[name] ?? ''}
            oninput={(e) => (paramValues = { ...paramValues, [name]: (e.currentTarget as HTMLInputElement).value })}
            onkeydown={(e) => e.key === 'Enter' && (e.preventDefault(), handleRunShortcut())}
          />
        </label>
      {/each}
    </div>
  {/if}
  <div class="editor-wrap flex-1 min-w-0" bind:this={editorHostWrap}>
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
      <span class="err-text flex-1 min-w-0">{errorMsg}</span>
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
  .sql-strip {
    display: flex;
    align-items: center;
    gap: 4px;
    overflow-x: auto;
  }
  .sql-tab {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-sm);
    border: 1px solid transparent;
    flex: none;
  }
  .sql-tab.active {
    background: var(--surface-2);
    border-color: var(--border);
  }
  .tab-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    border: none;
    background: transparent;
    color: var(--text-2);
    font-size: 0.7857rem;
    font-weight: 500;
    padding: 3px 7px;
    cursor: pointer;
    white-space: nowrap;
  }
  .sql-tab.active .tab-btn {
    color: var(--text);
    font-weight: 600;
  }
  .dirty-dot {
    width: 6px;
    height: 6px;
    border-radius: var(--radius-full);
    background: var(--accent);
    flex: none;
  }
  .tab-rename,
  .param-in,
  .timeout-in {
    height: var(--input-h-sm);
    padding: 0 5px;
    font-size: 0.7857rem;
  }
  .tab-rename,
  .param-in {
    width: 112px;
  }
  .timeout-in {
    width: 48px;
    text-align: right;
  }
  .tab-x {
    border: none;
    background: transparent;
    color: var(--muted);
    padding: 0 5px 0 0;
    font-size: 0.8571rem;
    cursor: pointer;
    line-height: 1;
  }
  .tab-x:hover,
  .tab-x:focus-visible {
    color: var(--text);
  }
  .tab-x:focus-visible {
    outline: 2px solid var(--accent);
    border-radius: var(--radius-xs);
  }
  .sql-actions,
  .sql-tab,
  .dirty-dot,
  .params-bar {
    flex: none;
  }
  .pane-lbl {
    font-size: 0.7857rem;
    font-weight: 600;
    margin-left: 6px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .params-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 5px 10px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
  }
  .inline-kv {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.7857rem;
  }
  .param-name {
    color: var(--accent);
  }
  .editor-wrap {
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .db-err {
    border-top: 1px solid var(--red-border);
    border-bottom: none;
    max-height: 88px;
    overflow-y: auto;
  }
  .err-text {
    overflow-wrap: anywhere;
  }
</style>
