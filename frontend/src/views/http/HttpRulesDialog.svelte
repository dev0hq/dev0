<script lang="ts">
  import { UiButton, UiCodeEditor, UiDialog, UiSelect } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';

  interface Props {
    importOpen: boolean;
    onCloseImport: () => void;
    onImported: (count: number) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { importOpen, onCloseImport, onImported, onLog }: Props = $props();

  let colName = $state('');
  let format = $state<'auto' | 'openapi' | 'postman' | 'curl'>('auto');
  let rawSpec = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let prevOpen = false;

  $effect(() => {
    if (importOpen && !prevOpen) {
      errMsg = '';
    }
    prevOpen = importOpen;
  });

  async function doImport() {
    if (!rawSpec.trim()) return;
    busy = true;
    errMsg = '';
    try {
      const count = await httpApi.importHTTPCollection(colName.trim(), rawSpec, format);
      onLog('http', 'ok', `Imported ${count} request(s)`);
      rawSpec = '';
      colName = '';
      onImported(count);
      onCloseImport();
    } catch (err) {
      errMsg = String(err);
    } finally {
      busy = false;
    }
  }
</script>

<UiDialog open={importOpen} onClose={onCloseImport} title="Import API Collection" width="640px">
  <div class="imp-stack">
    <div class="imp-row">
      <input
        class="ui-input"
        type="text"
        aria-label="Collection name"
        placeholder="Collection name (optional)"
        bind:value={colName}
      />
      <UiSelect
        items={[
          { value: 'auto', label: 'Auto-detect' },
          { value: 'openapi', label: 'OpenAPI 3.x JSON' },
          { value: 'postman', label: 'Postman v2.1 JSON' },
          { value: 'curl', label: 'cURL command' },
        ]}
        value={format}
        ariaLabel="Import format"
        onValueChange={(next) => (format = next as 'auto' | 'openapi' | 'postman' | 'curl')}
      />
    </div>
    <UiCodeEditor
      ariaLabel="Paste OpenAPI, Postman, or cURL spec"
      lang={format === 'curl' ? 'text' : 'json'}
      minHeight="220px"
      maxHeight="320px"
      placeholder="Paste OpenAPI 3.x JSON, Postman v2.1 JSON, or a cURL command…"
      bind:value={rawSpec}
    />
    {#if errMsg}
      <div class="field-error" role="alert">{errMsg}</div>
    {/if}
    <div class="imp-actions">
      <UiButton size="sm" variant="ghost" onclick={onCloseImport}>Cancel</UiButton>
      <UiButton variant="primary" size="sm" disabled={busy || !rawSpec.trim()} onclick={doImport}>
        {busy ? 'Importing…' : 'Import'}
      </UiButton>
    </div>
  </div>
</UiDialog>

<style>
  .imp-stack {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .imp-row {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .imp-row input {
    flex: 1;
  }
  .imp-actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
</style>
