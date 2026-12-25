<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import { httpApi, type HTTPRealtimeTemplate } from '../../modules/http/api';

  interface Props {
    mode: 'ws' | 'sse';
    currentUrl: string;
    currentPayload: string;
    onLoadTemplate: (tpl: HTTPRealtimeTemplate) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { mode, currentUrl, currentPayload, onLoadTemplate, onLog }: Props = $props();

  let templates = $state.raw<HTTPRealtimeTemplate[]>([]);
  let selectedId = $state('');
  let templateName = $state('');
  let busy = $state(false);
  let errMsg = $state('');
  let lastMode = '';

  const selectItems = $derived<UiSelectItem[]>([
    { value: '', label: templates.length ? 'Saved templates…' : 'No templates' },
    ...templates.map((t) => ({ value: t.id, label: t.name })),
  ]);

  const selectedTemplate = $derived(templates.find((t) => t.id === selectedId) ?? null);

  $effect(() => {
    if (mode !== lastMode) {
      lastMode = mode;
      selectedId = '';
      templateName = '';
      errMsg = '';
      void refresh();
    }
  });

  async function refresh() {
    const targetMode = mode;
    try {
      const list = await httpApi.listHTTPRealtimeTemplates(targetMode);
      if (mode !== targetMode) return;
      templates = list;
      if (selectedId && !list.some((t) => t.id === selectedId)) {
        selectedId = '';
      }
    } catch (err) {
      if (mode !== targetMode) return;
      errMsg = String(err);
    }
  }

  function pickTemplate(id: string) {
    selectedId = id;
    const tpl = templates.find((t) => t.id === id);
    if (!tpl) {
      templateName = '';
      return;
    }
    templateName = tpl.name;
    errMsg = '';
    onLoadTemplate(tpl);
  }

  async function saveTemplate() {
    const name = templateName.trim();
    const url = currentUrl.trim();
    if (!name || !url || busy) {
      errMsg = !name ? 'Enter a template name.' : 'Enter a URL before saving.';
      return;
    }
    busy = true;
    errMsg = '';
    try {
      const existing = templates.find((t) => t.id === selectedId && t.name === name);
      const saved = await httpApi.saveHTTPRealtimeTemplate({
        id: existing?.id ?? '',
        name,
        protocol: mode,
        url,
        payload: mode === 'ws' ? currentPayload : '',
        createdAt: existing?.createdAt ?? '',
        updatedAt: existing?.updatedAt ?? '',
      });
      await refresh();
      selectedId = saved.id;
      onLog('http', 'ok', `Saved ${mode.toUpperCase()} template "${saved.name}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }

  async function removeTemplate() {
    if (!selectedTemplate || busy) return;
    busy = true;
    errMsg = '';
    try {
      const name = selectedTemplate.name;
      await httpApi.deleteHTTPRealtimeTemplate(selectedTemplate.id);
      selectedId = '';
      templateName = '';
      await refresh();
      onLog('http', 'ok', `Deleted template "${name}"`);
    } catch (err) {
      errMsg = String(err);
      onLog('http', 'err', errMsg);
    } finally {
      busy = false;
    }
  }
</script>

<div class="rt-tpl-bar">
  <span class="tpl-label muted">Templates</span>
  <UiSelect
    compact
    ariaLabel="Load realtime template"
    items={selectItems}
    value={selectedId}
    disabled={busy || templates.length === 0}
    onValueChange={pickTemplate}
    className="rt-tpl-select"
  />
  <input
    class="ui-input tpl-name"
    type="text"
    aria-label="Template name"
    placeholder="Template name…"
    bind:value={templateName}
    disabled={busy}
    onkeydown={(e) => {
      if (e.key === 'Enter' && !busy) void saveTemplate();
    }}
  />
  <UiButton
    size="sm"
    icon="save"
    disabled={busy || !templateName.trim() || !currentUrl.trim()}
    loading={busy}
    onclick={() => void saveTemplate()}
  >
    Save
  </UiButton>
  {#if selectedTemplate}
    <UiButton
      size="sm"
      variant="ghost"
      icon="trash"
      disabled={busy}
      title={`Delete template "${selectedTemplate.name}"`}
      ariaLabel={`Delete template ${selectedTemplate.name}`}
      onclick={() => void removeTemplate()}
    />
  {/if}
</div>

{#if errMsg}
  <div class="inline-banner err" role="alert">
    <span class="tpl-err">{errMsg}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss template error" onclick={() => (errMsg = '')} />
  </div>
{/if}

<style>
  .rt-tpl-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-deep);
    flex-wrap: wrap;
    flex: none;
  }
  .tpl-label {
    font-size: 0.7857rem;
    font-weight: 600;
    flex: none;
  }
  :global(.rt-tpl-select) {
    min-width: 150px;
    max-width: 220px;
  }
  .tpl-name {
    width: 160px;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
    padding: 0 8px;
  }
  .tpl-err {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
