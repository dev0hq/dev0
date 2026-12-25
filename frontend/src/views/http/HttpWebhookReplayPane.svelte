<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import {
    UiButton,
    UiCodeEditor,
    UiEmptyState,
    UiTabs,
    type CodeEditorLang,
    type UiTabItem,
  } from '../../components/ui';
  import HttpHeadersList from './HttpHeadersList.svelte';
  import { httpApi } from '../../modules/http/api';
  import type { HTTPResponseSpec, Site, WebhookEvent } from '../../lib/types';
  import {
    detectBodyLang,
    formatBytes,
    formatStatusLabel,
    getHeaderValue,
    headerEntries,
    isLocalOrTestURL,
    sanitizeURLsInText,
    statusTone,
  } from './httpHelpers';

  interface Props {
    sites: Site[];
    event: WebhookEvent;
    clearSeq: number;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { sites, event, clearSeq, onLog }: Props = $props();

  let replayURL = $state('');
  let replaySeeded = false;
  let replayTouched = false;
  let replaying = $state(false);
  let replayErr = $state('');
  let replayResp = $state.raw<HTTPResponseSpec | null>(null);
  let replayTab = $state<'body' | 'headers'>('body');
  let replayConfirmTarget = $state<string | null>(null);
  let lastClearSeq = 0;

  const replayHeadersList = $derived(headerEntries(replayResp?.headers));
  const replayTabs = $derived<UiTabItem[]>([
    { id: 'body', label: 'Body' },
    { id: 'headers', label: 'Headers', count: replayHeadersList.length },
  ]);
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
    if (clearSeq !== lastClearSeq) {
      lastClearSeq = clearSeq;
      replayResp = null;
      replayErr = '';
    }
  });

  function requestReplay() {
    if (replaying) return;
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

  async function runReplay(target: string, localOnly = false) {
    if (replaying) return;
    replaying = true;
    replayErr = '';
    replayResp = null;
    try {
      replayResp = localOnly
        ? await httpApi.forwardWebhookToLocalSite(event.id, target)
        : await httpApi.replayWebhook(event.id, target);
      replayTab = 'body';
      onLog(
        'webhooks',
        replayResp.status >= 200 && replayResp.status < 400 ? 'ok' : 'warn',
        `${localOnly ? 'Forwarded' : 'Replayed'} ${event.id} -> ${replayResp.status}`,
      );
    } catch (err) {
      replayErr = sanitizeURLsInText(String(err));
      onLog('webhooks', 'err', replayErr);
    } finally {
      replaying = false;
    }
  }

  function forwardToLocalSite() {
    if (replaying) return;
    const target = replayURL.trim();
    if (!target) {
      replayErr = 'Enter a local loopback or .test target URL.';
      return;
    }
    if (!isLocalOrTestURL(target)) {
      replayErr = 'Forward to local site only accepts loopback or .test URLs.';
      return;
    }
    void runReplay(target, true);
  }
</script>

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
      size="sm"
      icon="external"
      disabled={replaying}
      title="Forward strictly to local loopback or .test site"
      onclick={forwardToLocalSite}
    >
      Forward .test
    </UiButton>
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
    background: var(--bg);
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
  .status-label.tone-ok {
    color: var(--teal);
  }
  .status-label.tone-warn {
    color: var(--accent);
  }
  .status-label.tone-red {
    color: var(--red);
  }
  .resp-meta {
    font-size: 0.7857rem;
    white-space: nowrap;
  }
</style>
