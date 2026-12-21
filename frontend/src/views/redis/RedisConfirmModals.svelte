<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import type { DBConnection } from '../../lib/types';
  import type { PendingProdAction } from './redisOps';

  interface Props {
    deleteConnTarget: DBConnection | null;
    pendingCliConfirm: { conn: DBConnection; cmd: string } | null;
    pendingDeleteKey: string | null;
    pendingProdAction: PendingProdAction | null;
    onCancelDeleteConn: () => void;
    onConfirmDeleteConn: () => void;
    onCancelCliConfirm: () => void;
    onConfirmCli: () => void;
    onCancelDeleteKey: () => void;
    onConfirmDeleteKey: () => void;
    onCancelProdAction: () => void;
    onConfirmProdAction: () => Promise<void>;
  }

  let {
    deleteConnTarget,
    pendingCliConfirm,
    pendingDeleteKey,
    pendingProdAction,
    onCancelDeleteConn,
    onConfirmDeleteConn,
    onCancelCliConfirm,
    onConfirmCli,
    onCancelDeleteKey,
    onConfirmDeleteKey,
    onCancelProdAction,
    onConfirmProdAction,
  }: Props = $props();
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
  open={pendingProdAction !== null}
  title={pendingProdAction?.title ?? ''}
  message={pendingProdAction?.message ?? ''}
  confirmLabel={pendingProdAction?.confirmLabel ?? 'Confirm'}
  danger={true}
  onCancel={onCancelProdAction}
  onConfirm={onConfirmProdAction}
/>
