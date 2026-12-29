<script lang="ts">
  import { UiButton, UiEmptyState, UiSplitPane } from '../../components/ui';
  import HttpWebhookPayloadPane from './HttpWebhookPayloadPane.svelte';
  import HttpWebhookReplayPane from './HttpWebhookReplayPane.svelte';
  import HttpWebhookSettingsDialog from './HttpWebhookSettingsDialog.svelte';
  import { httpApi } from '../../modules/http/api';
  import type { Site, WebhookEvent } from '../../lib/types';
  import { methodBadgeTone } from './httpHelpers';

  interface Props {
    sites: Site[];
    whPort: number;
    whRunning: boolean;
    whBusy: boolean;
    whErr: string;
    whEvents: WebhookEvent[];
    clearSeq: number;
    onWhErrChange: (val: string) => void;
    onToggleWH: () => void;
    onDeleteEvent: (eventId: string) => void;
    onSafeCopy: (text: string, okMsg: string) => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    sites,
    whPort,
    whRunning,
    whBusy,
    whErr,
    whEvents,
    clearSeq,
    onWhErrChange,
    onToggleWH,
    onDeleteEvent,
    onSafeCopy,
    onLog,
  }: Props = $props();

  let whSelected = $state.raw<WebhookEvent | null>(null);
  let whLoadingEvent = $state(false);
  let settingsOpen = $state(false);
  let whSelectSeq = 0;
  let lastClearSeq = 0;

  $effect(() => {
    if (whSelected && !whEvents.some((ev) => ev.id === whSelected?.id)) {
      whSelectSeq++;
      whSelected = null;
      whLoadingEvent = false;
    }
  });

  $effect(() => {
    if (clearSeq !== lastClearSeq) {
      lastClearSeq = clearSeq;
      whSelectSeq++;
      whSelected = null;
      whLoadingEvent = false;
    }
  });

  async function selectWebhook(ev: WebhookEvent) {
    const seq = ++whSelectSeq;
    whSelected = ev;
    whLoadingEvent = true;
    onWhErrChange('');
    try {
      const full = await httpApi.getWebhookEvent(ev.id);
      if (seq !== whSelectSeq) return;
      whSelected = full;
    } catch (err) {
      if (seq !== whSelectSeq) return;
      const msg = String(err);
      onWhErrChange(msg);
      onLog('webhooks', 'err', msg);
    } finally {
      if (seq === whSelectSeq) whLoadingEvent = false;
    }
  }

  async function removeEvent(eventId: string, ev?: MouseEvent) {
    ev?.stopPropagation();
    try {
      await httpApi.deleteWebhookEvent(eventId);
      if (whSelected?.id === eventId) whSelected = null;
      onDeleteEvent(eventId);
    } catch (err) {
      const msg = String(err);
      onWhErrChange(msg);
      onLog('webhooks', 'err', msg);
    }
  }
</script>

