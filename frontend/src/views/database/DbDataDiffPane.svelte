<script lang="ts">
  import {
    UiAlertDialog,
    UiButton,
    UiEmptyState,
    UiSelect,
    UiTabs,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import { copyText } from '../../lib/ui';
  import type { DataDiffResult, DBConnection } from '../../lib/types';
  import { databaseApi } from '../../modules/database/api';
  import DbDataDiffResults from './DbDataDiffResults.svelte';

  interface Props {
    active: DBConnection | null;
    diffTargetConns: DBConnection[];
    initialTargetId?: string;
    sourceDatabase?: string;
    tables?: string[];
    onLog: (source: string, level: string, message: string) => void;
  }

  let { active, diffTargetConns, initialTargetId = '', sourceDatabase = '', tables = [], onLog }: Props = $props();
  let targetConnId = $state('');
  let table = $state('');
  let keyColsInput = $state('');
  let running = $state(false);
  let applying = $state(false);
  let errorMsg = $state('');
  let diffResult = $state.raw<DataDiffResult | null>(null);
  let previewTab = $state<'changes' | 'sql'>('changes');
  let prodConfirmOpen = $state(false);
  let diffSeq = 0;

  $effect(() => {
    if (!targetConnId && initialTargetId && diffTargetConns.some((c) => c.id === initialTargetId)) {
      targetConnId = initialTargetId;
    }
    if (targetConnId && !diffTargetConns.some((c) => c.id === targetConnId)) {
      targetConnId = '';
      diffResult = null;
    }
  });
  $effect(() => {
    if (!table && tables.length > 0) table = tables[0];
  });

  const targetConn = $derived(diffTargetConns.find((c) => c.id === targetConnId) ?? null);
  const targetItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Select target connection…' },
    ...diffTargetConns.map((c) => ({ value: c.id, label: c.readOnly ? `${c.label} (RO)` : c.label })),
  ]);
  const tableItems = $derived<UiSelectItem[]>(tables.map((t) => ({ value: t, label: t })));
  const syncSqlText = $derived(diffResult?.syncSql.join('\n') ?? '');
  const hasDiffChanges = $derived(
    Boolean(
      diffResult && (diffResult.summary.added > 0 || diffResult.summary.removed > 0 || diffResult.summary.changed > 0),
    ),
  );
  const canApplySync = $derived(
    Boolean(diffResult && diffResult.syncSql.length > 0 && targetConn && !targetConn.readOnly && !applying && !running),
  );
  const resultTabs = $derived<UiTabItem[]>([
    {
      id: 'changes',
      label: 'Changes',
      count: diffResult
        ? diffResult.summary.added + diffResult.summary.removed + diffResult.summary.changed
        : undefined,
    },
    { id: 'sql', label: 'Sync SQL', count: diffResult?.syncSql.length || undefined },
  ]);

  async function runDataDiff() {
    if (!active || !targetConnId || !table.trim()) return;
    const seq = ++diffSeq;
    running = true;
    errorMsg = '';
    const keyColumns = keyColsInput
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    try {
      const res = await databaseApi.diffDBTableData(active.id, targetConnId, {
        sourceDatabase: sourceDatabase || active.databaseName || undefined,
        targetDatabase: targetConn?.databaseName || undefined,
        table: table.trim(),
        keyColumns: keyColumns.length > 0 ? keyColumns : undefined,
        maxRows: 500,
      });
      if (seq !== diffSeq) return;
      diffResult = res;
      previewTab = 'changes';
    } catch (err) {
      if (seq === diffSeq) errorMsg = String(err);
    } finally {
      if (seq === diffSeq) running = false;
    }
  }

  function requestApplySync() {
    if (!canApplySync || !targetConn) return;
    if (targetConn.env === 'production') prodConfirmOpen = true;
    else void executeApplySync(false);
  }

  async function executeApplySync(confirmProd: boolean) {
    prodConfirmOpen = false;
    if (!diffResult || !targetConn || diffResult.syncSql.length === 0) return;
    applying = true;
    errorMsg = '';
    try {
      await databaseApi.applyDBDataSync(targetConn.id, targetConn.databaseName || '', diffResult.syncSql, confirmProd);
      onLog('db', 'ok', `Applied ${diffResult.syncSql.length} sync statement(s) to "${targetConn.label}"`);
      await runDataDiff();
    } catch (err) {
      errorMsg = String(err);
      onLog('db', 'err', `Data sync failed: ${errorMsg}`);
    } finally {
      applying = false;
    }
  }

  async function handleCopySql() {
    if (!syncSqlText) return;
    const ok = await copyText(syncSqlText);
    onLog('db', ok ? 'ok' : 'warn', ok ? 'Copied data sync SQL' : 'Clipboard write failed — copy manually.');
  }
</script>

