<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiCodeEditor, UiTabs, type UiTabItem } from '../../components/ui';
  import { formatBytes, formatBytesHexPreview, type EditCellState, type InspectCellState } from './dbHelpers';

  interface Props {
    activeTable: string;
    inspectCell: InspectCellState | null;
    editCell: EditCellState | null;
    stagedCount?: number;
    batchPreviewSql?: string;
    batchApplying?: boolean;
    exported: string;
    exportedFormat: 'csv' | 'json';
    onCopyText: (text: string, okMsg: string) => void;
    onCloseInspector: () => void;
    onStageEdit: () => void;
    onSaveEditNow: () => void;
    onCancelEdit: () => void;
    onPreviewBatchSql?: () => void;
    onCloseBatchPreview?: () => void;
    onDiscardBatch?: () => void;
    onApplyBatch?: () => void;
    onSaveExportFile: () => void;
    onCopyExport: () => void;
    onCloseExport: () => void;
  }

  let {
    activeTable,
    inspectCell,
    editCell = $bindable(),
    stagedCount = 0,
    batchPreviewSql = '',
    batchApplying = false,
    exported,
    exportedFormat,
    onCopyText,
    onCloseInspector,
    onStageEdit,
    onSaveEditNow,
    onCancelEdit,
    onPreviewBatchSql,
    onCloseBatchPreview,
    onDiscardBatch,
    onApplyBatch,
    onSaveExportFile,
    onCopyExport,
    onCloseExport,
  }: Props = $props();

  const editIsMultiline = $derived(Boolean(editCell && (editCell.val.includes('\n') || editCell.val.length > 80)));

  let inspectMode = $state<'text' | 'json' | 'hex'>('text');

  $effect(() => {
    const ic = inspectCell;
    if (!ic) {
      inspectMode = 'text';
      return;
    }
    inspectMode = ic.isJSON ? 'json' : 'text';
  });

  const inspectTabs = $derived<UiTabItem[]>([
    { id: 'text', label: 'Text' },
    { id: 'json', label: 'JSON', disabled: !inspectCell?.isJSON },
    { id: 'hex', label: 'Hex', disabled: Boolean(inspectCell?.isNull) },
  ]);

  const inspectCharLen = $derived(
    inspectCell ? (inspectCell.charLength ?? (inspectCell.isNull ? 0 : inspectCell.raw.length)) : 0,
  );
  const inspectByteLen = $derived(
    inspectCell
      ? (inspectCell.byteLength ?? (inspectCell.isNull ? 0 : new TextEncoder().encode(inspectCell.raw).length))
      : 0,
  );
  const inspectHex = $derived(
    inspectCell && inspectMode === 'hex' && !inspectCell.isNull ? formatBytesHexPreview(inspectCell.raw) : '',
  );
  const inspectCopyText = $derived.by(() => {
    if (!inspectCell) return '';
    if (inspectMode === 'hex' && inspectHex) return inspectHex;
    if (inspectMode === 'json' && inspectCell.isJSON) return inspectCell.formatted;
    return inspectCell.raw;
  });

  function autofocusNode(node: HTMLElement) {
    queueMicrotask(() => {
      if (node.isConnected) node.focus();
    });
  }
</script>

