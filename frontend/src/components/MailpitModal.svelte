<script lang="ts">
  import ConfirmModal from './ConfirmModal.svelte';
  import { UiButton, UiDialog, UiDropdownMenu, type UiMenuItem } from './ui';
  import { coreApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import { servicesApi } from '../modules/services/api';
  import type { MailpitExtractedAction, MailpitMessageDetail, MailpitMessageSummary } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onChanged?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  const EMAIL_IFRAME_CSP = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src 'none';">`;
  const PAGE_SIZE = 50;

  let { open, onClose, onChanged, onLog }: Props = $props();
  let messages = $state<MailpitMessageSummary[]>([]);
  let selected = $state<MailpitMessageDetail | null>(null);
  let selectedRaw = $state('');
  let selectedHeaders = $state<Record<string, string[]> | null>(null);
  let quickActions = $state<MailpitExtractedAction[]>([]);
  let savingAttachment = $state('');
  let viewMode = $state<'text' | 'html' | 'headers' | 'raw'>('text');
  let search = $state('');
  let pageStart = $state(0);
  let totalCount = $state(0);
  let unreadCount = $state(0);
  let errorMsg = $state('');
  let busy = $state(false);
  let autoPoll = $state(false);
  let confirmClear = $state(false);
  let deleteTarget = $state<MailpitMessageDetail | null>(null);
  let listSeq = 0;
  let msgSeq = 0;
  let lastUnread: number | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  const filtered = $derived(messages);
  const selectedSummary = $derived(selected ? (messages.find((m) => m.id === selected?.id) ?? null) : null);

  const hasExternalImages = $derived(Boolean(selected?.html && /<img[^>]+src=["']https?:/i.test(selected.html)));

  const inboxMenuItems = $derived.by((): UiMenuItem[] => [
    {
      id: 'auto-poll',
      label: autoPoll ? 'Stop auto-refresh' : 'Auto-refresh (4s)',
      icon: autoPoll ? 'check' : 'clock',
      onSelect: () => (autoPoll = !autoPoll),
    },
    {
      id: 'mark-all',
      label: 'Mark all read',
      icon: 'check-circle',
      disabled: unreadCount === 0,
      onSelect: () => void markAllRead(),
    },
    {
      id: 'open-ui',
      label: 'Open web UI',
      icon: 'external',
      onSelect: () => void coreApi.openURL('http://127.0.0.1:8025'),
    },
    { kind: 'separator', id: 'sep-clear' },
    {
      id: 'clear-all',
      label: 'Clear all messages',
      icon: 'trash',
      danger: true,
      disabled: totalCount === 0,
      onSelect: () => (confirmClear = true),
    },
  ]);

  const messageMenuItems = $derived.by((): UiMenuItem[] => {
    if (!selected) return [];
    const items: UiMenuItem[] = [];
    if (selectedSummary) {
      items.push({
        id: 'toggle-read',
        label: selectedSummary.read ? 'Mark unread' : 'Mark read',
        icon: selectedSummary.read ? 'mail' : 'check',
        onSelect: () => void toggleRead(selected!.id, !selectedSummary.read),
      });
    }
    items.push(
      {
        id: 'copy-sender',
        label: 'Copy sender',
        icon: 'copy',
        onSelect: () => void copyField(selected!.from, 'sender'),
      },
      {
        id: 'copy-body',
        label: 'Copy body',
        icon: 'copy',
        onSelect: () =>
          void copyField(
            viewMode === 'html' ? selected!.html : viewMode === 'raw' ? selectedRaw : selected!.text || selected!.html,
            viewMode,
          ),
      },
      { kind: 'separator', id: 'sep-view' },
    );
    if (selected.html) {
      items.push({
        id: 'toggle-html',
        label: viewMode === 'html' ? 'View text' : 'View HTML',
        icon: 'code',
        onSelect: () => (viewMode = viewMode === 'html' ? 'text' : 'html'),
      });
    }
    items.push(
      {
        id: 'toggle-raw',
        label: viewMode === 'raw' ? 'View parsed' : 'Raw .eml',
        icon: 'file-text',
        onSelect: () => void showRaw(),
      },
      { kind: 'separator', id: 'sep-del' },
      {
        id: 'delete',
        label: 'Delete message',
        icon: 'trash',
        danger: true,
        onSelect: () => (deleteTarget = selected),
      },
    );
    return items;
  });

  function formatSize(bytes: number): string {
    if (!bytes || bytes <= 0) return '';
    if (bytes < 1024) return `${bytes} B`;
    return `${(bytes / 1024).toFixed(1)} KiB`;
  }

  function formatTime(raw: string): string {
    if (!raw) return '';
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }

  async function refresh(notify = false, start = pageStart) {
    const seq = ++listSeq;
    busy = true;
    errorMsg = '';
    try {
      const page = await servicesApi.mailpitSearchMessages(search.trim(), start, PAGE_SIZE);
      if (seq !== listSeq || !open) return;
      messages = page.messages ?? [];
      totalCount = page.total ?? messages.length;
      unreadCount = page.unread ?? messages.filter((m) => !m.read).length;
      pageStart = page.start ?? start;
      if (notify || (lastUnread !== null && unreadCount !== lastUnread)) {
        onChanged?.();
      }
      lastUnread = unreadCount;
    } catch (err) {
      if (seq !== listSeq || !open) return;
      messages = [];
      totalCount = 0;
      unreadCount = 0;
      errorMsg = String(err);
    } finally {
      if (seq === listSeq) busy = false;
    }
  }

  function scheduleSearch() {
    if (searchTimer) clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      pageStart = 0;
      void refresh(false, 0);
    }, 220);
  }

  async function openMsg(id: string) {
    const seq = ++msgSeq;
    selectedRaw = '';
    selectedHeaders = null;
    quickActions = [];
    try {
      const [detail, actions] = await Promise.all([
        servicesApi.mailpitGetMessage(id),
        servicesApi.mailpitExtractQuickActions(id).catch(() => [] as MailpitExtractedAction[]),
      ]);
      if (seq !== msgSeq || !open) return;
      selected = detail;
      quickActions = actions;
      if (!detail.html && viewMode === 'html') viewMode = 'text';
      if (viewMode === 'raw' || viewMode === 'headers') viewMode = 'text';
      const wasUnread = messages.some((m) => m.id === id && !m.read);
      if (wasUnread) {
        messages = messages.map((m) => (m.id === id ? { ...m, read: true } : m));
        unreadCount = Math.max(0, unreadCount - 1);
        onChanged?.();
      }
    } catch (err) {
      if (seq !== msgSeq || !open) return;
      onLog('mailpit', 'err', String(err));
    }
  }

  async function toggleRead(id: string, nextRead: boolean) {
    const prev = messages.find((m) => m.id === id)?.read;
    try {
      await servicesApi.mailpitMarkRead(id, nextRead);
      if (!open) return;
      messages = messages.map((m) => (m.id === id ? { ...m, read: nextRead } : m));
      if (prev !== undefined && prev !== nextRead) {
        unreadCount = Math.max(0, unreadCount + (nextRead ? -1 : 1));
        lastUnread = unreadCount;
      }
      onChanged?.();
    } catch (err) {
      if (open) onLog('mailpit', 'err', String(err));
    }
  }

  async function markAllRead() {
    try {
      await servicesApi.mailpitMarkAllRead();
      messages = messages.map((m) => ({ ...m, read: true }));
      unreadCount = 0;
      onChanged?.();
    } catch (err) {
      onLog('mailpit', 'err', String(err));
    }
  }

  async function showHeaders() {
    if (!selected) return;
    if (viewMode === 'headers') {
      viewMode = 'text';
      return;
    }
    if (!selectedHeaders) {
      const id = selected.id;
      const seq = msgSeq;
      try {
        const hdrs = await servicesApi.mailpitGetHeaders(id);
        if (seq !== msgSeq || !open || selected?.id !== id) return;
        selectedHeaders = hdrs;
      } catch (err) {
        if (seq === msgSeq && open) onLog('mailpit', 'err', String(err));
        return;
      }
    }
    viewMode = 'headers';
  }

  async function saveAttachment(msgId: string, partId: string, fileName: string) {
    savingAttachment = partId;
    try {
      const savedPath = await servicesApi.mailpitSaveAttachment(msgId, partId, fileName);
      onLog('mailpit', 'ok', `Saved attachment to ${savedPath}`);
    } catch (err) {
      onLog('mailpit', 'err', `Attachment save failed: ${String(err)}`);
    } finally {
      if (savingAttachment === partId) savingAttachment = '';
    }
  }

  async function showRaw() {
    if (!selected) return;
    if (viewMode === 'raw') {
      viewMode = 'text';
      return;
    }
    if (!selectedRaw) {
      const id = selected.id;
      const seq = msgSeq;
      try {
        const raw = await servicesApi.mailpitGetRawMessage(id);
        if (seq !== msgSeq || !open || selected?.id !== id) return;
        selectedRaw = raw;
      } catch (err) {
        if (seq === msgSeq && open) onLog('mailpit', 'err', String(err));
        return;
      }
    }
    viewMode = 'raw';
  }

  async function copyField(text: string, label: string) {
    const ok = await copyText(text);
    onLog('mailpit', ok ? 'ok' : 'warn', ok ? `Copied ${label}.` : `Failed to copy ${label}.`);
  }

  function handleModalKeydown(e: KeyboardEvent) {
    if (!open || confirmClear || deleteTarget) return;
    const tag = (e.target as HTMLElement | null)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    if (filtered.length === 0) return;
    if (e.key === 'j' || e.key === 'ArrowDown' || e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      const idx = filtered.findIndex((m) => m.id === selected?.id);
      const delta = e.key === 'j' || e.key === 'ArrowDown' ? 1 : -1;
      const nextIdx = idx < 0 ? 0 : (idx + delta + filtered.length) % filtered.length;
      void openMsg(filtered[nextIdx].id);
    }
  }

  $effect(() => {
    if (open) {
      void refresh(false, 0);
      return () => {
        if (searchTimer) {
          clearTimeout(searchTimer);
          searchTimer = undefined;
        }
      };
    } else {
      if (searchTimer) clearTimeout(searchTimer);
      listSeq += 1;
      msgSeq += 1;
      messages = [];
      selected = null;
      selectedRaw = '';
      viewMode = 'text';
      search = '';
      pageStart = 0;
      totalCount = 0;
      unreadCount = 0;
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

<svelte:window onkeydown={handleModalKeydown} />

<UiDialog
  {open}
  {onClose}
  ariaLabel="Mailpit inbox"
  level="top"
  width="980px"
  height="min(620px, calc(100dvh - 36px))"
  padding="0"
  overflow="hidden"
  dismissible={!confirmClear && !deleteTarget}
>
  <div class="modal-inner">
    <div class="mhead">
      <div class="head-left">
        <strong class="modal-title">Mailpit inbox</strong>
        <span class="mono muted port-label">127.0.0.1:8025</span>
        {#if totalCount > 0}
          <span class="badge off">{unreadCount} unread / {totalCount}</span>
        {/if}
        {#if autoPoll}
          <span class="mono text-ok poll-label">Auto-refresh on</span>
        {/if}
      </div>
      <div class="row-gap-sm">
        <UiButton
          variant="icon"
          size="sm"
          icon="refresh"
          disabled={busy}
          title={busy ? 'Refreshing…' : 'Refresh inbox'}
          ariaLabel="Refresh inbox"
          onclick={() => void refresh()}
        />
        <UiDropdownMenu
          triggerClass="btn-icon sm"
          triggerIcon="more-horizontal"
          triggerIconSize={14}
          align="end"
          ariaLabel="Inbox actions"
          title="Inbox actions"
          items={inboxMenuItems}
        />
        <UiButton
          variant="icon"
          size="sm"
          icon="close"
          title="Close"
          ariaLabel="Close Mailpit inbox"
          onclick={onClose}
        />
      </div>
    </div>
    {#if errorMsg}
      <div class="inline-banner err" role="alert">{errorMsg} — start Mailpit in Services to capture local emails.</div>
    {/if}
    <div class="mbody">
      <div class="list">
        <div class="filter-wrap">
          <input
            class="ui-input filter-in"
            type="search"
            bind:value={search}
            oninput={scheduleSearch}
            placeholder="Search Mailpit (subject, from, to)…"
            aria-label="Search emails"
            spellcheck="false"
          />
        </div>
        {#if errorMsg && messages.length === 0}
          <div class="wb-empty">
            <p class="wb-empty-desc">Unable to reach Mailpit inbox. Start Mailpit in Services and retry.</p>
            <UiButton size="sm" icon="refresh" disabled={busy} onclick={() => void refresh()}>Retry</UiButton>
          </div>
        {:else if filtered.length === 0}
          <div class="wb-empty">
            <p class="wb-empty-desc">
              {search.trim()
                ? `No email matches "${search.trim()}".`
                : 'No captured emails yet. Start Mailpit in Services or send SMTP mail to 127.0.0.1:1025.'}
            </p>
            {#if search.trim()}
              <UiButton
                size="sm"
                onclick={() => {
                  search = '';
                  pageStart = 0;
                  void refresh(false, 0);
                }}
              >
                Clear search
              </UiButton>
            {:else}
              <UiButton size="sm" icon="refresh" disabled={busy} onclick={() => void refresh()}>Refresh inbox</UiButton>
            {/if}
          </div>
        {:else}
          {#each filtered as m (m.id)}
            <button
              class="mrow"
              class:sel-row={selected?.id === m.id}
              class:unread={!m.read}
              type="button"
              onclick={() => openMsg(m.id)}
            >
              <div class="row-top">
                <span class="subj">
                  {#if !m.read}<span class="status-dot warn" aria-label="Unread"></span>{/if}
                  {m.subject || '(no subject)'}
                </span>
                {#if m.created}
                  <span class="mono muted ts">{formatTime(m.created)}</span>
                {/if}
              </div>
              <div class="meta mono muted">{m.from} → {m.to}{m.size ? ` · ${formatSize(m.size)}` : ''}</div>
              {#if m.snippet}
                <div class="snippet muted">{m.snippet}</div>
              {/if}
            </button>
          {/each}
          {#if totalCount > PAGE_SIZE}
            <div class="pager">
              <UiButton
                size="sm"
                disabled={busy || pageStart <= 0}
                onclick={() => void refresh(false, Math.max(0, pageStart - PAGE_SIZE))}
              >
                Prev
              </UiButton>
              <span class="mono muted ts">
                {pageStart + 1}–{Math.min(totalCount, pageStart + filtered.length)} / {totalCount}
              </span>
              <UiButton
                size="sm"
                disabled={busy || pageStart + PAGE_SIZE >= totalCount}
                onclick={() => void refresh(false, pageStart + PAGE_SIZE)}
              >
                Next
              </UiButton>
            </div>
          {/if}
        {/if}
      </div>
      <div class="preview">
        {#if !selected}
          <div class="wb-empty centered">
            <p class="wb-empty-desc">Select a message (or press j/k) to inspect its content.</p>
          </div>
        {:else}
          <div class="phead">
            <div class="phead-copy">
              <strong>{selected.subject || '(no subject)'}</strong>
              <div class="meta mono muted">
                {selected.from} → {selected.to}
                {#if selected.cc}
                  · CC: {selected.cc}{/if}
              </div>
              {#if selected.tags && selected.tags.length > 0}
                <div class="tag-row">
                  {#each selected.tags as tag (tag)}
                    <span class="badge off">{tag}</span>
                  {/each}
                </div>
              {/if}
              {#if quickActions.length > 0}
                <div class="quick-actions-row">
                  {#each quickActions as act (`${act.kind}:${act.value}`)}
                    <button
                      class="qa-pill mono"
                      type="button"
                      title="Copy {act.value}"
                      onclick={() => void copyField(act.value, act.kind === 'otp' ? 'OTP code' : 'link')}
                    >
                      {act.kind === 'otp' ? `Copy ${act.value}` : `Copy ${act.label}`}
                    </button>
                  {/each}
                </div>
              {/if}
              {#if selected.attachments && selected.attachments.length > 0}
                <div class="meta mono muted att-list">
                  {#each selected.attachments as att (att.partId)}
                    <button
                      class="att-btn mono"
                      type="button"
                      disabled={savingAttachment !== ''}
                      title="Save {att.fileName} to dev0 downloads folder"
                      onclick={() => void saveAttachment(selected!.id, att.partId, att.fileName)}
                    >
                      {savingAttachment === att.partId ? 'Saving…' : `${att.fileName} (${formatSize(att.size)})`}
                    </button>
                  {/each}
                </div>
              {/if}
            </div>
            <div class="row-gap-sm">
              {#if selected.html}
                <UiButton size="sm" variant="ghost" onclick={() => (viewMode = viewMode === 'html' ? 'text' : 'html')}>
                  {viewMode === 'html' ? 'Text' : 'HTML'}
                </UiButton>
              {/if}
              <UiButton size="sm" variant="ghost" onclick={showHeaders}>
                {viewMode === 'headers' ? 'Body' : 'Headers'}
              </UiButton>
              <UiButton
                variant="icon"
                size="sm"
                icon="copy"
                title="Copy message body"
                ariaLabel="Copy message body"
                onclick={() =>
                  void copyField(
                    viewMode === 'html'
                      ? selected!.html
                      : viewMode === 'raw'
                        ? selectedRaw
                        : selected!.text || selected!.html,
                    viewMode,
                  )}
              />
              <UiDropdownMenu
                triggerClass="btn-icon sm"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                align="end"
                ariaLabel="Message actions"
                title="Message actions"
                items={messageMenuItems}
              />
            </div>
          </div>
          {#if viewMode === 'raw'}
            <pre class="ptext">{selectedRaw || '(empty raw message)'}</pre>
          {:else if viewMode === 'headers'}
            <pre class="ptext">{selectedHeaders
                ? Object.entries(selectedHeaders)
                    .sort(([a], [b]) => a.localeCompare(b))
                    .map(([k, vals]) => `${k}: ${vals.join(', ')}`)
                    .join('\n')
                : '(no headers)'}</pre>
          {:else if viewMode === 'html' && selected.html}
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
  message={`Delete all ${totalCount} captured local emails from Mailpit?`}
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
  .modal-title {
    font-family: var(--font-display);
    font-size: 1.0714rem;
    font-weight: 700;
    letter-spacing: -0.02em;
  }
  .head-left {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .port-label,
  .poll-label {
    font-size: 0.7857rem;
  }
  .mbody {
    flex: 1;
    display: grid;
    grid-template-columns: 300px minmax(0, 1fr);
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
  .filter-in {
    width: 100%;
    height: var(--input-h-sm);
    font-size: 0.8571rem;
  }
  .mrow {
    position: relative;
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
  .row-top {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .subj {
    font-size: 0.9286rem;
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
  .ts {
    font-size: 0.7857rem;
    flex: none;
  }
  .meta {
    font-size: 0.7857rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .snippet {
    font-size: 0.7857rem;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tag-row {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 4px;
  }
  .pager {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px;
    border-top: 1px solid var(--border);
    background: var(--bg-ctx);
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
    align-items: flex-start;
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
    font-size: 0.7857rem;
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
    font-size: 0.8571rem;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    color: var(--text);
  }
  .quick-actions-row,
  .att-list {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }
  .qa-pill,
  .att-btn {
    padding: 2px 8px;
    border-radius: var(--radius-sm);
    border: 1px solid var(--border-strong);
    background: var(--surface-2);
    color: var(--text);
    font-size: 0.7857rem;
    cursor: pointer;
  }
  .qa-pill {
    border-color: var(--teal);
    color: var(--teal);
  }
  .qa-pill:hover,
  .qa-pill:focus-visible,
  .att-btn:hover,
  .att-btn:focus-visible {
    background: var(--surface-hover);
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
