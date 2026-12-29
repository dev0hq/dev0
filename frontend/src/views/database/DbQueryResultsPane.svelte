<script lang="ts">
  import type { UiMenuItem, UiTabItem } from '../../components/ui';
  import type { ForeignKeyEdge, QueryResult } from '../../lib/types';
  import type { QueryResultSet } from '../../modules/database/api';
  import DbDataGrid from './DbDataGrid.svelte';
  import DbExplainPane from './DbExplainPane.svelte';
  import type { CellPreview } from './dbHelpers';
  import DbQueryMessagesPane from './DbQueryMessagesPane.svelte';
  import DbQueryResultsToolbar from './DbQueryResultsToolbar.svelte';
  import type { QueryMessageItem } from './dbQueryStore.svelte';
  import type { SqlFormatterPlugin } from './sqlFormatterBridge';

  export interface PinnedResult {
    id: string;
    label: string;
    sql: string;
    result: QueryResult;
    resultSets: QueryResultSet[];
    activeSet: QueryResultSet;
    previewRows: CellPreview[][];
  }

  interface Props {
    tabItems: UiTabItem[];
    activeResultTab: 'results' | 'plan' | 'messages' | 'analytics';
    pinnedResults: PinnedResult[];
    activePinId: string;
    activePin: PinnedResult | null;
    hasActive: boolean;
    hasSql: boolean;
    running: boolean;
    result: QueryResult | null;
    resultSets: QueryResultSet[];
    activeResultSet: QueryResultSet | null;
    activeResultSetIdx: number;
    previewRows: CellPreview[][];
    activeTable: string;
    pkCols: string[];
    canEditRows: boolean;
    fkByColumn: Map<string, ForeignKeyEdge>;
    showingRange: string;
    gridOffset: number;
    hasMoreRows: boolean;
    pageSize: number;
    messages: QueryMessageItem[];
    repoOpen: boolean;
    sqlFormatPlugins: SqlFormatterPlugin[];
    formattingWithPlugin: boolean;
    exportItems: UiMenuItem[];
    connId: string;
    activeDatabase?: string;
    sql: string;
    engine: string;
    isProd: boolean;
    connLabel: string;
    explainTriggerSeq: number;
    onSelectResultTab: (v: string) => void;
    onSelectPin: (id: string) => void;
    onClosePin: (id: string) => void;
    onRun: () => void;
    onCancel?: () => void;
    onFormatWithPlugin: (plugin: SqlFormatterPlugin) => void;
    onPinResult: () => void;
    onToggleRepo: () => void;
    onPageGrid?: (delta: number) => void;
    onPageSizeChange?: (size: number) => void;
    onClearMessages?: () => void;
    onResultSetChange: (idx: number) => void;
    onNewConnection: () => void;
    onInspectCell: (col: string, cell: unknown) => void;
    onEditCell: (pkValues: Record<string, unknown>, col: string, cell: unknown) => void;
    onJumpFK: (fk: ForeignKeyEdge, cellVal: unknown) => void;
    onCopyCell?: (cell: unknown) => void;
    onCopyRowJSON: (row: unknown[]) => void;
    onDeleteRow: (pkValues: Record<string, unknown>) => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let p: Props = $props();
  let analyticsComp = $state.raw<typeof import('./DbFileAnalyticsPane.svelte').default | null>(null);

  $effect(() => {
    if (p.activeResultTab === 'analytics' && !analyticsComp) {
      void import('./DbFileAnalyticsPane.svelte').then((mod) => {
        analyticsComp = mod.default;
      });
    }
  });
</script>

<div class="wb-pane qw-results">
  <DbQueryResultsToolbar
    tabItems={p.tabItems}
    activeResultTab={p.activeResultTab}
    pinnedResults={p.pinnedResults}
    activePinId={p.activePinId}
    hasActive={p.hasActive}
    hasSql={p.hasSql}
    running={p.running}
    hasResult={Boolean(p.result)}
    canPin={Boolean(p.activeResultSet && p.pinnedResults.length < 6)}
    showingRange={p.showingRange}
    gridOffset={p.gridOffset}
    hasMoreRows={p.hasMoreRows}
    pageSize={p.pageSize}
    messageCount={p.messages.length}
    repoOpen={p.repoOpen}
    sqlFormatPlugins={p.sqlFormatPlugins}
    formattingWithPlugin={p.formattingWithPlugin}
    exportItems={p.exportItems}
    onSelectResultTab={p.onSelectResultTab}
    onSelectPin={p.onSelectPin}
    onClosePin={p.onClosePin}
    onRun={p.onRun}
    onCancel={p.onCancel}
    onFormatWithPlugin={p.onFormatWithPlugin}
    onPinResult={p.onPinResult}
    onToggleRepo={p.onToggleRepo}
    onPageGrid={p.onPageGrid}
    onPageSizeChange={p.onPageSizeChange}
    onClearMessages={p.onClearMessages}
  />
  <div class="qw-body">
    {#if p.activePin}
      <DbDataGrid
        hasActive={p.hasActive}
        running={false}
        result={p.activePin.result}
        resultSets={p.activePin.resultSets}
        activeResultSet={p.activePin.activeSet}
        activeResultSetIdx={0}
        previewRows={p.activePin.previewRows}
        activeTable=""
        pkCols={[]}
        canEditRows={false}
        fkByColumn={new Map<string, ForeignKeyEdge>()}
        onResultSetChange={() => undefined}
        onNewConnection={p.onNewConnection}
        onInspectCell={p.onInspectCell}
        onEditCell={p.onEditCell}
        onJumpFK={p.onJumpFK}
        onCopyCell={p.onCopyCell}
        onCopyRowJSON={p.onCopyRowJSON}
        onDeleteRow={p.onDeleteRow}
      />
    {:else if p.activeResultTab === 'plan'}
      <DbExplainPane
        connId={p.connId}
        database={p.activeDatabase}
        sql={p.sql}
        engine={p.engine}
        isProd={p.isProd}
        connLabel={p.connLabel}
        triggerSeq={p.explainTriggerSeq}
        onLog={p.onLog}
      />
    {:else if p.activeResultTab === 'analytics'}
      {#if analyticsComp}
        {const AnalyticsPane = $derived(analyticsComp)}
        <AnalyticsPane onLog={p.onLog} />
      {:else}
        <div class="muted" style="padding: 16px; font-size: 0.7857rem;">Loading analytics…</div>
      {/if}
    {:else if p.activeResultTab === 'messages'}
      <DbQueryMessagesPane messages={p.messages} />
    {:else}
      <DbDataGrid
        hasActive={p.hasActive}
        running={p.running}
        result={p.result}
        resultSets={p.resultSets}
        activeResultSet={p.activeResultSet}
        activeResultSetIdx={p.activeResultSetIdx}
        previewRows={p.previewRows}
        activeTable={p.activeTable}
        pkCols={p.pkCols}
        canEditRows={p.canEditRows}
        fkByColumn={p.fkByColumn}
        onResultSetChange={p.onResultSetChange}
        onNewConnection={p.onNewConnection}
        onInspectCell={p.onInspectCell}
        onEditCell={p.onEditCell}
        onJumpFK={p.onJumpFK}
        onCopyCell={p.onCopyCell}
        onCopyRowJSON={p.onCopyRowJSON}
        onDeleteRow={p.onDeleteRow}
      />
    {/if}
  </div>
</div>

<style>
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
