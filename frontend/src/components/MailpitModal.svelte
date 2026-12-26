<script lang="ts">
  import type { Component } from 'svelte';
  import MailpitConfirmModals from './mailpit/MailpitConfirmModals.svelte';
  import MailpitMessageList from './mailpit/MailpitMessageList.svelte';
  import MailpitMessagePreview from './mailpit/MailpitMessagePreview.svelte';
  import MailpitModalHeader from './mailpit/MailpitModalHeader.svelte';
  import { buildInboxMenuItems, buildMessageMenuItems, PAGE_SIZE } from './mailpit/mailpitHelpers';
  import { startMailpitLiveRefresh } from './mailpit/mailpitLive';
  import { UiDialog } from './ui';
  import { coreApi } from '../lib/coreApi';
  import { copyText } from '../lib/ui';
  import { servicesApi, type MailpitHTMLAuditReport } from '../modules/services/api';
  import type { MailpitExtractedAction, MailpitMessageDetail, MailpitMessageSummary } from '../lib/types';

  interface Props {
    open: boolean;
    onClose: () => void;
    onChanged?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, onClose, onChanged, onLog }: Props = $props();
  let messages = $state<MailpitMessageSummary[]>([]);
  let tags = $state<string[]>([]);
  let selectedTag = $state('');
  let isLoopback = $state(true);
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
  let confirmDeleteSearch = $state(false);
  let deleteTarget = $state<MailpitMessageDetail | null>(null);

  let auditOpen = $state(false);
  let auditLoading = $state(false);
  let auditError = $state('');
  let auditReport = $state<MailpitHTMLAuditReport | null>(null);
  let AuditDialogComp = $state.raw<Component<{
    open: boolean;
    subject: string;
    report: MailpitHTMLAuditReport | null;
    loading: boolean;
    errorMsg: string;
    onClose: () => void;
  }> | null>(null);

  let listSeq = 0;
  let msgSeq = 0;
  let lastUnread: number | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  const selectedSummary = $derived(selected ? (messages.find((m) => m.id === selected?.id) ?? null) : null);
  const hasExternalImages = $derived(Boolean(selected?.html && /<img[^>]+src=["']https?:/i.test(selected.html)));
  const activeSearchQuery = $derived(
    selectedTag
      ? search.trim()
        ? `tag:"${selectedTag.replaceAll('"', '\\"')}" ${search.trim()}`
        : `tag:"${selectedTag.replaceAll('"', '\\"')}"`
      : search.trim(),
  );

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

  async function refreshMeta() {
    const [nextTags, local] = await Promise.all([
      servicesApi.mailpitListTags().catch(() => [] as string[]),
      servicesApi.mailpitIsLoopback().catch(() => true),
    ]);
    if (!open) return;
    tags = nextTags;
    isLoopback = local;
  }

  async function refresh(notify = false, start = pageStart) {
    const seq = ++listSeq;
    busy = true;
    errorMsg = '';
    try {
      const page = selectedTag
        ? await servicesApi.mailpitSearchMessagesByTag(search.trim(), selectedTag, start, PAGE_SIZE)
        : await servicesApi.mailpitSearchMessages(search.trim(), start, PAGE_SIZE);
      if (seq !== listSeq || !open) return;
      messages = page.messages ?? [];
      totalCount = page.total ?? messages.length;
      unreadCount = page.unread ?? messages.filter((m) => !m.read).length;
      pageStart = page.start ?? start;
      if (notify || (lastUnread !== null && unreadCount !== lastUnread)) onChanged?.();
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
      if (messages.some((m) => m.id === id && !m.read)) {
        messages = messages.map((m) => (m.id === id ? { ...m, read: true } : m));
        unreadCount = Math.max(0, unreadCount - 1);
        onChanged?.();
      }
    } catch (err) {
      if (seq === msgSeq && open) onLog('mailpit', 'err', String(err));
    }
  }

  async function openAuditDialog() {
    if (!selected?.html) return;
    if (!AuditDialogComp) {
      const mod = await import('./mailpit/MailpitAuditDialog.svelte');
      AuditDialogComp = mod.default;
    }
    auditOpen = true;
    auditLoading = true;
    auditError = '';
    auditReport = null;
    try {
      auditReport = await servicesApi.mailpitAuditMessageHTML(selected.id);
    } catch (err) {
      auditError = String(err);
    } finally {
      auditLoading = false;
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

  async function toggleLazyMode(target: 'headers' | 'raw') {
    if (!selected) return;
    if (viewMode === target) {
      viewMode = 'text';
      return;
    }
    const needsLoad = target === 'headers' ? !selectedHeaders : !selectedRaw;
    if (needsLoad) {
      const id = selected.id;
      const seq = msgSeq;
      try {
        if (target === 'headers') {
          const hdrs = await servicesApi.mailpitGetHeaders(id);
          if (seq !== msgSeq || !open || selected?.id !== id) return;
          selectedHeaders = hdrs;
        } else {
          const raw = await servicesApi.mailpitGetRawMessage(id);
          if (seq !== msgSeq || !open || selected?.id !== id) return;
          selectedRaw = raw;
        }
      } catch (err) {
        if (seq === msgSeq && open) onLog('mailpit', 'err', String(err));
        return;
      }
    }
    viewMode = target;
  }

  const showHeaders = () => toggleLazyMode('headers');
  const showRaw = () => toggleLazyMode('raw');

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

  async function copyField(text: string, label: string) {
    const ok = await copyText(text);
    onLog('mailpit', ok ? 'ok' : 'warn', ok ? `Copied ${label}.` : `Failed to copy ${label}.`);
  }

  function handleModalKeydown(e: KeyboardEvent) {
    if (!open || confirmClear || confirmDeleteSearch || deleteTarget || auditOpen) return;
    const tag = (e.target as HTMLElement | null)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    if (messages.length === 0) return;
    if (e.key === 'j' || e.key === 'ArrowDown' || e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      const idx = messages.findIndex((m) => m.id === selected?.id);
      const delta = e.key === 'j' || e.key === 'ArrowDown' ? 1 : -1;
      const nextIdx = idx < 0 ? 0 : (idx + delta + messages.length) % messages.length;
      void openMsg(messages[nextIdx].id);
    }
  }

  $effect(() => {
    if (open) {
      void refresh(false, 0);
      void refreshMeta();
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
      tags = [];
      selectedTag = '';
      selected = null;
      selectedRaw = '';
      viewMode = 'text';
      search = '';
      pageStart = 0;
      totalCount = 0;
      unreadCount = 0;
      autoPoll = false;
      auditOpen = false;
      confirmDeleteSearch = false;
      errorMsg = '';
      busy = false;
      lastUnread = null;
    }
  });

  $effect(() => {
    if (!open || !autoPoll) return;
    return startMailpitLiveRefresh(() => {
      if (!busy) {
        void refresh(false);
        void refreshMeta();
      }
    });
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
  dismissible={!confirmClear && !confirmDeleteSearch && !deleteTarget && !auditOpen}
>
  <div class="modal-inner">
    <MailpitModalHeader
      {isLoopback}
      {totalCount}
      {unreadCount}
      {autoPoll}
      {busy}
      canAudit={Boolean(selected?.html)}
      {inboxMenuItems}
      onAudit={() => void openAuditDialog()}
      onRefresh={() => {
        void refresh();
        void refreshMeta();
      }}
      {onClose}
    />
    {#if errorMsg}
      <div class="inline-banner err" role="alert">{errorMsg} — start Mailpit in Services to capture local emails.</div>
    {/if}
    <div class="mbody">
      <MailpitMessageList
        {messages}
        selectedId={selected?.id ?? null}
        {search}
        {tags}
        {selectedTag}
        {pageStart}
        {totalCount}
        {busy}
        {errorMsg}
        onSearchChange={scheduleSearch}
        onTagChange={(t) => {
          selectedTag = t;
          pageStart = 0;
          void refresh(false, 0);
        }}
        onDeleteBySearch={() => (confirmDeleteSearch = true)}
        onClearSearch={() => {
          search = '';
          selectedTag = '';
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

{#if AuditDialogComp && auditOpen}
  <AuditDialogComp open={auditOpen} subject={selected?.subject ?? ''} report={auditReport} loading={auditLoading} errorMsg={auditError} onClose={() => (auditOpen = false)} />
{/if}

<MailpitConfirmModals
  {deleteTarget}
  {confirmDeleteSearch}
  {confirmClear}
  {isLoopback}
  {totalCount}
  {activeSearchQuery}
  {onLog}
  onCancelDelete={() => (deleteTarget = null)}
  onDeletedMessage={async (id) => {
    if (selected?.id === id) selected = null;
    await refresh(true);
  }}
  onCancelDeleteSearch={() => (confirmDeleteSearch = false)}
  onDeletedSearch={async () => {
    selected = null;
    await refresh(true, 0);
  }}
  onCancelClear={() => (confirmClear = false)}
  onCleared={async () => {
    msgSeq += 1;
    selected = null;
    if (open) await refresh(true);
    else onChanged?.();
  }}
/>

<style>
  .modal-inner { height: 100%; display: flex; flex-direction: column; overflow: hidden; }
  .mbody { flex: 1; display: grid; grid-template-columns: 300px minmax(0, 1fr); min-height: 0; }
  @media (max-width: 760px) { .mbody { grid-template-columns: 1fr; grid-template-rows: 180px 1fr; } }
</style>
