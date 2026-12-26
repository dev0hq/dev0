<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import { isProdEnv } from '../../lib/prodEnv';
  import type { RedisConnection } from '../../modules/redis/api';
  import type { PendingProdAction } from './redisOps';

  interface Props {
    deleteConnTarget: RedisConnection | null;
    pendingCliConfirm: { conn: RedisConnection; cmd: string } | null;
    pendingDeleteKey: string | null;
    pendingBulkDeleteKeys?: string[];
    bulkDeleteConn?: RedisConnection | null;
    pendingProdAction: PendingProdAction | null;
    onCancelDeleteConn: () => void;
    onConfirmDeleteConn: () => void;
    onCancelCliConfirm: () => void;
    onConfirmCli: () => void;
    onCancelDeleteKey: () => void;
    onConfirmDeleteKey: () => void;
    onCancelBulkDelete?: () => void;
    onConfirmBulkDelete?: () => void;
    onCancelProdAction: () => void;
    onConfirmProdAction: () => Promise<void>;
  }

  let {
    deleteConnTarget,
    pendingCliConfirm,
    pendingDeleteKey,
    pendingBulkDeleteKeys = [],
    bulkDeleteConn = null,
    pendingProdAction,
    onCancelDeleteConn,
    onConfirmDeleteConn,
    onCancelCliConfirm,
    onConfirmCli,
    onCancelDeleteKey,
    onConfirmDeleteKey,
    onCancelBulkDelete,
    onConfirmBulkDelete,
    onCancelProdAction,
    onConfirmProdAction,
  }: Props = $props();

  const bulkCount = $derived(pendingBulkDeleteKeys.length);
  const bulkPreview = $derived(
    bulkCount <= 8
      ? pendingBulkDeleteKeys.join('\n')
      : `${pendingBulkDeleteKeys.slice(0, 8).join('\n')}\n… and ${bulkCount - 8} more`,
  );
</script>

<ConfirmModal
  open={deleteConnTarget !== null}
  title={`Delete "${deleteConnTarget?.label ?? ''}"?`}
  message="This removes the Redis connection profile and deletes its stored password from Keyring."
  confirmLabel="Delete connection"
  danger={true}
  onCancel={onCancelDeleteConn}
  onConfirm={onConfirmDeleteConn}
/>

<ConfirmModal
  open={pendingCliConfirm !== null}
  title={`Run command on ${pendingCliConfirm?.conn.env ?? ''}?`}
  message={`"${pendingCliConfirm?.cmd ?? ''}" is not in the read-only allowlist. Run it on "${pendingCliConfirm?.conn.label ?? ''}" [${pendingCliConfirm?.conn.env ?? ''}]?`}
  detail={pendingCliConfirm?.cmd ?? ''}
  confirmLabel="Run command"
  danger={true}
  onCancel={onCancelCliConfirm}
  onConfirm={onConfirmCli}
/>

<ConfirmModal
  open={pendingDeleteKey !== null}
  title={`Delete key "${pendingDeleteKey ?? ''}"?`}
  message="This permanently removes the Redis key from the active database."
  confirmLabel="Delete key"
  danger={true}
  onCancel={onCancelDeleteKey}
  onConfirm={onConfirmDeleteKey}
/>

<ConfirmModal
  open={bulkCount > 0}
  title={isProdEnv(bulkDeleteConn?.env)
    ? `Delete ${bulkCount} keys on production?`
    : `Delete ${bulkCount} selected key${bulkCount === 1 ? '' : 's'}?`}
  message={isProdEnv(bulkDeleteConn?.env)
    ? `Confirm permanent deletion of ${bulkCount} Redis key${bulkCount === 1 ? '' : 's'} on production "${bulkDeleteConn?.label ?? 'Redis'}"?`
    : `Permanently delete ${bulkCount} selected key${bulkCount === 1 ? '' : 's'} from "${bulkDeleteConn?.label ?? 'Redis'}"?`}
  detail={bulkPreview}
  confirmLabel={`Delete ${bulkCount} key${bulkCount === 1 ? '' : 's'}`}
  danger={true}
  onCancel={() => onCancelBulkDelete?.()}
  onConfirm={() => onConfirmBulkDelete?.()}
/>

<ConfirmModal
  open={pendingProdAction !== null}
  title={pendingProdAction?.title ?? ''}
  message={pendingProdAction?.message ?? ''}
  confirmLabel={pendingProdAction?.confirmLabel ?? 'Confirm'}
  danger={true}
  onCancel={onCancelProdAction}
  onConfirm={onConfirmProdAction}
/>
