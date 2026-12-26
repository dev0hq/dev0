<script lang="ts">
  import { onMount, type ComponentProps } from 'svelte';
  import { UiSplitPane, type UiMenuItem, type UiTabItem } from '../../components/ui';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { DBConnection, ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { AnalyzedQueryPlan, QueryResultSet } from '../../modules/database/api';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbExplainPane from './DbExplainPane.svelte';
  import type { CellPreview } from './dbHelpers';
  import DbParamPromptDialog from './DbParamPromptDialog.svelte';
  import DbQueryMessagesPane from './DbQueryMessagesPane.svelte';
  import DbQueryResultsToolbar from './DbQueryResultsToolbar.svelte';
  import type { QueryMessageItem } from './dbQueryStore.svelte';
  import DbRepoQueriesPanel from './DbRepoQueriesPanel.svelte';
  import DbSqlEditorPane from './DbSqlEditorPane.svelte';
  import { formatSqlWithPlugin, listSqlFormatterPlugins, type SqlFormatterPlugin } from './sqlFormatterBridge';
  import { hasSqlParams } from './sqlParams';

  export type QueryResultTabId = 'results' | 'plan' | 'messages';
  type EditorProps = ComponentProps<typeof DbSqlEditorPane>;

  interface PinnedResult {
    id: string;
    label: string;
    sql: string;
    result: QueryResult;
    resultSets: QueryResultSet[];
    activeSet: QueryResultSet;
    previewRows: CellPreview[][];
  }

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
    onLog?: (source: string, level: string, message: string) => void;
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
    queryPlan: _queryPlan,
    planErr: _planErr = '',
    messages = [],
    showingRange = '',
    gridOffset = 0,
    hasMoreRows = false,
    pageSize = 50,
    activeResultTab = $bindable<QueryResultTabId>('results'),
    onCancel,
    onExplainAnalyze: _onExplainAnalyze,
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
    onLog,
    ...editorRest
  }: Props = $props();

  let editorPaneRef: DbSqlEditorPane | undefined = $state();
  let repoOpen = $state(false);
  let explainTriggerSeq = $state(0);
  let paramPromptOpen = $state(false);
  let paramPromptSql = $state('');
  let lastParamValues = $state<Record<string, string>>({});
  let pinnedResults = $state.raw<PinnedResult[]>([]);
  let activePinId = $state('');
  let pinSeq = 0;
  let sqlFormatPlugins = $state.raw<SqlFormatterPlugin[]>([]);
  let formattingWithPlugin = $state(false);

  export function focus() {
    editorPaneRef?.focus();
  }

  onMount(() => {
    void listSqlFormatterPlugins().then((list) => (sqlFormatPlugins = list));
  });

  const hasActive = $derived(Boolean(active));
  const isReadOnly = $derived(Boolean(active?.readOnly));
  const activePin = $derived(pinnedResults.find((p) => p.id === activePinId) ?? null);
  const tabItems = $derived<UiTabItem[]>([
    { id: 'results', label: 'Results', icon: 'table', count: activeResultSet?.rowCount },
    { id: 'plan', label: 'Plan', icon: 'zap' },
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

  function runWithParamCheck(rawStmt: string) {
    const stmt = rawStmt.trim();
    if (!hasActive || editorRest.running || !stmt) return;
    if (hasSqlParams(stmt)) {
      paramPromptSql = stmt;
      paramPromptOpen = true;
      return;
    }
    activePinId = '';
    activeResultTab = 'results';
    editorRest.onRun(stmt);
  }

  function handleRunClick() {
    runWithParamCheck(editorPaneRef?.resolveRawStatement() ?? sql);
  }

  function handleEditorRun(fallbackSql?: string) {
    runWithParamCheck(editorPaneRef?.resolveRawStatement() || fallbackSql || sql);
  }

  function handleExplainClick() {
    if (!hasActive || !sql.trim()) return;
    activePinId = '';
    activeResultTab = 'plan';
    explainTriggerSeq++;
  }

  function pinCurrentResult() {
    if (!result || !activeResultSet || pinnedResults.length >= 6) return;
    const id = `pin-${++pinSeq}`;
    const snap: PinnedResult = {
      id,
      label: `Pin ${pinSeq} (${activeResultSet.rowCount})`,
      sql: sql.trim(),
      result,
      resultSets: [...resultSets],
      activeSet: activeResultSet,
      previewRows: [...previewRows],
    };
    pinnedResults = [...pinnedResults, snap];
    activePinId = id;
    onLog?.('db', 'info', `Pinned result snapshot "${snap.label}"`);
  }

  function closePin(id: string) {
    pinnedResults = pinnedResults.filter((p) => p.id !== id);
    if (activePinId === id) activePinId = '';
  }

  async function handleFormatWithPlugin(plugin: SqlFormatterPlugin) {
    const raw = sql;
    if (!raw.trim() || formattingWithPlugin) return;
    formattingWithPlugin = true;
    try {
      const formatted = await formatSqlWithPlugin(plugin.id, raw);
      if (formatted && formatted.trim()) {
        sql = formatted;
        onLog?.('db', 'ok', `Formatted SQL via plugin "${plugin.name}"`);
      }
    } catch (err) {
      onLog?.('db', 'err', `SQL formatter plugin "${plugin.name}" failed: ${String(err)}`);
    } finally {
      formattingWithPlugin = false;
    }
  }
</script>

<div class="qw-shell">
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
        <DbSqlEditorPane
          bind:this={editorPaneRef}
          bind:sql
          {hasActive}
          {isReadOnly}
          {result}
          {...editorRest}
          onRun={handleEditorRun}
          onExplain={handleExplainClick}
        />
      {/snippet}
      {#snippet second()}
        <div class="wb-pane qw-results">
          <DbQueryResultsToolbar
            {tabItems}
            {activeResultTab}
            {pinnedResults}
            {activePinId}
            {hasActive}
            hasSql={Boolean(sql.trim())}
            running={editorRest.running}
            hasResult={Boolean(result)}
            canPin={Boolean(activeResultSet && pinnedResults.length < 6)}
            {showingRange}
            {gridOffset}
            {hasMoreRows}
            {pageSize}
            messageCount={messages.length}
            {repoOpen}
            {sqlFormatPlugins}
            {formattingWithPlugin}
            {exportItems}
            onSelectResultTab={(v) => {
              activePinId = '';
              activeResultTab = (v as QueryResultTabId) || 'results';
            }}
            onSelectPin={(id) => (activePinId = id)}
            onClosePin={closePin}
            onRun={handleRunClick}
            {onCancel}
            onFormatWithPlugin={(plugin) => void handleFormatWithPlugin(plugin)}
            onPinResult={pinCurrentResult}
            onToggleRepo={() => (repoOpen = !repoOpen)}
            {onPageGrid}
            {onPageSizeChange}
            {onClearMessages}
          />
          <div class="qw-body">
            {#if activePin}
              <DbDataGrid
                {hasActive}
                running={false}
                result={activePin.result}
                resultSets={activePin.resultSets}
                activeResultSet={activePin.activeSet}
                activeResultSetIdx={0}
                previewRows={activePin.previewRows}
                activeTable=""
                pkCols={[]}
                canEditRows={false}
                fkByColumn={new Map<string, ForeignKeyEdge>()}
                onResultSetChange={() => undefined}
                {onNewConnection}
                {onInspectCell}
                {onEditCell}
                {onJumpFK}
                {onCopyCell}
                {onCopyRowJSON}
                {onDeleteRow}
              />
            {:else if activeResultTab === 'plan'}
              <DbExplainPane
                connId={active?.id ?? ''}
                database={editorRest.activeDatabase}
                {sql}
                engine={active?.engine ?? ''}
                isProd={isProdEnv(active?.env)}
                connLabel={active?.label ?? ''}
                triggerSeq={explainTriggerSeq}
                {onLog}
              />
            {:else if activeResultTab === 'messages'}
              <DbQueryMessagesPane {messages} />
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

  <DbRepoQueriesPanel
    open={repoOpen}
    connLabel={active?.label ?? ''}
    activeDatabase={editorRest.activeDatabase}
    currentSql={sql}
    onLoadSql={(nextSql, title) => {
      sql = nextSql;
      onLog?.('db', 'info', `Loaded repo query "${title}"`);
      queueMicrotask(() => editorPaneRef?.focus());
    }}
    onClose={() => (repoOpen = false)}
    {onLog}
  />
</div>

<DbParamPromptDialog
  open={paramPromptOpen}
  sql={paramPromptSql}
  initialValues={lastParamValues}
  onCancel={() => (paramPromptOpen = false)}
  onSubmit={(resolvedSql, vals) => {
    lastParamValues = vals;
    paramPromptOpen = false;
    activePinId = '';
    activeResultTab = 'results';
    editorRest.onRun(resolvedSql);
  }}
/>

<style>
  .qw-shell {
    display: flex;
    flex: 1;
    height: 100%;
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .qw-root,
  .qw-results {
    display: flex;
    flex-direction: column;
    flex: 1;
    height: 100%;
    min-width: 0;
    min-height: 0;
  }
  .qw-body {
    flex: 1;
    min-width: 0;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
</style>
