<script lang="ts">
  import { onDestroy } from 'svelte';
  import { UiButton, UiFormField, UiSelect } from '../../components/ui';
  import { workspacesApi, type VaultConflictPolicy, type WorkspaceVaultDiff, type WorkspaceVaultResult } from './api';

  const vaultPolicyItems = [
    { value: 'merge', label: 'Merge (overwrite changed, keep local-only)' },
    { value: 'overwrite', label: 'Overwrite changed' },
    { value: 'keep_local', label: 'Keep local values' },
  ];

  interface Props {
    mode: 'rotate' | 'diff';
    projectDir: string;
    vaultExists: boolean;
    onError: (msg: string) => void;
    onRotated: (res: WorkspaceVaultResult) => void;
    onApplied?: (res: WorkspaceVaultResult) => void;
  }

  let { mode, projectDir, vaultExists, onError, onRotated, onApplied }: Props = $props();

  let oldPass = $state('');
  let newPass = $state('');
  let diffPass = $state('');
  let diffResult = $state.raw<WorkspaceVaultDiff | null>(null);
  let policy = $state<VaultConflictPolicy>('merge');
  let keepRemoved = $state(true);
  let selectedKeys = $state<string[]>([]);
  let busy = $state(false);
  let lastMode = '';

  const selectableKeys = $derived(diffResult ? [...diffResult.added, ...diffResult.changed] : []);
  const selectedSet = $derived(new Set(selectedKeys));

  $effect(() => {
    if (mode !== lastMode) {
      lastMode = mode;
      oldPass = '';
      newPass = '';
      diffPass = '';
      diffResult = null;
      selectedKeys = [];
      policy = 'merge';
      keepRemoved = true;
    }
  });

  onDestroy(() => {
    oldPass = '';
    newPass = '';
    diffPass = '';
    diffResult = null;
    selectedKeys = [];
  });

  function toggleKey(key: string) {
    if (selectedSet.has(key)) {
      selectedKeys = selectedKeys.filter((k) => k !== key);
    } else {
      selectedKeys = [...selectedKeys, key];
    }
  }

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
    if (diffPass.length < 12) {
      onError('Passphrase must be at least 12 characters.');
      return;
    }
    busy = true;
    onError('');
    diffResult = null;
    selectedKeys = [];
    try {
      const res = await workspacesApi.diffWorkspaceVault(projectDir, diffPass);
      diffResult = res;
      selectedKeys = [...res.added, ...res.changed];
    } catch (err) {
      onError(String(err));
    } finally {
      busy = false;
    }
  }

  async function handleApply() {
    if (diffPass.length < 12) {
      onError('Enter the vault passphrase to apply changes.');
      return;
    }
    busy = true;
    onError('');
    try {
      const res = await workspacesApi.unsealWorkspaceVaultWithOptions(projectDir, diffPass, {
        conflictPolicy: policy,
        keepRemoved: policy === 'merge' ? true : keepRemoved,
        selectedKeys: selectableKeys.length > 0 ? selectedKeys : undefined,
      });
      diffPass = '';
      diffResult = null;
      selectedKeys = [];
      onApplied?.(res);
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
    <input id="ws-vault-diff-pass" class="ui-input" type="password" autocomplete="off" bind:value={diffPass} />
  </UiFormField>
  {#if diffResult}
    <div class="vault-diff-box mono" role="status">
      <div class="vault-diff-controls">
        <div class="vault-opt">
          <span class="muted">Conflicts:</span>
          <UiSelect
            items={vaultPolicyItems}
            value={policy}
            compact={true}
            disabled={busy}
            ariaLabel="Vault conflict policy"
            onValueChange={(next) => (policy = next as VaultConflictPolicy)}
          />
        </div>
        {#if policy === 'overwrite'}
          <label class="vault-opt">
            <input type="checkbox" bind:checked={keepRemoved} disabled={busy} />
            <span>Keep keyring-only keys</span>
          </label>
        {/if}
      </div>

      {#if diffResult.added.length > 0}
        <div class="vault-diff-group">
          <span class="badge ok">Added ({diffResult.added.length})</span>
          <div class="vault-diff-keys">
            {#each diffResult.added as k (k)}
              <label class="vault-key-opt">
                <input type="checkbox" checked={selectedSet.has(k)} onchange={() => toggleKey(k)} disabled={busy} />
                <span>{k}</span>
              </label>
            {/each}
          </div>
        </div>
      {/if}
      {#if diffResult.changed.length > 0}
        <div class="vault-diff-group">
          <span class="badge warn">Changed ({diffResult.changed.length})</span>
          <div class="vault-diff-keys">
            {#each diffResult.changed as k (k)}
              <label class="vault-key-opt">
                <input type="checkbox" checked={selectedSet.has(k)} onchange={() => toggleKey(k)} disabled={busy} />
                <span>{k}</span>
              </label>
            {/each}
          </div>
        </div>
      {/if}
      <div class="muted">
        Removed from vault ({diffResult.removed.length}): {diffResult.removed.join(', ') || 'none'}
      </div>
      <div class="muted">Unchanged ({diffResult.unchanged.length}): {diffResult.unchanged.join(', ') || 'none'}</div>
    </div>
  {/if}
  <div class="vault-manage-acts">
    <UiButton
      variant={diffResult ? 'ghost' : 'primary'}
      icon="search"
      loading={busy}
      disabled={busy || !vaultExists || diffPass.length < 12}
      onclick={() => void handleDiff()}
    >
      Compare against Keyring
    </UiButton>
    {#if diffResult && onApplied}
      <UiButton
        variant="primary"
        icon="unlock"
        loading={busy}
        disabled={busy ||
          !vaultExists ||
          diffPass.length < 12 ||
          (selectableKeys.length > 0 && selectedKeys.length === 0)}
        onclick={() => void handleApply()}
      >
        Apply to Keyring
      </UiButton>
    {/if}
  </div>
{/if}

<style>
  .vault-manage-acts {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  .vault-diff-box {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg-deep);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .vault-diff-controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .vault-opt {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.7857rem;
  }
  .vault-diff-group {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .vault-diff-keys {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 10px;
  }
  .vault-key-opt {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    cursor: pointer;
  }
  .vault-key-opt input,
  .vault-opt input[type='checkbox'] {
    accent-color: var(--accent);
  }
</style>
