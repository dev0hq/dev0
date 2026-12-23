<script lang="ts">
  import { UiButton, UiEmptyState, UiSelect, UiTabs, type UiSelectItem, type UiTabItem } from '../../components/ui';
  import { coreApi } from '../../lib/coreApi';
  import { copyText } from '../../lib/ui';
  import { databaseApi } from '../../modules/database/api';
  import type { DBConnection, SchemaDiff } from '../../lib/types';
  import DbDataDiffPane from './DbDataDiffPane.svelte';

  interface Props {
    active: DBConnection | null;
    diffTargetConns: DBConnection[];
    diffTargetId: string;
    diffResult: SchemaDiff | null;
    diffing?: boolean;
    sourceDatabase?: string;
    tables?: string[];
    onDiffTargetChange: (id: string) => void;
    onRunDiff: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    active,
    diffTargetConns,
    diffTargetId,
    diffResult,
    diffing = false,
    sourceDatabase = '',
    tables = [],
    onDiffTargetChange,
    onRunDiff,
    onLog,
  }: Props = $props();

  let mode = $state<'schema' | 'data'>('schema');
  const modeTabs: UiTabItem[] = [
    { id: 'schema', label: 'Schema Diff' },
    { id: 'data', label: 'Data Diff' },
  ];

  const targetItems = $derived<UiSelectItem[]>([
    { value: '', label: 'Select target connection…' },
    ...diffTargetConns.map((c) => ({ value: c.id, label: c.label })),
  ]);

  const schemasMatch = $derived(
    Boolean(
      diffResult &&
      diffResult.missingInTarget.length === 0 &&
      diffResult.missingInSource.length === 0 &&
      diffResult.columnDiffs.length === 0 &&
      !diffResult.patchPreview.trim(),
    ),
  );

  async function handleCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    onLog('db', ok ? 'ok' : 'warn', ok ? okMsg : 'Clipboard write failed — copy manually.');
  }

  async function exportMigrationSQL() {
    if (!active || !diffResult) return;
    try {
      const sqlScript = await databaseApi.exportSchemaDiffSQL(active.engine, diffResult);
      if (coreApi.isDesktop()) {
        const saved = await coreApi.saveFileWithDialog(
          'Export schema diff migration SQL',
          `${active.label.replace(/[^a-zA-Z0-9_-]+/g, '_') || 'schema'}_migration.sql`,
          'SQL Migration',
          '*.sql',
          sqlScript,
        );
        if (saved) onLog('db', 'ok', `Exported schema migration SQL to ${saved}`);
      } else {
        await handleCopy(sqlScript, 'Copied schema diff migration SQL');
      }
    } catch (err) {
      onLog('db', 'err', `Failed to export migration SQL: ${String(err)}`);
    }
  }
</script>

<section class="wb-pane diff-pane">
  <div class="sub-bar">
    <div class="row-gap-sm flex-1 min-w-0">
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Diff mode"
        items={modeTabs}
        value={mode}
        onValueChange={(v) => (mode = v as 'schema' | 'data')}
      />
      {#if mode === 'schema'}
        <UiSelect
          compact
          ariaLabel="Diff target connection"
          placeholder="Target connection…"
          items={targetItems}
          value={diffTargetId}
          onValueChange={onDiffTargetChange}
          className="diff-select"
        />
        <UiButton
          variant="primary"
          size="sm"
          disabled={!active || !diffTargetId || diffing}
          loading={diffing}
          onclick={onRunDiff}
        >
          {diffing ? 'Comparing…' : 'Compare'}
        </UiButton>
      {/if}
    </div>
  </div>

  {#if mode === 'data'}
    <DbDataDiffPane {active} {diffTargetConns} initialTargetId={diffTargetId} {sourceDatabase} {tables} {onLog} />
  {:else}
    <div class="sec-scroll">
      {#if diffing}
        <div class="skel-pad">
          <div class="skel block-skel"></div>
        </div>
      {:else if diffResult}
        {#if schemasMatch}
          <div class="inline-banner ok">
            <span>Schemas match. No table or column differences detected.</span>
          </div>
        {:else}
          <div class="diff-block">
            {#if diffResult.missingInTarget.length > 0}
              <div class="diff-row">
                <span class="diff-label text-warn">Missing in target ({diffResult.missingInTarget.length})</span>
                <div class="mono diff-items">{diffResult.missingInTarget.join(', ')}</div>
              </div>
            {/if}
            {#if diffResult.missingInSource.length > 0}
              <div class="diff-row">
                <span class="diff-label text-err">Missing in source ({diffResult.missingInSource.length})</span>
                <div class="mono diff-items">{diffResult.missingInSource.join(', ')}</div>
              </div>
            {/if}
            {#if diffResult.columnDiffs.length > 0}
              <div class="diff-row">
                <span class="diff-label text-2">Column diffs ({diffResult.columnDiffs.length})</span>
                <ul class="mono diff-list">
                  {#each diffResult.columnDiffs as item, idx (`${item}:${idx}`)}
                    <li>{item}</li>
                  {/each}
                </ul>
              </div>
            {/if}
          </div>
          {#if diffResult.patchPreview.trim()}
            <div class="sub-bar patch-bar">
              <span class="sub-heading">SQL patch</span>
              <div class="row-gap-sm">
                <UiButton size="sm" icon="download" onclick={() => void exportMigrationSQL()}>
                  Export .sql migration
                </UiButton>
                <UiButton
                  size="sm"
                  icon="copy"
                  onclick={() => diffResult && handleCopy(diffResult.patchPreview, 'Copied schema diff patch')}
                >
                  Copy patch
                </UiButton>
              </div>
            </div>
            <pre class="sql-preview">{diffResult.patchPreview}</pre>
          {/if}
        {/if}
      {:else}
        <UiEmptyState
          centered
          icon="git-branch"
          title="Schema diff"
          description="Choose a target connection above to compare tables and columns against the active database."
        />
      {/if}
    </div>
  {/if}
</section>

<style>
  .diff-pane {
    flex: 1;
    min-width: 0;
    min-height: 0;
  }
  .sub-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 36px;
    padding: 4px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .sub-heading {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  :global(.diff-select) {
    min-width: 170px;
    max-width: 280px;
  }
  .sec-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
  }
  .skel-pad {
    padding: 12px;
  }
  .block-skel {
    height: 76px;
    width: 100%;
  }
  .diff-block {
    display: flex;
    flex-direction: column;
  }
  .diff-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
  }
  .diff-label {
    font-size: 0.8571rem;
    font-weight: 600;
  }
  .diff-items,
  .diff-list {
    font-size: 0.8571rem;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .diff-list {
    margin: 0;
    padding-left: 18px;
  }
  .patch-bar {
    border-top: 1px solid var(--border);
  }
  .sql-preview {
    margin: 0;
    padding: 10px 14px;
    background: var(--bg-deep);
    border-bottom: 1px solid var(--border);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-height: 220px;
    overflow: auto;
  }
</style>
