<script lang="ts">
  import MailpitConfirmModals from './mailpit/MailpitConfirmModals.svelte';
  import type { MailpitAuditDialogComponent } from './mailpit/mailpitModalHelpers';
  import type { MailpitHTMLAuditReport } from '../modules/services/api';
  import type { MailpitMessageDetail } from '../lib/types';

  interface Props {
    AuditDialogComp: MailpitAuditDialogComponent | null;
    auditOpen: boolean;
    auditSubject: string;
    auditReport: MailpitHTMLAuditReport | null;
    auditLoading: boolean;
    auditError: string;
    deleteTarget: MailpitMessageDetail | null;
    confirmDeleteSearch: boolean;
    confirmClear: boolean;
    isLoopback: boolean;
    totalCount: number;
    activeSearchQuery: string;
    onLog: (source: string, level: string, message: string) => void;
    onCloseAudit: () => void;
    onCancelDelete: () => void;
    onDeletedMessage: (id: string) => Promise<void>;
    onCancelDeleteSearch: () => void;
    onDeletedSearch: () => Promise<void>;
    onCancelClear: () => void;
    onCleared: () => Promise<void>;
  }

  let {
    AuditDialogComp,
    auditOpen,
    auditSubject,
    auditReport,
    auditLoading,
    auditError,
    deleteTarget,
    confirmDeleteSearch,
    confirmClear,
    isLoopback,
    totalCount,
    activeSearchQuery,
    onLog,
    onCloseAudit,
    onCancelDelete,
    onDeletedMessage,
    onCancelDeleteSearch,
    onDeletedSearch,
    onCancelClear,
    onCleared,
  }: Props = $props();
</script>

{#if AuditDialogComp && auditOpen}
  <AuditDialogComp
    open={auditOpen}
    subject={auditSubject}
    report={auditReport}
    loading={auditLoading}
    errorMsg={auditError}
    onClose={onCloseAudit}
  />
{/if}

<MailpitConfirmModals
  {deleteTarget}
  {confirmDeleteSearch}
  {confirmClear}
  {isLoopback}
  {totalCount}
  {activeSearchQuery}
  {onLog}
  {onCancelDelete}
  {onDeletedMessage}
  {onCancelDeleteSearch}
  {onDeletedSearch}
  {onCancelClear}
  {onCleared}
/>
