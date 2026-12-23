<script lang="ts">
  import type { ComponentProps } from 'svelte';
  import {
    UiButton,
    UiDropdownMenu,
    UiEmptyState,
    UiSelect,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import type { DBConnection, ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { AnalyzedQueryPlan, QueryResultSet } from '../../modules/database/api';
  import DbDataGrid from './DbDataGrid.svelte';
  import type { CellPreview } from './dbHelpers';
  import { PAGE_SIZE_OPTIONS, type QueryMessageItem } from './dbQueryStore.svelte';
  import DbSqlEditorPane from './DbSqlEditorPane.svelte';
  import QueryPlanView from './QueryPlanView.svelte';

  export type QueryResultTabId = 'results' | 'plan' | 'messages';
  type EditorProps = ComponentProps<typeof DbSqlEditorPane>;

  interface Props extends Omit<EditorProps, 'sql' | 'hasActive' | 'isReadOnly'> {
    active: DBConnection | null;
    sql: string;
    result: QueryResult | null;
    resultSets: QueryResultSet[];
    activeResultSet: QueryResultSet | null;
    activeResultSetIdx: number;
    previewRows: CellPreview[][];
    pkCols?: string[];
    canEditRows?: boolean;
    fkByColumn?: Map<string, ForeignKeyEdge>;
    queryPlan: AnalyzedQueryPlan | null;
    planErr?: string;
    messages?: QueryMessageItem[];
    showingRange?: string;
    gridOffset?: number;
    hasMoreRows?: boolean;
    pageSize?: number;
    activeResultTab?: QueryResultTabId;
    onCancel?: () => void;
    onExplainAnalyze?: () => void;
    onResultSetChange: (idx: number) => void;
    onPageGrid?: (delta: number) => void;
    onPageSizeChange?: (size: number) => void;
    onNewConnection?: () => void;
    onInspectCell?: (col: string, cell: unknown) => void;
    onEditCell?: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK?: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyCell?: (cell: unknown) => void;
    onCopyRowJSON?: (row: unknown[]) => void;
    onDeleteRow?: (pkValues: Record<string, unknown>) => void;
    onClearMessages?: () => void;
    onExportCSV?: () => void;
    onExportJSON?: () => void;
    onOpenTransfer?: () => void;
  }

  let {
    active,
    sql = $bindable(),
    result,
    resultSets,
    activeResultSet,
    activeResultSetIdx,
    previewRows,
    pkCols = [],
    canEditRows = false,
    fkByColumn = new Map<string, ForeignKeyEdge>(),
    queryPlan,
    planErr = '',
    messages = [],
    showingRange = '',
    gridOffset = 0,
    hasMoreRows = false,
    pageSize = 50,
    activeResultTab = $bindable<QueryResultTabId>('results'),
    onCancel,
    onExplainAnalyze,
    onResultSetChange,
    onPageGrid,
    onPageSizeChange,
    onNewConnection = () => undefined,
    onInspectCell = () => undefined,
    onEditCell = () => undefined,
    onJumpFK = () => undefined,
    onCopyCell,
    onCopyRowJSON = () => undefined,
    onDeleteRow = () => undefined,
    onClearMessages,
    onExportCSV,
    onExportJSON,
    onOpenTransfer,
    ...editorRest
  }: Props = $props();

  let editorPaneRef: DbSqlEditorPane | undefined = $state();
  export function focus() {
    editorPaneRef?.focus();
  }

  const hasActive = $derived(Boolean(active));
  const isReadOnly = $derived(Boolean(active?.readOnly));
  const pageSizeItems: UiSelectItem[] = PAGE_SIZE_OPTIONS.map((n) => ({ value: String(n), label: `${n} / page` }));
  const tabItems = $derived<UiTabItem[]>([
    { id: 'results', label: 'Results', icon: 'table', count: activeResultSet?.rowCount },
    { id: 'plan', label: 'Plan', icon: 'zap', count: queryPlan?.nodes.length },
    { id: 'messages', label: 'Messages', icon: 'logs', count: messages.length || undefined },
  ]);

  const exportItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [];
    if (onExportCSV)
      items.push({ id: 'csv', label: 'Export CSV', icon: 'download', disabled: !result, onSelect: onExportCSV });
    if (onExportJSON)
      items.push({ id: 'json', label: 'Export JSON', icon: 'code', disabled: !result, onSelect: onExportJSON });
    if (onOpenTransfer) {
      if (items.length > 0) items.push({ kind: 'separator', id: 'sep-sql' });
      items.push({
        id: 'transfer',
        label: 'Export database as SQL…',
        icon: 'save',
        disabled: !hasActive,
        onSelect: onOpenTransfer,
      });
    }
    return items;
  });

  function handleRunClick() {
    const stmt = hasActive && !editorRest.running ? (editorPaneRef?.resolveSqlForRun() ?? sql.trim()) : '';
    if (stmt) editorRest.onRun(stmt);
  }
</script>

