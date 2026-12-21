<script lang="ts">
  import { coreApi } from '../../lib/coreApi';
  import { UiButton, UiCodeEditor } from '../../components/ui';
  import type { EditCellState, InspectCellState } from './dbHelpers';

  interface Props {
    activeTable: string;
    inspectCell: InspectCellState | null;
    editCell: EditCellState | null;
    exported: string;
    exportedFormat: 'csv' | 'json';
    onCopyText: (text: string, okMsg: string) => void;
    onCloseInspector: () => void;
    onSaveEdit: () => void;
    onCancelEdit: () => void;
    onSaveExportFile: () => void;
    onCopyExport: () => void;
    onCloseExport: () => void;
  }

  let {
    activeTable,
    inspectCell,
    editCell = $bindable(),
    exported,
    exportedFormat,
    onCopyText,
    onCloseInspector,
    onSaveEdit,
    onCancelEdit,
    onSaveExportFile,
    onCopyExport,
    onCloseExport,
  }: Props = $props();

  const editIsMultiline = $derived(Boolean(editCell && (editCell.val.includes('\n') || editCell.val.length > 80)));

  function autofocusNode(node: HTMLElement) {
    queueMicrotask(() => {
      if (node.isConnected) node.focus();
    });
  }
</script>

{#if inspectCell}
  <div class="inspector-bar" role="group" aria-label={`Inspect column ${inspectCell.col}`}>
    <div class="inspector-head">
      <span class="mono row-gap-sm">
        <strong>{inspectCell.col}</strong>
        {#if inspectCell.isNull}
          <span class="null-badge">NULL</span>
        {:else if inspectCell.isJSON}
          <span class="badge off">JSON</span>
        {/if}
      </span>
      <div class="row-gap-sm">
        <UiButton size="sm" icon="copy" onclick={() => inspectCell && onCopyText(inspectCell.raw, 'Cell value copied')}>
          Copy
        </UiButton>
        <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close inspector" onclick={onCloseInspector} />
      </div>
    </div>
    {#if inspectCell.isJSON}
      <div class="inspector-json">
        <UiCodeEditor
          ariaLabel="JSON cell inspector"
          lang="json"
          readOnly={true}
          maxHeight="220px"
          value={inspectCell.formatted}
        />
      </div>
    {:else}
      <pre class="inspector-body">{inspectCell.formatted}</pre>
    {/if}
  </div>
{/if}

{#if editCell}
  <div class="editor-bar" role="region" aria-label={`Edit ${activeTable}.${editCell.col}`}>
    <div class="editor-head">
      <span class="mono muted">
        {activeTable}.{editCell.col} ({editCell.pkCol}={String(editCell.pkVal)})
      </span>
      <label class="chk">
        <input type="checkbox" bind:checked={editCell.isNull} />
        <span>Set NULL</span>
      </label>
    </div>
    <div class="editor-controls">
      {#if editIsMultiline}
        <textarea
          use:autofocusNode
          class="ui-textarea mono flex-1 editor-ta"
          aria-label={`New value for ${activeTable}.${editCell.col}`}
          disabled={editCell.isNull}
          bind:value={editCell.val}
          onkeydown={(e) => {
            if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
              e.preventDefault();
              onSaveEdit();
            }
            if (e.key === 'Escape') onCancelEdit();
          }}></textarea>
      {:else}
        <input
          use:autofocusNode
          class="ui-input mono flex-1"
          aria-label={`New value for ${activeTable}.${editCell.col}`}
          disabled={editCell.isNull}
          bind:value={editCell.val}
          onkeydown={(e) => {
            if (e.key === 'Enter') onSaveEdit();
            if (e.key === 'Escape') onCancelEdit();
          }}
        />
      {/if}
      <UiButton variant="primary" size="sm" onclick={onSaveEdit}>Save</UiButton>
      <UiButton size="sm" onclick={onCancelEdit}>Cancel</UiButton>
    </div>
  </div>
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
    background: var(--bg-ctx);
    border-top: 1px solid var(--border-strong);
    flex: none;
  }
  .inspector-head,
  .editor-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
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
  .export-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 14px;
    background: var(--bg-ctx);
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
