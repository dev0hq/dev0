<script lang="ts">
  import ConfirmModal from './ConfirmModal.svelte';
  import MailpitMessageList from './mailpit/MailpitMessageList.svelte';
  import MailpitMessagePreview from './mailpit/MailpitMessagePreview.svelte';
  import { buildInboxMenuItems, buildMessageMenuItems, PAGE_SIZE } from './mailpit/mailpitHelpers';
  import { UiButton, UiDialog, UiDropdownMenu } from './ui';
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

  const inboxMenuItems = $derived(
    buildInboxMenuItems({
      autoPoll,
      unreadCount,
      totalCount,
      onToggleAutoPoll: () => (autoPoll = !autoPoll),
      onMarkAllRead: () => void markAllRead(),
      onOpenWebUI: () => void coreApi.openURL('http://127.0.0.1:8025'),
      onClearAll: () => (confirmClear = true),
    }),
  );

  const messageMenuItems = $derived(
    buildMessageMenuItems({
      selected,
      selectedSummary,
      selectedRaw,
      viewMode,
      onToggleRead: (id, nextRead) => void toggleRead(id, nextRead),
      onCopyField: (text, label) => void copyField(text, label),
      onToggleHtml: () => (viewMode = viewMode === 'html' ? 'text' : 'html'),
      onToggleRaw: () => void showRaw(),
      onDelete: (msg) => (deleteTarget = msg),
    }),
  );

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

  function scheduleSearch(val: string) {
    search = val;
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
      <MailpitMessageList
        messages={filtered}
        selectedId={selected?.id ?? null}
        {search}
        {pageStart}
        {totalCount}
        {busy}
        {errorMsg}
        onSearchChange={scheduleSearch}
        onClearSearch={() => {
          search = '';
          pageStart = 0;
          void refresh(false, 0);
        }}
        onRefresh={(start) => void refresh(false, start)}
        onOpenMessage={(id) => void openMsg(id)}
      />
      <MailpitMessagePreview
        {selected}
        {selectedRaw}
        {selectedHeaders}
        {quickActions}
        {savingAttachment}
        {viewMode}
        {hasExternalImages}
        {messageMenuItems}
        onToggleHtml={() => (viewMode = viewMode === 'html' ? 'text' : 'html')}
        onShowHeaders={() => void showHeaders()}
        onCopyField={(text, label) => void copyField(text, label)}
        onSaveAttachment={(msgId, partId, fileName) => void saveAttachment(msgId, partId, fileName)}
      />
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
  @media (max-width: 760px) {
    .mbody {
      grid-template-columns: 1fr;
      grid-template-rows: 180px 1fr;
    }
  }
</style>
