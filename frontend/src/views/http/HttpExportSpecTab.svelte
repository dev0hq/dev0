<script lang="ts">
  import { UiButton, UiCodeEditor, UiSelect, type UiSelectItem } from '../../components/ui';

  interface Props {
    colItems: UiSelectItem[];
    exportColId: string;
    exportFormat: 'openapi' | 'insomnia' | 'har';
    exportFormats: UiSelectItem[];
    exportLabel: string;
    exportJson: string;
    busy: boolean;
    errMsg: string;
    onColChange: (id: string) => void;
    onFormatChange: (fmt: 'openapi' | 'insomnia' | 'har') => void;
    onGenerate: () => void;
    onCopy: () => void;
    onDownload: () => void;
    onClose: () => void;
  }

  let {
    colItems,
    exportColId,
    exportFormat,
    exportFormats,
    exportLabel,
    exportJson,
    busy,
    errMsg,
    onColChange,
    onFormatChange,
    onGenerate,
    onCopy,
    onDownload,
    onClose,
  }: Props = $props();
</script>

<div class="spec-row">
  <div class="flex-1 min-w-0">
    <UiSelect
      fullWidth
      compact
      ariaLabel="Collection to export"
      placeholder={colItems.length ? 'Select collection…' : 'No collections'}
      items={colItems}
      value={exportColId}
      disabled={colItems.length === 0}
      onValueChange={onColChange}
    />
  </div>
  <UiSelect
    compact
    ariaLabel="Export format"
    items={exportFormats}
    value={exportFormat}
    onValueChange={(v) => onFormatChange(v as 'openapi' | 'insomnia' | 'har')}
  />
  <UiButton size="sm" variant="primary" disabled={busy || !exportColId} loading={busy} onclick={onGenerate}>
    Export {exportFormat === 'har' ? 'HAR 1.2' : exportFormat === 'insomnia' ? 'Insomnia v4' : 'OpenAPI 3'}
  </UiButton>
</div>
{#if exportJson}
  <UiCodeEditor
    ariaLabel={`Exported ${exportLabel} JSON`}
    lang="json"
    readOnly
    minHeight="220px"
    maxHeight="300px"
    value={exportJson}
  />
{:else}
  <div class="empty-export muted">
    Select a collection and generate a secret-redacted {exportLabel} JSON document.
  </div>
{/if}
{#if errMsg}
  <div class="field-error" role="alert">{errMsg}</div>
{/if}
<div class="spec-actions">
  <UiButton size="sm" variant="ghost" onclick={onClose}>Close</UiButton>
  {#if exportJson}
    <UiButton size="sm" icon="copy" onclick={onCopy}>Copy JSON</UiButton>
    <UiButton size="sm" variant="primary" icon="download" onclick={onDownload}>Download .json</UiButton>
  {/if}
</div>

<style>
  .spec-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .empty-export {
    padding: 28px 16px;
    text-align: center;
    font-size: 0.8571rem;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }
  .spec-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
