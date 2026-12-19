<script lang="ts">
  import ConfirmModal from './ConfirmModal.svelte';
  import { UiDialog } from './ui';
  import { coreApi } from '../lib/coreApi';
  import { servicesApi } from '../modules/services/api';
  import type { MailpitMessageDetail, MailpitMessageSummary } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onChanged?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const EMAIL_IFRAME_CSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src 'none';">`;

  let { open, onClose, onChanged, onLog }: Props = $props();
  let messages = $state<MailpitMessageSummary[]>([]);
  let selected = $state<MailpitMessageDetail | null>(null);
  let search = $state('');
  let errorMsg = $state('');
  let busy = $state(false);
  let autoPoll = $state(false);
  let showHTML = $state(false);
  let confirmClear = $state(false);
  let deleteTarget = $state<MailpitMessageDetail | null>(null);
  let listSeq = 0;
  let msgSeq = 0;
  let lastUnread: number | null = null;

  const normalizedSearch = $derived(search.trim().toLowerCase());
  const filtered = $derived(
    normalizedSearch
      ? messages.filter(
          (m) =>
            m.subject.toLowerCase().includes(normalizedSearch) ||
            m.from.toLowerCase().includes(normalizedSearch) ||
            m.to.toLowerCase().includes(normalizedSearch),
        )
      : messages,
  );

  const hasExternalImages = $derived(Boolean(selected?.html && /<img[^>]+src=["']https?:/i.test(selected.html)));

  function formatTime(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }

  async function refresh(notify = false) {
    const seq = ++listSeq;
    busy = true;
    errorMsg = '';
    try {
      const next = await servicesApi.mailpitListMessages();
      if (seq !== listSeq || !open) return;
      messages = next;
      const unread = next.filter((m) => !m.read).length;
      if (notify || (lastUnread !== null && unread !== lastUnread)) {
        onChanged?.();
      }
      lastUnread = unread;
    } catch (err) {
      if (seq !== listSeq || !open) return;
      messages = [];
      errorMsg = String(err);
    } finally {
      if (seq === listSeq) busy = false;
    }
  }

  async function openMsg(id: string) {
    const seq = ++msgSeq;
    try {
      const detail = await servicesApi.mailpitGetMessage(id);
      if (seq !== msgSeq || !open) return;
      selected = detail;
      if (!detail.html) showHTML = false;
      messages = messages.map((m) => (m.id === id ? { ...m, read: true } : m));
    } catch (err) {
      if (seq !== msgSeq || !open) return;
      onLog('mailpit', 'err', String(err));
    }
  }

  $effect(() => {
    if (open) {
      refresh(false);
    } else {
      listSeq += 1;
      msgSeq += 1;
      messages = [];
      selected = null;
      search = '';
      showHTML = false;
      autoPoll = false;
      errorMsg = '';
      busy = false;
      lastUnread = null;
    }
  });

  $effect(() => {
    if (!open || !autoPoll) return;
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible' && !busy) {
        void refresh(false);
      }
    }, 4000);
    return () => clearInterval(timer);
  });
</script>

<UiDialog
  {open}
  {onClose}
  ariaLabel="Mailpit inbox"
  level="top"
  width="940px"
  height="min(580px, calc(100dvh - 36px))"
  padding="0"
  overflow="hidden"
  dismissible={!confirmClear && !deleteTarget}
