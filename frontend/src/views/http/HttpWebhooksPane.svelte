<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiSplitPane,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import { httpApi } from '../../modules/http/api';
  import type { HTTPResponseSpec, Site, WebhookEvent } from '../../lib/types';
  import {
    BODY_PREVIEW_LIMIT,
    detectBodyLang,
    formatBytes,
    formatJson,
    formatStatusLabel,
    getHeaderValue,
    headerEntries,
    headersToText,
    isLocalOrTestURL,
    methodBadgeTone,
    sanitizeURLsInText,
    statusTone,
  } from './httpHelpers';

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
    onSafeCopy,
    onLog,
  }: Props = $props();

  let whSelected = $state.raw<WebhookEvent | null>(null);
  let whTab = $state<'body' | 'headers'>('body');
  let whLoadingEvent = $state(false);
  let whShowFullBody = $state(false);
  let whFormatted = $state('');
  let replayURL = $state('');
  let replaySeeded = false;
  let replayTouched = false;
  let replaying = $state(false);
  let replayErr = $state('');
  let replayResp = $state.raw<HTTPResponseSpec | null>(null);
  let replayTab = $state<'body' | 'headers'>('body');
  let replayConfirmTarget = $state<string | null>(null);
  let whSelectSeq = 0;
  let lastClearSeq = 0;

  const whHeadersList = $derived(headerEntries(whSelected?.headers));
  const replayHeadersList = $derived(headerEntries(replayResp?.headers));
  const whActiveBody = $derived(whFormatted || whSelected?.body || '');

  const whTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: whHeadersList.length },
  ]);

  const replayTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: replayHeadersList.length },
  ]);

  const whTruncated = $derived(Boolean(whSelected && !whLoadingEvent && whActiveBody.length > BODY_PREVIEW_LIMIT));
  const whPreview = $derived.by(() => {
    if (!whSelected) return '';
    if (whLoadingEvent) return 'Loading payload…';
    if (!whActiveBody) return '(empty body)';
    if (whShowFullBody || whActiveBody.length <= BODY_PREVIEW_LIMIT) return whActiveBody;
    return `${whActiveBody.slice(0, BODY_PREVIEW_LIMIT)}\n… (truncated at 64 KiB of ${whActiveBody.length} chars)`;
  });

  const whBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(whActiveBody, getHeaderValue(whSelected?.headers, 'content-type')),
  );
  const replayBodyLang = $derived<CodeEditorLang>(
    detectBodyLang(replayResp?.body ?? '', getHeaderValue(replayResp?.headers, 'content-type')),
  );

  $effect(() => {
    if (!replaySeeded && !replayTouched && !replayURL && sites.length > 0) {
      replayURL = `${sites[0].tlsEnabled ? 'https' : 'http'}://${sites[0].domain}/api/webhook`;
      replaySeeded = true;
    }
  });

  $effect(() => {
    if (whSelected && !whEvents.some((ev) => ev.id === whSelected?.id)) {
      whSelectSeq++;
      whSelected = null;
      whLoadingEvent = false;
      whShowFullBody = false;
      whFormatted = '';
    }
  });

  $effect(() => {
    if (clearSeq !== lastClearSeq) {
      lastClearSeq = clearSeq;
      whSelectSeq++;
      whSelected = null;
      whLoadingEvent = false;
      whShowFullBody = false;
      whFormatted = '';
      replayResp = null;
      replayErr = '';
    }
  });

  function formatWhBody(mode: 'pretty' | 'minify') {
    if (!whSelected?.body) return;
    const out = formatJson(whSelected.body, mode);
    if (out === null) {
      onWhErrChange('Webhook body is not valid JSON.');
      return;
    }
    whFormatted = out;
    onWhErrChange('');
  }

  async function selectWebhook(ev: WebhookEvent) {
    const seq = ++whSelectSeq;
    whSelected = ev;
    whShowFullBody = false;
    whFormatted = '';
    whTab = 'body';
    whLoadingEvent = true;
    onWhErrChange('');
    replayErr = '';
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

  function requestReplay() {
    if (!whSelected || replaying) return;
    const target = replayURL.trim();
    if (!target) {
      replayErr = 'Enter a replay target URL.';
      return;
    }
    replayErr = '';
    if (!isLocalOrTestURL(target)) {
      replayConfirmTarget = target;
      return;
    }
    void runReplay(target);
  }

  async function runReplay(target: string) {
    if (!whSelected || replaying) return;
    replaying = true;
    replayErr = '';
    replayResp = null;
    try {
      replayResp = await httpApi.replayWebhook(whSelected.id, target);
      replayTab = 'body';
      onLog(
        'webhooks',
        replayResp.status >= 200 && replayResp.status < 400 ? 'ok' : 'warn',
        `Replayed ${whSelected.id} -> ${replayResp.status}`,
      );
    } catch (err) {
      replayErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', replayErr);
    } finally {
      replaying = false;
    }
  }
</script>

{#if whRunning}
  <div class="inline-banner ok">
    <span class="mono truncate">Listening at http://127.0.0.1:{whPort}/</span>
    <UiButton size="sm" icon="copy" onclick={() => onSafeCopy(`http://127.0.0.1:${whPort}/`, 'Copied listener URL')}>
      Copy URL
    </UiButton>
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
  defaultSize={300}
  minFirst={210}
  maxFirst={460}
  minSecond={300}
  ariaLabel="Resize webhook events sidebar"
>
  {#snippet first()}
    <aside class="wb-sidebar http-pane">
      <div class="wb-sidebar-head">
        <span class="sidebar-title">Captured</span>
        <span class="mono muted sidebar-count">{whEvents.length}</span>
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
            <button
              class="list-row wh-row"
              class:sel-row={whSelected?.id === ev.id}
              type="button"
              onclick={() => selectWebhook(ev)}
            >
              <span class="mono method-tag tone-{methodBadgeTone(ev.method)}">{ev.method}</span>
              <span class="mono wh-path" title={ev.path}>{ev.path}</span>
              <span class="mono muted wh-time">{ev.time}</span>
            </button>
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
            <div class="wb-pane http-pane">
              <div class="wb-pane-head tabs-head">
                <UiTabs
                  variant="underline"
                  size="sm"
                  ariaLabel="Webhook payload view"
                  items={whTabs}
                  value={whTab}
                  onValueChange={(v) => (whTab = v as 'body' | 'headers')}
                />
                <div class="row-gap-sm">
                  {#if whTab === 'body'}
                    <UiButton size="sm" variant="ghost" onclick={() => formatWhBody('pretty')}>Pretty</UiButton>
                    <UiButton size="sm" variant="ghost" onclick={() => formatWhBody('minify')}>Minify</UiButton>
                    {#if whTruncated}
                      <UiButton size="sm" variant="ghost" onclick={() => (whShowFullBody = !whShowFullBody)}>
                        {whShowFullBody ? 'Preview' : 'Full'}
                      </UiButton>
                    {/if}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="copy"
                      title="Copy body"
                      ariaLabel="Copy webhook body"
                      onclick={() => whSelected && onSafeCopy(whActiveBody, 'Copied webhook body')}
                    />
                  {:else}
                    <UiButton
                      variant="icon"
                      size="sm"
                      icon="copy"
                      title="Copy headers"
                      ariaLabel="Copy webhook headers"
                      onclick={() =>
                        whSelected && onSafeCopy(headersToText(whSelected.headers), 'Copied webhook headers')}
                    />
                  {/if}
                </div>
              </div>
              {#if whTab === 'body'}
                <UiCodeEditor value={whPreview} lang={whBodyLang} readOnly ariaLabel="Webhook body" />
              {:else}
                <HttpHeadersList headers={whHeadersList} emptyText="No captured headers." />
              {/if}
            </div>
          {/snippet}

          {#snippet second()}
            <div class="wb-pane http-pane">
              <div class="http-req-bar replay-bar">
                <input
                  class="ui-input mono flex-1"
                  type="text"
                  aria-label="Replay target URL"
                  placeholder="Replay target URL"
                  value={replayURL}
                  oninput={(e) => {
                    replayTouched = true;
                    replayURL = (e.currentTarget as HTMLInputElement).value;
                  }}
                  onkeydown={(e) => {
                    if (e.key === 'Enter' && !replaying) {
                      e.preventDefault();
                      requestReplay();
                    }
                  }}
                />
                <UiButton
                  variant="primary"
                  size="sm"
                  icon="refresh"
                  disabled={replaying}
                  loading={replaying}
                  onclick={requestReplay}
                >
                  {replaying ? 'Replaying…' : 'Replay'}
                </UiButton>
              </div>
              {#if replayErr}
                <div class="inline-banner err">{replayErr}</div>
              {/if}
              {#if replayResp}
                <div class="wb-pane-head tabs-head">
                  <div class="row-gap min-w-0">
                    <UiTabs
                      variant="underline"
                      size="sm"
                      ariaLabel="Replay response view"
                      items={replayTabs}
                      value={replayTab}
                      onValueChange={(v) => (replayTab = v as 'body' | 'headers')}
                    />
                    <span class="mono status-label tone-{statusTone(replayResp.status)}">
                      {formatStatusLabel(replayResp)}
                    </span>
                    <span class="mono muted resp-meta">
                      {replayResp.durationMs} ms · {formatBytes(replayResp.body)}
                    </span>
                  </div>
                </div>
                {#if replayTab === 'body'}
                  <UiCodeEditor
                    value={replayResp.body || '(empty body)'}
                    lang={replayBodyLang}
                    readOnly
                    ariaLabel="Replay response body"
                  />
                {:else}
                  <HttpHeadersList headers={replayHeadersList} />
                {/if}
              {:else}
                <UiEmptyState
                  centered
                  icon="refresh"
                  title="Replay payload"
                  description="Forward this webhook to a local or staging endpoint."
                />
              {/if}
            </div>
          {/snippet}
        </UiSplitPane>
      {/if}
    </section>
  {/snippet}
</UiSplitPane>

<ConfirmModal
  open={replayConfirmTarget !== null}
  title="Replay to external host?"
  message={`"${replayConfirmTarget ?? ''}" is not a loopback or .test URL. Replay the captured webhook payload to this destination?`}
  confirmLabel="Replay anyway"
  danger={true}
  onCancel={() => (replayConfirmTarget = null)}
  onConfirm={() => {
    const tgt = replayConfirmTarget;
    replayConfirmTarget = null;
    if (tgt) void runReplay(tgt);
  }}
/>

<style>
  .http-req-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex: none;
    min-width: 0;
  }
  .replay-bar {
    border-top: 1px solid var(--border);
  }
  .http-pane {
    height: 100%;
  }
  .tabs-head {
    padding: 0 10px 0 0;
    gap: 8px;
    min-height: 34px;
  }
  .status-label {
    font-size: 0.8571rem;
    font-weight: 600;
    white-space: nowrap;
  }
  .status-label.tone-ok,
  .method-tag.tone-ok {
    color: var(--teal);
  }
  .status-label.tone-warn,
  .method-tag.tone-warn {
    color: var(--accent);
  }
  .status-label.tone-red,
  .method-tag.tone-red {
    color: var(--red);
  }
  .method-tag.tone-off {
    color: var(--text-2);
  }
  .resp-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
  .err-text {
    overflow-wrap: anywhere;
    min-width: 0;
    flex: 1;
  }
  .sidebar-title {
    font-size: 0.7857rem;
    font-weight: 600;
    letter-spacing: 0.05em;
    text-transform: uppercase;
    color: var(--muted);
  }
  .sidebar-count {
    font-size: 0.7857rem;
  }
  .wh-row {
    width: 100%;
    text-align: left;
    gap: 8px;
    padding: 7px 10px;
    cursor: pointer;
  }
  .method-tag {
    font-size: 0.7857rem;
    font-weight: 700;
    min-width: 44px;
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
  .wh-time {
    flex: none;
    white-space: nowrap;
    font-size: 0.7857rem;
  }
</style>
