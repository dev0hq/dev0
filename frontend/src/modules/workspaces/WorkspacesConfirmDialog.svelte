<script lang="ts">
  import { UiAlertDialog, UiButton } from '../../components/ui';
  import type { WorkspaceInspection } from './api';

  interface Props {
    action: 'trust' | 'revoke' | 'migrate' | null;
    inspection: WorkspaceInspection | null;
    trustHookEntries: [string, string][];
    onClose: () => void;
    onConfirm: () => void;
  }

  let { action, inspection, trustHookEntries, onClose, onConfirm }: Props = $props();
</script>

<UiAlertDialog
  open={action !== null}
  title={action === 'trust'
    ? 'Approve workspace trust?'
    : action === 'revoke'
      ? 'Revoke workspace trust?'
      : 'Migrate .dev0.json to v4?'}
  description={action === 'trust'
    ? 'Trust pins this workspace to the exact SHA-256 digest of its current .dev0.json. Any future edit will require re-approval.'
    : action === 'revoke'
      ? 'Revoking trust blocks execution of workspace-declared commands until re-approved.'
      : 'Upgrades .dev0.json to schemaVersion 4 atomically and saves a backup copy of the v3 manifest.'}
  {onClose}
>
  {#snippet body()}
    {#if inspection}
      <div class="ws-dialog-meta mono">
        <div>Path: {inspection.path}</div>
        {#if action === 'trust' && inspection.manifestSha256}
          <div>SHA-256: {inspection.manifestSha256}</div>
        {/if}
        {#if action === 'trust' && trustHookEntries.length > 0}
          <div class="ws-trust-hooks">
            <div class="ws-trust-hooks-title">Declared lifecycle hooks that will run on Up / Down:</div>
            {#each trustHookEntries as [hName, hCmd] (hName)}
              <div>{hName}: {hCmd}</div>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  {/snippet}
  {#snippet actions()}
    <UiButton onclick={onClose}>Cancel</UiButton>
    <UiButton variant={action === 'revoke' ? 'danger' : 'primary'} onclick={onConfirm}>
      {action === 'trust' ? 'Approve & pin digest' : action === 'revoke' ? 'Revoke trust' : 'Migrate to v4'}
    </UiButton>
  {/snippet}
</UiAlertDialog>

<style>
  .ws-dialog-meta {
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
  .ws-trust-hooks {
    margin-top: 4px;
    padding-top: 6px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .ws-trust-hooks-title {
    color: var(--accent);
    font-family: var(--font-ui);
    font-weight: 600;
  }
</style>
