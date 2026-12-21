<script lang="ts">
  import { UiAlertDialog, UiButton } from '../../components/ui';
  import { canonicalSpec, type Devbox } from './api';

  interface Props {
    trustTarget: Devbox | null;
    trustSha: string;
    revokeTarget: Devbox | null;
    deleteTarget: Devbox | null;
    prodAction: { box: Devbox; service: string; action: 'start' | 'stop' | 'restart' } | null;
    prodTunnelTarget: Devbox | null;
    onCancelTrust: () => void;
    onConfirmTrust: () => void;
    onCancelRevoke: () => void;
    onConfirmRevoke: () => void;
    onCancelDelete: () => void;
    onConfirmDelete: () => void;
    onCancelProdAction: () => void;
    onConfirmProdAction: () => void;
    onCancelProdTunnel: () => void;
    onConfirmProdTunnel: () => void;
  }

  let {
    trustTarget,
    trustSha,
    revokeTarget,
    deleteTarget,
    prodAction,
    prodTunnelTarget,
    onCancelTrust,
    onConfirmTrust,
    onCancelRevoke,
    onConfirmRevoke,
    onCancelDelete,
    onConfirmDelete,
    onCancelProdAction,
    onConfirmProdAction,
    onCancelProdTunnel,
    onConfirmProdTunnel,
  }: Props = $props();
</script>

<UiAlertDialog
  open={trustTarget !== null}
  title="Pin trust for {trustTarget?.name ?? ''}?"
  description="Approves this exact canonical devbox spec (SHA-256). Any later change to host, port, user, supervisor, services, or tunnels automatically invalidates trust."
  onClose={onCancelTrust}
>
  {#snippet body()}
    {#if trustTarget}
      <div class="rm-dialog-meta mono">
        <div>Spec: {canonicalSpec(trustTarget)}</div>
        <div>SHA-256: {trustSha || 'computing…'}</div>
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={onCancelTrust}>Cancel</UiButton>
    <UiButton variant="primary" onclick={onConfirmTrust}>Pin trust</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={revokeTarget !== null}
  title="Revoke trust for {revokeTarget?.name ?? ''}?"
  description="Blocks remote status checks, service control, and log tailing until re-approved."
  onClose={onCancelRevoke}
>
  {#snippet actions()}
    <UiButton onclick={onCancelRevoke}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmRevoke}>Revoke</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={deleteTarget !== null}
  title="Delete devbox {deleteTarget?.name ?? ''}?"
  description="Removes this devbox record and clears any pinned SHA-256 trust record."
  onClose={onCancelDelete}
>
  {#snippet actions()}
    <UiButton onclick={onCancelDelete}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmDelete}>Delete</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={prodAction !== null}
  title="Confirm production service action"
  description="This devbox is marked as production ({prodAction?.box.env ?? ''}). Executing {prodAction?.action ??
    ''} on {prodAction?.service ?? ''} sends confirmProd=true."
  onClose={onCancelProdAction}
>
  {#snippet actions()}
    <UiButton onclick={onCancelProdAction}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmProdAction}>Run {prodAction?.action ?? 'action'}</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={prodTunnelTarget !== null}
  title="Validate production tunnels?"
  description="This devbox is marked as production ({prodTunnelTarget?.env ?? ''}). Continue with confirmProd=true?"
  onClose={onCancelProdTunnel}
>
  {#snippet actions()}
    <UiButton onclick={onCancelProdTunnel}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmProdTunnel}>Validate tunnels</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .rm-dialog-meta {
    font-size: 0.7857rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
</style>