<div class="qw-root">
  <UiSplitPane
    direction="vertical"
    storageKey="db:queryWorkspaceSplit"
    defaultSize={240}
    minFirst={140}
    maxFirst={520}
    minSecond={160}
    ariaLabel="Resize SQL editor and results"
  >
    {#snippet first()}
      <DbSqlEditorPane bind:this={editorPaneRef} bind:sql {hasActive} {isReadOnly} {result} {...editorRest} />
    {/snippet}
    {#snippet second()}
      <div class="wb-pane qw-results">
        <div class="wb-pane-head qw-bar">
          <UiTabs
            variant="underline"
            size="sm"
            ariaLabel="Query output tabs"
            items={tabItems}
            value={activeResultTab}
            onValueChange={(v) => (activeResultTab = (v as QueryResultTabId) || 'results')}
          />
          <div class="row-gap-sm qw-actions">
            {#if editorRest.running && onCancel}
              <UiButton size="sm" variant="danger" icon="stop" onclick={onCancel}>Stop</UiButton>
            {:else}
              <UiButton
                size="sm"
                variant="primary"
                icon="play"
                disabled={!hasActive || !sql.trim()}
                onclick={handleRunClick}
              >
                Run
              </UiButton>
            {/if}
            {#if activeResultTab === 'results' && result}
              {#if showingRange}<span class="mono muted qw-sub">{showingRange}</span>{/if}
              {#if onPageSizeChange}
                <UiSelect
                  ariaLabel="Rows per page"
                  items={pageSizeItems}
                  value={String(pageSize)}
                  onValueChange={(v) => onPageSizeChange(Number(v) || 50)}
                />
              {/if}
              {#if onPageGrid}
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="chevron-left"
                  disabled={gridOffset === 0 || editorRest.running}
                  title="Previous page"
                  ariaLabel="Previous page"
                  onclick={() => onPageGrid(-1)}
                />
                <UiButton
                  variant="icon"
                  size="sm"
                  icon="chevron-right"
                  disabled={!hasMoreRows || editorRest.running}
                  title="Next page"
                  ariaLabel="Next page"
                  onclick={() => onPageGrid(1)}
                />
              {/if}
            {/if}
            {#if activeResultTab === 'messages' && messages.length > 0 && onClearMessages}
              <UiButton size="sm" variant="ghost" icon="eraser" onclick={onClearMessages}>Clear</UiButton>
            {/if}
            {#if exportItems.length > 0}
              <UiDropdownMenu
                triggerClass="btn-icon sm"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                align="end"
                ariaLabel="Export actions"
                items={exportItems}
              />
            {/if}
          </div>
        </div>
        <div class="qw-body">
          {#if activeResultTab === 'plan'}
            <QueryPlanView
              plan={queryPlan}
              loading={editorRest.explaining ?? false}
              error={planErr}
              isProd={active?.env === 'production'}
              onRunExplain={hasActive && sql.trim() && editorRest.onExplain ? editorRest.onExplain : undefined}
              onRunAnalyze={hasActive && sql.trim() && onExplainAnalyze ? onExplainAnalyze : undefined}
            />
          {:else if activeResultTab === 'messages'}
            {#if messages.length === 0}
              <UiEmptyState
                centered
                icon="logs"
                title="No messages yet"
                description="Run a query to record row counts, timings, warnings, and errors."
              />
            {:else}
              <div class="wb-scroll" role="log" aria-label="Query execution messages">
                {#each messages as msg (msg.id)}
                  <div class="msg-row">
                    <span class="qw-sub mono muted">{msg.ts}</span>
                    <UiStatusDot tone={msg.kind === 'info' ? 'idle' : msg.kind} />
                    <div class="msg-main min-w-0 flex-1">
                      <span class="msg-text" class:msg-err={msg.kind === 'err'} class:msg-warn={msg.kind === 'warn'}>
                        {msg.text}
                      </span>
                      {#if msg.sql}<span class="msg-sql qw-sub mono muted">{msg.sql}</span>{/if}
                    </div>
                    <div class="msg-meta qw-sub mono muted">
                      {#if msg.rowCount !== undefined}<span>{msg.rowCount} rows</span>{/if}
                      {#if msg.durationMs !== undefined}<span>{msg.durationMs} ms</span>{/if}
                    </div>
                  </div>
                {/each}
              </div>
            {/if}
          {:else}
            <DbDataGrid
              {hasActive}
              running={editorRest.running}
              {result}
              {resultSets}
              {activeResultSet}
              {activeResultSetIdx}
              {previewRows}
              activeTable={editorRest.activeTable}
              {pkCols}
              {canEditRows}
              {fkByColumn}
              {onResultSetChange}
              {onNewConnection}
              {onInspectCell}
              {onEditCell}
              {onJumpFK}
              {onCopyCell}
              {onCopyRowJSON}
              {onDeleteRow}
            />
          {/if}
        </div>
      </div>
    {/snippet}
  </UiSplitPane>
</div>

<style>
  .qw-root,
  .qw-results {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-width: 0;
    min-height: 0;
  }
  .qw-bar {
    min-height: 36px;
    gap: 8px;
  }
  .qw-actions,
  .msg-meta {
    flex: none;
    white-space: nowrap;
  }
  .qw-sub {
    font-size: 0.7857rem;
  }
  .qw-body {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .msg-row {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 7px 12px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .msg-row:hover {
    background: var(--row-hover);
  }
  .msg-main {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .msg-text {
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .msg-err {
    color: var(--red);
  }
  .msg-warn {
    color: var(--accent);
  }
  .msg-sql {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .msg-meta {
    display: inline-flex;
    gap: 8px;
  }
</style>
