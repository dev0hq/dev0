import { copyText } from '../../lib/ui';
import { servicesApi } from '../../modules/services/api';
import type { MailpitExtractedAction, MailpitMessageDetail, MailpitMessageSummary } from '../../lib/types';
import { fetchMailpitLazyContent } from '../mailpitModalMenus';
import { createMailpitExtras } from './mailpitExtras.svelte';
import { PAGE_SIZE } from './mailpitHelpers';
import {
  buildMailpitSearchQuery,
  computeUnreadAfterToggle,
  fetchMailpitInboxMeta,
  fetchMailpitPage,
  findSelectedSummary,
  hasExternalImagesInHTML,
  nextMailpitMessageId,
} from './mailpitModalHelpers';

export interface MailpitModalStateOptions {
  isOpen: () => boolean;
  onChanged?: () => void;
  onLog: (source: string, level: string, message: string) => void;
}

/** Reactive inbox state, message loading, pagination, and keyboard navigation for MailpitModal. */
export function createMailpitModalState(opts: MailpitModalStateOptions) {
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

  let listSeq = 0;
  let msgSeq = 0;
  let lastUnread: number | null = null;
  let searchTimer: ReturnType<typeof setTimeout> | undefined;

  const extras = createMailpitExtras({
    isOpen: opts.isOpen,
    getSelectedId: () => selected?.id ?? null,
    getMsgSeq: () => msgSeq,
    onLog: (src, lvl, msg) => opts.onLog(src, lvl, msg),
    onError: (msg) => (errorMsg = msg),
    onRefreshAfterToggle: async () => {
      await Promise.all([refresh(true, 0), refreshMeta()]);
    },
  });

  const selectedSummary = $derived(findSelectedSummary(messages, selected));
  const hasExternalImages = $derived(hasExternalImagesInHTML(selected?.html));
  const activeSearchQuery = $derived(buildMailpitSearchQuery(search, selectedTag));

  async function refreshMeta() {
    const meta = await fetchMailpitInboxMeta();
    if (!opts.isOpen()) return;
    tags = meta.tags;
    isLoopback = meta.isLoopback;
    extras.fallbackStatus = meta.fallbackStatus;
  }

  async function refresh(notify = false, start = pageStart) {
    const seq = ++listSeq;
    busy = true;
    errorMsg = '';
    try {
      const page = await fetchMailpitPage(search, selectedTag, start, PAGE_SIZE);
      if (seq !== listSeq || !opts.isOpen()) return;
      messages = page.messages ?? [];
      totalCount = page.total ?? messages.length;
      unreadCount = page.unread ?? messages.filter((m) => !m.read).length;
      pageStart = page.start ?? start;
      if (notify || (lastUnread !== null && unreadCount !== lastUnread)) opts.onChanged?.();
      lastUnread = unreadCount;
    } catch (err) {
      if (seq !== listSeq || !opts.isOpen()) return;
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

  function clearSearchTimer() {
    if (searchTimer) {
      clearTimeout(searchTimer);
      searchTimer = undefined;
    }
  }

  async function openMsg(id: string) {
    const seq = ++msgSeq;
    selectedRaw = '';
    selectedHeaders = null;
    quickActions = [];
    extras.resetMessage();
    try {
      const [detail, actions] = await Promise.all([
        servicesApi.mailpitGetMessage(id),
        servicesApi.mailpitExtractQuickActions(id).catch(() => [] as MailpitExtractedAction[]),
      ]);
      if (seq !== msgSeq || !opts.isOpen()) return;
      selected = detail;
      quickActions = actions;
      if (!detail.html && viewMode === 'html') viewMode = 'text';
      if (viewMode === 'raw' || viewMode === 'headers') viewMode = 'text';
      if (messages.some((m) => m.id === id && !m.read)) {
        messages = messages.map((m) => (m.id === id ? { ...m, read: true } : m));
        unreadCount = Math.max(0, unreadCount - 1);
        opts.onChanged?.();
      }
    } catch (err) {
      if (seq === msgSeq && opts.isOpen()) opts.onLog('mailpit', 'err', String(err));
    }
  }

  async function toggleRead(id: string, nextRead: boolean) {
    try {
      await servicesApi.mailpitMarkRead(id, nextRead);
      if (!opts.isOpen()) return;
      const updated = computeUnreadAfterToggle(messages, unreadCount, id, nextRead);
      messages = updated.messages;
      unreadCount = updated.unreadCount;
      lastUnread = unreadCount;
      opts.onChanged?.();
    } catch (err) {
      if (opts.isOpen()) opts.onLog('mailpit', 'err', String(err));
    }
  }

  async function markAllRead() {
    try {
      await servicesApi.mailpitMarkAllRead();
      messages = messages.map((m) => ({ ...m, read: true }));
      unreadCount = 0;
      opts.onChanged?.();
    } catch (err) {
      opts.onLog('mailpit', 'err', String(err));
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
        const res = await fetchMailpitLazyContent(id, target);
        if (seq !== msgSeq || !opts.isOpen() || selected?.id !== id) return;
        if (res.headers !== undefined) selectedHeaders = res.headers;
        if (res.raw !== undefined) selectedRaw = res.raw;
      } catch (err) {
        if (seq === msgSeq && opts.isOpen()) opts.onLog('mailpit', 'err', String(err));
        return;
      }
    }
    viewMode = target;
  }

  async function saveAttachment(msgId: string, partId: string, fileName: string) {
    savingAttachment = partId;
    try {
      const savedPath = await servicesApi.mailpitSaveAttachment(msgId, partId, fileName);
      opts.onLog('mailpit', 'ok', `Saved attachment to ${savedPath}`);
    } catch (err) {
      opts.onLog('mailpit', 'err', `Attachment save failed: ${String(err)}`);
    } finally {
      if (savingAttachment === partId) savingAttachment = '';
    }
  }

  async function copyField(text: string, label: string) {
    const ok = await copyText(text);
    opts.onLog('mailpit', ok ? 'ok' : 'warn', ok ? `Copied ${label}.` : `Failed to copy ${label}.`);
  }

  function handleModalKeydown(e: KeyboardEvent) {
    if (!opts.isOpen() || confirmClear || confirmDeleteSearch || deleteTarget || extras.auditOpen) return;
    const tag = (e.target as HTMLElement | null)?.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return;
    const nextId = nextMailpitMessageId(messages, selected?.id, e.key);
    if (!nextId) return;
    e.preventDefault();
    void openMsg(nextId);
  }

  function resetAll() {
    clearSearchTimer();
    listSeq += 1;
    msgSeq += 1;
    messages = [];
    tags = [];
    selectedTag = '';
    selected = null;
    selectedRaw = '';
    extras.resetMessage();
    viewMode = 'text';
    search = '';
    pageStart = 0;
    totalCount = 0;
    unreadCount = 0;
    autoPoll = false;
    extras.auditOpen = false;
    confirmDeleteSearch = false;
    errorMsg = '';
    busy = false;
    lastUnread = null;
  }

  return {
    extras,
    get messages() {
      return messages;
    },
    get tags() {
      return tags;
    },
    get selectedTag() {
      return selectedTag;
    },
    set selectedTag(v: string) {
      selectedTag = v;
    },
    get isLoopback() {
      return isLoopback;
    },
    get selected() {
      return selected;
    },
    set selected(v: MailpitMessageDetail | null) {
      selected = v;
    },
    get selectedSummary() {
      return selectedSummary;
    },
    get selectedRaw() {
      return selectedRaw;
    },
    get selectedHeaders() {
      return selectedHeaders;
    },
    get quickActions() {
      return quickActions;
    },
    get savingAttachment() {
      return savingAttachment;
    },
    get viewMode() {
      return viewMode;
    },
    set viewMode(v: 'text' | 'html' | 'headers' | 'raw') {
      viewMode = v;
    },
    get hasExternalImages() {
      return hasExternalImages;
    },
    get search() {
      return search;
    },
    set search(v: string) {
      search = v;
    },
    get activeSearchQuery() {
      return activeSearchQuery;
    },
    get pageStart() {
      return pageStart;
    },
    set pageStart(v: number) {
      pageStart = v;
    },
    get totalCount() {
      return totalCount;
    },
    get unreadCount() {
      return unreadCount;
    },
    get errorMsg() {
      return errorMsg;
    },
    get busy() {
      return busy;
    },
    get autoPoll() {
      return autoPoll;
    },
    set autoPoll(v: boolean) {
      autoPoll = v;
    },
    get confirmClear() {
      return confirmClear;
    },
    set confirmClear(v: boolean) {
      confirmClear = v;
    },
    get confirmDeleteSearch() {
      return confirmDeleteSearch;
    },
    set confirmDeleteSearch(v: boolean) {
      confirmDeleteSearch = v;
    },
    get deleteTarget() {
      return deleteTarget;
    },
    set deleteTarget(v: MailpitMessageDetail | null) {
      deleteTarget = v;
    },
    bumpMsgSeq: () => (msgSeq += 1),
    refreshMeta,
    refresh,
    scheduleSearch,
    clearSearchTimer,
    openMsg,
    toggleRead,
    markAllRead,
    showHeaders: () => toggleLazyMode('headers'),
    showRaw: () => toggleLazyMode('raw'),
    saveAttachment,
    copyField,
    handleModalKeydown,
    resetAll,
  };
}
