<script lang="ts">
  import ConfirmModal from './ConfirmModal.svelte';
  import { backend } from '../lib/backend';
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
  let errorMsg = $state('');
  let showHTML = $state(false);
  let confirmClear = $state(false);
  let listSeq = 0;
  let msgSeq = 0;
  let lastUnread: number | null = null;

  async function refresh(notify = false) {
    const seq = ++listSeq;
    errorMsg = '';
    try {
      const next = await backend.mailpitListMessages();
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
    }
  }

  async function openMsg(id: string) {
    const seq = ++msgSeq;
    try {
      const detail = await backend.mailpitGetMessage(id);
      if (seq !== msgSeq || !open) return;
      selected = detail;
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
      showHTML = false;
      errorMsg = '';
      lastUnread = null;
    }
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (open && e.key === 'Escape' && !confirmClear) onClose();
  }}
/>

{#if open}
  <div class="veil" role="presentation" onclick={(e) => { if (e.target === e.currentTarget) onClose(); }}>
    <div class="modal" role="dialog" aria-modal="true" aria-label="Mailpit inbox">
      <div class="mhead">
        <strong>Mailpit inbox (127.0.0.1:8025)</strong>
        <div class="actions">
          <button class="btn btn-sm" type="button" onclick={() => refresh()}>Refresh</button>
          <button class="btn btn-sm" type="button" onclick={() => (confirmClear = true)}>Clear all</button>
          <button class="btn btn-sm" type="button" onclick={onClose}>Close</button>
        </div>
      </div>
      {#if errorMsg}
        <div class="err">{errorMsg} — start Mailpit in Services to capture local emails.</div>
      {/if}
      <div class="mbody">
        <div class="list">
          {#if messages.length === 0}
            <div class="empty-state">
              <p>No captured emails yet. Start Mailpit in Services or send SMTP mail to 127.0.0.1:1025.</p>
              <button class="btn btn-sm" type="button" onclick={() => refresh()}>Refresh inbox</button>
            </div>
          {:else}
            {#each messages as m (m.id)}
              <button class="mrow" class:sel={selected?.id === m.id} type="button" onclick={() => openMsg(m.id)}>
                <div class="subj">{m.subject || '(no subject)'}</div>
                <div class="meta mono muted">{m.from} → {m.to}</div>
              </button>
            {/each}
          {/if}
        </div>
        <div class="preview">
          {#if !selected}
            <div class="empty-state"><p>Select a message to inspect its content.</p></div>
          {:else}
            <div class="phead">
              <div>
                <strong>{selected.subject || '(no subject)'}</strong>
                <div class="meta mono muted">{selected.from} → {selected.to}</div>
              </div>
              <button class="btn btn-sm" type="button" onclick={() => (showHTML = !showHTML)}>
                {showHTML ? 'View text' : 'View HTML'}
              </button>
            </div>
            {#if showHTML && selected.html}
              <iframe class="frame" title="Email preview" sandbox="" srcdoc={`${EMAIL_IFRAME_CSP}${selected.html}`}></iframe>
            {:else}
              <pre class="ptext">{selected.text || selected.html || '(empty body)'}</pre>
            {/if}
          {/if}
        </div>
      </div>
    </div>
  </div>
{/if}

<ConfirmModal
  open={confirmClear}
  title="Clear Mailpit inbox?"
  message="Delete all captured local emails from Mailpit?"
  confirmLabel="Clear all"
  danger={true}
  onCancel={() => (confirmClear = false)}
  onConfirm={() => {
    confirmClear = false;
    backend
      .mailpitDeleteAll()
      .then(() => {
        msgSeq += 1;
        selected = null;
        if (open) {
          refresh(true);
        } else {
          onChanged?.();
        }
      })
      .catch((e) => onLog('mailpit', 'err', String(e)));
  }}
/>

<style>
  .veil { position: fixed; inset: 0; z-index: 95; background: var(--overlay); display: grid; place-items: center; }
  .modal { width: min(920px, 94vw); height: min(560px, 86vh); background: var(--surface); border: 1px solid var(--border-strong); border-radius: 8px; display: flex; flex-direction: column; overflow: hidden; box-shadow: var(--shadow-lg); }
  .mhead { display: flex; justify-content: space-between; align-items: center; padding: 12px 16px; border-bottom: 1px solid var(--border); background: var(--bg-ctx); }
  .err { padding: 10px 16px; background: var(--red-bg); color: var(--red); font-size: 13px; border-bottom: 1px solid var(--border); }
  .mbody { flex: 1; display: grid; grid-template-columns: 300px 1fr; min-height: 0; }
  .list { overflow-y: auto; border-right: 1px solid var(--border); }
  .mrow { width: 100%; text-align: left; padding: 10px 12px; border-bottom: 1px solid var(--border); display: flex; flex-direction: column; gap: 3px; }
  .mrow:hover { background: var(--surface-hover); }
  .mrow.sel { background: var(--accent-bg); }
  .subj { font-size: 13px; font-weight: 600; color: var(--text); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .meta { font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .preview { display: flex; flex-direction: column; min-height: 0; }
  .phead { display: flex; justify-content: space-between; align-items: center; padding: 10px 14px; border-bottom: 1px solid var(--border); gap: 8px; }
  .frame { flex: 1; border: none; background: var(--paper-bg); }
  .ptext { flex: 1; margin: 0; padding: 14px; overflow: auto; font-family: var(--font-mono); font-size: 12px; white-space: pre-wrap; color: var(--text); }
</style>
