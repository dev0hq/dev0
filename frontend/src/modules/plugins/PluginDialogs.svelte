<script lang="ts">
  import { UiAlertDialog, UiButton } from '../../components/ui';
  import type { PluginInfo } from './api';

  interface UninstallTarget {
    kind: 'plugin' | 'pack';
    id: string;
    name: string;
  }

  interface Props {
    approveTarget: PluginInfo | null;
    revokeTarget: PluginInfo | null;
    uninstallTarget: UninstallTarget | null;
    resetPinTarget?: { id: string; name: string; publicKey?: string } | null;
    onCancelApprove: () => void;
    onConfirmApprove: () => void;
    onCancelRevoke: () => void;
    onConfirmRevoke: () => void;
    onCancelUninstall: () => void;
    onConfirmUninstall: () => void;
    onCancelResetPin?: () => void;
    onConfirmResetPin?: () => void;
  }

  let {
    approveTarget,
    revokeTarget,
    uninstallTarget,
    resetPinTarget = null,
    onCancelApprove,
    onConfirmApprove,
    onCancelRevoke,
    onConfirmRevoke,
    onCancelUninstall,
    onConfirmUninstall,
    onCancelResetPin,
    onConfirmResetPin,
  }: Props = $props();

  const approveAddedCaps = $derived.by(() => {
    if (!approveTarget?.approved) return [] as string[];
    const prev = new Set(approveTarget.approvedCapabilities ?? []);
    return (approveTarget.manifest.capabilities ?? []).filter((c) => !prev.has(c));
  });

  const approveRemovedCaps = $derived.by(() => {
    if (!approveTarget?.approved) return [] as string[];
    const cur = new Set(approveTarget.manifest.capabilities ?? []);
    return (approveTarget.approvedCapabilities ?? []).filter((c) => !cur.has(c));
  });

  const approveShaChanged = $derived(
    Boolean(
      approveTarget?.approved &&
      approveTarget.approvedSha256 &&
      approveTarget.approvedSha256.toLowerCase() !== approveTarget.manifest.sha256.toLowerCase(),
    ),
  );
</script>

<UiAlertDialog
  open={approveTarget !== null}
  title={approveTarget?.approved ? 'Re-approve updated plugin?' : 'Approve plugin execution?'}
  description="Local plugins run as separate processes with the permissions listed below. Approval pins this exact binary hash and permission set."
  onClose={onCancelApprove}
>
  {#snippet body()}
    {#if approveTarget}
      <div class="pl-dialog-meta mono">
        <div>
          <strong>{approveTarget.manifest.name}</strong> ({approveTarget.manifest.id} v{approveTarget.manifest.version})
        </div>
        <div>Entry: {approveTarget.manifest.entry}</div>
        {#if approveShaChanged}
          <div class="diff-row">
            <span class="badge err">Old SHA-256</span>
            <span class="diff-old">{approveTarget.approvedSha256}</span>
          </div>
          <div class="diff-row">
            <span class="badge warn">New SHA-256</span>
            <span class="diff-new">{approveTarget.manifest.sha256}</span>
          </div>
        {:else}
          <div>SHA-256: {approveTarget.manifest.sha256}</div>
        {/if}
        <div>Permissions: {(approveTarget.manifest.capabilities ?? []).join(', ') || 'none'}</div>
        {#if approveAddedCaps.length > 0}
          <div class="diff-row">
            <span class="badge warn">Added</span>
            <span>{approveAddedCaps.join(', ')}</span>
          </div>
        {/if}
        {#if approveRemovedCaps.length > 0}
          <div class="diff-row">
            <span class="badge">Removed</span>
            <span>{approveRemovedCaps.join(', ')}</span>
          </div>
        {/if}
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={onCancelApprove}>Cancel</UiButton>
    <UiButton variant="primary" onclick={onConfirmApprove}>
      {approveTarget?.approved ? 'Re-approve plugin' : 'Approve plugin'}
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={revokeTarget !== null}
  title="Revoke plugin approval?"
  description="Stops the plugin if running and removes its saved approval."
  onClose={onCancelRevoke}
>
  {#snippet actions()}
    <UiButton onclick={onCancelRevoke}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmRevoke}>Revoke</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={uninstallTarget !== null}
  title={`Uninstall ${uninstallTarget?.kind ?? 'item'} "${uninstallTarget?.name ?? ''}"?`}
  description={uninstallTarget?.kind === 'plugin'
    ? 'Stops the plugin, revokes approval, and permanently deletes its plugin folder.'
    : 'Permanently deletes this extension pack file.'}
  onClose={onCancelUninstall}
>
  {#snippet actions()}
    <UiButton onclick={onCancelUninstall}>Cancel</UiButton>
    <UiButton variant="danger" onclick={onConfirmUninstall}>Uninstall</UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={resetPinTarget !== null}
  title={`Reset TOFU pin for "${resetPinTarget?.name ?? ''}"?`}
  description="Clears the pinned Ed25519 key so the next signed load can accept a rotated key. Only reset pins after verifying key rotation out-of-band."
  onClose={() => onCancelResetPin?.()}
>
  {#snippet body()}
    {#if resetPinTarget?.publicKey}
      <div class="pl-dialog-meta mono">Current pinned key: {resetPinTarget.publicKey}</div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={() => onCancelResetPin?.()}>Cancel</UiButton>
    <UiButton variant="danger" onclick={() => onConfirmResetPin?.()}>Reset pin</UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .pl-dialog-meta {
    font-size: 0.7857rem;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    color: var(--text-2);
    overflow-wrap: anywhere;
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .diff-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  .diff-old {
    color: var(--red);
    text-decoration: line-through;
  }
  .diff-new {
    color: var(--accent);
    font-weight: 600;
  }
</style>
