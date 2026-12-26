<script lang="ts">
  import { onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { UiButton, UiEmptyState } from '../../components/ui';
  import {
    pluginsApi,
    type PanelAction,
    type PanelCard,
    type PanelTable,
    type PluginPanelSchema,
    type PluginTabInfo,
  } from '../../modules/plugins/api';

  interface Props {
    tab?: PluginTabInfo | null;
    pluginId?: string;
    pluginName?: string;
    title?: string;
    onLog?: (source: string, level: string, message: string) => void;
    onClose?: () => void;
  }

  let { tab = null, pluginId = '', pluginName = '', title = '', onLog, onClose }: Props = $props();

  let schema = $state.raw<PluginPanelSchema | null>(null);
  let loading = $state(false);
  let busyAction = $state('');
  let errMsg = $state('');
  let lastKey = '';

  const resolvedPluginId = $derived((tab?.pluginId || pluginId || '').trim());
  const resolvedPluginName = $derived((tab?.pluginName || pluginName || resolvedPluginId).trim());
  const resolvedTitle = $derived((schema?.title || tab?.title || title || 'Plugin Tab').trim());

  function isSafeString(v: unknown): v is string {
    return typeof v === 'string';
  }

  function validateSchema(raw: unknown): PluginPanelSchema | null {
    if (!raw || typeof raw !== 'object') return null;
    const obj = raw as Record<string, unknown>;
    if (!isSafeString(obj.title) || !obj.title.trim()) return null;

    const cards: PanelCard[] = [];
    if (Array.isArray(obj.cards)) {
      for (const c of obj.cards) {
        if (!c || typeof c !== 'object') continue;
        const card = c as Record<string, unknown>;
        if (!isSafeString(card.id) || !isSafeString(card.label) || !isSafeString(card.value)) continue;
        const tone = isSafeString(card.tone) && ['ok', 'warn', 'err', 'muted'].includes(card.tone) ? card.tone : '';
        cards.push({
          id: card.id,
          label: card.label,
          value: card.value,
          tone: tone as PanelCard['tone'],
          hint: isSafeString(card.hint) ? card.hint : undefined,
        });
      }
    }

    const tables: PanelTable[] = [];
    if (Array.isArray(obj.tables)) {
      for (const t of obj.tables) {
        if (!t || typeof t !== 'object') continue;
        const tbl = t as Record<string, unknown>;
        if (!isSafeString(tbl.id) || !Array.isArray(tbl.columns) || !Array.isArray(tbl.rows)) continue;
        const columns = tbl.columns.filter(isSafeString);
        const rows = tbl.rows
          .filter(Array.isArray)
          .map((r) => (r as unknown[]).map((cell) => (isSafeString(cell) ? cell : String(cell ?? ''))));
        tables.push({
          id: tbl.id,
          title: isSafeString(tbl.title) ? tbl.title : undefined,
          columns,
          rows,
        });
      }
    }

    const actions: PanelAction[] = [];
    if (Array.isArray(obj.actions)) {
      for (const a of obj.actions) {
        if (!a || typeof a !== 'object') continue;
        const act = a as Record<string, unknown>;
        if (!isSafeString(act.id) || !isSafeString(act.label) || !isSafeString(act.method)) continue;
        const tone = isSafeString(act.tone) && ['primary', 'danger'].includes(act.tone) ? act.tone : '';
        actions.push({
          id: act.id,
          label: act.label,
          method: act.method,
          tone: tone as PanelAction['tone'],
        });
      }
    }

    return {
      title: obj.title,
      cards,
      tables,
      actions,
    };
  }

  $effect(() => {
    const key = `${resolvedPluginId}|${tab?.id ?? ''}`;
    if (key !== lastKey) {
      lastKey = key;
      schema = null;
      errMsg = '';
      if (resolvedPluginId) {
        void loadPanel();
      }
    }
  });

  onMount(() => {
    const off = Events.On('plugins:tab-update', (ev: { data?: { pluginId?: string; tab?: { id?: string } } }) => {
      const payload = ev?.data;
      if (!payload || payload.pluginId !== resolvedPluginId) return;
      if (tab?.id && payload.tab?.id && payload.tab.id !== tab.id) return;
      void loadPanel();
    });
    return () => {
      off?.();
    };
  });

  async function loadPanel() {
    if (!resolvedPluginId) return;
    loading = true;
    errMsg = '';
    try {
      const raw = await pluginsApi.renderPluginPanel(resolvedPluginId);
      const valid = validateSchema(raw);
      if (!valid) {
        schema = null;
        errMsg = 'Plugin returned an invalid declarative panel schema.';
        return;
      }
      schema = valid;
    } catch (err) {
      schema = null;
      errMsg = String(err);
    } finally {
      loading = false;
    }
  }

  async function runAction(method: string, actionId: string) {
    if (!resolvedPluginId || busyAction) return;
    busyAction = actionId;
    errMsg = '';
    try {
      await pluginsApi.callPluginAction(resolvedPluginId, method, tab ? { tabId: tab.id, route: tab.route } : {});
      onLog?.('plugins', 'ok', `Executed ${method} on ${resolvedPluginName}`);
      await loadPanel();
    } catch (err) {
      errMsg = String(err);
      onLog?.('plugins', 'err', errMsg);
    } finally {
      busyAction = '';
    }
  }

  function toneClass(tone?: string): string {
    if (tone === 'ok' || tone === 'warn' || tone === 'err' || tone === 'muted') return tone;
    return '';
  }

  function buttonVariant(tone?: string): 'primary' | 'danger' | 'default' {
    if (tone === 'primary' || tone === 'danger') return tone;
    return 'default';
  }
</script>

<section class="pth-root" aria-label={`Plugin tab ${resolvedTitle}`}>
  <header class="pth-head">
    <div class="pth-title-group">
      <strong class="pth-title">{resolvedTitle}</strong>
      {#if resolvedPluginName}
        <span class="mono muted pth-sub">{resolvedPluginName}</span>
      {/if}
      {#if tab?.route}
        <span class="mono pth-route">{tab.route}</span>
      {/if}
    </div>
    <div class="pth-head-actions">
      <UiButton
        size="sm"
        variant="ghost"
        icon="refresh"
        disabled={!resolvedPluginId || loading}
        {loading}
        onclick={() => void loadPanel()}
      >
        Refresh
      </UiButton>
      {#if onClose}
        <UiButton size="sm" variant="icon" icon="close" ariaLabel="Close plugin tab" onclick={onClose} />
      {/if}
    </div>
  </header>

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="pth-err">{errMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => void loadPanel()}>Retry</UiButton>
    </div>
  {/if}

  <div class="pth-body">
    {#if !resolvedPluginId}
      <UiEmptyState
        centered
        icon="plug"
        title="No plugin selected"
        description="Select a running ui:tab plugin to render its declarative view."
      />
    {:else if loading && !schema}
      <div class="pth-loading muted">Loading plugin tab…</div>
    {:else if !schema}
      <UiEmptyState
        centered
        icon="layers"
        title="No declarative content"
        description="This plugin did not return a validated ui:panel schema."
      />
    {:else}
      {#if (schema.cards?.length ?? 0) > 0}
        <div class="pth-cards">
          {#each schema.cards ?? [] as card (card.id)}
            <div class="pth-card {toneClass(card.tone)}">
              <div class="pth-card-label">{card.label}</div>
              <div class="pth-card-val mono">{card.value}</div>
              {#if card.hint}
                <div class="pth-card-hint">{card.hint}</div>
              {/if}
            </div>
          {/each}
        </div>
      {/if}

      {#if (schema.tables?.length ?? 0) > 0}
        {#each schema.tables ?? [] as tbl (tbl.id)}
          <div class="pth-section">
            {#if tbl.title}
              <div class="pth-table-title">{tbl.title}</div>
            {/if}
            <div class="pth-table-scroll">
              <table class="pth-table">
                <thead>
                  <tr>
                    {#each tbl.columns as col, cIdx (`${tbl.id}-h-${cIdx}`)}
                      <th>{col}</th>
                    {/each}
                  </tr>
                </thead>
                <tbody>
                  {#each tbl.rows as row, rIdx (`${tbl.id}-r-${rIdx}`)}
                    <tr>
                      {#each row as cell, cIdx (`${tbl.id}-c-${rIdx}-${cIdx}`)}
                        <td class="mono">{cell}</td>
                      {/each}
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          </div>
        {/each}
      {/if}

      {#if (schema.actions?.length ?? 0) > 0}
        <div class="pth-actions">
          {#each schema.actions ?? [] as action (action.id)}
            <UiButton
              size="sm"
              variant={buttonVariant(action.tone)}
              loading={busyAction === action.id}
              disabled={busyAction !== ''}
              onclick={() => void runAction(action.method, action.id)}
            >
              {action.label}
            </UiButton>
          {/each}
        </div>
      {/if}

      {#if !(schema.cards?.length || schema.tables?.length || schema.actions?.length)}
        <UiEmptyState
          centered
          icon="layers"
          title={schema.title}
          description="Plugin rendered an empty declarative schema."
        />
      {/if}
    {/if}
  </div>
</section>

<style>
  .pth-root {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    height: 100%;
    background: var(--bg-deep);
    overflow: hidden;
  }
  .pth-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
    flex: none;
    flex-wrap: wrap;
  }
  .pth-title-group {
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
    min-width: 0;
  }
  .pth-title {
    font-size: 0.9286rem;
    font-weight: 600;
  }
  .pth-sub,
  .pth-route {
    font-size: 0.7857rem;
  }
  .pth-route {
    padding: 1px 6px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    color: var(--text-2);
  }
  .pth-head-actions {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .pth-body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    padding: var(--panel-pad);
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .pth-loading {
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 28px;
    font-size: 0.8571rem;
  }
  .pth-err {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .pth-cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
    gap: 8px;
  }
  .pth-card {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    padding: 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .pth-card.ok {
    border-color: color-mix(in srgb, var(--teal) 45%, var(--border));
  }
  .pth-card.warn {
    border-color: var(--accent-border);
  }
  .pth-card.err {
    border-color: var(--red-border);
  }
  .pth-card-label {
    font-size: 0.7857rem;
    color: var(--muted);
  }
  .pth-card-val {
    font-size: 1rem;
    font-weight: 600;
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .pth-card-hint {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .pth-section {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .pth-table-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .pth-table-scroll {
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }
  .pth-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.8571rem;
  }
  .pth-table th,
  .pth-table td {
    text-align: left;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    overflow-wrap: anywhere;
  }
  .pth-table th {
    font-weight: 600;
    color: var(--muted);
    background: var(--surface);
  }
  .pth-table tbody tr:last-child td {
    border-bottom: none;
  }
  .pth-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
</style>
