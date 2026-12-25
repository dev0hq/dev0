<script lang="ts">
  import { onMount } from 'svelte';
  import type { ShellEventHandler } from '../../lib/moduleTypes';
  import type { PluginTabInfo } from '../../modules/plugins/api';

  interface PluginTabOpenPayload {
    tab?: PluginTabInfo | null;
    pluginId?: string;
    pluginName?: string;
    title?: string;
  }

  interface Props {
    on: (event: string, handler: ShellEventHandler) => () => void;
    onLog?: (source: string, level: string, message: string) => void;
  }

  let { on, onLog }: Props = $props();

  let traceOpen = $state(false);
  let traceId = $state('');
  let traceComp = $state.raw<typeof import('../../views/http/RequestTraceDrawer.svelte').default | null>(null);

  let pluginOpen = $state(false);
  let pluginPayload = $state.raw<PluginTabOpenPayload | null>(null);
  let pluginComp = $state.raw<typeof import('../../views/plugins/PluginTabHost.svelte').default | null>(null);

  let unmounted = false;

  async function ensureTraceLoaded() {
    if (traceComp) return;
    const mod = await import('../../views/http/RequestTraceDrawer.svelte');
    if (!unmounted) traceComp = mod.default;
  }

  async function ensurePluginTabLoaded() {
    if (pluginComp) return;
    const mod = await import('../../views/plugins/PluginTabHost.svelte');
    if (!unmounted) pluginComp = mod.default;
  }

  onMount(() => {
    const offTrace = on('trace:open', (data) => {
      if (typeof data === 'string') {
        traceId = data.trim();
      } else if (data && typeof data === 'object' && 'traceId' in data) {
        const raw = (data as { traceId?: unknown }).traceId;
        traceId = typeof raw === 'string' ? raw.trim() : '';
      } else {
        traceId = '';
      }
      traceOpen = true;
      void ensureTraceLoaded();
    });
    const offPluginTab = on('plugin-tab:open', (data) => {
      if (data && typeof data === 'object') {
        pluginPayload = data as PluginTabOpenPayload;
      } else if (typeof data === 'string' && data.trim()) {
        pluginPayload = { pluginId: data.trim() };
      } else {
        return;
      }
      pluginOpen = true;
      void ensurePluginTabLoaded();
    });
    return () => {
      unmounted = true;
      offTrace();
      offPluginTab();
    };
  });
</script>

{#if traceOpen && traceComp}
  {@const TraceDrawer = traceComp}
  <TraceDrawer open={traceOpen} initialTraceId={traceId} onClose={() => (traceOpen = false)} {onLog} />
{/if}

{#if pluginOpen && pluginComp && pluginPayload}
  {@const PluginTab = pluginComp}
  <div
    class="v7-plugin-backdrop"
    role="presentation"
    onclick={(e) => e.target === e.currentTarget && (pluginOpen = false)}
  >
    <div
      class="v7-plugin-sheet"
      role="dialog"
      aria-modal="true"
      aria-label={pluginPayload.title || pluginPayload.tab?.title || 'Plugin Tab'}
    >
      <PluginTab
        tab={pluginPayload.tab ?? null}
        pluginId={pluginPayload.pluginId ?? ''}
        pluginName={pluginPayload.pluginName ?? ''}
        title={pluginPayload.title ?? ''}
        {onLog}
        onClose={() => (pluginOpen = false)}
      />
    </div>
  </div>
{/if}

<style>
  .v7-plugin-backdrop {
    position: fixed;
    inset: 0;
    z-index: 60;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--overlay);
    padding: 24px;
  }

  .v7-plugin-sheet {
    width: min(920px, 100%);
    max-height: min(82vh, 720px);
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--bg-panel);
    box-shadow: var(--shadow-lg);
  }
</style>
