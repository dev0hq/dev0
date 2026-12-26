<script lang="ts">
  import {
    UiButton,
    UiCodeEditor,
    UiDialog,
    UiSelect,
    UiTabs,
    type UiSelectItem,
    type UiTabItem,
  } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import type { HTTPCollection, ImportedCollection } from '../../lib/types';
  import { copyText } from '../../lib/ui';
  import {
    downloadSpecFile,
    looksLikeCurlCommand,
    looksLikeHARExport,
    looksLikeInsomniaExport,
    saveImportedCollection,
  } from './httpSpecHelpers';

  interface Props {
    open: boolean;
    collections: HTTPCollection[];
    onClose: () => void;
    onImported: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, collections, onClose, onImported, onLog }: Props = $props();

  const TABS: UiTabItem[] = [
    { id: 'import', label: 'Import Spec' },
    { id: 'export', label: 'Export Collection' },
  ];

  const IMPORT_FORMATS: UiSelectItem[] = [
    { value: 'auto', label: 'Auto (OpenAPI / Postman / Insomnia / HAR / cURL)' },
    { value: 'spec', label: 'OpenAPI 3.x / Postman v2.1' },
    { value: 'insomnia', label: 'Insomnia v4' },
    { value: 'har', label: 'HAR 1.2' },
    { value: 'curl', label: 'cURL command' },
  ];

  const EXPORT_FORMATS: UiSelectItem[] = [
    { value: 'openapi', label: 'OpenAPI 3.0.3' },
    { value: 'insomnia', label: 'Insomnia v4' },
    { value: 'har', label: 'HAR 1.2' },
  ];

  let tab = $state<'import' | 'export'>('import');
  let importFormat = $state<'auto' | 'spec' | 'insomnia' | 'har' | 'curl'>('auto');
  let exportFormat = $state<'openapi' | 'insomnia' | 'har'>('openapi');
  let colName = $state('');
  let rawSpec = $state('');
  let preview = $state.raw<ImportedCollection | null>(null);
  let busy = $state(false);
  let errMsg = $state('');

  let exportColId = $state('');
  let exportJson = $state('');
  let fileInputEl: HTMLInputElement | undefined = $state();
  let prevOpen = false;

  const colItems = $derived<UiSelectItem[]>(collections.map((c) => ({ value: c.id, label: c.name })));
  const isCurl = $derived(importFormat === 'curl' || (importFormat === 'auto' && looksLikeCurlCommand(rawSpec)));
  const exportLabel = $derived(
    exportFormat === 'insomnia' ? 'Insomnia v4' : exportFormat === 'har' ? 'HAR 1.2' : 'OpenAPI 3.0.3',
  );

  $effect(() => {
    if (open && !prevOpen) {
      errMsg = '';
      if (!exportColId && collections.length > 0) exportColId = collections[0].id;
    }
    prevOpen = open;
  });

  async function onFilePicked(e: Event) {
    const file = (e.currentTarget as HTMLInputElement).files?.[0];
    if (!file) return;
    errMsg = '';
    try {
      rawSpec = await file.text();
      preview = null;
    } catch (err) {
      errMsg = `Failed to read file: ${String(err)}`;
    }
    if (fileInputEl) fileInputEl.value = '';
  }

  async function previewSpec() {
    if (!rawSpec.trim() || busy) return;
    busy = true;
    errMsg = '';
    try {
      const useHAR = importFormat === 'har' || (importFormat === 'auto' && looksLikeHARExport(rawSpec));
      const useInsomnia =
        !useHAR && (importFormat === 'insomnia' || (importFormat === 'auto' && looksLikeInsomniaExport(rawSpec)));
      preview = useHAR
        ? await httpApi.importHARCollection(rawSpec)
        : useInsomnia
          ? await httpApi.importInsomniaCollection(rawSpec)
          : await httpApi.importHTTPCollectionSpec(rawSpec);
    } catch (err) {
      preview = null;
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function commitImport() {
    if (busy || !rawSpec.trim()) return;
    if (isCurl) {
      busy = true;
      errMsg = '';
      try {
        const count = await httpApi.importHTTPCollection(colName.trim(), rawSpec, 'curl');
        onLog('http', 'ok', `Imported ${count} request(s) from cURL`);
        rawSpec = '';
        colName = '';
        preview = null;
        onImported();
        onClose();
      } catch (err) {
        errMsg = String(err);
      } finally {
        busy = false;
      }
      return;
    }
    if (!preview) return;
    busy = true;
    errMsg = '';
    try {
      const named = colName.trim() ? { ...preview, name: colName.trim() } : preview;
      const saved = await saveImportedCollection(named);
      onLog('http', 'ok', `Imported "${saved.name}" (${saved.count} request(s), secrets scrubbed)`);
      rawSpec = '';
      colName = '';
      preview = null;
      onImported();
      onClose();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function generateExport() {
    if (!exportColId || busy) return;
    busy = true;
    errMsg = '';
    try {
      exportJson =
        exportFormat === 'har'
          ? await httpApi.exportHARCollection(exportColId)
          : exportFormat === 'insomnia'
            ? await httpApi.exportInsomniaCollection(exportColId)
            : await httpApi.exportHTTPCollectionOpenAPI(exportColId);
      onLog('http', 'ok', `Generated ${exportLabel} JSON export`);
    } catch (err) {
      exportJson = '';
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }

  async function copyExport() {
    if (!exportJson) return;
    const ok = await copyText(exportJson);
    onLog('http', ok ? 'ok' : 'warn', ok ? `Copied ${exportLabel} JSON` : 'Clipboard write failed.');
  }

  function downloadExport() {
    if (!exportJson) return;
    const col = collections.find((c) => c.id === exportColId);
    downloadSpecFile(
      col?.name || 'collection',
      exportJson,
      exportFormat === 'har' ? '.har.json' : exportFormat === 'insomnia' ? '.insomnia.json' : '.openapi.json',
    );
  }
</script>

<UiDialog {open} {onClose} title="Import / Export API Spec" width="680px">
  <div class="spec-stack">
    <UiTabs
      variant="segmented"
      size="sm"
      ariaLabel="Spec dialog mode"
      items={TABS}
      value={tab}
      onValueChange={(v) => {
        tab = v as 'import' | 'export';
        errMsg = '';
      }}
    />

    {#if tab === 'import'}
      <div class="spec-row">
        <div class="row-gap-sm flex-1 min-w-0">
          <UiSelect
            compact
            ariaLabel="Import spec format"
            items={IMPORT_FORMATS}
            value={importFormat}
            onValueChange={(v) => {
              importFormat = v as 'auto' | 'spec' | 'insomnia' | 'har' | 'curl';
              preview = null;
            }}
          />
          <input
            class="ui-input flex-1 min-w-0"
            type="text"
            aria-label="Collection name"
            placeholder="Collection name (optional)"
            bind:value={colName}
          />
        </div>
        <input
          bind:this={fileInputEl}
          type="file"
          accept=".json,.har,application/json"
          class="hidden-file"
          onchange={onFilePicked}
        />
        <UiButton size="sm" icon="upload" onclick={() => fileInputEl?.click()}>Pick JSON</UiButton>
      </div>
      <UiCodeEditor
        ariaLabel="OpenAPI 3, Postman v2.1, Insomnia v4, HAR 1.2 JSON, or cURL"
        lang={isCurl ? 'text' : 'json'}
        minHeight="180px"
        maxHeight="240px"
        placeholder="OpenAPI 3.x, Postman v2.1, Insomnia v4, HAR 1.2 JSON, or cURL command"
        bind:value={rawSpec}
      />
      {#if preview}
        <div class="preview-box">
          <div class="preview-head">
            <span class="preview-name">{preview.name}</span>
            <span class="row-gap-sm">
              <span class="badge ok">{preview.format}</span>
              <span class="mono muted">{preview.requests.length} req</span>
            </span>
          </div>
          <div class="preview-note muted">Sensitive headers and variables are automatically scrubbed.</div>
          <div class="preview-list">
            {#each preview.requests.slice(0, 40) as req, idx (`${idx}-${req.name}`)}
              <div class="preview-item mono">
                <span class="pv-method">{req.request.method}</span>
                <span class="truncate" title={req.request.url}>
                  {req.folder ? `${req.folder} / ` : ''}{req.name}
                </span>
              </div>
            {/each}
          </div>
        </div>
      {/if}
      {#if errMsg}
        <div class="field-error" role="alert">{errMsg}</div>
      {/if}
      <div class="spec-actions">
        <UiButton size="sm" variant="ghost" onclick={onClose}>Cancel</UiButton>
        {#if !isCurl}
          <UiButton size="sm" disabled={busy || !rawSpec.trim()} loading={busy && !preview} onclick={previewSpec}>
            Preview spec
          </UiButton>
        {/if}
        <UiButton
          size="sm"
          variant="primary"
          disabled={busy || (isCurl ? !rawSpec.trim() : !preview || preview.requests.length === 0)}
          loading={busy && (isCurl || Boolean(preview))}
          onclick={commitImport}
        >
          Import collection
        </UiButton>
      </div>
    {:else}
      <div class="spec-row">
        <div class="flex-1 min-w-0">
          <UiSelect
            fullWidth
            compact
            ariaLabel="Collection to export"
            placeholder={collections.length ? 'Select collection…' : 'No collections'}
            items={colItems}
            value={exportColId}
            disabled={collections.length === 0}
            onValueChange={(v) => {
              exportColId = v;
              exportJson = '';
            }}
          />
        </div>
        <UiSelect
          compact
          ariaLabel="Export format"
          items={EXPORT_FORMATS}
          value={exportFormat}
          onValueChange={(v) => {
            exportFormat = v as 'openapi' | 'insomnia' | 'har';
            exportJson = '';
          }}
        />
        <UiButton size="sm" variant="primary" disabled={busy || !exportColId} loading={busy} onclick={generateExport}>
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
          <UiButton size="sm" icon="copy" onclick={() => void copyExport()}>Copy JSON</UiButton>
          <UiButton size="sm" variant="primary" icon="download" onclick={downloadExport}>Download .json</UiButton>
        {/if}
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .spec-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .spec-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .preview-note {
    font-size: 0.7857rem;
  }
  .hidden-file {
    display: none;
  }
  .preview-box {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    overflow: hidden;
  }
  .preview-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.8571rem;
  }
  .preview-name {
    font-weight: 600;
  }
  .preview-note {
    padding: 4px 10px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
  }
  .preview-list {
    max-height: 140px;
    overflow-y: auto;
  }
  .preview-item {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 10px;
    font-size: 0.7857rem;
    border-bottom: 1px solid var(--border);
  }
  .preview-item:last-child {
    border-bottom: none;
  }
  .pv-method {
    font-weight: 700;
    min-width: 48px;
    color: var(--accent);
    flex: none;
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
