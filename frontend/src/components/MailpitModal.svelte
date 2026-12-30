<script lang="ts">
  import MailpitModalContent from './MailpitModalContent.svelte';
  import MailpitModalDialogs from './MailpitModalDialogs.svelte';
  import { makeMailpitInboxMenu, makeMailpitMessageMenu } from './mailpitModalMenus';
  import { startMailpitLiveRefresh } from './mailpit/mailpitLive';
  import { createMailpitModalState } from './mailpit/mailpitModalState.svelte';
  import { UiDialog } from './ui';

  interface Props {
    open: boolean;
    onClose: () => void;
    onChanged?: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let { open, onClose, onChanged, onLog }: Props = $props();

  const state = createMailpitModalState({
    isOpen: () => open,
    onChanged: () => onChanged?.(),
    onLog: (source, level, message) => onLog(source, level, message),
  });
  const extras = state.extras;

  const inboxMenuItems = $derived(
    makeMailpitInboxMenu({
      autoPoll: state.autoPoll,
      unreadCount: state.unreadCount,
      totalCount: state.totalCount,
      onToggleAutoPoll: () => (state.autoPoll = !state.autoPoll),
      onMarkAllRead: () => void state.markAllRead(),
      onClearAll: () => (state.confirmClear = true),
      onLog,
    }),
  );

  const messageMenuItems = $derived(
    makeMailpitMessageMenu({
      selected: state.selected,
      selectedSummary: state.selectedSummary,
      selectedRaw: state.selectedRaw,
      viewMode: state.viewMode,
      onToggleRead: (id, nextRead) => void state.toggleRead(id, nextRead),
      onCopyField: (text, label) => void state.copyField(text, label),
      onToggleHtml: () => (state.viewMode = state.viewMode === 'html' ? 'text' : 'html'),
      onToggleRaw: () => void state.showRaw(),
      onDelete: (msg) => (state.deleteTarget = msg),
    }),
  );

  $effect(() => {
    if (open) {
      void state.refresh(false, 0);
      void state.refreshMeta();
      return () => state.clearSearchTimer();
    } else {
      state.resetAll();
    }
  });

  $effect(() => {
    if (!open || !state.autoPoll) return;
    return startMailpitLiveRefresh(() => {
      if (!state.busy) {
        void state.refresh(false);
        void state.refreshMeta();
      }
    });
  });
</script>

<svelte:window onkeydown={state.handleModalKeydown} />

<UiDialog
  {open}
  {onClose}
  ariaLabel="Mailpit inbox"
  level="top"
  width="980px"
  height="min(620px, calc(100dvh - 36px))"
  padding="0"
  overflow="hidden"
  dismissible={!state.confirmClear && !state.confirmDeleteSearch && !state.deleteTarget && !extras.auditOpen}
>
  <MailpitModalContent
    isLoopback={state.isLoopback}
    fallbackStatus={extras.fallbackStatus}
    fallbackBusy={extras.fallbackBusy}
    messages={state.messages}
    selected={state.selected}
    selectedRaw={state.selectedRaw}
    selectedHeaders={state.selectedHeaders}
    quickActions={state.quickActions}
    diagnostics={extras.diagnostics}
    linkChecks={extras.linkChecks}
    diagBusy={extras.diagBusy}
    linksBusy={extras.linksBusy}
    savingAttachment={state.savingAttachment}
    viewMode={state.viewMode}
    hasExternalImages={state.hasExternalImages}
    search={state.search}
    tags={state.tags}
    selectedTag={state.selectedTag}
    pageStart={state.pageStart}
    totalCount={state.totalCount}
    unreadCount={state.unreadCount}
    autoPoll={state.autoPoll}
    busy={state.busy}
    errorMsg={state.errorMsg}
    {inboxMenuItems}
    {messageMenuItems}
    onToggleFallback={() => void extras.toggleFallback()}
    onAudit={() => void extras.openAudit(Boolean(state.selected?.html))}
    onRefreshHeader={() => {
      void state.refresh();
      void state.refreshMeta();
    }}
    {onClose}
    onSearchChange={state.scheduleSearch}
    onTagChange={(t) => {
      state.selectedTag = t;
      state.pageStart = 0;
      void state.refresh(false, 0);
    }}
    onDeleteBySearch={() => (state.confirmDeleteSearch = true)}
    onClearSearch={() => {
      state.search = '';
      state.selectedTag = '';
      state.pageStart = 0;
      void state.refresh(false, 0);
    }}
    onRefreshList={(start) => void state.refresh(false, start)}
    onOpenMessage={(id) => void state.openMsg(id)}
    onToggleHtml={() => (state.viewMode = state.viewMode === 'html' ? 'text' : 'html')}
    onShowHeaders={() => void state.showHeaders()}
    onDiagnose={() => void extras.runCheck('diag')}
    onCheckLinks={() => void extras.runCheck('links')}
    onCopyField={(text, label) => void state.copyField(text, label)}
    onSaveAttachment={(msgId, partId, fileName) => void state.saveAttachment(msgId, partId, fileName)}
  />
</UiDialog>

<MailpitModalDialogs
  AuditDialogComp={extras.AuditDialogComp}
  auditOpen={extras.auditOpen}
  auditSubject={state.selected?.subject ?? ''}
  auditReport={extras.auditReport}
  auditLoading={extras.auditLoading}
  auditError={extras.auditError}
  deleteTarget={state.deleteTarget}
  confirmDeleteSearch={state.confirmDeleteSearch}
  confirmClear={state.confirmClear}
  isLoopback={state.isLoopback}
  totalCount={state.totalCount}
  activeSearchQuery={state.activeSearchQuery}
  {onLog}
  onCloseAudit={() => (extras.auditOpen = false)}
  onCancelDelete={() => (state.deleteTarget = null)}
  onDeletedMessage={async (id) => {
    if (state.selected?.id === id) state.selected = null;
    await state.refresh(true);
  }}
  onCancelDeleteSearch={() => (state.confirmDeleteSearch = false)}
  onDeletedSearch={async () => {
    state.selected = null;
    await state.refresh(true, 0);
  }}
  onCancelClear={() => (state.confirmClear = false)}
  onCleared={async () => {
    state.bumpMsgSeq();
    state.selected = null;
    if (open) await state.refresh(true);
    else onChanged?.();
  }}
/>
