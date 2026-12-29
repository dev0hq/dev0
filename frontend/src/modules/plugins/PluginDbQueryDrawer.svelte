<script lang="ts">
  import { UiButton, UiSelect, type UiSelectItem } from '../../components/ui';
  import type { PluginInfo } from './api';
  import {
    hasDbDriverCapability,
    hasDbStreamCapability,
    runPluginDbQuery,
    streamPluginDbQuery,
    type PluginDbQueryResult,
  } from './pluginDbRunner';

  interface Props {
    plugin: PluginInfo | null;
    plugins?: PluginInfo[];
    onClose?: () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { plugin, plugins = [], onClose, onLog }: Props = $props();

  let selectedId = $state('');
  let queryText = $state('{"find":"users","limit":10}');
  let running = $state(false);
  let error = $state('');
  let result = $state.raw<PluginDbQueryResult | null>(null);

  const activePlugin = $derived.by(() => {
    if (plugin) return plugin;
    if (selectedId) return plugins.find((p) => p.manifest.id === selectedId) ?? plugins[0] ?? null;
    return plugins[0] ?? null;
  });

  const canQuery = $derived(activePlugin ? hasDbDriverCapability(activePlugin) : false);
  const canStream = $derived(activePlugin ? hasDbStreamCapability(activePlugin) : false);
  const pluginItems = $derived<UiSelectItem[]>(plugins.map((p) => ({ value: p.manifest.id, label: p.manifest.name })));

  async function execute(useStream = false) {
    const target = activePlugin;
    if (!target || running) return;
    running = true;
    error = '';
    try {
      const shouldStream = useStream || (!canQuery && canStream);
      result = shouldStream
        ? await streamPluginDbQuery(target.manifest.id, queryText)
        : await runPluginDbQuery(target.manifest.id, queryText);
      const label = shouldStream ? 'db:driver:stream' : 'db:driver';
      onLog?.('plugins', 'ok', `Ran ${label} query on ${target.manifest.name} (${result.durationMs} ms)`);
    } catch (err) {
      error = String(err);
      onLog?.('plugins', 'err', error);
    } finally {
      running = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      void execute(!canQuery && canStream);
    }
  }
</script>

{#if activePlugin}
  <section class="pdr-drawer" aria-label="Query DB plugin">
    <div class="pdr-head">
      <div class="row-gap-sm min-w-0">
        <strong>Query DB Plugin</strong>
        {#if !plugin && plugins.length > 1}
          <UiSelect
            compact
            ariaLabel="Select DB driver plugin"
            items={pluginItems}
            value={activePlugin.manifest.id}
            onValueChange={(val) => (selectedId = val)}
          />
        {:else}
          <span class="badge mono">{activePlugin.manifest.name}</span>
        {/if}
        <span class="muted pdr-hint">Safe Mode enforced</span>
      </div>
      <div class="row-gap-sm">
        {#if canQuery}
          <UiButton
            size="sm"
            variant="primary"
            icon="play"
            loading={running}
            disabled={running || !queryText.trim()}
            onclick={() => void execute(false)}
          >
            Run (Ctrl+Enter)
          </UiButton>
        {/if}
        {#if canStream}
          <UiButton
            size="sm"
            variant={canQuery ? 'ghost' : 'primary'}
            icon="layers"
            loading={running}
            disabled={running || !queryText.trim()}
            onclick={() => void execute(true)}
          >
            Stream
          </UiButton>
        {/if}
        {#if onClose}
          <UiButton variant="icon" size="sm" icon="close" ariaLabel="Close query drawer" onclick={onClose} />
        {/if}
      </div>
    </div>

    <textarea
      class="ui-textarea mono pdr-input"
      rows="4"
      spellcheck="false"
      aria-label="Plugin database query"
      placeholder={'{"find":"users","limit":10}'}
      bind:value={queryText}
      onkeydown={handleKeydown}></textarea>

    {#if error}
      <div class="inline-banner err mono" role="alert">{error}</div>
    {/if}

    {#if result}
      <div class="pdr-res">
        <div class="pdr-res-meta mono muted">
          <span>
            {result.streamed ? 'Streamed from' : 'Result from'}
            {result.pluginId}{result.streamed
              ? ` · ${result.totalRows ?? 0} rows${result.truncated ? ' (truncated)' : ''}`
              : ''}
          </span>
          <span>{result.durationMs} ms</span>
        </div>
        <pre class="pdr-out mono">{result.formatted}</pre>
      </div>
    {/if}
  </section>
{/if}

<style>
  .pdr-drawer {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    background: var(--surface);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pdr-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }
  .pdr-hint {
    font-size: 0.7857rem;
  }
  .pdr-input {
    width: 100%;
    font-size: 0.8571rem;
  }
  .pdr-res {
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    overflow: hidden;
  }
  .pdr-res-meta {
    display: flex;
    justify-content: space-between;
    padding: 4px 8px;
    border-bottom: 1px solid var(--border);
    font-size: 0.7857rem;
  }
  .pdr-out {
    margin: 0;
    padding: 8px 10px;
    max-height: 240px;
    overflow: auto;
    font-size: 0.7857rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
