<script lang="ts">
  import ConfirmModal from '../ConfirmModal.svelte';
  import { servicesApi } from '../../modules/services/api';
  import type { MailpitMessageDetail } from '../../lib/types';

  interface Props {
    deleteTarget: MailpitMessageDetail | null;
    confirmDeleteSearch: boolean;
    confirmClear: boolean;
    isLoopback: boolean;
    totalCount: number;
    activeSearchQuery: string;
    onCancelDelete: () => void;
    onDeletedMessage: (id: string) => Promise<void>;
    onCancelDeleteSearch: () => void;
    onDeletedSearch: () => Promise<void>;
    onCancelClear: () => void;
    onCleared: () => Promise<void>;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    deleteTarget,
    confirmDeleteSearch,
    confirmClear,
    isLoopback,
    totalCount,
    activeSearchQuery,
    onCancelDelete,
    onDeletedMessage,
    onCancelDeleteSearch,
    onDeletedSearch,
    onCancelClear,
    onCleared,
    onLog,
  }: Props = $props();
</script>

<ConfirmModal
  open={Boolean(deleteTarget)}
  title="Delete email?"
  message={`Delete "${deleteTarget?.subject || '(no subject)'}" from Mailpit?`}
  confirmLabel="Delete"
  danger={true}
  onCancel={onCancelDelete}
  onConfirm={async () => {
    const tgt = deleteTarget;
    onCancelDelete();
    if (!tgt) return;
    try {
      await servicesApi.mailpitDeleteMessage(tgt.id);
      await onDeletedMessage(tgt.id);
    } catch (e) {
      onLog('mailpit', 'err', String(e));
    }
  }}
/>

<ConfirmModal
  open={confirmDeleteSearch}
  title={isLoopback ? 'Delete matching emails?' : 'Delete matching emails on REMOTE Mailpit?'}
  message={`Delete ${totalCount} message(s) matching ${activeSearchQuery}?${isLoopback ? '' : ' This targets a non-loopback Mailpit server.'}`}
  confirmLabel="Delete matches"
  danger={true}
  onCancel={onCancelDeleteSearch}
  onConfirm={async () => {
    onCancelDeleteSearch();
    try {
      const n = await servicesApi.mailpitDeleteBySearch(activeSearchQuery, !isLoopback);
      onLog('mailpit', 'ok', `Deleted ${n} matching message(s).`);
      await onDeletedSearch();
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
  onCancel={onCancelClear}
  onConfirm={async () => {
    onCancelClear();
    try {
      await servicesApi.mailpitDeleteAll();
      await onCleared();
    } catch (e) {
      onLog('mailpit', 'err', String(e));
    }
  }}
/>
