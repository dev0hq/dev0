<script lang="ts">
  import { UiButton, UiCodeEditor, UiDialog, UiSelect } from '../../components/ui';
  import { httpApi } from '../../modules/http/api';
  import type { WebhookForwardRule } from '../../lib/types';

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

  // Webhook auto-forward rules state (exported via methods or inline section)
  let fwdRules = $state.raw<WebhookForwardRule[]>([]);
  let newRuleName = $state('');
  let newRulePrefix = $state('/webhooks');
  let newRuleTarget = $state('http://127.0.0.1:8080/webhook');

  export async function loadForwardRules() {
    try {
      fwdRules = await httpApi.listWebhookForwardRules();
    } catch (err) {
      fwdRules = [];
      errMsg = String(err);
      onLog('webhook', 'err', `Failed to load forward rules: ${errMsg}`);
    }
  }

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

  async function addForwardRule() {
    if (!newRuleName.trim() || !newRuleTarget.trim()) return;
    try {
      await httpApi.saveWebhookForwardRule({
        id: '',
        name: newRuleName.trim(),
        pathPrefix: newRulePrefix.trim(),
        targetUrl: newRuleTarget.trim(),
        enabled: true,
      });
      newRuleName = '';
      await loadForwardRules();
      onLog('webhook', 'ok', 'Saved auto-forward rule');
    } catch (err) {
      errMsg = String(err);
      onLog('webhook', 'err', errMsg);
    }
  }

  async function deleteForwardRule(id: string) {
    try {
      await httpApi.deleteWebhookForwardRule(id);
      await loadForwardRules();
    } catch (err) {
      errMsg = String(err);
      onLog('webhook', 'err', errMsg);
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

{#if false}
  <!-- Forward rules helper block exposed for future inline expansion -->
  <div>
    <input bind:value={newRuleName} /><input bind:value={newRulePrefix} /><input bind:value={newRuleTarget} />
    <button onclick={addForwardRule}>Add</button>
    {#each fwdRules as r (r.id)}
      <button onclick={() => deleteForwardRule(r.id)}>{r.name}</button>
    {/each}
  </div>
{/if}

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