>
  <div class="modal-inner">
    <div class="mhead">
      <div class="head-left">
        <strong>Mailpit inbox</strong>
        <span class="mono muted port-label">127.0.0.1:8025</span>
      </div>
      <div class="actions">
        <label class="poll-chk">
          <input type="checkbox" bind:checked={autoPoll} />
          <span>Auto-refresh</span>
        </label>
        <button class="btn btn-sm" type="button" onclick={() => void coreApi.openURL('http://127.0.0.1:8025')}>
          Open web UI
        </button>
        <button class="btn btn-sm" type="button" disabled={busy} onclick={() => refresh()}>
          {busy ? 'Refreshing…' : 'Refresh'}
        </button>
        <button class="btn btn-sm" type="button" disabled={messages.length === 0} onclick={() => (confirmClear = true)}>
          Clear all
        </button>
        <button class="btn btn-sm" type="button" onclick={onClose}>Close</button>
      </div>
    </div>
    {#if errorMsg}
      <div class="err" role="alert">{errorMsg} — start Mailpit in Services to capture local emails.</div>
    {/if}
    <div class="mbody">
      <div class="list">
        {#if messages.length > 0}
          <div class="filter-wrap">
            <input
              type="text"
              bind:value={search}
              placeholder="Filter subject, sender, recipient…"
              aria-label="Filter emails"
              spellcheck="false"
            />
          </div>
        {/if}
        {#if errorMsg && messages.length === 0}
          <div class="empty-state">
            <p>Unable to reach Mailpit inbox. Start Mailpit in Services and retry.</p>
            <button class="btn btn-sm" type="button" disabled={busy} onclick={() => refresh()}>Retry</button>
          </div>
        {:else if messages.length === 0}
          <div class="empty-state">
            <p>No captured emails yet. Start Mailpit in Services or send SMTP mail to 127.0.0.1:1025.</p>
            <button class="btn btn-sm" type="button" disabled={busy} onclick={() => refresh()}>Refresh inbox</button>
          </div>
        {:else if filtered.length === 0}
          <div class="empty-state">
            <p>No email matches "{search.trim()}".</p>
            <button class="btn btn-sm" type="button" onclick={() => (search = '')}>Clear filter</button>
          </div>
        {:else}
          {#each filtered as m (m.id)}
            <button
              class="mrow"
              class:sel={selected?.id === m.id}
              class:unread={!m.read}
              type="button"
              onclick={() => openMsg(m.id)}
            >
              <div class="row-top">
                <span class="subj">
                  {#if !m.read}<span class="unread-dot" aria-label="Unread"></span>{/if}
                  {m.subject || '(no subject)'}
                </span>
                {#if m.created}
                  <span class="mono muted ts">{formatTime(m.created)}</span>
                {/if}
              </div>
              <div class="meta mono muted">{m.from} -> {m.to}</div>
            </button>
          {/each}
        {/if}
      </div>
      <div class="preview">
        {#if !selected}
          <div class="empty-state"><p>Select a message to inspect its content.</p></div>
        {:else}
          <div class="phead">
            <div class="phead-copy">
              <strong>{selected.subject || '(no subject)'}</strong>
              <div class="meta mono muted">{selected.from} -> {selected.to}</div>
            </div>
            <div class="actions">
              {#if selected.html}
                <button class="btn btn-sm" type="button" onclick={() => (showHTML = !showHTML)}>
                  {showHTML ? 'View text' : 'View HTML'}
                </button>
              {/if}
              <button class="btn btn-sm" type="button" onclick={() => (deleteTarget = selected)}>Delete</button>
            </div>
          </div>
          {#if showHTML && selected.html}
            {#if hasExternalImages}
              <div class="csp-note muted">External images blocked for safety.</div>
            {/if}
            <iframe class="frame" title="Email preview" sandbox="" srcdoc={`${EMAIL_IFRAME_CSP}${selected.html}`}
            ></iframe>
          {:else}
            <pre class="ptext">{selected.text || selected.html || '(empty body)'}</pre>
          {/if}
        {/if}
      </div>
    </div>
  </div>
</UiDialog>

<ConfirmModal
  open={Boolean(deleteTarget)}
  title="Delete email?"
  message={`Delete "${deleteTarget?.subject || '(no subject)'}" from Mailpit?`}
  confirmLabel="Delete"
  danger={true}
  onCancel={() => (deleteTarget = null)}
  onConfirm={async () => {
    const tgt = deleteTarget;
    deleteTarget = null;
    if (!tgt) return;
    try {
      await servicesApi.mailpitDeleteMessage(tgt.id);
      if (selected?.id === tgt.id) selected = null;
      await refresh(true);
    } catch (e) {
      onLog('mailpit', 'err', String(e));
    }
  }}
/>

<ConfirmModal
  open={confirmClear}
  title="Clear Mailpit inbox?"
  message={`Delete all ${messages.length} captured local emails from Mailpit?`}
  confirmLabel="Clear all"
  danger={true}
  onCancel={() => (confirmClear = false)}
  onConfirm={async () => {
    confirmClear = false;
    try {
      await servicesApi.mailpitDeleteAll();
      msgSeq += 1;
      selected = null;
      if (open) {
        await refresh(true);
      } else {
        onChanged?.();
      }
    } catch (e) {
      onLog('mailpit', 'err', String(e));
    }
  }}
/>

<style>
  .modal-inner {
    height: 100%;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }
  .mhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .head-left {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .port-label {
    font-size: 12px;
  }
  .poll-chk {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: var(--text-2);
    cursor: pointer;
  }
  .err {
    padding: 10px 16px;
    background: var(--red-bg);
    color: var(--red);
    font-size: 13px;
    border-bottom: 1px solid var(--border);
  }
  .mbody {
    flex: 1;
    display: grid;
    grid-template-columns: 300px 1fr;
    min-height: 0;
  }
  .list {
    overflow-y: auto;
    border-right: 1px solid var(--border);
    display: flex;
    flex-direction: column;
  }
  .filter-wrap {
    padding: 8px;
    border-bottom: 1px solid var(--border);
    background: var(--bg-ctx);
  }
  .filter-wrap input {
    width: 100%;
    height: var(--input-h-sm);
    padding: 0 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--surface);
    font-size: 12px;
  }
  .mrow {
    width: 100%;
    text-align: left;
    padding: var(--list-row-pad);
    border-bottom: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .mrow:hover {
    background: var(--surface-hover);
  }
  .mrow.sel {
    background: var(--accent-bg);
    box-shadow: inset 0 0 0 1px var(--accent-border);
  }
  .row-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .subj {
    font-size: 13px;
    font-weight: 500;
    color: var(--text);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .mrow.unread .subj {
    font-weight: 700;
  }
  .unread-dot {
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--accent);
    flex: none;
  }
  .ts {
    font-size: 11px;
    flex: none;
  }
  .meta {
    font-size: 11px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .preview {
    display: flex;
    flex-direction: column;
    min-height: 0;
    min-width: 0;
  }
  .phead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border);
    gap: 8px;
  }
  .phead-copy {
    min-width: 0;
    flex: 1;
  }
  .csp-note {
    padding: 5px 14px;
    font-size: 11px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
  }
  .frame {
    flex: 1;
    border: none;
    background: var(--paper-bg);
  }
  .ptext {
    flex: 1;
    margin: 0;
    padding: 14px;
    overflow: auto;
    font-family: var(--font-mono);
    font-size: 12px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text);
  }

  @media (max-width: 760px) {
    .mbody {
      grid-template-columns: 1fr;
      grid-template-rows: 180px 1fr;
    }
    .list {
      border-right: none;
      border-bottom: 1px solid var(--border);
    }
  }
</style>
