<script lang="ts">
  import MailpitMessageList from './mailpit/MailpitMessageList.svelte';
  import MailpitMessagePreview from './mailpit/MailpitMessagePreview.svelte';
  import MailpitModalHeader from './mailpit/MailpitModalHeader.svelte';
  import type { UiMenuItem } from './ui';
  import type {
    MailpitLoopbackLinkCheck,
    MailpitMessageDiagnostics,
    SMTPFallbackStatus,
  } from '../modules/services/api';
  import type { MailpitExtractedAction, MailpitMessageDetail, MailpitMessageSummary } from '../lib/types';

  interface Props {
    isLoopback: boolean;
    fallbackStatus: SMTPFallbackStatus;
    fallbackBusy: boolean;
    messages: MailpitMessageSummary[];
    selected: MailpitMessageDetail | null;
    selectedRaw: string;
    selectedHeaders: Record<string, string[]> | null;
    quickActions: MailpitExtractedAction[];
    diagnostics: MailpitMessageDiagnostics | null;
    linkChecks: MailpitLoopbackLinkCheck[] | null;
    diagBusy: boolean;
    linksBusy: boolean;
    savingAttachment: string;
    viewMode: 'text' | 'html' | 'headers' | 'raw';
    hasExternalImages: boolean;
    search: string;
    tags: string[];
    selectedTag: string;
    pageStart: number;
    totalCount: number;
    unreadCount: number;
    autoPoll: boolean;
    busy: boolean;
    errorMsg: string;
    inboxMenuItems: UiMenuItem[];
    messageMenuItems: UiMenuItem[];
    onToggleFallback: () => void;
    onAudit: () => void;
    onRefreshHeader: () => void;
    onClose: () => void;
    onSearchChange: (val: string) => void;
    onTagChange: (tag: string) => void;
    onDeleteBySearch: () => void;
    onClearSearch: () => void;
    onRefreshList: (start?: number) => void;
    onOpenMessage: (id: string) => void;
    onToggleHtml: () => void;
    onShowHeaders: () => void;
    onDiagnose: () => void;
    onCheckLinks: () => void;
    onCopyField: (text: string, label: string) => void;
    onSaveAttachment: (msgId: string, partId: string, fileName: string) => void;
  }

  let {
    isLoopback,
    fallbackStatus,
    fallbackBusy,
    messages,
    selected,
    selectedRaw,
    selectedHeaders,
    quickActions,
    diagnostics,
    linkChecks,
    diagBusy,
    linksBusy,
    savingAttachment,
    viewMode,
    hasExternalImages,
    search,
    tags,
    selectedTag,
    pageStart,
    totalCount,
    unreadCount,
    autoPoll,
    busy,
    errorMsg,
    inboxMenuItems,
    messageMenuItems,
    onToggleFallback,
    onAudit,
    onRefreshHeader,
    onClose,
    onSearchChange,
    onTagChange,
    onDeleteBySearch,
    onClearSearch,
    onRefreshList,
    onOpenMessage,
    onToggleHtml,
    onShowHeaders,
    onDiagnose,
    onCheckLinks,
    onCopyField,
    onSaveAttachment,
  }: Props = $props();
</script>

<div class="modal-inner">
  <MailpitModalHeader
    {isLoopback}
    {fallbackStatus}
    {fallbackBusy}
    {totalCount}
    {unreadCount}
    {autoPoll}
    {busy}
    canAudit={Boolean(selected?.html)}
    {inboxMenuItems}
    {onToggleFallback}
    {onAudit}
    onRefresh={onRefreshHeader}
    {onClose}
  />
  {#if errorMsg}
    <div class="inline-banner err" role="alert">
      {errorMsg} — start Mailpit in Services or click Start SMTP for zero-binary capture.
    </div>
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
      {onSearchChange}
      {onTagChange}
      {onDeleteBySearch}
      {onClearSearch}
      onRefresh={onRefreshList}
      {onOpenMessage}
    />
    <MailpitMessagePreview
      {selected}
      {selectedRaw}
      {selectedHeaders}
      {quickActions}
      {diagnostics}
      {linkChecks}
      {diagBusy}
      {linksBusy}
      {savingAttachment}
      {viewMode}
      {hasExternalImages}
      {messageMenuItems}
      {onToggleHtml}
      {onShowHeaders}
      {onDiagnose}
      {onCheckLinks}
      {onCopyField}
      {onSaveAttachment}
    />
  </div>
</div>

<style>
  .modal-inner {
    height: 100%;
    display: flex;
    flex-direction: column;
    overflow: hidden;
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
