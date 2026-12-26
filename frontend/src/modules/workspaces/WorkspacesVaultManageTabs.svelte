<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiButton, UiFormField } from '../../components/ui';
  import { workspacesApi, type WorkspaceVaultDiff, type WorkspaceVaultResult } from './api';

  interface Props {
    mode: 'rotate' | 'diff';
    projectDir: string;
    vaultExists: boolean;
    onError: (msg: string) => void;
    onRotated: (res: WorkspaceVaultResult) => void;
  }

  let { mode, projectDir, vaultExists, onError, onRotated }: Props = $props();

  let oldPass = $state('');
  let newPass = $state('');
  let diffResult = $state.raw<WorkspaceVaultDiff | null>(null);
  let busy = $state(false);
  let lastMode = '';

  $effect(() => {
    if (mode !== lastMode) {
      lastMode = mode;
      oldPass = '';
      newPass = '';
      diffResult = null;
    }
  });

  onDestroy(() => {
    oldPass = '';
    newPass = '';
    diffResult = null;
  });

  async function handleRotate() {
    if (oldPass.length < 12 || newPass.length < 12) {
      onError('Both passphrases must be at least 12 characters.');
      return;
    }
    busy = true;
    onError('');
    try {
      const res = await workspacesApi.rotateWorkspaceVaultPassphrase(projectDir, oldPass, newPass);
      oldPass = '';
      newPass = '';
      onRotated(res);
    } catch (err) {
      onError(String(err));
    } finally {
      busy = false;
    }
  }

  async function handleDiff() {
    if (oldPass.length < 12) {
      onError('Passphrase must be at least 12 characters.');
      return;
    }
    busy = true;
    onError('');
    diffResult = null;
    try {
      diffResult = await workspacesApi.diffWorkspaceVault(projectDir, oldPass);
      oldPass = '';
    } catch (err) {
      onError(String(err));
    } finally {
      busy = false;
    }
  }
</script>

{#if mode === 'rotate'}
  <UiFormField label="Current passphrase (min 12 chars)" forId="ws-vault-old-pass">
    <input id="ws-vault-old-pass" class="ui-input" type="password" autocomplete="off" bind:value={oldPass} />
  </UiFormField>
  <UiFormField label="New passphrase (min 12 chars)" forId="ws-vault-new-pass">
    <input id="ws-vault-new-pass" class="ui-input" type="password" autocomplete="off" bind:value={newPass} />
  </UiFormField>
  <div class="vault-manage-acts">
    <UiButton
      variant="primary"
      icon="key"
      loading={busy}
      disabled={busy || !vaultExists || oldPass.length < 12 || newPass.length < 12}
      onclick={() => void handleRotate()}
    >
      Rotate passphrase
    </UiButton>
  </div>
{:else}
  <UiFormField label="Vault passphrase (min 12 chars)" forId="ws-vault-diff-pass">
    <input id="ws-vault-diff-pass" class="ui-input" type="password" autocomplete="off" bind:value={oldPass} />
  </UiFormField>
  {#if diffResult}
    <div class="vault-diff-box mono" role="status">
      <div>Added in vault ({diffResult.added.length}): {diffResult.added.join(', ') || 'none'}</div>
      <div>Removed from vault ({diffResult.removed.length}): {diffResult.removed.join(', ') || 'none'}</div>
      <div>Changed ({diffResult.changed.length}): {diffResult.changed.join(', ') || 'none'}</div>
      <div class="muted">Unchanged ({diffResult.unchanged.length}): {diffResult.unchanged.join(', ') || 'none'}</div>
    </div>
  {/if}
  <div class="vault-manage-acts">
    <UiButton
      variant="primary"
      icon="search"
      loading={busy}
      disabled={busy || !vaultExists || oldPass.length < 12}
      onclick={() => void handleDiff()}
    >
      Compare against Keyring
    </UiButton>
  </div>
{/if}

<style>
  .vault-manage-acts {
    display: flex;
    justify-content: flex-end;
  }
  .vault-diff-box {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
</style>
