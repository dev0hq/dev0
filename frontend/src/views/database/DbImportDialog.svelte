<script lang="ts">
  import { UiButton, UiDialog, UiSelect } from '../../components/ui';
  import { databaseApi } from '../../modules/database/api';
  import type { DBConnection, ImportPreview } from '../../lib/types';

  interface Props {
    open: boolean;
    active: DBConnection | null;
    tables: string[];
    activeTable: string;
    onClose: () => void;
    onImported: (connId: string, table: string) => Promise<void> | void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, active, tables, activeTable, onClose, onImported, onLog }: Props = $props();

  let importPath = $state('');
  let importFormat = $state<'csv' | 'json'>('csv');
  let importTable = $state('');
  let importHasHeader = $state(true);
  let importConfirmProd = $state(false);
  let importPreview = $state.raw<ImportPreview | null>(null);
  let importBusy = $state(false);
  let importErr = $state('');
  let prevOpen = false;

  $effect(() => {
    if (open && !prevOpen) {
      importTable = activeTable || tables[0] || '';
      importPreview = null;
      importErr = '';
      importConfirmProd = false;
    }
    prevOpen = open;
  });

  async function previewImportFile() {
    if (!importPath.trim()) return;
    importBusy = true;
    importErr = '';
    try {
      importPreview = await databaseApi.previewDBImportFile(importPath.trim(), importFormat);
    } catch (err) {
      importPreview = null;
      importErr = String(err);
    } finally {
      importBusy = false;
    }
  }

  async function runDataImport() {
    if (!active || !importPath.trim() || !importTable) return;
    importBusy = true;
    importErr = '';
    try {
      const connId = active.id;
      const table = importTable;
      const res = await databaseApi.importDBTableData({
        connectionId: connId,
        table,
        filePath: importPath.trim(),
        format: importFormat,
        hasHeader: importHasHeader,
        confirmProd: active.env === 'production' ? importConfirmProd : false,
      });
      onLog('db', 'ok', `Imported ${res.rowsInserted} row(s) into ${table} (${res.durationMs} ms)`);
      onClose();
      if (activeTable === table) {
        await onImported(connId, table);
      }
    } catch (err) {
      importErr = String(err);
    } finally {
      importBusy = false;
    }
  }
</script>

<UiDialog {open} {onClose} title="Import CSV / JSON" width="600px">
  <div class="insert-fields">
    <div class="insert-row">
      <label class="muted" for="imp-table">Target table</label>
      <UiSelect
        items={tables.map((t) => ({ value: t, label: t }))}
        value={importTable}
        mono={true}
        ariaLabel="Target table for import"
        onValueChange={(next) => (importTable = next)}
      />
    </div>
    <div class="insert-row">
      <label class="muted" for="imp-format">Format</label>
      <UiSelect
        items={[
          { value: 'csv', label: 'CSV' },
          { value: 'json', label: 'JSON / NDJSON' },
        ]}
        value={importFormat}
        ariaLabel="Import file format"
        onValueChange={(next) => (importFormat = next === 'json' ? 'json' : 'csv')}
      />
    </div>
    <div class="insert-row">
      <label class="muted" for="imp-path">Local file path</label>
      <input id="imp-path" class="ui-input mono" type="text" placeholder="C:\data\users.csv" bind:value={importPath} />
    </div>
    {#if importFormat === 'csv'}
      <label class="check-row">
        <input type="checkbox" bind:checked={importHasHeader} />
        <span>First row contains column headers</span>
      </label>
    {/if}
    {#if active?.env === 'production'}
      <label class="check-row">
        <input type="checkbox" bind:checked={importConfirmProd} />
        <span>I confirm importing into production connection "{active.label}"</span>
      </label>
    {/if}
    {#if importErr}
      <div class="field-error" role="alert">{importErr}</div>
    {/if}
    {#if importPreview}
      <div class="mono muted import-est">
        {importPreview.columns.length} column(s) · ~{importPreview.totalEstimate} row(s)
      </div>
      <div class="import-preview-wrap">
        <table class="grid mono">
          <thead>
            <tr>
              {#each importPreview.columns as c (c)}<th>{c}</th>{/each}
            </tr>
          </thead>
          <tbody>
            {#each importPreview.sampleRows as sr, ri (ri)}
              <tr>
                {#each sr as val, ci (ci)}<td>{val}</td>{/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
    <div class="row-gap-sm import-actions">
      <UiButton size="sm" disabled={importBusy || !importPath.trim()} onclick={previewImportFile}>Preview</UiButton>
      <UiButton
        variant="primary"
        size="sm"
        disabled={importBusy ||
          !importPath.trim() ||
          !importTable ||
          (active?.env === 'production' && !importConfirmProd)}
        onclick={runDataImport}
      >
        {importBusy ? 'Importing…' : 'Import rows'}
      </UiButton>
      <UiButton size="sm" variant="ghost" onclick={onClose}>Cancel</UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .insert-fields {
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-height: 55dvh;
    overflow-y: auto;
  }
  .insert-row {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 0.8571rem;
  }
  .import-est {
    font-size: 0.7857rem;
  }
  .import-preview-wrap {
    max-height: 180px;
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .import-actions {
    justify-content: flex-end;
    padding-top: 4px;
  }
</style>