<div class="data-diff-wrap">
  <div class="dd-bar">
    <UiSelect
      compact
      ariaLabel="Data diff target connection"
      placeholder="Target connection…"
      items={targetItems}
      value={targetConnId}
      onValueChange={(id) => {
        targetConnId = id;
        diffResult = null;
      }}
      className="diff-select"
    />
    {#if tableItems.length > 0}
      <UiSelect
        compact
        mono
        ariaLabel="Table to compare"
        placeholder="Select table…"
        items={tableItems}
        value={table}
        onValueChange={(t) => {
          table = t;
          diffResult = null;
        }}
        className="dd-table-sel"
      />
    {:else}
      <input
        class="ui-input ui-input-sm mono dd-input"
        type="text"
        aria-label="Table to compare"
        placeholder="Table name"
        bind:value={table}
      />
    {/if}
    <input
      class="ui-input ui-input-sm mono dd-input"
      type="text"
      aria-label="Optional key columns"
      placeholder="Key cols (auto PK)"
      bind:value={keyColsInput}
    />
    <UiButton
      variant="primary"
      size="sm"
      disabled={!active || !targetConnId || !table.trim() || running}
      loading={running}
      onclick={() => void runDataDiff()}
    >
      {running ? 'Comparing…' : 'Compare data'}
    </UiButton>
  </div>

  {#if errorMsg}<div class="inline-banner err" role="alert"><span>{errorMsg}</span></div>{/if}

  <div class="dd-scroll">
    {#if running}
      <div class="skel-pad"><div class="skel dd-skel"></div></div>
    {:else if diffResult}
      <div class="dd-bar dd-between">
        <div class="dd-counts mono">
          <span class="text-ok">Added: {diffResult.summary.added}</span>
          <span class="text-err">Removed: {diffResult.summary.removed}</span>
          <span class="text-warn">Changed: {diffResult.summary.changed}</span>
          <span class="muted">Unchanged: {diffResult.summary.unchanged}</span>
          {#if diffResult.keyColumns.length > 0}
            <span class="muted">PK: {diffResult.keyColumns.join(', ')}</span>
          {/if}
        </div>
        <div class="row-gap-sm">
          <UiTabs
            variant="segmented"
            size="sm"
            ariaLabel="Data diff view"
            items={resultTabs}
            value={previewTab}
            onValueChange={(v) => (previewTab = v as 'changes' | 'sql')}
          />
          <UiButton
            variant={targetConn?.env === 'production' ? 'danger' : 'primary'}
            size="sm"
            disabled={!canApplySync}
            loading={applying}
            title={targetConn?.readOnly
              ? 'Apply disabled: target connection is read-only'
              : diffResult.syncSql.length === 0
                ? 'No sync SQL statements to apply'
                : `Apply sync SQL to ${targetConn?.label ?? ''}`}
            onclick={requestApplySync}
          >
            {applying ? 'Applying…' : 'Apply sync'}
          </UiButton>
        </div>
      </div>
      {#if diffResult.truncated}
        <div class="inline-banner warn">
          <span>Result truncated at row limit. Sync SQL reflects only the compared subset.</span>
        </div>
      {/if}
      {#if !hasDiffChanges}
        <div class="inline-banner ok">
          <span>Row data matches for "{diffResult.table}". No differences detected.</span>
        </div>
      {:else}
        <DbDataDiffResults {diffResult} {previewTab} {syncSqlText} onCopySql={() => void handleCopySql()} />
      {/if}
    {:else}
      <UiEmptyState
        centered
        icon="layers"
        title="Data diff"
        description="Choose a target connection and table to compare row data and generate transactional sync SQL."
      />
    {/if}
  </div>
</div>

<UiAlertDialog
  open={prodConfirmOpen}
  title="Apply data sync to production?"
  description={`Execute ${diffResult?.syncSql.length ?? 0} sync SQL statements on production connection "${targetConn?.label ?? ''}"? All statements run inside a transaction.`}
  onClose={() => (prodConfirmOpen = false)}
>
  {#snippet actions()}
    <UiButton onclick={() => (prodConfirmOpen = false)}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => void executeApplySync(true)}>Apply to production</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .data-diff-wrap {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
    min-height: 0;
  }
  .dd-bar {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 6px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
  }
  .dd-between {
    justify-content: space-between;
  }
  :global(.dd-table-sel) {
    min-width: 140px;
    max-width: 220px;
  }
  .dd-input {
    width: 160px;
    height: var(--input-h-sm);
  }
  .dd-counts {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    font-size: 0.8571rem;
  }
  .text-ok {
    color: var(--teal);
  }
  .dd-scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
  }
  .skel-pad {
    padding: 12px;
  }
  .dd-skel {
    height: 76px;
    width: 100%;
  }
</style>