{#if inspectCell}
  <div class="inspector-bar" role="group" aria-label={`Inspect column ${inspectCell.col}`}>
    <div class="inspector-head">
      <div class="inspector-title row-gap-sm">
        <strong class="mono">{inspectCell.col}</strong>
        {#if inspectCell.isNull}
          <span class="null-badge">NULL</span>
        {:else if inspectCell.isJSON}
          <span class="badge off">JSON</span>
        {/if}
        <span class="mono muted inspector-meta">
          {inspectCharLen} ch · {formatBytes(inspectByteLen)}
        </span>
      </div>
      <div class="row-gap-sm">
        <UiTabs
          variant="segmented"
          size="sm"
          ariaLabel="Cell inspector format"
          items={inspectTabs}
          value={inspectMode}
          onValueChange={(v) => (inspectMode = v === 'json' || v === 'hex' ? v : 'text')}
        />
        <UiButton size="sm" icon="copy" onclick={() => onCopyText(inspectCopyText, 'Cell value copied')}>Copy</UiButton>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close inspector" onclick={onCloseInspector} />
      </div>
    </div>
    {#if inspectMode === 'json' && inspectCell.isJSON}
      <div class="inspector-json">
        <UiCodeEditor
          ariaLabel="JSON cell inspector"
          lang="json"
          readOnly={true}
          maxHeight="220px"
          value={inspectCell.formatted}
        />
      </div>
    {:else if inspectMode === 'hex'}
      <pre class="inspector-body">{inspectHex}</pre>
    {:else}
      <pre class="inspector-body">{inspectCell.isNull ? inspectCell.formatted : inspectCell.raw}</pre>
    {/if}
  </div>
{/if}

{#if editCell}
  <div class="editor-bar" role="region" aria-label={`Edit ${activeTable}.${editCell.col}`}>
    <div class="editor-head">
      <span class="mono muted">
        {activeTable}.{editCell.col} ({editCell.pkSummary})
      </span>
      <label class="chk">
        <input type="checkbox" bind:checked={editCell.isNull} />
        <span>Set NULL</span>
      </label>
    </div>
    <div class="editor-controls">
      {#if editIsMultiline}
        <textarea
          {@attach autofocusNode}
          class="ui-textarea mono flex-1 editor-ta"
          aria-label={`New value for ${activeTable}.${editCell.col}`}
          disabled={editCell.isNull}
          bind:value={editCell.val}
          onkeydown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
              e.preventDefault();
              onStageEdit();
            }
            if (e.key === 'Escape') onCancelEdit();
          }}></textarea>
      {:else}
        <input
          {@attach autofocusNode}
          class="ui-input mono flex-1"
          aria-label={`New value for ${activeTable}.${editCell.col}`}
          disabled={editCell.isNull}
          bind:value={editCell.val}
          onkeydown={(e) => {
            if (e.key === 'Enter') onStageEdit();
            if (e.key === 'Escape') onCancelEdit();
          }}
        />
      {/if}
      <UiButton variant="primary" size="sm" onclick={onStageEdit}>Stage</UiButton>
      <UiButton size="sm" onclick={onSaveEditNow}>Save now</UiButton>
      <UiButton size="sm" variant="ghost" onclick={onCancelEdit}>Cancel</UiButton>
    </div>
  </div>
{/if}

{#if stagedCount > 0}
  <div class="batch-bar" role="region" aria-label="Staged batch edits">
    <span class="mono batch-count">
      {stagedCount} pending change{stagedCount === 1 ? '' : 's'} on {activeTable}
    </span>
    <div class="row-gap-sm">
      {#if onPreviewBatchSql}
        <UiButton size="sm" variant="ghost" icon="code" disabled={batchApplying} onclick={onPreviewBatchSql}>
          Preview SQL
        </UiButton>
      {/if}
      {#if onDiscardBatch}
        <UiButton size="sm" variant="ghost" disabled={batchApplying} onclick={onDiscardBatch}>Discard</UiButton>
      {/if}
      {#if onApplyBatch}
        <UiButton size="sm" variant="primary" loading={batchApplying} disabled={batchApplying} onclick={onApplyBatch}>
          {batchApplying ? 'Applying…' : 'Apply'}
        </UiButton>
      {/if}
    </div>
  </div>
{/if}

{#if batchPreviewSql}
  <div class="export-bar">
    <span class="mono muted flex-1">Batch SQL preview (not executed)</span>
    <UiButton size="sm" icon="copy" onclick={() => onCopyText(batchPreviewSql, 'Copied batch SQL preview')}>
      Copy
    </UiButton>
    {#if onCloseBatchPreview}
      <UiButton
        variant="icon"
        size="sm"
        icon="close"
        ariaLabel="Hide batch SQL preview"
        onclick={onCloseBatchPreview}
      />
    {/if}
  </div>
  <pre class="inspector-body batch-sql-preview">{batchPreviewSql}</pre>
{/if}

{#if exported}
  <div class="export-bar">
    <span class="mono muted flex-1">Export preview ({exportedFormat.toUpperCase()})</span>
    {#if coreApi.isDesktop()}
      <UiButton variant="primary" size="sm" icon="save" onclick={onSaveExportFile}>Save file…</UiButton>
    {/if}
    <UiButton size="sm" icon="copy" onclick={onCopyExport}>Copy</UiButton>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Hide export preview" onclick={onCloseExport} />
  </div>
  <textarea class="export-ta" aria-label="Export preview" readonly value={exported}></textarea>
{/if}

<style>
  .null-badge {
    font-style: italic;
    color: var(--muted);
    background: var(--surface-2);
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    font-size: 0.7857rem;
  }
  .inspector-bar,
  .editor-bar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 8px 14px;
    background: var(--bg);
    border-top: 1px solid var(--border-strong);
    flex: none;
  }
  .inspector-head,
  .editor-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 10px;
  }
  .inspector-title {
    min-width: 0;
  }
  .inspector-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .inspector-body {
    margin: 0;
    max-height: 150px;
    overflow: auto;
    padding: 8px 10px;
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--term-text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .inspector-json {
    border-top: 1px solid var(--border);
    max-height: 240px;
    overflow: auto;
  }
  .editor-controls {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }
  .editor-ta {
    min-height: 70px;
    resize: vertical;
  }
  .batch-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 14px;
    background: var(--surface);
    border-top: 1px solid var(--accent-border);
    flex: none;
  }
  .batch-count {
    font-size: 0.8571rem;
    color: var(--accent);
    font-weight: 600;
  }
  .batch-sql-preview {
    border-top: 1px solid var(--border);
    border-radius: 0;
  }
  .export-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 14px;
    background: var(--bg);
    border-top: 1px solid var(--border);
    font-size: 0.8571rem;
    flex: none;
  }
  .export-ta {
    width: 100%;
    height: 120px;
    padding: 8px 14px;
    border: none;
    border-top: 1px solid var(--border);
    background: var(--bg-deep);
    color: var(--text);
    font-family: var(--font-mono);
    font-size: 0.8571rem;
    resize: vertical;
    flex: none;
  }
  .chk {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }
  .chk input {
    margin: 0;
  }
</style>