{#if whRunning}
  <div class="inline-banner ok">
    <span class="mono truncate">Listening at http://127.0.0.1:{whPort}/</span>
    <div class="row-gap-sm">
      <UiButton size="sm" variant="ghost" icon="sliders" onclick={() => (settingsOpen = true)}>Mock & Rules</UiButton>
      <UiButton size="sm" icon="copy" onclick={() => onSafeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL')}>
        Copy URL
      </UiButton>
    </div>
  </div>
{/if}

{#if whErr}
  <div class="inline-banner err" role="alert">
    <span class="err-text">{whErr}</span>
    <UiButton variant="icon" size="sm" icon="close" ariaLabel="Dismiss error" onclick={() => onWhErrChange('')} />
  </div>
{/if}

<UiSplitPane
  storageKey="httpWhSplit"
  defaultSize={320}
  minFirst={220}
  maxFirst={480}
  minSecond={300}
  ariaLabel="Resize webhook events sidebar"
>
  {#snippet first()}
    <aside class="wb-sidebar http-pane">
      <div class="wb-sidebar-head">
        <div class="row-gap-sm">
          <span class="sidebar-title">Captured</span>
          <span class="mono muted sidebar-count">{whEvents.length}</span>
        </div>
        <UiButton
          size="sm"
          variant="ghost"
          icon="sliders"
          title="Configure mock response, HMAC verification & forward rules"
          onclick={() => (settingsOpen = true)}
        >
          Mock & Rules
        </UiButton>
      </div>
      <div class="wb-sidebar-list">
        {#if whEvents.length === 0}
          <UiEmptyState
            centered
            icon="zap"
            title={whRunning ? 'Waiting for webhooks' : 'Listener stopped'}
            description={whRunning
              ? `POST or GET http://127.0.0.1:${whPort}/`
              : 'Start listening to capture inbound callbacks.'}
          >
            {#snippet action()}
              {#if !whRunning}
                <UiButton size="sm" variant="primary" icon="play" disabled={whBusy} onclick={onToggleWH}>
                  Listen
                </UiButton>
              {/if}
            {/snippet}
          </UiEmptyState>
        {:else}
          {#each whEvents as ev (ev.id)}
            <div class={['wh-row-wrap', { 'sel-row': Boolean(whSelected?.id === ev.id) }]}>
              <button class="list-row wh-row" type="button" onclick={() => selectWebhook(ev)}>
                <span class="mono method-tag tone-{methodBadgeTone(ev.method)}">{ev.method}</span>
                <span class="mono wh-path" title={ev.path}>{ev.path}</span>
                {#if ev.hmacValid === true}
                  <span class="hmac-badge tone-ok mono" title="HMAC-SHA256 verified">HMAC ✓</span>
                {:else if ev.hmacValid === false}
                  <span class="hmac-badge tone-red mono" title="HMAC-SHA256 invalid">HMAC ✗</span>
                {/if}
                <span class="mono muted wh-time">{ev.time}</span>
              </button>
              <UiButton
                variant="icon"
                size="sm"
                icon="trash"
                title="Delete event"
                ariaLabel={`Delete webhook event ${ev.path}`}
                onclick={(e) => void removeEvent(ev.id, e)}
              />
            </div>
          {/each}
        {/if}
      </div>
    </aside>
  {/snippet}

  {#snippet second()}
    <section class="wb-pane http-pane">
      {#if !whSelected}
        <UiEmptyState
          centered
          icon="http"
          title="No webhook selected"
          description="Select a captured event on the left to inspect or replay it."
        />
      {:else}
        {const activeEvent = $derived(whSelected)}
        <UiSplitPane
          direction="vertical"
          storageKey="httpWhDetailSplit"
          defaultSize={280}
          minFirst={120}
          maxFirst={560}
          minSecond={120}
          ariaLabel="Resize webhook payload and replay panes"
        >
          {#snippet first()}
            <HttpWebhookPayloadPane
              event={activeEvent}
              loading={whLoadingEvent}
              {onWhErrChange}
              onDeleteEvent={(id) => void removeEvent(id)}
              {onSafeCopy}
            />
          {/snippet}
          {#snippet second()}
            <HttpWebhookReplayPane {sites} event={activeEvent} {clearSeq} {onLog} />
          {/snippet}
        </UiSplitPane>
      {/if}
    </section>
  {/snippet}
</UiSplitPane>

<HttpWebhookSettingsDialog open={settingsOpen} onClose={() => (settingsOpen = false)} {onLog} />

<style>
  .http-pane {
    height: 100%;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
  }
  .sidebar-count,
  .wh-time {
    font-size: 0.7857rem;
    flex: none;
    white-space: nowrap;
  }
  .wh-row-wrap {
    display: flex;
    align-items: center;
    padding-right: 4px;
  }
  .wh-row {
    flex: 1;
    min-width: 0;
    text-align: left;
    gap: 6px;
    padding: 7px 8px;
    cursor: pointer;
  }
  .method-tag {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 42px;
    flex: none;
  }
  .wh-path {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 0.8571rem;
  }
  .hmac-badge {
    font-size: 0.7143rem;
    font-weight: 600;
    padding: 1px 5px;
    border-radius: var(--radius-xs);
    background: var(--surface-2);
    flex: none;
    white-space: nowrap;
  }
  .tone-ok {
    color: var(--teal);
  }
  .tone-warn {
    color: var(--accent);
  }
  .tone-red {
    color: var(--red);
  }
  .tone-off {
    color: var(--text-2);
  }
</style>
