<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import HttpClientPane from './http/HttpClientPane.svelte';
  import HttpEnvDialog from './http/HttpEnvDialog.svelte';
  import HttpPasteCurlDialog from './http/HttpPasteCurlDialog.svelte';
  import HttpImportSpecDialog from './http/HttpImportSpecDialog.svelte';
  import HttpTrafficPanel from './http/HttpTrafficPanel.svelte';
  import HttpWebhooksPane from './http/HttpWebhooksPane.svelte';
  import { HttpClientState, type HttpPrefillPayload } from './http/httpClientState.svelte';
  import { httpApi, type CapturedExchange } from '../modules/http/api';
  import {
    UiButton,
    UiDropdownMenu,
    UiSelect,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
  import { copyText } from '../lib/ui';
  import { isDesktop } from '../lib/invoke';
  import type { Site, WebhookEvent } from '../lib/types';
  import { buildHttpClientMenuItems } from './http/httpMenus';
  import {
    buildCurlCommand,
    kvRowsToRecord,
    sanitizeURLsInText,
    type HttpClientProtocol,
    type HttpTopMode,
    type ParsedCurl,
  } from './http/httpHelpers';

  interface Props {
    sites: Site[];
    prefill?: HttpPrefillPayload | null;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { sites, prefill = null, onLog }: Props = $props();
  const client = new HttpClientState((src, lvl, msg) => onLog(src, lvl, msg));

  let activeMode = $state<HttpTopMode>('client');
  let clientProtocol = $state<HttpClientProtocol>('rest');
  let sidebarOpen = $state(true);
  let saveBarOpen = $state(false);
  let importOpen = $state(false);
  let pasteCurlOpen = $state(false);
  let envDialogOpen = $state(false);
  let envDialogTab = $state<'envs' | 'session'>('envs');

  let whPort = $state(4040);
  let whRunning = $state(false);
  let whBusy = $state(false);
  let whErr = $state('');
  let whEvents = $state.raw<WebhookEvent[]>([]);
  let clearConfirmOpen = $state(false);
  let clearSeq = $state(0);

  let whRefreshSeq = 0;
  let lastPrefillSeq = 0;
  let offWebhookEvent: (() => void) | null = null;
  let offCollectionProgress: (() => void) | null = null;

  const modeTabs = $derived<UiTabItem[]>([
    { id: 'client', label: 'Client' },
    { id: 'grpc', label: 'gRPC' },
    { id: 'webhooks', label: 'Webhooks', count: whEvents.length || undefined },
    { id: 'traffic', label: 'Traffic' },
  ]);

  const envItems = $derived<UiSelectItem[]>([
    { value: '', label: 'No env' },
    ...client.environments.map((e) => ({ value: e.id, label: e.name })),
  ]);

  const clientMenuItems = $derived<UiMenuItem[]>(
    buildHttpClientMenuItems({
      protocol: clientProtocol,
      saveBarOpen,
      sessionVarCount: client.sessionVars.length,
      sites,
      onToggleSaveBar: () => (saveBarOpen = !saveBarOpen),
      onCopyCurl: copyAsCurl,
      onOpenPasteCurl: () => (pasteCurlOpen = true),
      onOpenImport: () => (importOpen = true),
      onOpenEnvs: () => {
        envDialogTab = 'envs';
        envDialogOpen = true;
      },
      onOpenVars: () => {
        envDialogTab = 'session';
        envDialogOpen = true;
      },
      onApplySiteOrigin: (origin) => client.applySiteOrigin(origin),
    }),
  );

  const whMenuItems = $derived.by<UiMenuItem[]>(() => {
    const items: UiMenuItem[] = [];
    if (whRunning) {
      items.push({
        id: 'copy-url',
        label: 'Copy listener URL',
        icon: 'copy',
        onSelect: () => void safeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL'),
      });
      items.push({ kind: 'separator', id: 'sep-wh' });
    }
    items.push({
      id: 'clear-wh',
      label: 'Clear webhooks',
      icon: 'trash',
      danger: true,
      disabled: whBusy || whEvents.length === 0,
      onSelect: () => (clearConfirmOpen = true),
    });
    return items;
  });

  $effect(() => {
    if (prefill && prefill.seq !== lastPrefillSeq) {
      lastPrefillSeq = prefill.seq;
      client.applyPrefill(prefill);
      activeMode = 'client';
      clientProtocol = 'rest';
    }
  });

  function handleWebhookPushed(payload: unknown) {
    const ev = payload as Partial<WebhookEvent> | null;
    if (ev && typeof ev.id === 'string' && ev.id) {
      const nextEv: WebhookEvent = {
        id: ev.id,
        time: ev.time ?? new Date().toISOString(),
        method: ev.method ?? 'POST',
        path: ev.path ?? '/',
        headers: ev.headers ?? {},
        body: ev.body ?? '',
        hmacValid: ev.hmacValid,
      };
      whEvents = [nextEv, ...whEvents.filter((item) => item.id !== nextEv.id)].slice(0, 100);
      if (ev.headers !== undefined && ev.body !== undefined) return;
    }
    if (whRunning && !whBusy) void refreshWH(true);
  }

  function handleVisibilityChange() {
    if (!document.hidden && whRunning && !whBusy) void refreshWH(true);
  }

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    onLog('http', ok ? 'ok' : 'warn', ok ? okMsg : 'Clipboard write failed — copy manually.');
  }

  function copyAsCurl() {
    const mp = client.bodyMode === 'multipart' ? kvRowsToRecord(client.multipartRows) : undefined;
    void safeCopy(
      buildCurlCommand(
        client.method,
        client.url,
        client.headersText,
        client.bodyMode === 'raw' ? client.reqBody : '',
        mp,
      ),
      'Copied request as cURL',
    );
  }

  function replayTraffic(ex: CapturedExchange) {
    client.replayTraffic(ex);
    activeMode = 'client';
    clientProtocol = 'rest';
  }

  function applyPasteCurl(parsed: ParsedCurl) {
    client.applyPasteCurl(parsed);
    pasteCurlOpen = false;
    activeMode = 'client';
    clientProtocol = 'rest';
  }

  async function refreshWH(silent = false, preserveErr = false) {
    const seq = ++whRefreshSeq;
    if (!silent) whBusy = true;
    try {
      const snap = await httpApi.webhookSummaries();
      if (seq !== whRefreshSeq) return;
      whRunning = snap.running;
      if (snap.port) whPort = snap.port;
      whEvents = snap.events;
      if (!preserveErr) whErr = '';
    } catch (err) {
      if (seq !== whRefreshSeq) return;
      whErr = String(err);
      onLog('webhooks', 'err', whErr);
    } finally {
      if (seq === whRefreshSeq && !silent) whBusy = false;
    }
  }

  async function toggleWH() {
    if (whBusy) return;
    whErr = '';
    if (!whRunning) {
      const p = Number(whPort);
      if (!Number.isInteger(p) || p < 1 || p > 65535) {
        whErr = 'Enter a valid webhook port (1–65535).';
        return;
      }
    }
    whBusy = true;
    let hadErr = false;
    try {
      if (whRunning) await httpApi.stopWebhookCatcher();
      else await httpApi.startWebhookCatcher(Number(whPort));
    } catch (err) {
      hadErr = true;
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
    await refreshWH(false, hadErr);
  }

  async function confirmClearWH() {
    clearConfirmOpen = false;
    if (whBusy) return;
    whBusy = true;
    whErr = '';
    try {
      await httpApi.clearWebhooks();
      whEvents = [];
      clearSeq++;
      onLog('webhooks', 'ok', 'Cleared captured webhooks');
    } catch (err) {
      whErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', whErr);
    } finally {
      whBusy = false;
    }
  }

  onMount(() => {
    void Promise.all([
      refreshWH(),
      client.refreshCollections(),
      client.refreshHistory(),
      client.refreshEnvsAndVars(),
      client.refreshRules(),
    ]);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    if (isDesktop('HTTPAPI')) {
      offWebhookEvent = Events.On('http:webhook-event', (event) => {
        handleWebhookPushed(event.data);
      });
      offCollectionProgress = Events.On('http:collection-progress', (event) => {
        client.handleCollectionProgress(event.data);
      });
    }
  });

  onDestroy(() => {
    offWebhookEvent?.();
    offWebhookEvent = null;
    offCollectionProgress?.();
    offCollectionProgress = null;
    document.removeEventListener('visibilitychange', handleVisibilityChange);
  });
</script>

<div class="workbench">
  <UiToolbar title="HTTP">
    {#snippet center()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="HTTP workspace mode"
        items={modeTabs}
        value={activeMode}
        onValueChange={(v) => (activeMode = v as HttpTopMode)}
      />
    {/snippet}
    {#snippet actions()}
      {#if activeMode === 'client'}
        <UiSelect
          compact
          ariaLabel="Active environment"
          items={envItems}
          value={client.activeEnvId}
          onValueChange={(id) => void client.setActiveEnv(id)}
          className="env-select"
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="HTTP client actions"
          items={clientMenuItems}
        />
      {:else if activeMode === 'webhooks'}
        <input
          class="ui-input mono port-in"
          type="number"
          min="1"
          max="65535"
          aria-label="Webhook listener port"
          bind:value={whPort}
          disabled={whRunning || whBusy}
        />
        <UiButton
          size="sm"
          variant={whRunning ? 'default' : 'primary'}
          icon={whRunning ? 'stop' : 'play'}
          disabled={whBusy}
          onclick={toggleWH}
        >
          {whRunning ? 'Stop' : 'Listen'}
        </UiButton>
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={whBusy}
          title="Refresh webhooks"
          ariaLabel="Refresh webhooks"
          onclick={() => refreshWH(false)}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Webhook actions"
          items={whMenuItems}
        />
      {/if}
    {/snippet}
  </UiToolbar>

  <div class="wb-body">
    {#if activeMode === 'client'}
      <HttpClientPane
        {client}
        protocol={clientProtocol}
        {sidebarOpen}
        {saveBarOpen}
        onProtocolChange={(p) => (clientProtocol = p)}
        onToggleSidebar={() => (sidebarOpen = !sidebarOpen)}
        onCloseSaveBar={() => (saveBarOpen = false)}
        onSafeCopy={(text, msg) => void safeCopy(text, msg)}
        {onLog}
      />
    {:else if activeMode === 'grpc'}
      {#await import('./http/HttpGrpcPane.svelte') then mod}
        <mod.default {onLog} />
      {/await}
    {:else if activeMode === 'traffic'}
      <HttpTrafficPanel
        {sites}
        onReplay={replayTraffic}
        onSafeCopy={(text, msg) => void safeCopy(text, msg)}
        onAssertionSaved={() => void client.refreshRules()}
        {onLog}
      />
    {:else}
      <HttpWebhooksPane
        {sites}
        {whPort}
        {whRunning}
        {whBusy}
        {whErr}
        {whEvents}
        {clearSeq}
        onWhErrChange={(v) => (whErr = v)}
        onToggleWH={() => void toggleWH()}
        onDeleteEvent={(id) => (whEvents = whEvents.filter((ev) => ev.id !== id))}
        onSafeCopy={(text, msg) => void safeCopy(text, msg)}
        {onLog}
      />
    {/if}
  </div>
</div>

<HttpImportSpecDialog
  open={importOpen}
  collections={client.collections}
  onClose={() => (importOpen = false)}
  onImported={() => {
    sidebarOpen = true;
    activeMode = 'client';
    clientProtocol = 'rest';
    void client.refreshCollections();
  }}
  {onLog}
/>

<HttpEnvDialog
  open={envDialogOpen}
  environments={client.environments}
  sessionVars={client.sessionVars}
  initialTab={envDialogTab}
  onClose={() => (envDialogOpen = false)}
  onChanged={() => void client.refreshEnvsAndVars()}
  {onLog}
/>

<HttpPasteCurlDialog open={pasteCurlOpen} onClose={() => (pasteCurlOpen = false)} onApply={applyPasteCurl} />

<ConfirmModal
  open={clearConfirmOpen}
  title="Clear captured webhooks?"
  message={`Remove all ${whEvents.length} captured webhook event${whEvents.length === 1 ? '' : 's'} from memory?`}
  confirmLabel="Clear webhooks"
  danger={true}
  onCancel={() => (clearConfirmOpen = false)}
  onConfirm={confirmClearWH}
/>

<style>
  :global(.env-select) {
    min-width: 110px;
    max-width: 170px;
  }
  .port-in {
    width: 74px;
    height: var(--input-h-sm);
    padding: 0 8px;
    font-size: 0.8571rem;
  }
</style>
